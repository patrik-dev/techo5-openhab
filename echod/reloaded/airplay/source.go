package airplay

// Herkunft: TECHO5 internal/feature/streaming/audio.go (pump, drain, Stand fefb1019) and
// airplay.go (airplayPending). Without media,
// Home Assistant and the per-track gain (level: shairport-sync passes the audio as it comes).

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/audio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// Kind is the music source kind of AirPlay.
const Kind = "airplay"

// What shairport-sync sends: S16LE stereo at 44.1 kHz; the player takes 48 kHz.
const (
	inRate         = 44100
	outRate        = 48000
	channels       = 2
	frameBytes     = channels * 2
	bytesPerSecond = inRate * frameBytes
)

// setAside is how long the sender must be quiet before what it sends counts as asked for again, after
// something else took the speaker from it (TECHO5 setAside); and how long a source waits for audio
// before its track is over, unless the sender said it paused.
var setAside = 2 * time.Second

// pendingEvery is how often the source tells the AirPlay 2 receiver how much is still to be heard while
// no audio moves; every chunk read or queued tells it at once (tookIn, passed).
const pendingEvery = 100 * time.Millisecond

var errOutput = errors.New("airplay: sound output failed")

// pacer keeps reading at real time: what is thrown away is not read faster than it would play.
type pacer struct {
	start time.Time
	n     int64
}

// pace counts n bytes and waits until they would have played.
func (r *Receiver) pace(ctx context.Context, p *pacer, n int) {
	now := r.now()
	if p.start.IsZero() {
		p.start, p.n = now, 0
	}
	p.n += int64(n)
	switch ahead := time.Duration(p.n)*time.Second/bytesPerSecond - now.Sub(p.start); {
	case ahead > 0:
		r.sleep(ctx, ahead)
	case ahead < -time.Second:
		p.start = time.Time{} // the sender stalled: paced from now, not caught up
	}
}

// pump reads shairport-sync's audio until r ends, handing it to the AirPlay source (deliver).
func (r *Receiver) pump(ctx context.Context, rd io.Reader) {
	buf := make([]byte, 16384)
	r.inFlight.Store(0)
	var drain pacer
	for {
		n, err := rd.Read(buf)
		if n > 0 {
			r.tookIn(n)
			if r.deliver(ctx, buf[:n]) {
				drain = pacer{}
			} else {
				r.pace(ctx, &drain, n)
				r.passed(n)
			}
		}
		if err != nil {
			return
		}
	}
}

// deliver hands chunk to the AirPlay source, starting one (which ends the radio) when the audio is
// asked for: not silenced, and not set aside after something else took the speaker. It says whether the
// chunk was taken (the source then counts it out of flight); one that was not is thrown away at real
// time by the caller.
func (r *Receiver) deliver(ctx context.Context, chunk []byte) bool {
	r.mu.Lock()
	now := r.now()
	if r.aside && !r.lastAudio.IsZero() && now.Sub(r.lastAudio) >= setAside {
		r.aside = false // quiet long enough: what comes now is asked for again
	}
	r.lastAudio = now
	src := r.src
	if src == nil && !r.silenced && !r.aside && ctx.Err() == nil {
		src = r.newSource()
		r.src = src
		r.mu.Unlock()
		if err := r.player.Play(ctx, src); err != nil {
			r.mu.Lock()
			if r.src == src {
				r.src = nil
			}
			r.mu.Unlock()
			return false
		}
	} else {
		r.mu.Unlock()
	}
	if src == nil {
		return false
	}
	cp := getChunk(chunk)
	select {
	case src.in <- cp:
		return true
	case <-src.done:
		putChunk(cp)
		return false
	}
}

// chunks are the pieces of audio on their way from the pump to the source, used again: shairport-sync
// writes about 125 a second, and a new one each time made garbage at 750 KB a second.
var chunks = sync.Pool{New: func() any { return new([]byte) }}

// getChunk is a copy of b from the pool; the source gives it back with putChunk once it is converted.
func getChunk(b []byte) *[]byte {
	p := chunks.Get().(*[]byte)
	*p = append((*p)[:0], b...)
	return p
}

func putChunk(p *[]byte) { chunks.Put(p) }

// source is AirPlay as a music source: what shairport-sync sends while a sender plays.
type source struct {
	r    *Receiver
	in   chan *[]byte  // from the pool (getChunk); the source puts each back
	end  chan struct{} // closed when the receiver ends the track (finish)
	once sync.Once
	done chan struct{} // closed when Run has returned

	mu           sync.Mutex
	meta         func(music.Track)
	localPaused  bool // paused here: the audio is thrown away at real time
	senderPaused bool // the sender said it paused
	fresh        bool // the next audio heard is a start (Started)
}

func (r *Receiver) newSource() *source {
	return &source{r: r, in: make(chan *[]byte), end: make(chan struct{}), done: make(chan struct{}), fresh: true}
}

func (s *source) Kind() string { return Kind }

// Pause mutes the sender here: it sends on, and what it sends is thrown away at real time, so
// Resume goes on at the sender's present point.
func (s *source) Pause() error  { s.setLocalPaused(true); return nil }
func (s *source) Resume() error { s.setLocalPaused(false); return nil }

// Next is not possible here: only the sender skips (P6-R5).
func (s *source) Next() error { return music.ErrUnsupported }

func (s *source) setLocalPaused(v bool) {
	s.mu.Lock()
	s.localPaused = v
	s.mu.Unlock()
}

func (s *source) setSenderPaused(v bool) {
	s.mu.Lock()
	s.senderPaused = v
	s.mu.Unlock()
}

func (s *source) setFresh() {
	s.mu.Lock()
	s.fresh = true
	s.mu.Unlock()
}

func (s *source) finish() { s.once.Do(func() { close(s.end) }) }

func (s *source) ended() bool {
	select {
	case <-s.end:
		return true
	default:
		return false
	}
}

func (s *source) metaFunc() func(music.Track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}

// Run plays what shairport-sync sends, resampled to 48 kHz, until ctx ends, the receiver ends the
// track (session over, silenced), or the sender is quiet for setAside without having paused. With every
// chunk, and every pendingEvery, it tells the AirPlay 2 receiver how much is still to be heard.
func (s *source) Run(ctx context.Context, out music.Sink, meta func(music.Track)) error {
	defer close(s.done)
	defer func() { s.r.detach(s, ctx.Err() != nil && !s.ended()) }()
	s.mu.Lock()
	s.meta = meta
	s.mu.Unlock()
	meta(s.r.track())
	conv := audio.NewConverter(inRate, outRate, channels)
	tick := time.NewTicker(pendingEvery)
	defer tick.Stop()
	quiet := time.NewTimer(setAside)
	defer quiet.Stop()
	// The buffers are used again from chunk to chunk: the bytes left of a frame cut short and the
	// chunk after them, the samples, and what the converter gives. WritePCM does not keep what it is
	// given (music.Sink).
	var work, rest []byte
	var pcm, o []int16
	var drop pacer
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.end:
			return nil
		case <-tick.C:
			s.r.tellPending()
		case <-quiet.C:
			s.mu.Lock()
			paused := s.senderPaused
			s.mu.Unlock()
			if !paused {
				return nil
			}
			quiet.Reset(setAside)
		case c := <-s.in:
			quiet.Reset(setAside)
			n := len(*c)
			s.mu.Lock()
			muted := s.localPaused
			s.mu.Unlock()
			if muted {
				s.r.pace(ctx, &drop, n)
				putChunk(c)
				s.r.passed(n)
				continue
			}
			drop = pacer{}
			work = append(append(work[:0], rest...), *c...)
			putChunk(c)
			whole := len(work) / frameBytes * frameBytes
			pcm = slices.Grow(pcm[:0], whole/2)[:whole/2]
			for i := range pcm {
				pcm[i] = int16(binary.LittleEndian.Uint16(work[2*i:]))
			}
			rest = append(rest[:0], work[whole:]...)
			o = conv.Run(pcm, o[:0])
			if len(o) == 0 {
				s.r.passed(n)
				continue
			}
			err := out.WritePCM(o)
			s.r.passed(n)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return errOutput
			}
			s.mu.Lock()
			fresh := s.fresh
			s.fresh = false
			s.mu.Unlock()
			if fresh {
				s.r.markStarted()
			}
		}
	}
}

// tookIn counts n bytes read from the receiver's pipe and tells the receiver at once: it sees they have
// left the pipe, and what it is not told of it takes for played. Told only every 100 ms it saw itself up
// to 300 ms off, kept correcting what was right, and skipped: heard as soon as a second speaker plays
// along.
func (r *Receiver) tookIn(n int) {
	r.inFlight.Add(int64(n))
	r.tellPending()
}

// passed counts n bytes out of flight, queued for the speaker or thrown away, and tells the receiver.
func (r *Receiver) passed(n int) {
	r.inFlight.Add(-int64(n))
	r.tellPending()
}

// tellPending writes how much of the audio taken so far is still to be heard, queued or on its way to
// the queue, for the AirPlay 2 receiver (SPS_STDOUT_DELAY_FILE), while it runs.
func (r *Receiver) tellPending() {
	r.tellMu.Lock()
	defer r.tellMu.Unlock()
	f := r.pendingOut.Load()
	if f == nil || r.o.Pending == nil {
		return
	}
	flying := time.Duration(max(r.inFlight.Load(), 0)) * time.Second / bytesPerSecond
	writePending(f, r.o.Pending()+flying, r.now())
}

// writePending writes the delay file as TECHO5 does (airplayPending): nanoseconds pending and the
// wall-clock nanosecond that was true at, rewritten at the front.
func writePending(f io.WriterAt, pending time.Duration, at time.Time) {
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%019d %019d\n", pending.Nanoseconds(), at.UnixNano())), 0)
}
