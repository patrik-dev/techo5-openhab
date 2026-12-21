package camera

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// A frame is panel-shaped, as display.FrameScene wants it: 480x960, 4 bytes per pixel (BGRA).
const (
	FrameWidth  = 480
	FrameHeight = 960
	FrameSize   = FrameWidth * FrameHeight * 4
)

// Stream is a camera's live picture.
//
// Frames delivers the newest frame only: one not taken before the next is decoded is dropped. A frame
// received stays as it is until the next one is received from Frames; then its buffer is reused. The
// channel is closed when the stream ends. Close stops the decoder and waits for it; it may be called
// more than once and from any goroutine.
type Stream interface {
	Frames() <-chan []byte
	Close() error
}

// ffmpegPath is the image's decoder (32-bit build; cronos runs a 32-bit kernel).
var ffmpegPath = "/usr/local/bin/techo5-ffmpeg"

// termWait is how long the decoder has to end after SIGTERM before it is killed.
var termWait = 2 * time.Second

// OpenStream starts the image's ffmpeg on the camera's RTSP stream (TCP), as the unprivileged decoder
// user, limited and niced as TECHO5 runs it, and reads raw panel-shaped BGRA frames from it. The
// stream ends when ctx ends. The address with the login is only ever an argument of ffmpeg.
func OpenStream(ctx context.Context, c config.Camera) (Stream, error) {
	out, p, errs, err := startDecoder(ffmpegArgs(rtspURL(c)))
	if err != nil {
		return nil, err
	}
	s := newStream(out, p, c, errs)
	safego.Go("camera stream close", func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.closed:
		}
	})
	return s, nil
}

// rtspURL is a Dahua station's stream: main (subtype=0) or sub (subtype=1).
func rtspURL(c config.Camera) string {
	sub := "0"
	if c.Stream == config.StreamSub {
		sub = "1"
	}
	u := url.URL{Scheme: "rtsp", Host: c.Host, Path: "/cam/realmonitor", RawQuery: "channel=1&subtype=" + sub}
	if c.User != "" {
		u.User = url.UserPassword(c.User, c.Password)
	}
	return u.String()
}

// ffmpegArgs decodes the RTSP stream to raw panel-shaped BGRA on standard output, without sound.
// ffmpeg says only errors: its banner and stream info would repeat the address.
func ffmpegArgs(addr string) []string {
	return []string{
		"-hide_banner", "-nostats", "-loglevel", "error",
		"-rtsp_transport", "tcp", "-i", addr, "-an",
		"-vf", "transpose=1,scale=480:960", "-pix_fmt", "bgra", "-f", "rawvideo", "pipe:1",
	}
}

// limits and niceness are TECHO5's for its decoder (internal/feature/video/proc.go): memory well under
// what the device has, no files, no core, few descriptors; below the daemon in priority.
var limits = []string{"-v 655360", "-f 0", "-c 0", "-n 64"}

const niceness = "5"

// shellPath starts the decoder (wrap).
var shellPath = "/bin/sh"

// wrap runs path through the shell, which lowers its own limits and niceness and then execs path: the
// decoder starts bounded. The script is fixed; path and args (the address among them) reach it as its
// arguments ("$0" "$@"), never as text it runs.
func wrap(path string, args []string) (string, []string) {
	script := "echo 1000 > /proc/self/oom_score_adj && "
	for _, l := range limits {
		script += "ulimit " + l + " && "
	}
	script += `exec nice -n ` + niceness + ` "$0" "$@"`
	return shellPath, append([]string{"-c", script, path}, args...)
}

// process is a started decoder.
type process interface {
	Terminate() error        // SIGTERM to its process group
	Kill() error             // SIGKILL to its process group
	Exited() <-chan struct{} // closed once it has been waited for
}

// stream reads frames from a decoder's output.
type stream struct {
	cam    config.Camera
	out    io.ReadCloser
	p      process
	errs   func() string // what the decoder said last (nil: nothing)
	frames chan []byte
	ready  chan struct{}

	bufs [3][]byte // one being read, one in frames, one held by the receiver

	mu       sync.Mutex
	stopping bool

	readDone chan struct{}
	once     sync.Once
	closed   chan struct{}
}

// newStream reads frames from out, the output of p; errs (may be nil) is what p said last.
func newStream(out io.ReadCloser, p process, c config.Camera, errs func() string) *stream {
	s := &stream{
		cam:      c,
		out:      out,
		p:        p,
		errs:     errs,
		frames:   make(chan []byte, 1),
		ready:    make(chan struct{}, 1),
		readDone: make(chan struct{}),
		closed:   make(chan struct{}),
	}
	for i := range s.bufs {
		s.bufs[i] = make([]byte, FrameSize)
	}
	safego.Go("camera stream read", s.read)
	return s
}

func (s *stream) Frames() <-chan []byte { return s.frames }

// Ready signals (without blocking, buffer of 1) that a frame is waiting; it is closed when the stream
// ends, after Frames.
func (s *stream) Ready() <-chan struct{} { return s.ready }

// read reads whole frames into three reused buffers and keeps the newest in frames.
func (s *stream) read() {
	defer close(s.readDone)
	defer close(s.ready)
	defer close(s.frames)
	inChan, held := -1, -1
	for {
		w := 0
		for w == inChan || w == held {
			w++
		}
		if _, err := io.ReadFull(s.out, s.bufs[w]); err != nil {
			s.ended(err)
			return
		}
		select {
		case <-s.frames: // not taken: its buffer is free again
		default:
			if inChan >= 0 {
				held = inChan // taken: the receiver holds it until it takes the next
			}
		}
		s.frames <- s.bufs[w] // only this goroutine sends, and the channel is empty now
		inChan = w
		select {
		case s.ready <- struct{}{}:
		default:
		}
	}
}

// ended logs why the decoder's output ended, unless Close ended it.
func (s *stream) ended(err error) {
	s.mu.Lock()
	stopping := s.stopping
	s.mu.Unlock()
	if stopping {
		return
	}
	// What the decoder said is complete once it has been waited for (usually it already has).
	t := time.NewTimer(termWait)
	select {
	case <-s.p.Exited():
	case <-t.C:
	}
	t.Stop()
	why := ""
	if s.errs != nil {
		why = s.errs()
	}
	if why == "" {
		why = err.Error()
	}
	slog.Warn("camera: live stream ended", "why", clip(redact(s.cam, why), maxWhy))
}

// maxWhy bounds a logged reason. It is cut only after redaction, so a cut cannot leave part of a
// password behind.
const maxWhy = 300

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// Close stops the decoder: SIGTERM, after termWait SIGKILL, then waits for it and for the reader.
func (s *stream) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.stopping = true
		s.mu.Unlock()
		_ = s.p.Terminate()
		select {
		case <-s.p.Exited():
		case <-time.After(termWait):
			_ = s.p.Kill()
			<-s.p.Exited()
		}
		_ = s.out.Close() // unblocks the reader if anything still holds the pipe's write end
		<-s.readDone
		close(s.closed)
	})
	<-s.closed
	return nil
}

// userinfo matches the login part of any URL.
var userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s@]*@`)

// Redact removes the camera's password, raw or escaped, and the login of any URL from s. Everything
// logged about a camera goes through it.
func Redact(c config.Camera, s string) string { return redact(c, s) }

func redact(c config.Camera, s string) string {
	s = userinfo.ReplaceAllString(s, "${1}[redacted]@")
	if c.Password == "" {
		return s
	}
	forms := []string{
		c.Password,
		url.QueryEscape(c.Password),
		url.PathEscape(c.Password),
		strings.TrimPrefix(url.UserPassword("", c.Password).String(), ":"),
	}
	for _, f := range forms {
		if f != "" {
			s = strings.ReplaceAll(s, f, "[redacted]")
		}
	}
	return s
}
