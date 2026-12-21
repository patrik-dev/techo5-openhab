package display

import (
	"image"
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// fakeNight is a night schedule the test switches.
type fakeNight struct {
	active atomic.Bool
	mode   atomic.Value // string
	level  atomic.Int32
}

func newFakeNight(active bool, mode string, level int) *fakeNight {
	n := &fakeNight{}
	n.active.Store(active)
	n.mode.Store(mode)
	n.level.Store(int32(level))
	return n
}

func (n *fakeNight) Active(time.Time) bool      { return n.active.Load() }
func (n *fakeNight) Screen() (string, int)      { return n.mode.Load().(string), int(n.level.Load()) }
func testLevels() config.Display                { return testCfg }
func nightOn(mode string, level int) *fakeNight { return newFakeNight(true, mode, level) }
func nightPolicy(n *fakeNight) func(time.Time, Priority, time.Duration) Light {
	return NightPolicy(n, testLevels)
}

// nightRig is a running display at night with home as the panel and a night scene (mark 60).
func nightRig(t *testing.T, n *fakeNight) (*Display, *fakeHW, *fakeClock, *gestureScene, *gestureScene) {
	t.Helper()
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond
	home := newGestureScene(Idle, 50)
	nightScene := newGestureScene(Idle, 60)
	d.SetIdle(home)
	d.SetNightIdle(nightScene)
	d.SetPolicy(nightPolicy(n))
	t.Cleanup(startWith(t, d))
	return d, hw, clk, home, nightScene
}

func TestNightIdleReplacesHome(t *testing.T) {
	_, hw, _, home, _ := nightRig(t, nightOn(config.NightClock, 8))
	waitFor(t, "night scene", presented(hw, 60))
	waitFor(t, "night level", func() bool { return hw.last("backlight:") == "backlight:8" })
	time.Sleep(30 * time.Millisecond)
	if n := home.draws.Load(); n != 0 {
		t.Fatalf("home drawn %d times at night", n)
	}
}

// Review Focus 1 (P5-R4): a tap on the dark screen lands where a tile is, but only wakes the screen.
func TestFirstTapAtNightOnlyWakes(t *testing.T) {
	_, hw, clk, home, nightScene := nightRig(t, nightOn(config.NightClock, 8))
	waitFor(t, "night scene", presented(hw, 60))
	hw.tap(200, 200) // where a tile is
	waitFor(t, "home after the tap", presented(hw, 50))
	if n := home.tapCount(); n != 0 {
		t.Fatalf("the waking tap reached home (%d taps)", n)
	}
	if n := nightScene.tapCount(); n != 0 {
		t.Fatalf("the night scene got %d taps", n)
	}
	waitFor(t, "idle level after the tap", func() bool { return hw.last("backlight:") == "backlight:40" })
	clk.add(10 * time.Second)
	hw.tap(200, 200)
	waitFor(t, "second tap delivered", func() bool { return home.tapCount() == 1 })

	// Hold, Release and swipes on the night scene do not reach home either.
	clk.add(31 * time.Second)
	waitFor(t, "night again", presented(hw, 60))
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(200, 200)}
	waitFor(t, "home after the hold", presented(hw, 50))
	hw.gestures <- Gesture{Kind: GestureRelease, At: image.Pt(200, 200)}
	waitFor(t, "release taken", func() bool { return len(hw.gestures) == 0 })
	time.Sleep(20 * time.Millisecond) // Run has counted the release as a touch
	clk.add(31 * time.Second)
	waitFor(t, "night again", presented(hw, 60))
	hw.gestures <- Gesture{Kind: GestureSwipeLeft}
	waitFor(t, "home after the swipe", presented(hw, 50))
	time.Sleep(30 * time.Millisecond)
	if g := home.gestures(); len(g) != 0 {
		t.Fatalf("home got %+v from gestures on the night scene", g)
	}
	if n := home.tapCount(); n != 1 {
		t.Fatalf("home taps %d, want only the second tap", n)
	}
	if g := nightScene.gestures(); len(g) != 0 || nightScene.tapCount() != 0 {
		t.Fatalf("night scene got %+v / %d taps", g, nightScene.tapCount())
	}
}

func TestNightReturnsAfter30s(t *testing.T) {
	_, hw, clk, _, _ := nightRig(t, nightOn(config.NightClock, 8))
	waitFor(t, "night scene", presented(hw, 60))
	hw.tap(10, 10)
	waitFor(t, "home", presented(hw, 50))
	clk.add(29 * time.Second)
	time.Sleep(30 * time.Millisecond)
	if got := hw.last("present:"); got != "present:50" {
		t.Fatalf("after 29 s: %s", got)
	}
	clk.add(2 * time.Second)
	waitFor(t, "night after 30 s", presented(hw, 60))
	waitFor(t, "night level", func() bool { return hw.last("backlight:") == "backlight:8" })
}

// The night clock is black with gray digits and redraws at the next full minute; mode off is the
// same black scene at level 0.
func TestNightClockMinuteRedraw(t *testing.T) {
	now := time.Date(2026, 12, 19, 23, 30, 45, 0, time.Local)
	s := NewNightClock(func() time.Time { return now })
	if s.Priority() != Idle {
		t.Fatalf("priority %v", s.Priority())
	}
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	if next := s.Draw(cv, now); next != 15*time.Second {
		t.Fatalf("next = %v, want 15s", next)
	}
	if c := cv.RGBAAt(0, 0); c != (color.RGBA{A: 255}) {
		t.Fatalf("ground %v, want #000000", c)
	}
	var brightest uint8
	for y := 150; y < 340; y++ {
		for x := 0; x < 960; x++ {
			c := cv.RGBAAt(x, y)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("pixel %d,%d not gray: %v", x, y, c)
			}
			brightest = max(brightest, c.R)
		}
	}
	if brightest != 0x8a {
		t.Fatalf("brightest pixel %#x, want the time's #8a8a8a", brightest)
	}
	// Nothing above the time or below the date.
	for _, y := range []int{5, 100, 475} {
		for x := 0; x < 960; x++ {
			if c := cv.RGBAAt(x, y); c != (color.RGBA{A: 255}) {
				t.Fatalf("pixel %d,%d lit: %v", x, y, c)
			}
		}
	}
	if s.Tap(image.Pt(480, 240)) {
		t.Fatal("a tap closes the night clock")
	}

	// In a running display it is drawn again once the minute is over.
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 5 * time.Millisecond
	counted := &countingScene{Scene: NewNightClock(clk.now)}
	d.SetNightIdle(counted)
	d.SetPolicy(nightPolicy(nightOn(config.NightOff, 0)))
	defer startWith(t, d)()
	waitFor(t, "night clock drawn", func() bool { return counted.draws.Load() == 1 })
	waitFor(t, "off: level 0", func() bool { return hw.last("backlight:") == "backlight:0" })
	clk.add(61 * time.Second)
	waitFor(t, "redraw after the minute", func() bool { return counted.draws.Load() == 2 })
}

// countingScene counts its draws.
type countingScene struct {
	Scene
	draws atomic.Int32
}

func (s *countingScene) Draw(cv *image.RGBA, now time.Time) time.Duration {
	s.draws.Add(1)
	return s.Scene.Draw(cv, now)
}

func TestCameraFullBrightAtNight(t *testing.T) {
	d, hw, _, _, _ := nightRig(t, nightOn(config.NightClock, 8))
	waitFor(t, "night level", func() bool { return hw.last("backlight:") == "backlight:8" })
	closeCam := d.Show(&testScene{prio: Camera, mark: 90})
	waitFor(t, "camera", presented(hw, 90))
	waitFor(t, "camera at full brightness", func() bool { return hw.last("backlight:") == "backlight:160" })
	closeCam()
	waitFor(t, "night again", presented(hw, 60))
	waitFor(t, "night level", func() bool { return hw.last("backlight:") == "backlight:8" })

	f := nightPolicy(nightOn(config.NightClock, 8))
	dim := nightPolicy(nightOn(config.NightDim, 12))
	day := nightPolicy(newFakeNight(false, config.NightClock, 8))
	long, short := time.Minute, 5*time.Second
	for _, c := range []struct {
		name  string
		f     func(time.Time, Priority, time.Duration) Light
		top   Priority
		since time.Duration
		want  Light
	}{
		{"night idle", f, Idle, long, Light{8, true, true}},
		{"night idle at 30 s", f, Idle, 30 * time.Second, Light{8, true, true}},
		{"night idle touched", f, Idle, short, Light{40, false, false}},
		{"night player", f, Player, long, Light{40, false, true}},
		{"night banner", f, Banner, long, Light{40, false, true}},
		{"night voice", f, Voice, short, Light{40, false, false}},
		{"night camera", f, Camera, long, Light{160, false, false}},
		{"dim idle", dim, Idle, long, Light{12, false, true}},
		{"dim camera", dim, Camera, long, Light{160, false, false}},
		{"day idle", day, Idle, long, Light{40, false, false}},
		{"day idle touched", day, Idle, short, Light{160, false, false}},
		{"day player", day, Player, long, Light{40, false, false}},
		{"day banner", day, Banner, long, Light{160, false, false}},
		{"day camera", day, Camera, long, Light{160, false, false}},
	} {
		if got := c.f(time.Time{}, c.top, c.since); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// P5-R11: in mode dim the panel stays up at night, but the first gesture after 30 s without a touch
// still only wakes the screen (tap, hold and swipe); within the 30 s gestures go through.
func TestFirstTapAtNightDimOnlyWakes(t *testing.T) {
	_, hw, clk, home, nightScene := nightRig(t, nightOn(config.NightDim, 12))
	waitFor(t, "dim panel", presented(hw, 50))
	waitFor(t, "dim level", func() bool { return hw.last("backlight:") == "backlight:12" })
	hw.tap(200, 200) // where a tile is
	waitFor(t, "lit after the tap", func() bool { return hw.last("backlight:") == "backlight:40" })
	time.Sleep(20 * time.Millisecond)
	if n := home.tapCount(); n != 0 {
		t.Fatalf("the waking tap reached the panel (%d taps)", n)
	}
	clk.add(10 * time.Second)
	hw.tap(200, 200)
	waitFor(t, "second tap delivered", func() bool { return home.tapCount() == 1 })

	clk.add(31 * time.Second)
	waitFor(t, "dim again", func() bool { return hw.last("backlight:") == "backlight:12" })
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(200, 200)}
	waitFor(t, "lit after the hold", func() bool { return hw.last("backlight:") == "backlight:40" })
	hw.gestures <- Gesture{Kind: GestureRelease, At: image.Pt(200, 200)}
	waitFor(t, "release taken", func() bool { return len(hw.gestures) == 0 })
	time.Sleep(20 * time.Millisecond)
	clk.add(31 * time.Second)
	waitFor(t, "dim again", func() bool { return hw.last("backlight:") == "backlight:12" })
	hw.gestures <- Gesture{Kind: GestureSwipeLeft}
	waitFor(t, "lit after the swipe", func() bool { return hw.last("backlight:") == "backlight:40" })
	time.Sleep(20 * time.Millisecond)
	if g := home.gestures(); len(g) != 0 {
		t.Fatalf("panel got %+v from waking gestures", g)
	}
	// Within the lit 30 s a hold goes through.
	hw.gestures <- Gesture{Kind: GestureHold, At: image.Pt(200, 200)}
	waitFor(t, "hold delivered while lit", func() bool { return len(home.gestures()) == 1 })
	if n := home.tapCount(); n != 1 {
		t.Fatalf("panel taps %d, want only the second tap", n)
	}
	if nightScene.draws.Load() != 0 {
		t.Fatal("night picture drawn in mode dim")
	}
}

// A banner at night on a dark screen: the first tap only wakes, it does not close the banner.
func TestFirstTapOnBannerAtNightOnlyWakes(t *testing.T) {
	d, hw, _, _, _ := nightRig(t, nightOn(config.NightClock, 8))
	banner := &testScene{prio: Banner, mark: 70, closeTaps: true}
	d.Show(banner)
	waitFor(t, "banner", presented(hw, 70))
	hw.tap(480, 240)
	time.Sleep(30 * time.Millisecond)
	if n := banner.tapCount(); n != 0 {
		t.Fatalf("waking tap reached the banner (%d)", n)
	}
	hw.tap(480, 240)
	waitFor(t, "second tap closes the banner", func() bool { return banner.tapCount() == 1 })
}

// P5-R13: a ringing timer at night, the screen untouched for long: one tap on "Stopp" stops it; a
// tap beside it reaches neither the ring nor a tile behind it.
func TestRingStopsWithOneTapAtNight(t *testing.T) {
	d, hw, clk, home, _ := nightRig(t, nightOn(config.NightClock, 8))
	waitFor(t, "night scene", presented(hw, 60))
	var stops atomic.Int32
	d.Show(NewRinging("Nudeln", func() { stops.Add(1) }))
	waitFor(t, "ring drawn", func() bool { return hw.last("present:") != "present:60" })
	clk.add(time.Minute)
	time.Sleep(20 * time.Millisecond)
	stopAt := ringStop.Min.Add(ringStop.Size().Div(2))
	hw.tap(stopAt.X, stopAt.Y)
	waitFor(t, "one tap stops the ring", func() bool { return stops.Load() == 1 })
	waitFor(t, "ring closed", presented(hw, 50))

	// Beside "Stopp", after another long while: nothing, and not the panel either.
	clk.add(time.Minute)
	d.Show(NewRinging("Tee", func() { stops.Add(1) }))
	waitFor(t, "second ring drawn", func() bool { p := hw.last("present:"); return p != "present:60" && p != "present:50" })
	clk.add(time.Minute)
	time.Sleep(20 * time.Millisecond)
	hw.tap(100, 100)
	time.Sleep(30 * time.Millisecond)
	if stops.Load() != 1 || home.tapCount() != 0 {
		t.Fatalf("tap beside Stopp: stops %d, panel taps %d", stops.Load(), home.tapCount())
	}
	if p := hw.last("present:"); p == "present:50" || p == "present:60" {
		t.Fatalf("ring closed by a tap beside Stopp: %s", p)
	}
}
