// Package display owns the screen: it shows the highest-priority scene, lights the backlight for it
// and hands gestures to it. Below every scene lies the idle picture (the clock, or what SetIdle put
// there); at night the night picture (SetNightIdle) takes its place.
package display

import (
	"context"
	"image"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// Hardware is the screen and touch panel the display draws on and listens to.
//
// Canvas is landscape 960x480 RGBA, shown with Present; PresentFrame shows a panel-shaped frame (see
// FrameScene). Settle waits until the last frame is on the panel. SetBacklight takes 0 (off) to 255.
// Gestures delivers gestures in canvas coordinates. Only Display.Run calls these.
type Hardware interface {
	Canvas() *image.RGBA
	Present() error
	PresentFrame(frame []byte, over image.Rectangle) error
	Settle() error
	SetBacklight(level int) error
	Gestures() <-chan Gesture
}

const (
	// minRedraw is the shortest time between two draws of a Notifier that is not a FrameScene (the
	// panel, the player): signals that come quicker are drawn together.
	minRedraw = 250 * time.Millisecond
	// touchBright is how long the screen stays at Brightness after a touch, with the default levels.
	touchBright = 30 * time.Second
	// statsEvery is how often the draw times are logged.
	statsEvery = 10 * time.Minute
	// slowDraw is the longest a draw should take; a slower one is logged with its scene.
	slowDraw = 40 * time.Millisecond
)

// Light is what a Policy decides: the backlight level 0 to 255, and whether the night picture is
// shown in place of the idle picture (only while the idle picture is on top).
//
// Wake marks a dark screen: a gesture now only wakes it (it counts as a touch and no scene gets
// it), so the first tap at night never reaches a tile, whatever is drawn (P5-R4, P5-R11). Gestures
// while the night picture is up are treated so in any case.
type Light struct {
	Level int
	Night bool
	Wake  bool
}

// Policy decides the light: from the time, the priority on top and how long ago the screen was last
// touched (very long when never).
type Policy func(now time.Time, top Priority, sinceTouch time.Duration) Light

// Display shows scenes by priority. Show, SetIdle, SetNightIdle, SetPolicy and the close Show
// returns may be called from any goroutine; all drawing happens in Run.
type Display struct {
	hw    Hardware
	cfg   config.Display
	clock func() time.Time
	// recheck is how often Run asks the policy again while nothing else happens.
	recheck time.Duration

	mu        sync.Mutex
	idle      Scene
	nightIdle Scene  // nil: no night picture
	idleSeq   uint64 // counts SetIdle and SetNightIdle calls, so Run sees the idle picture changed
	policy    Policy
	seq       uint64
	scenes    map[uint64]Scene

	// wake tells Run that the scenes, the idle pictures or the policy changed.
	wake chan struct{}

	// held is the scene that got the last Hold (holding: its Release has not come yet). Run only.
	held    shown
	holding bool
}

// New makes a display on hw with cfg's backlight levels; clock gives the time scenes are drawn for.
func New(hw Hardware, cfg config.Display, clock func() time.Time) *Display {
	d := &Display{
		hw:      hw,
		cfg:     cfg,
		clock:   clock,
		recheck: time.Second,
		idle:    NewIdle(),
		scenes:  make(map[uint64]Scene),
		wake:    make(chan struct{}, 1),
	}
	d.policy = d.defaultPolicy
	return d
}

// defaultPolicy is DayLevel with cfg's levels: never night.
func (d *Display) defaultPolicy(_ time.Time, top Priority, sinceTouch time.Duration) Light {
	return Light{Level: DayLevel(d.cfg, top, sinceTouch)}
}

// DayLevel is the level by day: Brightness while a scene above the music player is up (banner,
// voice, camera) or for 30 s after a touch, IdleBrightness otherwise: the player, like the panel,
// does not keep the screen lit (P4-R16).
func DayLevel(cfg config.Display, top Priority, sinceTouch time.Duration) int {
	if top > Player || sinceTouch < touchBright {
		return cfg.Brightness
	}
	return cfg.IdleBrightness
}

// SetIdle makes s the idle picture, shown when no other scene is (its priority should be Idle). A
// gesture aimed at the old one is dropped.
func (d *Display) SetIdle(s Scene) {
	d.mu.Lock()
	d.idle = s
	d.idleSeq++
	d.mu.Unlock()
	d.poke()
}

// SetNightIdle makes s the night picture: while only the idle picture is on top and the policy says
// Night, s is drawn in its place (the idle picture not at all). A gesture while the night picture is
// up is not handed to any scene: it only counts as a touch, so the first tap on the dark screen
// wakes it and never reaches a tile (P5-R4).
func (d *Display) SetNightIdle(s Scene) {
	d.mu.Lock()
	d.nightIdle = s
	d.idleSeq++
	d.mu.Unlock()
	d.poke()
}

// SetPolicy replaces how the light is chosen (see Policy; the default is DayLevel with the display's
// levels, never night). Run asks it before every draw, after every touch and once a second.
func (d *Display) SetPolicy(f func(now time.Time, top Priority, sinceTouch time.Duration) Light) {
	d.mu.Lock()
	d.policy = f
	d.mu.Unlock()
	d.poke()
}

// Show puts s on the display. Of all scenes shown, the one with the highest priority is drawn (the
// latest one among equals). close removes s; calling it again does nothing.
func (d *Display) Show(s Scene) (close func()) {
	d.mu.Lock()
	d.seq++
	id := d.seq
	d.scenes[id] = s
	d.mu.Unlock()
	d.poke()
	var once sync.Once
	return func() { once.Do(func() { d.remove(id) }) }
}

func (d *Display) remove(id uint64) {
	d.mu.Lock()
	delete(d.scenes, id)
	d.mu.Unlock()
	d.poke()
}

func (d *Display) poke() {
	notify(d.wake)
}

// shown identifies what is on top: a scene's id, or 0 and the idle picture's generation, and whether
// the night picture stands in for the idle picture.
type shown struct {
	id, idle uint64
	night    bool
}

// top drops expired scenes and returns the one to draw, with what identifies it.
func (d *Display) top(now time.Time) (Scene, shown) {
	s, id, gen := d.topLocked(now)
	if id != 0 {
		gen = 0
	}
	return s, shown{id: id, idle: gen}
}

func (d *Display) topLocked(now time.Time) (Scene, uint64, uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	best, bestID := d.idle, uint64(0)
	for id, s := range d.scenes {
		if e, ok := s.(Expirer); ok && e.Expired(now) {
			delete(d.scenes, id)
			continue
		}
		if s.Priority() > best.Priority() || (s.Priority() == best.Priority() && id > bestID) {
			best, bestID = s, id
		}
	}
	return best, bestID, d.idleSeq
}

// Top is the priority of the scene on top now (Idle when only the idle clock is left), whether or
// not Run has drawn it yet.
func (d *Display) Top() Priority {
	s, _ := d.top(d.clock())
	return s.Priority()
}

// Run draws until ctx ends. It returns nil then, or the first error from the screen, after a
// best-effort dim to IdleBrightness so a broken screen is not left fully lit.
func (d *Display) Run(ctx context.Context) error {
	err := d.run(ctx)
	if err != nil {
		_ = d.hw.SetBacklight(d.cfg.IdleBrightness)
	}
	return err
}

// dropGestures discards gestures already waiting: they were aimed at what was on the screen before.
func (d *Display) dropGestures() {
	gs := d.hw.Gestures()
	for {
		select {
		case <-gs:
		default:
			return
		}
	}
}

// drain discards a pending signal on ready: the draw about to happen shows what it announced.
func drain(ready <-chan struct{}) {
	select {
	case <-ready:
	default:
	}
}

// drawStats collects how long draws take and logs them every statsEvery.
type drawStats struct {
	since time.Time
	took  []time.Duration
}

func (st *drawStats) add(took time.Duration, now time.Time) {
	if st.since.IsZero() {
		st.since = now
	}
	st.took = append(st.took, took)
	if now.Sub(st.since) < statsEvery {
		return
	}
	slices.Sort(st.took)
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	slog.Info("display: draws", "n", len(st.took), "p50_ms", ms(st.took[len(st.took)/2]),
		"max_ms", ms(st.took[len(st.took)-1]))
	st.since, st.took = now, st.took[:0]
}

func (d *Display) run(ctx context.Context) error {
	var (
		cur        shown
		drawn      bool
		deadline   time.Time // zero: no redraw scheduled
		lastDraw   time.Time
		light      = -1 // backlight level last set
		fresh      bool // a FrameScene signalled a new frame
		dirty      bool // a Notifier (not a FrameScene) signalled; drawn at lastDraw+minRedraw
		idleLogged bool // "display: idle shown" was logged at Info
		touched    time.Time
		stats      drawStats
		timer      *time.Timer
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	recheck := time.NewTicker(d.recheck)
	defer recheck.Stop()
	cv := d.hw.Canvas()
	// Work out the glass background once now, so the first draw does not pay for it (and the draw
	// times logged are the scenes' own).
	Background(cv)
	for {
		now := d.clock()
		s, id := d.top(now)
		lit := d.lightFor(now, s.Priority(), touched)
		if id.id == 0 && lit.Night {
			if ns := d.nightPicture(); ns != nil {
				s, id.night = ns, true
			}
		}
		changed := !drawn || id != cur
		due := !deadline.IsZero() && !now.Before(deadline)
		_, isFrames := s.(FrameScene)
		redraw := dirty && !now.Before(lastDraw.Add(minRedraw))
		switch {
		case changed || due || redraw:
			if n, ok := s.(Notifier); ok && (changed || redraw) {
				// What this draw shows covers every signal so far (a hidden scene may have signalled
				// many times): only later ones ask again.
				drain(n.Ready())
			}
			if a, ok := s.(Animator); ok {
				a.Animate(!changed && !id.night && lit.Level > 0 && !lit.Wake)
			}
			began := time.Now()
			next := s.Draw(cv, now)
			took := time.Since(began)
			stats.add(took, time.Now())
			if took > slowDraw {
				slog.Info("display: slow draw", "ms", float64(took.Microseconds())/1000,
					"priority", int(s.Priority()), "new", changed)
			}
			if err := d.present(s); err != nil {
				return err
			}
			if changed {
				d.dropGestures()
				if id.night {
					slog.Debug("display: night shown")
				} else if id.id == 0 {
					// Info once (the screen works), then Debug: it comes back after every scene.
					level := slog.LevelDebug
					if !idleLogged {
						level, idleLogged = slog.LevelInfo, true
					}
					slog.Log(ctx, level, "display: idle shown")
				} else {
					slog.Debug("display: scene shown", "priority", int(s.Priority()))
				}
			}
			drawn, cur, deadline, lastDraw, dirty = true, id, time.Time{}, now, false
			if next > 0 {
				deadline = now.Add(next)
			}
		case fresh && isFrames:
			if f, ok := s.(FrameScene).Frame(); ok {
				if err := d.hw.PresentFrame(f, image.Rectangle{}); err != nil {
					return err
				}
			}
		}
		fresh = false
		if err := d.setLight(lit.Level, &light); err != nil {
			return err
		}

		wakeAt := deadline
		if dirty {
			if at := lastDraw.Add(minRedraw); wakeAt.IsZero() || at.Before(wakeAt) {
				wakeAt = at
			}
		}
		var tick <-chan time.Time
		if !wakeAt.IsZero() {
			wait := max(wakeAt.Sub(d.clock()), time.Millisecond)
			if timer == nil {
				timer = time.NewTimer(wait)
			} else {
				timer.Reset(wait)
			}
			tick = timer.C
		}
		var ready <-chan struct{}
		if n, ok := s.(Notifier); ok {
			ready = n.Ready()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-d.wake:
		case <-tick:
		case <-recheck.C:
		case <-ready:
			if isFrames {
				fresh = true
			} else {
				dirty = true
			}
		case g := <-d.hw.Gestures():
			at := d.clock()
			// Asked anew with the touch before this one: the light above may be up to recheck old.
			wakeOnly := d.lightFor(at, s.Priority(), touched).Wake
			touched = at
			d.deliver(s, cur, g, wakeOnly)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// deliver hands g to s, the scene drawn as cur. Only while it is still on top: a gesture aimed at a
// scene closed or covered meanwhile is dropped rather than handed to the one now on top.
//
// Taps go to Tap, other gestures to a Gesturer. A scene that is not a Gesturer gets a Hold as a tap
// (a firm press still closes a banner or the camera view) and no Release. A Release goes only to the
// scene that got its Hold.
//
// No gesture reaches a scene while the night picture is up or the policy said Wake (wakeOnly): it
// only woke the screen (Run counted it as a touch, so the idle picture comes back and the screen is
// lit for 30 s). A WakeTaker (the ringing timer) still gets it under Wake.
func (d *Display) deliver(s Scene, cur shown, g Gesture, wakeOnly bool) {
	_, taker := s.(WakeTaker)
	if cur.night || (wakeOnly && !taker) {
		d.holding = false // the Release of a Hold that woke the screen goes nowhere
		slog.Debug("display: gesture wakes the screen", "kind", g.Kind.String())
		return
	}
	if _, now := d.top(d.clock()); now != cur {
		return
	}
	gs, isGesturer := s.(Gesturer)
	var closed bool
	switch {
	case g.Kind == GestureTap:
		closed = s.Tap(g.At)
	case g.Kind == GestureHold:
		d.held, d.holding = cur, true
		if isGesturer {
			closed = gs.Gesture(g)
		} else {
			closed = s.Tap(g.At)
		}
	case g.Kind == GestureRelease:
		mine := d.holding && d.held == cur
		d.holding = false
		if mine && isGesturer {
			closed = gs.Gesture(g)
		}
	case isGesturer:
		closed = gs.Gesture(g)
	}
	if closed && cur.id != 0 {
		d.remove(cur.id)
	}
}

// lightFor asks the policy for now, with top on top and the last touch at touched (zero: never).
func (d *Display) lightFor(now time.Time, top Priority, touched time.Time) Light {
	since := time.Duration(1<<63 - 1)
	if !touched.IsZero() {
		since = now.Sub(touched)
	}
	d.mu.Lock()
	policy := d.policy
	d.mu.Unlock()
	return policy(now, top, since)
}

// nightPicture is the scene SetNightIdle set, or nil.
func (d *Display) nightPicture() Scene {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.nightIdle
}

// setLight sets the backlight to want, if that changed. It raises the level only once the last
// picture is on the panel.
func (d *Display) setLight(want int, light *int) error {
	if want == *light {
		return nil
	}
	if want > *light {
		if err := d.hw.Settle(); err != nil {
			return err
		}
	}
	if err := d.hw.SetBacklight(want); err != nil {
		return err
	}
	*light = want
	return nil
}

// present shows what s drew: a FrameScene's newest frame if it has one, the canvas otherwise.
func (d *Display) present(s Scene) error {
	if fs, ok := s.(FrameScene); ok {
		if f, ok := fs.Frame(); ok {
			return d.hw.PresentFrame(f, image.Rectangle{})
		}
	}
	return d.hw.Present()
}
