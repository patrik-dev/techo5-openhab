package radio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// ErrUnreachable is returned when a station cannot be played: its address is refused or is not
// audio, or its stream broke off and did not come back after the reconnects.
var ErrUnreachable = errors.New("radio: station unreachable")

// errNoDecoder: ffmpeg could not be started at all.
var errNoDecoder = errors.New("decoder not started")

// errOutput: the sink refused audio for a reason other than the end of Run's context. Run ends at once.
var errOutput = errors.New("radio: sound output failed")

// errFeedPanic ends a play whose feeder or pump panicked (logged by safego).
var errFeedPanic = errors.New("radio: internal error")

// Reconnects: after a stream breaks off it is fetched again after each of these pauses in turn; one
// more break ends the station. A stream that played for stableAfter has its count reset.
var backoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

const (
	stableAfter  = time.Minute
	defaultStall = 15 * time.Second // no PCM for this long (from the start of a connection): reconnect
)

// clock is time for the reconnect pauses (a fake in tests).
type clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type options struct {
	client   *http.Client
	pol      policy
	start    starter
	clk      clock
	termWait time.Duration
	stall    time.Duration
	reload   time.Duration // HLS playlist reload interval; 0: from the playlist
}

// source plays one station.
type source struct {
	st Station
	options

	mu      sync.Mutex
	paused  bool
	endConn context.CancelFunc // ends the current connection (nil between connections)
	wake    chan struct{}      // Resume after Pause
}

// NewSource returns a music.Source (kind "radio") that plays st: Go fetches the stream, HLS playlists
// and segments included (internet addresses only, ICY titles reported through meta), and the image's
// ffmpeg, as techo5-video, decodes the bytes from its stdin. A broken stream is fetched again after 1, 2 and 4 s;
// then Run returns ErrUnreachable. Pause stops the sound and the connection but keeps the station;
// Resume connects again. Next returns music.ErrUnsupported.
func NewSource(st Station) music.Source {
	return newSource(st, options{client: defaultClient, pol: defaultPolicy, start: startDecoder,
		clk: realClock{}, termWait: defaultTermWait, stall: defaultStall})
}

func newSource(st Station, o options) *source {
	return &source{st: st, options: o, wake: make(chan struct{}, 1)}
}

func (s *source) Kind() string { return "radio" }

func (s *source) Next() error { return music.ErrUnsupported }

func (s *source) Pause() error {
	s.mu.Lock()
	s.paused = true
	end := s.endConn
	s.mu.Unlock()
	if end != nil {
		end()
	}
	return nil
}

func (s *source) Resume() error {
	s.mu.Lock()
	was := s.paused
	s.paused = false
	s.mu.Unlock()
	if was {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *source) isPaused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Run plays the station until ctx ends (nil), the address is refused, or the stream stays broken
// (ErrUnreachable). Errors carry no address.
func (s *source) Run(ctx context.Context, out music.Sink, meta func(music.Track)) error {
	tm := &titles{st: s.st.Name, meta: meta}
	tm.report("")
	failures := 0
	for {
		if err := s.waitWhilePaused(ctx, out); err != nil {
			return nil
		}
		started := s.clk.Now()
		err := s.connection(ctx, out, tm)
		if ctx.Err() != nil {
			return nil
		}
		if s.isPaused() {
			continue
		}
		if errors.Is(err, errOutput) {
			return err
		}
		if err != nil && final(err) {
			return fmt.Errorf("%w: %s", ErrUnreachable, why(err))
		}
		if s.clk.Now().Sub(started) >= stableAfter {
			failures = 0
		}
		reason := "stream ended"
		if err != nil {
			reason = why(err)
		}
		if failures >= len(backoff) {
			return fmt.Errorf("%w: %s", ErrUnreachable, reason)
		}
		slog.Warn("radio: stream broke off, reconnecting", "station", s.st.Name, "try", failures+1, "why", reason)
		if s.clk.Sleep(ctx, backoff[failures]) != nil {
			return nil
		}
		failures++
	}
}

// waitWhilePaused flushes the sink and waits for Resume while paused; it fails when ctx ends.
func (s *source) waitWhilePaused(ctx context.Context, out music.Sink) error {
	flushed := false
	for s.isPaused() {
		if !flushed {
			out.Flush()
			flushed = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.wake:
		}
	}
	return ctx.Err()
}

// connection plays one connection to the station: it ends when the stream or the decoder ends, when
// no audio came for the stall time, on Pause, or with ctx. ffmpeg is always stopped and reaped, and
// every goroutine it started has returned, before it returns.
func (s *source) connection(ctx context.Context, out music.Sink, tm *titles) error {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.paused {
		s.mu.Unlock()
		return nil
	}
	s.endConn = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.endConn = nil
		s.mu.Unlock()
	}()

	in, err := s.open(cctx)
	if err != nil {
		return err
	}
	d, err := s.start(ffmpegArgs())
	if err != nil {
		in.body.Close()
		slog.Warn("radio: decoder did not start", "why", redact(err.Error()))
		return errNoDecoder
	}

	var feeding sync.WaitGroup
	var feedErr error // read error of the stream (not of ffmpeg's stdin); valid after feeding.Wait
	feeding.Add(1)
	safego.Go("radio feeder", func() {
		defer feeding.Done()
		defer d.stdin.Close() // ffmpeg decodes what it has and ends
		defer in.body.Close()
		r := &readErr{r: newICYReader(in.body, in.metaint, tm.report)}
		if safego.Run("radio feeder", func() { _, _ = io.Copy(d.stdin, r) }) {
			r.err = errFeedPanic
		}
		feedErr = r.err
	})
	var last atomic.Int64 // UnixNano of the start or of the last PCM block
	last.Store(time.Now().UnixNano())
	var drain atomic.Bool
	sinkErr := make(chan error, 1)
	pumped := make(chan error, 1)
	safego.Go("radio audio", func() {
		err := errFeedPanic // if pump panics: the source ends with an error instead of hanging
		safego.Run("radio audio", func() { err = pump(d.stdout, out, &last, &drain, sinkErr) })
		pumped <- err
	})

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var result error
	pumpDone := false
wait:
	for {
		select {
		case result = <-pumped:
			pumpDone = true
			break wait
		case err := <-sinkErr:
			if ctx.Err() == nil && cctx.Err() == nil {
				result = fmt.Errorf("%w: %s", errOutput, redact(err.Error()))
			}
			break wait
		case <-cctx.Done():
			break wait
		case <-tick.C:
			if time.Since(time.Unix(0, last.Load())) > s.stall {
				result = errors.New("no audio")
				break wait
			}
		}
	}
	// From here on the output is only drained: ffmpeg blocked on a full pipe would not get to its
	// SIGTERM, and the sink no longer wants audio.
	drain.Store(true)
	cancel() // ends the fetch
	d.stop(s.termWait)
	_ = d.stdout.Close()
	if !pumpDone {
		if e := <-pumped; result == nil {
			result = e
		}
	}
	feeding.Wait()
	if final(feedErr) && !errors.Is(result, errOutput) {
		return feedErr // e.g. an HLS segment redirected into the LAN
	}
	if result == nil || errors.Is(result, io.EOF) || errors.Is(result, io.ErrUnexpectedEOF) || errors.Is(result, os.ErrClosed) {
		if e := d.errs(); e != "" {
			return errors.New(redact(e))
		}
		return nil
	}
	return result
}

// readErr remembers the error its reader ended with.
type readErr struct {
	r   io.Reader
	err error
}

func (r *readErr) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// pump reads PCM from the decoder and writes it to out in 20 ms blocks until the decoder's output
// ends. Once out fails (reported once on sinkErr) or drain is set, it only reads and drops.
func pump(r io.Reader, out music.Sink, last *atomic.Int64, drain *atomic.Bool, sinkErr chan<- error) error {
	buf := make([]byte, blockBytes)
	pcm := make([]int16, blockBytes/2)
	for {
		n, err := io.ReadFull(r, buf)
		n &^= 1
		if n > 0 && !drain.Load() {
			for i := 0; i < n/2; i++ {
				pcm[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
			}
			last.Store(time.Now().UnixNano())
			if werr := out.WritePCM(pcm[:n/2]); werr != nil {
				drain.Store(true)
				sinkErr <- werr
			}
		}
		if err != nil {
			return err
		}
	}
}

// titles turns ICY titles into tracks for meta, each change once (also across reconnects).
type titles struct {
	st   string
	meta func(music.Track)

	mu   sync.Mutex
	sent bool
	last string
}

func (t *titles) report(title string) {
	t.mu.Lock()
	if t.sent && title == t.last {
		t.mu.Unlock()
		return
	}
	t.sent, t.last = true, title
	t.mu.Unlock()
	artist, name := splitTitle(title)
	t.meta(music.Track{Source: "radio", Station: t.st, Artist: artist, Title: name})
}
