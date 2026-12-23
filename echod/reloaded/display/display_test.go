package display

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// fakeHW records what the display does with the hardware.
type fakeHW struct {
	cv       *image.RGBA
	gestures chan Gesture

	mu  sync.Mutex
	ops []string
	// failAfter > 0 makes the failAfter-th Present fail.
	failAfter int
	presents  int
	// entered/gate, when set, hold the next Present: entered is closed, then Present waits for gate.
	entered, gate chan struct{}
}

// hold makes the next Present close entered and wait until gate is closed.
func (h *fakeHW) hold(entered, gate chan struct{}) {
	h.mu.Lock()
	h.entered, h.gate = entered, gate
	h.mu.Unlock()
}

func newFakeHW() *fakeHW {
	return &fakeHW{cv: image.NewRGBA(image.Rect(0, 0, 960, 480)), gestures: make(chan Gesture, 8)}
}

func (h *fakeHW) rec(op string) {
	h.mu.Lock()
	h.ops = append(h.ops, op)
	h.mu.Unlock()
}

func (h *fakeHW) Canvas() *image.RGBA { return h.cv }

// Present records the color of the canvas's first pixel, which test scenes paint with their mark.
func (h *fakeHW) Present() error {
	h.mu.Lock()
	h.presents++
	fail := h.failAfter > 0 && h.presents >= h.failAfter
	entered, gate := h.entered, h.gate
	h.entered, h.gate = nil, nil
	h.mu.Unlock()
	if entered != nil {
		close(entered)
		<-gate
	}
	if fail {
		h.rec("present-failed")
		return errScreen
	}
	c := h.cv.RGBAAt(0, 0)
	h.rec(fmt.Sprintf("present:%d", c.R))
	return nil
}

var errScreen = errors.New("screen broke")

func (h *fakeHW) PresentFrame(frame []byte, over image.Rectangle) error {
	h.rec(fmt.Sprintf("frame:%d", frame[0]))
	return nil
}

func (h *fakeHW) Settle() error { h.rec("settle"); return nil }

func (h *fakeHW) SetBacklight(level int) error { h.rec(fmt.Sprintf("backlight:%d", level)); return nil }

func (h *fakeHW) Gestures() <-chan Gesture { return h.gestures }

// tap queues a tap at (x, y).
func (h *fakeHW) tap(x, y int) { h.gestures <- Gesture{Kind: GestureTap, At: image.Pt(x, y)} }

func (h *fakeHW) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.ops...)
}

func (h *fakeHW) last(prefix string) string {
	ops := h.snapshot()
	for i := len(ops) - 1; i >= 0; i-- {
		if strings.HasPrefix(ops[i], prefix) {
			return ops[i]
		}
	}
	return ""
}

// waitFor polls until cond holds or fails the test after two seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// testScene paints its mark into the canvas's red channel and counts taps.
type testScene struct {
	prio      Priority
	mark      uint8
	closeTaps bool

	mu   sync.Mutex
	taps int
}

func (s *testScene) Priority() Priority { return s.prio }

func (s *testScene) Draw(cv *image.RGBA, _ time.Time) time.Duration {
	cv.SetRGBA(0, 0, color.RGBA{R: s.mark, A: 255})
	return 0
}

func (s *testScene) Tap(image.Point) bool {
	s.mu.Lock()
	s.taps++
	s.mu.Unlock()
	return s.closeTaps
}

func (s *testScene) tapCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taps
}

var testCfg = config.Display{Brightness: 160, IdleBrightness: 40}

func start(t *testing.T) (*Display, *fakeHW) {
	t.Helper()
	hw := newFakeHW()
	d := New(hw, testCfg, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	return d, hw
}

func presented(hw *fakeHW, mark uint8) func() bool {
	want := fmt.Sprintf("present:%d", mark)
	return func() bool { return hw.last("present:") == want }
}

func TestHigherSceneCoversLowerAndCloseRevealsIt(t *testing.T) {
	d, hw := start(t)
	low := &testScene{prio: Banner, mark: 10}
	high := &testScene{prio: Camera, mark: 20}
	closeLow := d.Show(low)
	defer closeLow()
	waitFor(t, "low scene", presented(hw, 10))
	closeHigh := d.Show(high)
	waitFor(t, "high scene", presented(hw, 20))
	// A lower scene shown later stays hidden.
	closeVoice := d.Show(&testScene{prio: Voice, mark: 30})
	defer closeVoice()
	time.Sleep(20 * time.Millisecond)
	if got := hw.last("present:"); got != "present:20" {
		t.Fatalf("after showing a lower scene: %s", got)
	}
	closeHigh()
	waitFor(t, "voice scene after close", presented(hw, 30))
	closeHigh() // a second close does nothing
}

func TestTapGoesOnlyToTopScene(t *testing.T) {
	d, hw := start(t)
	low := &testScene{prio: Banner, mark: 10}
	top := &testScene{prio: Voice, mark: 20, closeTaps: true}
	defer d.Show(low)()
	d.Show(top)
	waitFor(t, "top scene", presented(hw, 20))
	hw.tap(100, 100)
	waitFor(t, "tap closes top", presented(hw, 10))
	if top.tapCount() != 1 || low.tapCount() != 0 {
		t.Fatalf("taps top=%d low=%d", top.tapCount(), low.tapCount())
	}
}

func TestBannerDisappearsAfterUntil(t *testing.T) {
	d, hw := start(t)
	waitFor(t, "idle", func() bool { return hw.last("backlight:") == "backlight:40" })
	d.Show(NewBanner("Die Waschmaschine ist fertig", time.Now().Add(150*time.Millisecond)))
	waitFor(t, "banner backlight", func() bool { return hw.last("backlight:") == "backlight:160" })
	waitFor(t, "banner gone", func() bool { return hw.last("backlight:") == "backlight:40" })
}

func TestBacklightBannerAndIdle(t *testing.T) {
	d, hw := start(t)
	waitFor(t, "idle backlight", func() bool { return hw.last("backlight:") == "backlight:40" })
	closeB := d.Show(NewBanner("Hallo", time.Now().Add(time.Hour)))
	waitFor(t, "banner backlight", func() bool { return hw.last("backlight:") == "backlight:160" })
	// The backlight goes up only after the banner's frame is on the panel.
	ops := hw.snapshot()
	for i, op := range ops {
		if op == "backlight:160" {
			if i < 2 || ops[i-1] != "settle" || !strings.HasPrefix(ops[i-2], "present:") {
				t.Fatalf("backlight raised without present+settle first: %v", ops)
			}
		}
	}
	closeB()
	waitFor(t, "idle backlight again", func() bool { return hw.last("backlight:") == "backlight:40" })
}

// frameScene delivers frames through a channel.
type frameScene struct {
	testScene
	ready  chan struct{}
	mu     sync.Mutex
	frames [][]byte
}

func (s *frameScene) Ready() <-chan struct{} { return s.ready }

func (s *frameScene) Frame() ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.frames) == 0 {
		return nil, false
	}
	f := s.frames[0]
	s.frames = s.frames[1:]
	return f, true
}

// push queues a frame and signals as a producer must: non-blocking on a 1-buffered channel.
func (s *frameScene) push(b byte) {
	f := make([]byte, 480*960*4)
	f[0] = b
	s.mu.Lock()
	s.frames = append(s.frames, f)
	s.mu.Unlock()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func TestFrameSceneUsesPresentFrame(t *testing.T) {
	d, hw := start(t)
	fs := &frameScene{testScene: testScene{prio: Camera, mark: 50}, ready: make(chan struct{}, 1)}
	closeFS := d.Show(fs)
	// No frame yet: the placeholder drawn on the canvas, with Present.
	waitFor(t, "placeholder", presented(hw, 50))
	fs.push(7)
	waitFor(t, "frame 7", func() bool { return hw.last("frame:") == "frame:7" })
	fs.push(8)
	waitFor(t, "frame 8", func() bool { return hw.last("frame:") == "frame:8" })
	closeFS()
	other := &testScene{prio: Banner, mark: 60}
	defer d.Show(other)()
	waitFor(t, "plain scene", presented(hw, 60))
	frames := 0
	for _, op := range hw.snapshot() {
		if strings.HasPrefix(op, "frame:") {
			frames++
		}
	}
	if frames != 2 {
		t.Fatalf("PresentFrame calls = %d, want 2", frames)
	}
}

func TestWrapTextBreaksAtWords(t *testing.T) {
	f, err := fonts.Face("inter", true, 48)
	if err != nil {
		t.Fatal(err)
	}
	s := "Die Waschmaschine ist fertig und kann ausgeräumt werden"
	lines := WrapText(f, s, 400)
	if len(lines) < 2 {
		t.Fatalf("not wrapped: %q", lines)
	}
	if got := strings.Join(lines, " "); got != s {
		t.Fatalf("words lost or changed: %q", got)
	}
	for _, l := range lines {
		if w := fonts.MeasureString(f, l).Ceil(); w > 400 && strings.Contains(l, " ") {
			t.Errorf("line %q is %d px wide", l, w)
		}
	}
}

func TestGermanDate(t *testing.T) {
	d := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if got := longDate(d); got != "Samstag, 19. Dezember" {
		t.Fatalf("germanDate = %q", got)
	}
	if got := longDate(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)); got != "Montag, 1. März" {
		t.Fatalf("germanDate = %q", got)
	}
}

func TestIdleRedrawsAtNextMinute(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	now := time.Date(2026, 12, 19, 10, 0, 45, 0, time.Local)
	if next := NewIdle().Draw(cv, now); next != 15*time.Second {
		t.Fatalf("next = %v", next)
	}
}

func TestStaleTapsBeforeSceneChangeAreDropped(t *testing.T) {
	hw := newFakeHW()
	d := New(hw, testCfg, time.Now)
	sc := &testScene{prio: Banner, mark: 10}
	d.Show(sc)
	hw.tap(1, 1) // queued before the scene was ever drawn
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor(t, "scene", presented(hw, 10))
	time.Sleep(20 * time.Millisecond)
	if n := sc.tapCount(); n != 0 {
		t.Fatalf("stale tap delivered: %d", n)
	}
	hw.tap(2, 2)
	waitFor(t, "fresh tap", func() bool { return sc.tapCount() == 1 })
}

// gatedScene, once armed, holds its next Draw until gate is closed and says so on entered, so a
// test can act while Run is known to be redrawing.
type gatedScene struct {
	testScene
	armed   atomic.Bool
	entered chan struct{}
	gate    chan struct{}
}

func (s *gatedScene) Draw(cv *image.RGBA, now time.Time) time.Duration {
	if s.armed.CompareAndSwap(true, false) {
		close(s.entered)
		<-s.gate
	}
	return s.testScene.Draw(cv, now)
}

// A tap that arrives for a scene that was closed is not handed to the scene uncovered by the close.
// The tap is queued while Run is redrawing the uncovered scene (synchronised on that Draw, not on
// timing), so Run must drop it as stale once the new scene is up.
func TestTapForClosedSceneDoesNotReachSceneBelow(t *testing.T) {
	for i := 0; i < 20; i++ {
		d, hw := start(t)
		low := &gatedScene{testScene: testScene{prio: Banner, mark: 10},
			entered: make(chan struct{}), gate: make(chan struct{})}
		high := &testScene{prio: Camera, mark: 20}
		d.Show(low)
		closeHigh := d.Show(high)
		waitFor(t, "high", presented(hw, 20))
		low.armed.Store(true)
		closeHigh()
		<-low.entered // Run is drawing low now
		hw.tap(5, 5)  // aimed at high, now closed
		close(low.gate)
		waitFor(t, "low", presented(hw, 10))
		waitFor(t, "tap dropped", func() bool { return len(hw.gestures) == 0 })
		// One more scene drawn: Run has handled everything before it, so a tap handed to low (or
		// high) would be counted by now.
		closeNext := d.Show(&testScene{prio: Camera, mark: 30})
		waitFor(t, "next", presented(hw, 30))
		closeNext()
		if low.tapCount() != 0 || high.tapCount() != 0 {
			t.Fatalf("round %d: taps low=%d high=%d", i, low.tapCount(), high.tapCount())
		}
	}
}

func TestScreenErrorDimsBacklight(t *testing.T) {
	hw := newFakeHW()
	hw.failAfter = 2
	d := New(hw, testCfg, time.Now)
	done := make(chan error, 1)
	go func() { done <- d.Run(context.Background()) }()
	waitFor(t, "idle", func() bool { return hw.last("backlight:") == "backlight:40" })
	d.Show(&testScene{prio: Camera, mark: 20})
	select {
	case err := <-done:
		if !errors.Is(err, errScreen) {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
	ops := hw.snapshot()
	if ops[len(ops)-2] != "present-failed" || ops[len(ops)-1] != "backlight:40" {
		t.Fatalf("ops = %v", ops)
	}
}

// selfClosing closes itself from inside Tap.
type selfClosing struct {
	testScene
	close func()
}

func (s *selfClosing) Tap(p image.Point) bool {
	s.testScene.Tap(p)
	s.close()
	return false
}

func TestCloseFromInsideTap(t *testing.T) {
	d, hw := start(t)
	defer d.Show(&testScene{prio: Banner, mark: 10})()
	sc := &selfClosing{testScene: testScene{prio: Voice, mark: 20}}
	sc.close = d.Show(sc)
	waitFor(t, "self-closing", presented(hw, 20))
	hw.tap(1, 1)
	waitFor(t, "scene below", presented(hw, 10))
}

func TestShowAndCloseAfterRunReturned(t *testing.T) {
	hw := newFakeHW()
	d := New(hw, testCfg, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	waitFor(t, "idle", func() bool { return hw.last("backlight:") == "backlight:40" })
	cancel()
	<-done
	ok := make(chan struct{})
	go func() {
		for i := 0; i < 5; i++ {
			d.Show(NewBanner("x", time.Now().Add(time.Hour)))()
		}
		close(ok)
	}()
	select {
	case <-ok:
	case <-time.After(time.Second):
		t.Fatal("Show/close blocked after Run returned")
	}
}

// expiring is a test scene that expires at until.
type expiring struct {
	testScene
	until time.Time
}

func (s *expiring) Expired(now time.Time) bool { return !now.Before(s.until) }

func TestExpiredSceneUnderHigherIsNeverDrawnLater(t *testing.T) {
	d, hw := start(t)
	d.Show(&expiring{testScene: testScene{prio: Banner, mark: 10}, until: time.Now().Add(50 * time.Millisecond)})
	waitFor(t, "banner", presented(hw, 10))
	closeCam := d.Show(&testScene{prio: Camera, mark: 20})
	waitFor(t, "camera", presented(hw, 20))
	time.Sleep(80 * time.Millisecond)
	n := len(hw.snapshot())
	closeCam()
	waitFor(t, "idle backlight", func() bool { return hw.last("backlight:") == "backlight:40" })
	for _, op := range hw.snapshot()[n:] {
		if op == "present:10" {
			t.Fatalf("expired scene drawn again: %v", hw.snapshot()[n:])
		}
	}
}

func TestBannerEllipsisFitsWidth(t *testing.T) {
	f, err := fonts.Face("inter", true, bannerSize)
	if err != nil {
		t.Fatal(err)
	}
	// Several word lengths, so that some text fills its fifth line close to the width.
	for _, word := range []string{"Waschmaschine", "ist", "fertig", "ausgeräumt", "Haustür", "WWWWWW"} {
		s := strings.Repeat(word+" ", 80)
		lines := fitLines(f, s, bannerWidth, bannerMaxRow)
		if len(lines) != bannerMaxRow || !strings.HasSuffix(lines[bannerMaxRow-1], ellipsis) {
			t.Fatalf("%s: lines = %q", word, lines)
		}
		for _, l := range lines {
			if w := fonts.MeasureString(f, l).Ceil(); w > bannerWidth {
				t.Errorf("%s: line %q is %d px wide", word, l, w)
			}
		}
	}
}

func TestTopIsHighestScene(t *testing.T) {
	d := New(newFakeHW(), testCfg, time.Now)
	if d.Top() != Idle {
		t.Fatalf("top %v without scenes", d.Top())
	}
	closeVoice := d.Show(NewVoice(VoiceListening))
	if d.Top() != Voice {
		t.Fatalf("top %v, want Voice", d.Top())
	}
	closeCam := d.Show(&testScene{prio: Camera})
	d.Show(NewBanner("x", time.Now().Add(time.Minute)))
	if d.Top() != Camera {
		t.Fatalf("top %v, want Camera", d.Top())
	}
	closeCam()
	if d.Top() != Voice {
		t.Fatalf("top %v after camera closed, want Voice", d.Top())
	}
	closeVoice()
	if d.Top() != Banner {
		t.Fatalf("top %v, want Banner", d.Top())
	}
}

func TestVoiceStatesDraw(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	var pics [][]byte
	for _, st := range []VoiceState{VoiceListening, VoiceThinking} {
		s := NewVoice(st)
		if s.Priority() != Voice {
			t.Fatal(s.Priority())
		}
		if s.Tap(image.Pt(480, 200)) || s.Tap(image.Pt(1, 1)) {
			t.Fatal("a tap closes the voice scene")
		}
		if next := s.Draw(cv, time.Now()); next > 0 {
			t.Fatalf("voice scene asks for redraws: %v", next)
		}
		if !litWhite(cv, image.Rect(0, 280, 960, 480)) {
			t.Fatalf("state %d: no text under the circle", st)
		}
		pics = append(pics, append([]byte(nil), cv.Pix...))
	}
	if string(pics[0]) == string(pics[1]) {
		t.Fatal("listening and thinking look the same")
	}
}

// litWhite is whether some pixel in r is near white.
func litWhite(cv *image.RGBA, r image.Rectangle) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if c := cv.RGBAAt(x, y); c.R > 200 && c.G > 200 && c.B > 200 {
				return true
			}
		}
	}
	return false
}

// outsideIsBackground fails the test when s, drawn, changed a pixel outside r (the scene's glass).
func outsideIsBackground(t *testing.T, s Scene, r image.Rectangle) {
	t.Helper()
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	bg := image.NewRGBA(cv.Bounds())
	Background(bg)
	s.Draw(cv, time.Now())
	for y := 0; y < 480; y++ {
		for x := 0; x < 960; x++ {
			if image.Pt(x, y).In(r) {
				continue
			}
			if cv.RGBAAt(x, y) != bg.RGBAAt(x, y) {
				t.Fatalf("pixel (%d,%d) outside %v drawn on", x, y, r)
			}
		}
	}
	if !litWhite(cv, r) {
		t.Fatal("no text drawn")
	}
}

func TestExchangeExpiresAfter8s(t *testing.T) {
	now := time.Now()
	s := NewExchange("Wie spät ist es?", "Es ist 14:03 Uhr.", now.Add(8*time.Second))
	if s.Priority() != Voice {
		t.Fatal(s.Priority())
	}
	e, ok := s.(Expirer)
	if !ok {
		t.Fatal("exchange is not an Expirer")
	}
	if e.Expired(now.Add(7*time.Second)) || !e.Expired(now.Add(8*time.Second)) {
		t.Fatal("exchange does not end after 8 s")
	}
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	if next := s.Draw(cv, now); next <= 0 || next > 8*time.Second {
		t.Fatalf("next draw %v", next)
	}
	if !s.Tap(image.Pt(10, 10)) || !s.Tap(image.Pt(480, 240)) {
		t.Fatal("a tap does not close the exchange")
	}
	outsideIsBackground(t, s, exchangeRect)
	long := strings.Repeat("Waschmaschine ", 40)
	outsideIsBackground(t, NewExchange(long, long+strings.Repeat("W", 400), now.Add(time.Minute)), exchangeRect)
}

// What was heard keeps its closing quote when it is cut to two lines, and when a single word is
// too wide; a short one is quoted whole.
func TestExchangeHeardKeepsClosingQuote(t *testing.T) {
	f := NewFace(false, exchangeHeardSize)
	width := exchangeRect.Dx() - 2*exchangePad
	for _, s := range []string{strings.Repeat("sehr lange Frage ", 40), strings.Repeat("W", 300), "Wie spät ist es?"} {
		lines := fitQuoted(f, s, width, exchangeHeardRows)
		if len(lines) == 0 || len(lines) > exchangeHeardRows {
			t.Fatalf("%d lines", len(lines))
		}
		last := lines[len(lines)-1]
		if !strings.HasPrefix(lines[0], "„") || !strings.HasSuffix(last, "“") {
			t.Errorf("quotes lost: %q", lines)
		}
		for _, l := range lines {
			if w := fonts.MeasureString(f, l).Ceil(); w > width {
				t.Errorf("line %q is %d px, wider than %d", l, w, width)
			}
		}
		if len(s) > 100 && !strings.HasSuffix(last, "…“") {
			t.Errorf("cut text without ellipsis before the quote: %q", last)
		}
	}
	if got := fitQuoted(f, "Wie spät ist es?", width, 2); len(got) != 1 || got[0] != "„Wie spät ist es?“" {
		t.Errorf("short: %q", got)
	}
}

func TestExchangeCleansText(t *testing.T) {
	now := time.Now()
	dirty := NewExchange("Wie \u2066spät\u2069 ist es?", "Gut.", now.Add(time.Minute))
	clean := NewExchange("Wie spät ist es?", "Gut.", now.Add(time.Minute))
	a := image.NewRGBA(image.Rect(0, 0, 960, 480))
	b := image.NewRGBA(a.Bounds())
	dirty.Draw(a, now)
	clean.Draw(b, now)
	if string(a.Pix) != string(b.Pix) {
		t.Fatal("isolate marks reach the screen")
	}
}

func TestBannerWithinGlass(t *testing.T) {
	f := Face(true, bannerSize)
	text := strings.Repeat("Die Waschmaschine ist fertig. ", 17)[:500]
	if lines := bannerLines(f, CleanText(text)); len(lines) > bannerMaxRow {
		t.Fatalf("%d lines", len(lines))
	}
	outsideIsBackground(t, NewBanner(text, time.Now().Add(time.Minute)), bannerRect)
	outsideIsBackground(t, NewBanner(strings.Repeat("W", 500), time.Now().Add(time.Minute)), bannerRect)
}

func TestIdleShownLoggedAtInfoOnce(t *testing.T) {
	var buf safeBuf
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)
	d, hw := start(t)
	waitFor(t, "idle", func() bool { return strings.Contains(buf.String(), "display: idle shown") })
	closeS := d.Show(&testScene{prio: Banner, mark: 10})
	waitFor(t, "scene", presented(hw, 10))
	closeS()
	waitFor(t, "idle again", func() bool { return hw.last("backlight:") == "backlight:40" && hw.last("present:") != "present:10" })
	if n := strings.Count(buf.String(), "display: idle shown"); n != 1 {
		t.Fatalf("idle shown logged %d times at Info", n)
	}
}

type safeBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safeBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestPriorityOrder(t *testing.T) {
	if !(Idle < Player && Player < Banner && Banner < Voice && Voice < Camera) {
		t.Fatalf("order: Idle=%d Player=%d Banner=%d Voice=%d Camera=%d", Idle, Player, Banner, Voice, Camera)
	}
}

// gestureScene is a test scene that also takes gestures other than taps, and may signal Ready.
type gestureScene struct {
	testScene
	ready chan struct{}

	gmu   sync.Mutex
	got   []Gesture
	state atomic.Int32 // what Draw paints next, set by the test
	draws atomic.Int32
	drawn atomic.Int32 // state seen by the last Draw
}

func newGestureScene(prio Priority, mark uint8) *gestureScene {
	return &gestureScene{testScene: testScene{prio: prio, mark: mark}, ready: make(chan struct{}, 1)}
}

func (s *gestureScene) Gesture(g Gesture) bool {
	s.gmu.Lock()
	s.got = append(s.got, g)
	s.gmu.Unlock()
	return false
}

func (s *gestureScene) gestures() []Gesture {
	s.gmu.Lock()
	defer s.gmu.Unlock()
	return append([]Gesture(nil), s.got...)
}

func (s *gestureScene) Ready() <-chan struct{} { return s.ready }

func (s *gestureScene) signal() {
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func (s *gestureScene) Draw(cv *image.RGBA, now time.Time) time.Duration {
	s.draws.Add(1)
	s.drawn.Store(s.state.Load())
	return s.testScene.Draw(cv, now)
}

func TestHoldGoesToGesturer(t *testing.T) {
	d, hw := start(t)
	s := newGestureScene(Banner, 10)
	defer d.Show(s)()
	waitFor(t, "scene", presented(hw, 10))
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(30, 40)}
	waitFor(t, "hold", func() bool { return len(s.gestures()) == 1 })
	if g := s.gestures()[0]; g.Kind != GestureHold || g.At != image.Pt(30, 40) {
		t.Fatalf("got %+v", g)
	}
	if s.tapCount() != 0 {
		t.Fatal("hold reached Tap")
	}
}

func TestTapStillGoesToTap(t *testing.T) {
	d, hw := start(t)
	s := newGestureScene(Banner, 10)
	defer d.Show(s)()
	waitFor(t, "scene", presented(hw, 10))
	hw.tap(5, 6)
	waitFor(t, "tap", func() bool { return s.tapCount() == 1 })
	time.Sleep(20 * time.Millisecond)
	if n := len(s.gestures()); n != 0 {
		t.Fatalf("tap also reached Gesture: %d", n)
	}
}

// A gesture that comes while a higher scene has just been put on top (not drawn yet) goes to no
// scene: neither to the one it was aimed at nor to the new one.
func TestGestureForCoveredSceneDropped(t *testing.T) {
	for i := 0; i < 5; i++ {
		d, hw := start(t)
		low := newGestureScene(Player, 10)
		d.Show(low)
		waitFor(t, "low", presented(hw, 10))
		// Hold Run inside the Present of low's next (unchanged-scene) redraw.
		entered, gate := make(chan struct{}), make(chan struct{})
		hw.hold(entered, gate)
		low.signal()
		<-entered
		high := newGestureScene(Voice, 20)
		closeHigh := d.Show(high)
		hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(1, 1)}
		hw.tap(2, 2)
		close(gate)
		waitFor(t, "high", presented(hw, 20))
		waitFor(t, "gestures consumed", func() bool { return len(hw.gestures) == 0 })
		// One more scene drawn: Run has handled everything queued before it.
		closeNext := d.Show(&testScene{prio: Camera, mark: 30})
		waitFor(t, "next", presented(hw, 30))
		closeNext()
		closeHigh()
		if len(low.gestures()) != 0 || len(high.gestures()) != 0 || low.tapCount() != 0 || high.tapCount() != 0 {
			t.Fatalf("round %d: low g=%d t=%d, high g=%d t=%d", i, len(low.gestures()), low.tapCount(),
				len(high.gestures()), high.tapCount())
		}
	}
}

func TestHiddenNotifierNotDrawn(t *testing.T) {
	d, hw := start(t)
	p := newGestureScene(Player, 10)
	d.Show(p)
	waitFor(t, "player", presented(hw, 10))
	closeCam := d.Show(&testScene{prio: Camera, mark: 20})
	waitFor(t, "camera", presented(hw, 20))
	before := p.draws.Load()
	for i := 1; i <= 20; i++ {
		p.state.Store(int32(i))
		p.signal()
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := p.draws.Load() - before; n != 0 {
		t.Fatalf("hidden scene drawn %d times", n)
	}
	closeCam()
	waitFor(t, "player again", presented(hw, 10))
	time.Sleep(minRedraw + 100*time.Millisecond)
	if n := p.draws.Load() - before; n != 1 {
		t.Fatalf("after the camera closed: %d draws, want 1", n)
	}
	if got := p.drawn.Load(); got != 20 {
		t.Fatalf("drawn state %d, want 20", got)
	}
}

// fakeClock is a clock the test moves.
type fakeClock struct{ ns atomic.Int64 }

func newFakeClock() *fakeClock {
	c := &fakeClock{}
	c.ns.Store(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC).UnixNano())
	return c
}
func (c *fakeClock) now() time.Time      { return time.Unix(0, c.ns.Load()) }
func (c *fakeClock) add(d time.Duration) { c.ns.Add(int64(d)) }
func startWith(t *testing.T, d *Display) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	stop := func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
	return stop
}

func TestNotifierRedrawRateLimited(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	defer startWith(t, d)()
	p := newGestureScene(Player, 10)
	d.Show(p)
	waitFor(t, "player", presented(hw, 10))
	base := p.draws.Load()
	for i := 1; i <= 10; i++ { // 10 signals in 100 ms
		clk.add(10 * time.Millisecond)
		p.state.Store(int32(i))
		p.signal()
		time.Sleep(2 * time.Millisecond)
	}
	if n := p.draws.Load() - base; n != 0 {
		t.Fatalf("%d redraws within %v of the last draw", n, minRedraw)
	}
	clk.add(200 * time.Millisecond) // 300 ms since the first draw
	d.poke()
	waitFor(t, "redraw", func() bool { return p.draws.Load()-base >= 1 })
	time.Sleep(30 * time.Millisecond)
	if n := p.draws.Load() - base + 1; n > 2 {
		t.Fatalf("%d draws in 300 ms, want at most 2", n)
	}
	if got := p.drawn.Load(); got != 10 {
		t.Fatalf("drawn state %d, want the newest (10)", got)
	}
}

func TestLevelsBrightAfterTouch(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond
	defer startWith(t, d)()
	waitFor(t, "idle dim", func() bool { return hw.last("backlight:") == "backlight:40" })
	hw.tap(480, 240)
	waitFor(t, "bright after tap", func() bool { return hw.last("backlight:") == "backlight:160" })
	clk.add(29 * time.Second)
	time.Sleep(30 * time.Millisecond)
	if got := hw.last("backlight:"); got != "backlight:160" {
		t.Fatalf("after 29 s: %s", got)
	}
	clk.add(2 * time.Second)
	waitFor(t, "dim after 30 s", func() bool { return hw.last("backlight:") == "backlight:40" })
}

// The music player does not keep the screen lit (P4-R16): with the player up and no touch for
// 30 s the backlight is at IdleBrightness; a banner above it is full brightness.
func TestLevelsPlayerDimsAfterTouch(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond
	defer startWith(t, d)()
	waitFor(t, "idle dim", func() bool { return hw.last("backlight:") == "backlight:40" })
	closePlayer := d.Show(&testScene{prio: Player, mark: 7})
	defer closePlayer()
	time.Sleep(30 * time.Millisecond)
	if got := hw.last("backlight:"); got != "backlight:40" {
		t.Fatalf("player shown without a touch: %s", got)
	}
	hw.tap(10, 10)
	waitFor(t, "bright after tap", func() bool { return hw.last("backlight:") == "backlight:160" })
	clk.add(31 * time.Second)
	waitFor(t, "player dims after 30 s", func() bool { return hw.last("backlight:") == "backlight:40" })
	closeBanner := d.Show(&testScene{prio: Banner, mark: 9})
	waitFor(t, "banner bright", func() bool { return hw.last("backlight:") == "backlight:160" })
	closeBanner()
	waitFor(t, "player dim again", func() bool { return hw.last("backlight:") == "backlight:40" })
	for _, c := range []struct {
		top   Priority
		since time.Duration
		want  int
	}{{Idle, time.Minute, 40}, {Player, time.Minute, 40}, {Player, 10 * time.Second, 160}, {Banner, time.Minute, 160}, {Voice, time.Hour, 160}, {Camera, time.Hour, 160}} {
		if got := d.defaultPolicy(time.Time{}, c.top, c.since); got != (Light{Level: c.want}) {
			t.Errorf("top %v since %v: %+v, want level %d", c.top, c.since, got, c.want)
		}
	}
}

func TestSetPolicyReplacesPolicy(t *testing.T) {
	hw := newFakeHW()
	d := New(hw, testCfg, time.Now)
	defer startWith(t, d)()
	waitFor(t, "idle dim", func() bool { return hw.last("backlight:") == "backlight:40" })
	var gotTop atomic.Int32
	gotTop.Store(-1)
	d.SetPolicy(func(_ time.Time, top Priority, _ time.Duration) Light {
		gotTop.Store(int32(top))
		return Light{Level: 77}
	})
	waitFor(t, "policy level", func() bool { return hw.last("backlight:") == "backlight:77" })
	defer d.Show(&testScene{prio: Banner, mark: 10})()
	waitFor(t, "banner", presented(hw, 10))
	waitFor(t, "policy sees banner", func() bool { return Priority(gotTop.Load()) == Banner })
	if got := hw.last("backlight:"); got != "backlight:77" {
		t.Fatalf("with banner: %s", got)
	}
}

func TestSetIdleReplacesIdleScene(t *testing.T) {
	d, hw := start(t)
	waitFor(t, "idle", func() bool { return hw.last("backlight:") == "backlight:40" })
	d.SetIdle(&testScene{prio: Idle, mark: 99})
	waitFor(t, "new idle", presented(hw, 99))
}

// A firm press (Hold, then Release) on a scene that takes no gestures counts as a tap: it still
// closes a banner.
func TestHoldOnNonGesturerIsTap(t *testing.T) {
	d, hw := start(t)
	defer d.Show(&testScene{prio: Player, mark: 10})()
	banner := &testScene{prio: Banner, mark: 20, closeTaps: true}
	d.Show(banner)
	waitFor(t, "banner", presented(hw, 20))
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(7, 8)}
	waitFor(t, "banner closed by the hold", presented(hw, 10))
	hw.gestures <- Gesture{Kind: GestureRelease, At: image.Pt(7, 8)}
	time.Sleep(20 * time.Millisecond)
	if n := banner.tapCount(); n != 1 {
		t.Fatalf("banner taps %d, want 1 (the hold; the release is no tap)", n)
	}
}

// A Release goes only to the scene that got the Hold.
func TestReleaseForOtherSceneDropped(t *testing.T) {
	d, hw := start(t)
	a := newGestureScene(Player, 10)
	d.Show(a)
	waitFor(t, "a", presented(hw, 10))
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(1, 1)}
	waitFor(t, "hold to a", func() bool { return len(a.gestures()) == 1 })
	b := newGestureScene(Banner, 20)
	defer d.Show(b)()
	waitFor(t, "b", presented(hw, 20))
	hw.gestures <- Gesture{Kind: GestureRelease, At: image.Pt(1, 1)}
	// A later hold and release on b go through: Run has handled the first release by then.
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(2, 2)}
	hw.gestures <- Gesture{Kind: GestureRelease, At: image.Pt(2, 2)}
	waitFor(t, "b's own hold and release", func() bool { return len(b.gestures()) == 2 })
	got := b.gestures()
	if got[0].Kind != GestureHold || got[1].Kind != GestureRelease || got[1].At != image.Pt(2, 2) {
		t.Fatalf("b got %+v", got)
	}
	if n := len(a.gestures()); n != 1 {
		t.Fatalf("a got %d gestures, want only its hold", n)
	}
}

// slowScene takes longer to draw than the 40 ms an image may take.
type slowScene struct{ testScene }

func (s *slowScene) Draw(cv *image.RGBA, now time.Time) time.Duration {
	time.Sleep(slowDraw + 15*time.Millisecond)
	return s.testScene.Draw(cv, now)
}

// A draw slower than 40 ms is logged at Info with its time and the scene's priority, so the
// device's draw statistics can be traced to a scene.
func TestSlowDrawLogged(t *testing.T) {
	var buf safeBuf
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)
	d, hw := start(t)
	waitFor(t, "idle", func() bool { return strings.Contains(buf.String(), "display: idle shown") })
	closeS := d.Show(&slowScene{testScene{prio: Banner, mark: 11}})
	defer closeS()
	waitFor(t, "slow scene", presented(hw, 11))
	waitFor(t, "slow draw line", func() bool { return strings.Contains(buf.String(), "display: slow draw") })
	if s := buf.String(); !strings.Contains(s, "priority="+strconv.Itoa(int(Banner))+" new=true") || !strings.Contains(s, "ms=") {
		t.Fatalf("slow draw line without priority or time: %s", s)
	}
}

// The radio view has the panel's priority: a banner covers it and its gestures do not reach it, the
// view is still there when the banner goes, and the night picture keeps gestures from it too.
func TestRadioBelowOtherScenes(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond
	night := newFakeNight(false, config.NightClock, 8)
	d.SetPolicy(nightPolicy(night))
	nightScene := newGestureScene(Idle, 60)
	d.SetNightIdle(nightScene)

	r := newFakeRadio(stations("SWR3")...)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := NewHome(ctx, HomeModel{Store: nil, Radio: r.model()}).(*home)
	h.now = clk.now
	homeMark := background().RGBAAt(0, 0).R
	if homeMark == 10 || homeMark == 60 {
		t.Fatalf("the panel's mark %d is a test scene's", homeMark)
	}
	h.OpenRadio()
	d.SetIdle(h)
	t.Cleanup(startWith(t, d))
	waitFor(t, "radio open", func() bool { return len(r.opened()) == 1 })
	waitFor(t, "panel", presented(hw, homeMark))

	closeBanner := d.Show(&testScene{prio: Banner, mark: 10})
	waitFor(t, "banner", presented(hw, 10))
	if d.Top() != Banner {
		t.Fatalf("top %v, want the banner", d.Top())
	}
	hw.gestures <- Gesture{Kind: GestureSwipeLeft}
	waitFor(t, "swipe taken", func() bool { return len(hw.gestures) == 0 })
	closeBanner()
	waitFor(t, "panel again", presented(hw, homeMark))
	if got := r.opened(); len(got) != 1 {
		t.Fatalf("OnOpen %v after a swipe on the banner", got)
	}

	night.active.Store(true)
	clk.add(31 * time.Second) // the swipe on the banner was a touch: night comes 30 s after it
	waitFor(t, "night picture", presented(hw, 60))
	hw.gestures <- Gesture{Kind: GestureSwipeLeft} // only wakes
	waitFor(t, "panel after waking", presented(hw, homeMark))
	time.Sleep(30 * time.Millisecond)
	if got := r.opened(); len(got) != 1 {
		t.Fatalf("OnOpen %v after a swipe on the night picture", got)
	}
	// The view was there all along: the next swipe (screen awake) closes it.
	clk.add(time.Second)
	hw.gestures <- Gesture{Kind: GestureSwipeLeft}
	waitFor(t, "radio closed", func() bool { got := r.opened(); return len(got) == 2 && !got[1] })
}

// The calendar page is a state of the panel: a banner covers it and takes the swipe meant for it, and
// once the banner is gone the page is still open (P9-R12).
func TestCalendarBelowOtherScenes(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond

	c := newFakeCal(testAgenda())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := NewHome(ctx, HomeModel{Store: nil, Calendar: c.model()}).(*home)
	h.now = clk.now
	homeMark := background().RGBAAt(0, 0).R
	d.SetIdle(h)
	t.Cleanup(startWith(t, d))
	waitFor(t, "panel", presented(hw, homeMark))
	if len(c.calls()) != 0 {
		t.Fatal("agenda read before the page opened")
	}
	clk.add(time.Second)                           // a touch later than the panel's first picture, as in TestRadioBelowOtherScenes
	hw.gestures <- Gesture{Kind: GestureSwipeLeft} // a single page: the calendar opens
	waitFor(t, "calendar open", func() bool { return len(c.calls()) > 0 })

	closeBanner := d.Show(&testScene{prio: Banner, mark: 10})
	waitFor(t, "banner", presented(hw, 10))
	if d.Top() != Banner {
		t.Fatalf("top %v, want the banner", d.Top())
	}
	hw.gestures <- Gesture{Kind: GestureSwipeRight} // would close the page
	waitFor(t, "swipe taken", func() bool { return len(hw.gestures) == 0 })
	before := len(c.calls())
	closeBanner()
	waitFor(t, "panel again", presented(hw, homeMark))
	waitFor(t, "calendar drawn again", func() bool { return len(c.calls()) > before })

	// Still open: the next swipe to the right closes it, and the tiles' page reads no agenda.
	clk.add(time.Second)
	hw.gestures <- Gesture{Kind: GestureSwipeRight}
	waitFor(t, "swipe taken", func() bool { return len(hw.gestures) == 0 })
	time.Sleep(30 * time.Millisecond)
	after := len(c.calls())
	h.poke()
	time.Sleep(30 * time.Millisecond)
	if got := len(c.calls()); got != after {
		t.Fatalf("agenda read %d times after the page closed", got-after)
	}
}
