package camera

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// fakeProc stands in for ffmpeg: it records signals and exits on SIGTERM unless told to ignore it.
type fakeProc struct {
	mu         sync.Mutex
	signals    []string
	ignoreTerm bool
	exited     chan struct{}
	once       sync.Once
}

func newFakeProc() *fakeProc { return &fakeProc{exited: make(chan struct{})} }

func (p *fakeProc) exit() { p.once.Do(func() { close(p.exited) }) }

func (p *fakeProc) Terminate() error {
	p.mu.Lock()
	p.signals = append(p.signals, "TERM")
	ignore := p.ignoreTerm
	p.mu.Unlock()
	if !ignore {
		p.exit()
	}
	return nil
}

func (p *fakeProc) Kill() error {
	p.mu.Lock()
	p.signals = append(p.signals, "KILL")
	p.mu.Unlock()
	p.exit()
	return nil
}

func (p *fakeProc) Exited() <-chan struct{} { return p.exited }

func (p *fakeProc) got() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.signals...)
}

func frameOf(b byte) []byte {
	f := make([]byte, FrameSize)
	for i := range f {
		f[i] = b
	}
	return f
}

func TestStreamDeliversWholeFramesOnly(t *testing.T) {
	r, w := io.Pipe()
	p := newFakeProc()
	s := newStream(r, p, config.Camera{}, nil)
	go func() {
		_, _ = w.Write(frameOf(1))
		_, _ = w.Write(frameOf(2)[:FrameSize/2]) // cut off: never delivered
		_ = w.Close()
		p.exit()
	}()
	var got []byte
	for f := range s.Frames() {
		if len(f) != FrameSize {
			t.Fatalf("frame of %d bytes, want %d", len(f), FrameSize)
		}
		got = append(got, f[0])
	}
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("frames %v, want [1]", got)
	}
	select {
	case _, ok := <-s.Ready():
		for ok {
			_, ok = <-s.Ready()
		}
	case <-time.After(time.Second):
		t.Fatal("Ready not closed after the stream ended")
	}
	p.exit()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// The frame last received stays intact while the reader reads all the others (it may be on the
// panel), and the next one received is among the newest: older ones are dropped.
func TestStreamKeepsReceivedFrameAndNewestOnly(t *testing.T) {
	r, w := io.Pipe()
	p := newFakeProc()
	s := newStream(r, p, config.Camera{}, nil)
	defer s.Close()
	written := make(chan struct{})
	go func() {
		defer close(written)
		for i := 1; i <= 10; i++ {
			// io.Pipe: a Write returns only once the reader has taken all of it.
			if _, err := w.Write(frameOf(byte(i))); err != nil {
				return
			}
		}
	}()
	var held []byte
	select {
	case held = <-s.Frames():
	case <-time.After(2 * time.Second):
		t.Fatal("no frame")
	}
	first := held[0]
	select {
	case <-written: // all ten read into the reader's buffers while we hold the first
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not read all frames while one was held")
	}
	for i, b := range held {
		if b != first {
			t.Fatalf("held frame overwritten at byte %d: %d, want %d", i, b, first)
		}
	}
	// The tenth may still be on its way into the channel; nothing older than the ninth may come.
	next := <-s.Frames()
	if next[0] < 9 {
		t.Fatalf("next frame is %d, want 9 or 10 (older ones dropped)", next[0])
	}
	if next[0] == 9 {
		select {
		case next = <-s.Frames():
		case <-time.After(2 * time.Second):
			t.Fatal("newest frame not delivered")
		}
		if next[0] != 10 {
			t.Fatalf("newest frame is %d, want 10", next[0])
		}
	}
}

// When ffmpeg exits on its own, the logged reason is what it said (redacted), not the pipe's EOF.
func TestStreamEndLogsDecoderReason(t *testing.T) {
	logs := captureLogs(t)
	c := config.Camera{User: "admin", Password: "Geheim-123"}
	r, w := io.Pipe()
	p := newFakeProc()
	said := "rtsp://admin:Geheim-123@192.0.2.7/cam/realmonitor: Connection refused"
	s := newStream(r, p, c, func() string { return said })
	_ = w.Close()
	p.exit()
	for range s.Frames() {
	}
	out := logs.String()
	if !strings.Contains(out, "Connection refused") || strings.Contains(out, "EOF") {
		t.Fatalf("log does not give ffmpeg's reason:\n%s", out)
	}
	if strings.Contains(out, "Geheim") {
		t.Fatalf("log carries the password:\n%s", out)
	}
	_ = s.Close()
}

// A long line is redacted before it is cut, so a cut inside the login leaves no part of it.
func TestStreamEndRedactsBeforeCut(t *testing.T) {
	logs := captureLogs(t)
	c := config.Camera{User: "admin", Password: "Geheim-123"}
	pre := "rtsp://admin:Gehe"
	said := strings.Repeat("x", maxWhy-len(pre)) + "rtsp://admin:Geheim-123@192.0.2.7/cam: 401 Unauthorized"
	r, w := io.Pipe()
	p := newFakeProc()
	s := newStream(r, p, c, func() string { return said })
	_ = w.Close()
	p.exit()
	for range s.Frames() {
	}
	if out := logs.String(); strings.Contains(out, "Gehe") || strings.Contains(out, "admin:") {
		t.Fatalf("cut left part of the login:\n%s", out)
	}
	_ = s.Close()
}

func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	b := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(b, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return b
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestStreamCloseTermThenKill(t *testing.T) {
	old := termWait
	termWait = 100 * time.Millisecond
	t.Cleanup(func() { termWait = old })

	r, _ := io.Pipe()
	p := newFakeProc()
	p.ignoreTerm = true
	s := newStream(r, p, config.Camera{}, nil)
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < termWait {
		t.Fatalf("killed after %v, want SIGTERM and a wait of %v first", d, termWait)
	}
	if got := strings.Join(p.got(), ","); got != "TERM,KILL" {
		t.Fatalf("signals %s, want TERM,KILL", got)
	}
	select {
	case <-p.Exited():
	default:
		t.Fatal("Close returned before the process was waited for")
	}
	// Idempotent: no second round of signals.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.got(), ","); got != "TERM,KILL" {
		t.Fatalf("second Close signalled again: %s", got)
	}
	if _, ok := <-s.Frames(); ok {
		t.Fatal("Frames still open after Close")
	}
}

func TestStreamCloseTermSuffices(t *testing.T) {
	r, _ := io.Pipe()
	p := newFakeProc()
	s := newStream(r, p, config.Camera{}, nil)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = s.Close() }()
	}
	wg.Wait()
	if got := strings.Join(p.got(), ","); got != "TERM" {
		t.Fatalf("signals %s, want TERM only", got)
	}
}

func TestRTSPURLAndArgs(t *testing.T) {
	c := config.Camera{Host: "192.0.2.7", User: "admin", Password: "p@ss:w/rd", Stream: config.StreamSub}
	u := rtspURL(c)
	if !strings.HasPrefix(u, "rtsp://admin:p%40ss%3Aw%2Frd@192.0.2.7/cam/realmonitor?") || !strings.HasSuffix(u, "channel=1&subtype=1") {
		t.Fatalf("url %q", u)
	}
	c.Stream = config.StreamMain
	if !strings.HasSuffix(rtspURL(c), "subtype=0") {
		t.Fatalf("main stream url %q", rtspURL(c))
	}
	args := strings.Join(ffmpegArgs("URL"), " ")
	want := "-rtsp_transport tcp -i URL -an -vf transpose=1,scale=480:960 -pix_fmt bgra -f rawvideo pipe:1"
	if !strings.HasSuffix(args, want) {
		t.Fatalf("args %q, want ending in %q", args, want)
	}
}

func TestWrapRunsLimitedAndNiced(t *testing.T) {
	name, argv := wrap("/usr/local/bin/techo5-ffmpeg", []string{"-i", "rtsp://u:p@h/x"})
	if name != "/bin/sh" || argv[0] != "-c" {
		t.Fatalf("wrap = %s %v", name, argv)
	}
	script := argv[1]
	for _, part := range []string{"ulimit -v 655360", `exec nice -n 5 "$0" "$@"`} {
		if !strings.Contains(script, part) {
			t.Fatalf("script %q lacks %q", script, part)
		}
	}
	if strings.Contains(script, "rtsp://") {
		t.Fatal("the address must reach ffmpeg as an argument, never as shell text")
	}
	if argv[2] != "/usr/local/bin/techo5-ffmpeg" || argv[4] != "rtsp://u:p@h/x" {
		t.Fatalf("argv %v", argv)
	}
}

func TestRedact(t *testing.T) {
	c := config.Camera{Host: "192.0.2.7", User: "admin", Password: "p@ss:w/rd"}
	in := "rtsp://admin:p%40ss%3Aw%2Frd@192.0.2.7/cam: 401 Unauthorized; raw p@ss:w/rd; http://x:y@h/z"
	out := redact(c, in)
	for _, leak := range []string{"p@ss:w/rd", "p%40ss%3Aw%2Frd", "x:y@"} {
		if strings.Contains(out, leak) {
			t.Fatalf("redact left %q in %q", leak, out)
		}
	}
	if !strings.Contains(out, "401 Unauthorized") {
		t.Fatalf("redact dropped the reason: %q", out)
	}
}
