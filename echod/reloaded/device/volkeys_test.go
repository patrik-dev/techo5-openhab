package device

import (
	"context"
	"errors"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
)

// volRig is volumeKeys over a fake music volume, a fake ring and a counting screen.
type volRig struct {
	v       *volumeKeys
	level   int
	steps   int
	ringing bool
	stops   int
	shown   []display.Scene
	open    int
	now     time.Time
}

func newVolRig(level int) *volRig {
	r := &volRig{level: level, now: time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)}
	r.v = &volumeKeys{
		step: func(d int) int {
			r.steps++
			r.level = min(max(r.level+d, 0), 10)
			return r.level
		},
		level: func() int { return r.level },
		stopRing: func() bool {
			if !r.ringing {
				return false
			}
			r.ringing = false
			r.stops++
			return true
		},
		show: func(s display.Scene) func() {
			r.shown = append(r.shown, s)
			r.open++
			var once sync.Once
			return func() { once.Do(func() { r.open-- }) }
		},
		now: func() time.Time { return r.now },
	}
	return r
}

// press is one press of key at the rig's time: its tap, then n repeats (as the buttons package
// reports a held volume button: a tap at once, then a repeat every 200 ms).
func (r *volRig) press(key volKey, repeats int) {
	at := r.now
	r.v.handle(volPress{key: key, down: true, at: at})
	for range repeats {
		r.now = r.now.Add(200 * time.Millisecond)
		r.v.handle(volPress{key: key, repeat: true, down: true, at: at})
	}
	r.now = r.now.Add(time.Second)
}

func TestVolumeKeyOnePressOneStep(t *testing.T) {
	r := newVolRig(5)
	r.press(volUp, 0)
	if r.level != 6 || r.steps != 1 {
		t.Fatalf("up: level %d after %d steps", r.level, r.steps)
	}
	r.press(volDown, 0)
	r.press(volDown, 0)
	if r.level != 4 || r.steps != 3 {
		t.Fatalf("down twice: level %d after %d steps", r.level, r.steps)
	}
}

func TestVolumeKeyHoldRepeats(t *testing.T) {
	r := newVolRig(2)
	r.press(volUp, 4) // held about a second
	if r.level != 7 || r.steps != 5 {
		t.Fatalf("hold: level %d after %d steps", r.level, r.steps)
	}
}

// At the ends a held button goes quiet (no step, no indicator), as TECHO5's endRepeat; a tap there
// still shows the level, so the end is seen.
func TestVolumeKeyClamps(t *testing.T) {
	r := newVolRig(9)
	r.press(volUp, 5)
	if r.level != 10 || r.steps != 1 {
		t.Fatalf("up past the top: level %d after %d steps", r.level, r.steps)
	}
	n := len(r.shown)
	r.press(volUp, 0)
	if r.level != 10 || len(r.shown) != n+1 {
		t.Fatalf("tap at the top: level %d, %d indicators (want %d)", r.level, len(r.shown), n+1)
	}
	r = newVolRig(1)
	r.press(volDown, 5)
	if r.level != 0 || r.steps != 1 {
		t.Fatalf("down past 0: level %d after %d steps", r.level, r.steps)
	}
}

// Every step shows the indicator with the new level for 1.5 s; only one indicator is up at a time.
func TestVolumeKeyShowsIndicator(t *testing.T) {
	r := newVolRig(3)
	start := r.now
	r.press(volUp, 2)
	if len(r.shown) != 3 || r.open != 1 {
		t.Fatalf("%d indicators shown, %d open", len(r.shown), r.open)
	}
	last := r.shown[len(r.shown)-1]
	if last.Priority() != display.Indicator {
		t.Fatal(last.Priority())
	}
	e := last.(display.Expirer)
	lastStep := start.Add(400 * time.Millisecond)
	if e.Expired(lastStep.Add(volumeShowFor-time.Millisecond)) || !e.Expired(lastStep.Add(volumeShowFor)) {
		t.Fatal("indicator not up for 1.5 s after the last step")
	}
	// The indicator shows the level: drawn like a fresh one at level 6.
	a := image.NewRGBA(image.Rect(0, 0, 960, 480))
	b := image.NewRGBA(a.Bounds())
	last.Draw(a, lastStep)
	display.NewVolume(6, lastStep.Add(time.Hour)).Draw(b, lastStep)
	if string(a.Pix) != string(b.Pix) {
		t.Fatal("indicator does not show level 6")
	}
}

// A volume button over a ringing timer stops the ring and leaves the level alone (TECHO5: "A ring
// takes the press"); the rest of that press does nothing, the next press steps again.
func TestVolumeKeyStopsRing(t *testing.T) {
	r := newVolRig(5)
	r.ringing = true
	r.press(volDown, 5)
	if r.stops != 1 || r.steps != 0 || r.level != 5 || len(r.shown) != 0 {
		t.Fatalf("stops %d, steps %d, level %d, indicators %d", r.stops, r.steps, r.level, len(r.shown))
	}
	r.press(volDown, 0)
	if r.level != 4 {
		t.Fatalf("next press: level %d", r.level)
	}
	// A ring that starts while a button is held is stopped by that press's next repeat.
	at := r.now
	r.v.handle(volPress{key: volUp, down: true, at: at})
	r.ringing = true
	r.v.handle(volPress{key: volUp, repeat: true, down: true, at: at})
	r.v.handle(volPress{key: volUp, repeat: true, down: true, at: at})
	if r.stops != 2 || r.level != 5 {
		t.Fatalf("ring during a hold: stops %d, level %d", r.stops, r.level)
	}
}

// Both volume buttons held together do not fight each other with repeats (TECHO5).
func TestVolumeKeyBothHeld(t *testing.T) {
	r := newVolRig(5)
	at := r.now
	r.v.handle(volPress{key: volUp, down: true, at: at})
	r.v.handle(volPress{key: volDown, down: true, at: at})
	for range 5 {
		r.v.handle(volPress{key: volUp, repeat: true, both: true, down: true, at: at})
		r.v.handle(volPress{key: volDown, repeat: true, both: true, down: true, at: at})
	}
	if r.steps != 2 || r.level != 5 {
		t.Fatalf("both held: steps %d, level %d", r.steps, r.level)
	}
}

// A release that never arrived (the key still reported down) does not ramp the volume to the end:
// repeats stop once the press is older than volumeHoldCap; a new press of the key steps again.
func TestVolumeKeyMissedReleaseCapped(t *testing.T) {
	r := newVolRig(0)
	at := r.now
	r.v.handle(volPress{key: volUp, down: true, at: at})
	for range 100 { // 20 s of repeats
		r.now = r.now.Add(200 * time.Millisecond)
		r.v.handle(volPress{key: volUp, repeat: true, down: true, at: at})
	}
	if r.level != 10 {
		t.Fatalf("level %d", r.level) // 0 to 10 takes 2 s: the ramp itself still works
	}
	r = newVolRig(10)
	at = r.now
	r.v.handle(volPress{key: volDown, down: true, at: at})
	steps := r.steps
	for range 100 {
		r.now = r.now.Add(200 * time.Millisecond)
		if r.now.Sub(at) > volumeHoldCap {
			r.v.handle(volPress{key: volDown, repeat: true, down: true, at: at})
		}
	}
	if r.steps != steps || r.level != 9 {
		t.Fatalf("repeats past the cap stepped: %d steps, level %d", r.steps-steps, r.level)
	}
	r.now = r.now.Add(time.Second)
	r.press(volDown, 0)
	if r.level != 8 {
		t.Fatalf("new press after the cap: level %d", r.level)
	}
}

// A repeat that slips out after the key was let go (reported up) does nothing.
func TestVolumeKeyRepeatAfterRelease(t *testing.T) {
	r := newVolRig(5)
	at := r.now
	r.v.handle(volPress{key: volUp, down: true, at: at})
	r.now = r.now.Add(200 * time.Millisecond)
	r.v.handle(volPress{key: volUp, repeat: true, down: false, at: at})
	if r.level != 6 {
		t.Fatalf("level %d", r.level)
	}
}

// A leaked repeat ticker beside a real hold (a missed release) does not double the ramp: repeats of
// one key closer than volumeRepeatGap to its last step are dropped.
func TestVolumeKeyLeakedTickerDoesNotDouble(t *testing.T) {
	r := newVolRig(0)
	at := r.now
	r.v.handle(volPress{key: volUp, down: true, at: at})
	for range 5 {
		r.now = r.now.Add(100 * time.Millisecond)
		r.v.handle(volPress{key: volUp, repeat: true, down: true, at: at})
		r.now = r.now.Add(100 * time.Millisecond)
		r.v.handle(volPress{key: volUp, repeat: true, down: true, at: at})
	}
	if r.level != 6 {
		t.Fatalf("1 s of hold with two tickers: level %d, want 6", r.level)
	}
}

// The buttons part is started again after it failed, with a growing pause, until ctx ends.
func TestRetryPart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var runs atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = retryPart(ctx, "buttons", func(context.Context) error {
			if runs.Add(1) == 3 {
				cancel()
			}
			return errors.New("node gone")
		}, time.Millisecond, 4*time.Millisecond)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("retryPart did not end with ctx")
	}
	if runs.Load() != 3 {
		t.Fatalf("%d runs", runs.Load())
	}
}
