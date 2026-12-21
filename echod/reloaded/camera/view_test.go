package camera

import (
	"bytes"
	"context"
	"errors"
	"image"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
)

// screen records what the viewer shows.
type screen struct {
	mu     sync.Mutex
	scenes []*shown
}

type shown struct {
	s      display.Scene
	closed atomic.Bool
}

func (sc *screen) show(s display.Scene) func() {
	sh := &shown{s: s}
	sc.mu.Lock()
	sc.scenes = append(sc.scenes, sh)
	sc.mu.Unlock()
	return func() { sh.closed.Store(true) }
}

// open returns the scenes not closed.
func (sc *screen) open() []display.Scene {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var out []display.Scene
	for _, sh := range sc.scenes {
		if !sh.closed.Load() {
			out = append(out, sh.s)
		}
	}
	return out
}

func (sc *screen) count() int {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return len(sc.scenes)
}

// fakeStream is a live stream the test feeds.
type fakeStream struct {
	frames chan []byte
	ready  chan struct{}
	closed atomic.Bool

	gate chan struct{} // when set, Close waits for it (a decoder slow to end)

	mu    sync.Mutex
	ended bool
}

func newFakeStream() *fakeStream {
	return &fakeStream{frames: make(chan []byte, 1), ready: make(chan struct{}, 1)}
}

func (s *fakeStream) Frames() <-chan []byte  { return s.frames }
func (s *fakeStream) Ready() <-chan struct{} { return s.ready }

func (s *fakeStream) Close() error {
	if s.gate != nil {
		<-s.gate
	}
	s.end()
	s.closed.Store(true)
	return nil
}

func (s *fakeStream) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.ended = true
		close(s.frames)
		close(s.ready)
	}
}

// send delivers f as the newest frame, as the real stream does; nothing after the end.
func (s *fakeStream) send(f []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	select {
	case <-s.frames:
	default:
	}
	s.frames <- f
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

type fakes struct {
	mu        sync.Mutex
	opens     int
	streams   []*fakeStream
	openErr   error
	openDelay time.Duration
	snapErr   error
	snapHang  bool          // snapshots never answer (until the view ends)
	gate      chan struct{} // given to streams opened from now on
	snaps     atomic.Int32
}

func (f *fakes) last() *fakeStream {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.streams) == 0 {
		return nil
	}
	return f.streams[len(f.streams)-1]
}

func (f *fakes) openCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens
}

// Shortened give-up timings, for the tests about giving up. useFakes leaves both off (an hour): a
// test about live frames or snapshots must not race them. With the race detector or on a loaded
// runner one fake snapshot (fit) alone can take longer than the shortened give-up, and a test that
// reads its frame later than the live check gets none: the view had given the stream up meanwhile.
const (
	shortLiveCheck = 300 * time.Millisecond
	shortGiveUp    = 250 * time.Millisecond
)

// useFakes swaps OpenStream and Snapshot for fakes and shortens the viewer's timings; the live
// check and the banner are off unless the test turns them on (shortLiveCheck, shortGiveUp).
func useFakes(t *testing.T) *fakes {
	t.Helper()
	f := &fakes{}
	oldOpen, oldSnap := openStream, takeSnapshot
	oldLive, oldMin, oldPoll, oldGive, oldWatch, oldStall := liveCheck, minLiveFrames, pollEvery, giveUpAfter, watchEvery, stallAfter
	openStream = func(ctx context.Context, c config.Camera) (Stream, error) {
		f.mu.Lock()
		delay := f.openDelay
		f.mu.Unlock()
		time.Sleep(delay)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.opens++
		if f.openErr != nil {
			return nil, f.openErr
		}
		s := newFakeStream()
		s.gate = f.gate
		f.streams = append(f.streams, s)
		return s, nil
	}
	takeSnapshot = func(ctx context.Context, c config.Camera) (image.Image, error) {
		f.snaps.Add(1)
		f.mu.Lock()
		err, hang := f.snapErr, f.snapHang
		f.mu.Unlock()
		if hang {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		m := image.NewRGBA(image.Rect(0, 0, 160, 90))
		for i := range m.Pix {
			m.Pix[i] = 200
		}
		return m, nil
	}
	liveCheck, minLiveFrames, pollEvery, giveUpAfter, watchEvery, stallAfter = time.Hour, 5, 30*time.Millisecond, time.Hour, 10*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() {
		openStream, takeSnapshot = oldOpen, oldSnap
		liveCheck, minLiveFrames, pollEvery, giveUpAfter, watchEvery, stallAfter = oldLive, oldMin, oldPoll, oldGive, oldWatch, oldStall
	})
	return f
}

var cams = map[string]config.Camera{
	"haustuer": {Host: "192.0.2.7", User: "admin", Password: "Geheim-123", Stream: "main", ViewSeconds: config.Duration{Duration: time.Minute}},
	"garten":   {Host: "192.0.2.8", User: "admin", Password: "Geheim-456", Stream: "sub", ViewSeconds: config.Duration{Duration: time.Minute}},
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func cameraScene(sc *screen) *view {
	for _, s := range sc.open() {
		if v, ok := s.(*view); ok {
			return v
		}
	}
	return nil
}

func TestOpenUnknownCamera(t *testing.T) {
	useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	if err := v.Open("keller", 0); !errors.Is(err, ErrUnknownCamera) {
		t.Fatalf("Open(keller) = %v, want ErrUnknownCamera", err)
	}
	if sc.count() != 0 {
		t.Fatal("unknown camera showed something")
	}
}

func TestOpenWithoutScreen(t *testing.T) {
	f := useFakes(t)
	v := NewViewer(cams, nil)
	if err := v.Open("haustuer", 0); !errors.Is(err, ErrNoScreen) {
		t.Fatalf("Open without screen = %v, want ErrNoScreen", err)
	}
	if v.Showing() || f.openCount() != 0 {
		t.Fatal("a viewer without screen started something")
	}
	v.Close()
}

func TestOpenShowsSceneAndLiveFrames(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	if err := v.Open("haustuer", 0); err != nil {
		t.Fatal(err)
	}
	w := cameraScene(sc)
	if w == nil {
		t.Fatal("no camera scene shown right away")
	}
	if w.Priority() != display.Camera {
		t.Fatalf("priority %v, want Camera", w.Priority())
	}
	var _ display.FrameScene = w
	var _ display.Notifier = w
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	w.Draw(cv, time.Now()) // the hint, before any picture
	waitFor(t, "snapshot", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.picture != nil })
	w.Draw(cv, time.Now())
	if c := cv.RGBAAt(480, 240); c.R < 150 {
		t.Fatalf("snapshot not drawn: center %v", c)
	}
	// Letterbox: 16:9 into 2:1 leaves bars left and right.
	if c := cv.RGBAAt(2, 240); c.R > 20 {
		t.Fatalf("no letterbox bar: %v", c)
	}
	// The live stream is the view's (not only opened) before its frame is sent: Ready may already
	// hold the snapshot's signal, and a Frame before then finds no stream to read.
	waitFor(t, "stream", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.stream != nil })
	st := f.last()
	st.send(frameOf(7)[:16])
	waitFor(t, "ready", func() bool {
		select {
		case <-w.Ready():
			return true
		default:
			return false
		}
	})
	fr, ok := w.Frame()
	if !ok || fr[0] != 7 {
		t.Fatalf("Frame = %v, %v", ok, fr)
	}
	if _, ok := w.Frame(); ok {
		t.Fatal("Frame returned the same frame twice")
	}
}

func TestSecondOpenExtendsOnly(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	if err := v.Open("haustuer", 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stream", func() bool { return f.openCount() == 1 })
	stop := feed(f, sc)
	defer stop()
	// Extended while it shows, well before the first deadline, and well beyond it.
	if err := v.Open("haustuer", 1500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // past the first deadline
	if cameraScene(sc) == nil {
		t.Fatal("view closed at the first deadline although Open extended it")
	}
	if n := f.openCount(); n != 1 {
		t.Fatalf("%d streams opened, want 1", n)
	}
	if f.last().closed.Load() {
		t.Fatal("live stream closed before the extended deadline")
	}
	waitFor(t, "close at the extended deadline", func() bool { return cameraScene(sc) == nil })
	waitFor(t, "stream closed", func() bool { return f.last().closed.Load() })
}

// feed keeps the newest fake stream delivering frames and consumes them as the display would.
func feed(f *fakes, sc *screen) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(10 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-done:
				return
			case <-tk.C:
			}
			if s := f.last(); s != nil {
				s.send(frameOf(1)[:4])
			}
			if w := cameraScene(sc); w != nil {
				w.Frame()
			}
		}
	}()
	return func() { close(done); wg.Wait() }
}

func TestOpenOtherCameraReplaces(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	if err := v.Open("haustuer", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first stream", func() bool { return f.openCount() == 1 })
	first := f.last()
	first.send(nil) // keep it alive
	if err := v.Open("garten", 0); err != nil {
		t.Fatal(err)
	}
	if !first.closed.Load() {
		t.Fatal("first camera's stream still open after another camera was opened")
	}
	open := sc.open()
	if len(open) != 1 || open[0].(*view).name != "garten" {
		t.Fatalf("scenes open: %d, want only garten", len(open))
	}
	waitFor(t, "second stream", func() bool { return f.openCount() == 2 })
}

func TestNoFramesFallsBackToSnapshots(t *testing.T) {
	f := useFakes(t)
	liveCheck = shortLiveCheck
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	if err := v.Open("haustuer", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stream", func() bool { return f.last() != nil })
	st := f.last()
	waitFor(t, "live stream given up", func() bool { return st.closed.Load() })
	before := f.snaps.Load()
	waitFor(t, "snapshot polling", func() bool { return f.snaps.Load() >= before+3 })
	w := cameraScene(sc)
	if w == nil {
		t.Fatal("camera view gone in fallback")
	}
	if _, ok := w.Frame(); ok {
		t.Fatal("Frame in fallback")
	}
	// Shown afresh (so the display draws the snapshot, not the last live frame), and only once.
	sc.mu.Lock()
	n, latestOpen := len(sc.scenes), !sc.scenes[len(sc.scenes)-1].closed.Load()
	sc.mu.Unlock()
	if open := len(sc.open()); n != 2 || open != 1 || !latestOpen {
		t.Fatalf("shown %d times, %d open, latest open %v; want 2, 1 (the latest)", n, open, latestOpen)
	}
	if d := w.Draw(image.NewRGBA(image.Rect(0, 0, 960, 480)), time.Now()); d <= 0 {
		t.Fatal("fallback view does not ask to be redrawn for new snapshots")
	}
}

// A stream that opens only after the live picture was given up is closed at once, not shown.
func TestLateStreamClosed(t *testing.T) {
	f := useFakes(t)
	liveCheck = shortLiveCheck
	f.openDelay = liveCheck + 200*time.Millisecond
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	_ = v.Open("haustuer", 0)
	waitFor(t, "late stream", func() bool { return f.last() != nil })
	waitFor(t, "late stream closed", func() bool { return f.last().closed.Load() })
	f.last().send(frameOf(3)[:4])
	if _, ok := cameraScene(sc).Frame(); ok {
		t.Fatal("frame from a stream opened after the fallback")
	}
}

func TestStreamEndFallsBack(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	before := f.snaps.Load()
	f.last().end() // ffmpeg died
	waitFor(t, "snapshot polling", func() bool { return f.snaps.Load() >= before+2 })
	if cameraScene(sc) == nil {
		t.Fatal("camera view gone")
	}
}

func TestBothFailShowBanner(t *testing.T) {
	f := useFakes(t)
	giveUpAfter = shortGiveUp
	f.openErr = errors.New("rtsp://admin:Geheim-123@192.0.2.7/cam: Connection refused")
	f.snapErr = errors.New("dial tcp 192.0.2.7:80: connect: no route to host")
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	start := time.Now()
	_ = v.Open("haustuer", 0)
	waitFor(t, "banner", func() bool {
		for _, s := range sc.open() {
			if s.Priority() == display.Banner {
				return true
			}
		}
		return false
	})
	if d := time.Since(start); d > giveUpAfter+500*time.Millisecond {
		t.Fatalf("banner after %v", d)
	}
	var banner display.Scene
	for _, s := range sc.open() {
		if s.Priority() == display.Banner {
			banner = s
		}
	}
	if !sceneSays(banner, "Kamera nicht erreichbar") {
		t.Fatal("banner does not say Kamera nicht erreichbar")
	}
	waitFor(t, "camera view closed", func() bool { return cameraScene(sc) == nil })
	v.Close()
	if strings.Contains(logs.String(), "Geheim") {
		t.Fatalf("log carries the password:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "camera") {
		t.Fatalf("nothing logged:\n%s", logs.String())
	}
}

// sceneSays is whether s is a banner with text: drawn, it must differ from a banner with other text.
func sceneSays(s display.Scene, text string) bool {
	if s == nil {
		return false
	}
	a := image.NewRGBA(image.Rect(0, 0, 960, 480))
	b := image.NewRGBA(image.Rect(0, 0, 960, 480))
	now := time.Now()
	s.Draw(a, now)
	display.NewBanner(text, now.Add(time.Minute)).Draw(b, now)
	return bytes.Equal(a.Pix, b.Pix)
}

func TestTapClosesAndEndsStream(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	w := cameraScene(sc)
	if !w.Tap(image.Pt(100, 100)) {
		t.Fatal("Tap did not close the view")
	}
	waitFor(t, "stream closed", func() bool { return f.last().closed.Load() })
	waitFor(t, "scene closed", func() bool { return cameraScene(sc) == nil })
	// A new Open after the tap starts afresh.
	if err := v.Open("haustuer", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second stream", func() bool { return f.openCount() == 2 })
}

func TestCloseIdempotentAndWaits(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	v.Close()
	if !f.last().closed.Load() {
		t.Fatal("Close returned with the stream open")
	}
	if cameraScene(sc) != nil {
		t.Fatal("Close left the scene")
	}
	v.Close()
	v.Close()
}

func TestLabel(t *testing.T) {
	if got := label("haustuer"); got != "Haustür" {
		t.Fatalf("label(haustuer) = %q", got)
	}
	if got := label("garage"); got != "garage" {
		t.Fatalf("label(garage) = %q", got)
	}
}

func bannerShown(sc *screen) bool {
	for _, s := range sc.open() {
		if s.Priority() == display.Banner {
			return true
		}
	}
	return false
}

// A snapshot that never answers and no live stream: the banner comes within 3 s, with the real
// give-up time.
func TestBlackHoleBannerWithin3s(t *testing.T) {
	f := useFakes(t)
	giveUpAfter = defaultGiveUp // the production value, not a shortened one
	f.openErr = errors.New("connection refused")
	f.snapHang = true
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	start := time.Now()
	_ = v.Open("haustuer", 0)
	deadline := start.Add(3 * time.Second)
	for !bannerShown(sc) {
		if time.Now().After(deadline) {
			t.Fatalf("no banner within 3 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitFor(t, "camera view closed", func() bool { return cameraScene(sc) == nil })
}

// An old view that gives up while another camera replaces it must not leave its banner under the
// new view.
func TestReplacedViewShowsNoBanner(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	old := cameraScene(sc)
	f.mu.Lock()
	f.gate = nil
	f.mu.Unlock()
	opened := make(chan error, 1)
	go func() { opened <- v.Open("garten", 0) }()
	waitFor(t, "old view ending", func() bool { old.mu.Lock(); defer old.mu.Unlock(); return old.ending })
	v.banner(old) // the old view giving up while Open waits for its decoder
	close(gate)
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
	if bannerShown(sc) {
		t.Fatal("banner of the replaced view shown under the new one")
	}
	if w := cameraScene(sc); w == nil || w.name != "garten" {
		t.Fatal("garten not shown")
	}
}

// Open of the same camera while its view is ending starts a new view instead of extending it.
func TestOpenSameCameraWhileEndingStartsNew(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	old := cameraScene(sc)
	f.mu.Lock()
	f.gate = nil
	f.mu.Unlock()
	old.end() // e.g. tapped; its decoder is slow to end (gate)
	opened := make(chan error, 1)
	go func() { opened <- v.Open("haustuer", 0) }()
	time.Sleep(50 * time.Millisecond)
	close(gate)
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second stream", func() bool { return f.openCount() == 2 })
	if w := cameraScene(sc); w == nil || w == old {
		t.Fatal("no new view for the same camera after the old one ended")
	}
}

// After the banner, opening the same camera again starts a new view and takes the banner down.
func TestOpenAfterBannerStartsNew(t *testing.T) {
	f := useFakes(t)
	giveUpAfter = shortGiveUp
	f.openErr = errors.New("refused")
	f.snapErr = errors.New("refused")
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	_ = v.Open("haustuer", 0)
	waitFor(t, "banner", func() bool { return bannerShown(sc) })
	f.mu.Lock()
	f.openErr, f.snapErr = nil, nil
	f.mu.Unlock()
	if err := v.Open("haustuer", 0); err != nil {
		t.Fatal(err)
	}
	if bannerShown(sc) {
		t.Fatal("banner still shown")
	}
	if cameraScene(sc) == nil {
		t.Fatal("no new view")
	}
}

func TestShowing(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	if v.Showing() {
		t.Fatal("showing before Open")
	}
	_ = v.Open("haustuer", 0)
	if !v.Showing() {
		t.Fatal("not showing after Open")
	}
	waitFor(t, "stream", func() bool { return f.last() != nil })
	cameraScene(sc).Tap(image.Pt(1, 1))
	waitFor(t, "not showing after a tap", func() bool { return !v.Showing() })
	_ = v.Open("haustuer", 0)
	v.Close()
	if v.Showing() {
		t.Fatal("showing after Close")
	}
}

func TestStatsCountLiveFrames(t *testing.T) {
	f := useFakes(t)
	sc := &screen{}
	v := NewViewer(cams, sc.show)
	defer v.Close()
	_ = v.Open("haustuer", 0)
	waitFor(t, "stream", func() bool { return f.last() != nil })
	w := cameraScene(sc)
	for i := 0; i < 3; i++ {
		f.last().send([]byte{byte(i)})
		waitFor(t, "frame", func() bool { _, ok := w.Frame(); return ok })
		time.Sleep(10 * time.Millisecond)
	}
	st := w.stats()
	got := map[string]any{}
	for i := 0; i+1 < len(st); i += 2 {
		got[st[i].(string)] = st[i+1]
	}
	if got["frames"] != 3 || got["first_frame_ms"].(int64) < 0 || got["fps"].(float64) <= 0 {
		t.Fatalf("stats %v", got)
	}
}

// Before the first picture: the glass background with the doorbell icon and "Verbinde mit Kamera …",
// the camera's name in a pill; once a picture is there, it fills the screen with the pill over it.
func TestPlaceholderDraws(t *testing.T) {
	w := newView(&Viewer{}, "haustuer", cams["haustuer"], time.Now().Add(time.Minute))
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	bg := image.NewRGBA(cv.Bounds())
	display.Background(bg)
	if next := w.Draw(cv, time.Now()); next <= 0 {
		t.Fatalf("placeholder asks for no redraw: %v", next)
	}
	if cv.RGBAAt(5, 470) != bg.RGBAAt(5, 470) || cv.RGBAAt(950, 240) != bg.RGBAAt(950, 240) {
		t.Fatal("placeholder not on the glass background")
	}
	white := func(r image.Rectangle) bool {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if c := cv.RGBAAt(x, y); c.R > 220 && c.G > 220 && c.B > 220 {
					return true
				}
			}
		}
		return false
	}
	if !white(image.Rect(430, 140, 530, 240)) {
		t.Fatal("no doorbell icon")
	}
	if !white(image.Rect(200, 260, 760, 340)) {
		t.Fatal("no hint text")
	}
	if !white(image.Rect(16, 16, 200, 64)) {
		t.Fatal("no name pill")
	}

	pic := image.NewRGBA(cv.Bounds())
	for i := range pic.Pix {
		pic.Pix[i] = 0x80
	}
	w.mu.Lock()
	w.picture = pic
	w.mu.Unlock()
	w.Draw(cv, time.Now())
	if c := cv.RGBAAt(480, 400); c.R != 0x80 {
		t.Fatalf("picture not drawn: %v", c)
	}
	if !white(image.Rect(16, 16, 200, 64)) {
		t.Fatal("no name pill over the picture")
	}
}
