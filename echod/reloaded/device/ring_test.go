package device

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

func TestRingClosesFollowUpWindow(t *testing.T) {
	cases := []struct {
		open, follow, pending bool
		drop, cancel          bool
	}{
		{open: true, follow: true, drop: true}, // follow-up listening: closed
		{pending: true, cancel: true},          // follow-up about to open: not opened
		{open: true, follow: false},            // asked with the wake word: kept
		{},                                     // nothing open
		{open: true, follow: true, pending: true, drop: true, cancel: true},
	}
	for _, c := range cases {
		drop, cancel := followUpOnRing(c.open, c.follow, c.pending)
		if drop != c.drop || cancel != c.cancel {
			t.Errorf("%+v: drop %v cancel %v", c, drop, cancel)
		}
	}
}

// A turn that ends while a timer rings opens no follow-up window, and a pending one does not open
// while it rings (P3-R12).
func TestNoFollowUpWhileRinging(t *testing.T) {
	if followUpAfterTurn(true, true) || followUpAfterTurn(false, false) || !followUpAfterTurn(true, false) {
		t.Fatal("followUpAfterTurn")
	}
	if openFollowUpNow(true, false, true, true) {
		t.Fatal("follow-up opened during a ring")
	}
	if !openFollowUpNow(true, false, false, true) {
		t.Fatal("follow-up not opened")
	}
	for _, c := range [][4]bool{{false, false, false, true}, {true, true, false, true}, {true, false, false, false}} {
		if openFollowUpNow(c[0], c[1], c[2], c[3]) {
			t.Errorf("%v opened", c)
		}
	}
}

// tapScreen is display hardware that draws nowhere and takes gestures from the test.
type tapScreen struct {
	noScreen
	g chan display.Gesture
}

func (s *tapScreen) Gestures() <-chan display.Gesture { return s.g }

// ringRig is a ringer as the voice loop drives it: its sound runs until stopped, the sound floor
// is counted.
type ringRig struct {
	r        *ringer
	floors   atomic.Int32 // sound floors held
	sounding atomic.Bool
}

func newRingRig(show func(display.Scene) func(), limit time.Duration) *ringRig {
	g := &ringRig{}
	g.r = newRinger(show, func() func() {
		g.floors.Add(1)
		var once sync.Once
		return func() { once.Do(func() { g.floors.Add(-1) }) }
	}, func(ctx context.Context) {
		g.sounding.Store(true)
		<-ctx.Done()
		g.sounding.Store(false)
	}, limit)
	return g
}

// fakeLoop is the voice loop's ring and follow-up part (assistant.run): a ring request closes the
// follow-up window and rings, a touch stop ends the ring like the wake word (stopRing), a turn that
// asks back opens a window only when no timer rings.
type fakeLoop struct {
	g             *ringRig
	ringReq       chan timer.Timer
	turnDone      chan bool // followUp
	followPending bool
	isRinging     bool // published by run after each event
	mu            sync.Mutex
}

func (l *fakeLoop) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			l.g.r.stop("shutdown")
			return
		case t := <-l.ringReq:
			l.mu.Lock()
			_, cancel := followUpOnRing(false, false, l.followPending)
			if cancel {
				l.followPending = false
			}
			l.mu.Unlock()
			l.g.r.start(ctx, t.Name)
		case gen := <-l.g.r.stopReq:
			if l.g.r.current(gen) {
				l.g.r.stop("touch")
			}
		case <-l.g.r.doneC():
			l.g.r.ended()
		case f := <-l.turnDone:
			l.mu.Lock()
			l.followPending = followUpAfterTurn(f, l.g.r.ringing())
			l.mu.Unlock()
		}
		// The ringer belongs to this goroutine: the test reads the state published here.
		l.mu.Lock()
		l.isRinging = l.g.r.ringing()
		l.mu.Unlock()
	}
}

func (l *fakeLoop) pending() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.followPending }

// ringingNow is whether the loop's ringer rang after the last event the loop handled.
func (l *fakeLoop) ringingNow() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.isRinging }

// A tap on the ring's "Stopp" ends the ring exactly like the wake word: the sound stops, the sound
// floor is let go, the scene is gone, and no follow-up window opens.
func TestTouchStopsRing(t *testing.T) {
	scr := &tapScreen{noScreen: noScreen{cv: image.NewRGBA(image.Rect(0, 0, 960, 480))}, g: make(chan display.Gesture, 1)}
	d := display.New(scr, config.Display{}, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.Run(ctx)

	g := newRingRig(d.Show, time.Minute)
	l := &fakeLoop{g: g, ringReq: make(chan timer.Timer, 4), turnDone: make(chan bool, 1)}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); l.run(ctx) }()

	l.ringReq <- timer.Timer{Name: "Nudeln"}
	waitUntil(t, "ring", func() bool { return g.sounding.Load() && d.Top() == display.Banner })
	if g.floors.Load() != 1 {
		t.Fatalf("%d sound floors while ringing", g.floors.Load())
	}
	// A turn ends during the ring and asks back: no window (P3-R12).
	l.turnDone <- true
	time.Sleep(20 * time.Millisecond)
	if l.pending() {
		t.Fatal("follow-up window pending during the ring")
	}

	// A tap beside the button does nothing; let the display draw the scene first.
	time.Sleep(50 * time.Millisecond)
	scr.g <- display.Gesture{Kind: display.GestureTap, At: image.Pt(100, 100)}
	time.Sleep(50 * time.Millisecond)
	if !g.sounding.Load() || d.Top() != display.Banner {
		t.Fatal("a tap beside Stopp ended the ring")
	}
	// A firm press on Stopp (Hold acts as a tap on the ring scene, P4-R10).
	scr.g <- display.Gesture{Kind: display.GestureHold, At: image.Pt(480, 376)}
	waitUntil(t, "ring stopped", func() bool { return !g.sounding.Load() && d.Top() == display.Idle && g.floors.Load() == 0 })
	time.Sleep(20 * time.Millisecond)
	if l.pending() || l.ringingNow() {
		t.Fatalf("after the touch stop: follow-up pending %v, ringing %v", l.pending(), l.ringingNow())
	}

	// A next ring works again, and a stale stop of the old ring does not end it.
	l.ringReq <- timer.Timer{Name: "Tee"}
	waitUntil(t, "second ring", func() bool { return g.sounding.Load() && d.Top() == display.Banner })
	g.r.requestStop(1)
	time.Sleep(30 * time.Millisecond)
	if !g.sounding.Load() {
		t.Fatal("a stop of the old ring ended the new one")
	}
	cancel()
	<-loopDone
	if g.sounding.Load() || g.floors.Load() != 0 {
		t.Fatal("ring left running at shutdown")
	}
}

// A ring that ends at its time limit takes its scene down and lets the floor go.
func TestRingTimeLimitClosesScene(t *testing.T) {
	c := &countShow{}
	g := newRingRig(c.show, 60*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.r.start(ctx, "Eier")
	if open, _ := c.count(); open != 1 || !g.r.ringing() {
		t.Fatal("ring scene not shown")
	}
	if g.r.start(ctx, "noch einer") {
		t.Fatal("second ring started while ringing")
	}
	select {
	case <-g.r.doneC():
		g.r.ended()
	case <-time.After(2 * time.Second):
		t.Fatal("ring did not end at its limit")
	}
	if open, _ := c.count(); open != 0 || g.r.ringing() || g.floors.Load() != 0 {
		t.Fatalf("after the limit: %d scenes, ringing %v, floors %d", open, g.r.ringing(), g.floors.Load())
	}
}

// A volume button stops a ringing timer from its own goroutine (requestStopCurrent), as TECHO5's
// volume buttons do; without a ring it reports false and stops nothing.
func TestButtonStopsRing(t *testing.T) {
	g := newRingRig(func(display.Scene) func() { return func() {} }, time.Minute)
	if g.r.requestStopCurrent() {
		t.Fatal("stop reported without a ring")
	}
	l := &fakeLoop{g: g, ringReq: make(chan timer.Timer, 4), turnDone: make(chan bool, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); l.run(ctx) }()

	l.ringReq <- timer.Timer{Name: "Nudeln"}
	waitUntil(t, "ring", func() bool { return g.sounding.Load() && l.ringingNow() })
	if !g.r.requestStopCurrent() {
		t.Fatal("no stop reported while ringing")
	}
	waitUntil(t, "ring stopped", func() bool { return !g.sounding.Load() && !l.ringingNow() && g.floors.Load() == 0 })
	if g.r.requestStopCurrent() {
		t.Fatal("stop reported after the ring ended")
	}
	cancel()
	<-loopDone
}
