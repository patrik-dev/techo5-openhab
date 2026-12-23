package device

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// volumeShowFor is how long the volume indicator stays after the last step.
const volumeShowFor = 1500 * time.Millisecond

const (
	// volumeHoldCap ends a hold's repeats: 0 to 10 takes 2 s, so a press older than this is a release
	// that never arrived (TECHO5's reader then repeats until the next node failure).
	volumeHoldCap = 10 * time.Second
	// volumeRepeatGap is the least time between two steps of a held key: a repeat sooner than this
	// after the key's last step comes from a second, leaked repeat ticker and is dropped.
	volumeRepeatGap = 150 * time.Millisecond
)

// volKey is one of the Show's two volume buttons.
type volKey int

const (
	volUp volKey = iota
	volDown
)

// volPress is what a volume button did, as TECHO5's buttons package reports it (buttons_linux.go
// translates): the tap the moment it goes down, then a repeat every 200 ms while it is held. at is
// when that press went down (the same for its tap and its repeats); both is whether the other volume
// button is down too.
type volPress struct {
	key    volKey
	repeat bool
	both   bool
	down   bool // the key is still reported down as this is handled
	at     time.Time
}

// volumeKeys gives the volume buttons the meaning they have under TECHO5: a press is one step of the
// music volume (the level the voice's "lauter"/"leiser" and the player's - and + change), a held
// button ramps (at most one step per volumeRepeatGap, and not past volumeHoldCap, so a missed
// release cannot run the volume to an end), at the ends a held button goes quiet, and a press over a ringing timer stops the ring
// and leaves the level alone. Each step shows the level on the screen for volumeShowFor. handle is
// called on the buttons' reader goroutine and never blocks.
type volumeKeys struct {
	step     func(delta int) int // changes the music volume by delta, clamped; returns the new level
	level    func() int          // the music volume now (0-10)
	stopRing func() bool         // stops a ringing timer; false: none rang
	show     func(display.Scene) func()
	now      func() time.Time

	mu        sync.Mutex
	closeLast func()               // takes the last indicator down (nil: none shown yet)
	swallowed map[volKey]time.Time // the press of each button that stopped a ring, by when it went down
	stepped   map[volKey]time.Time // when each button last stepped the volume
}

func (v *volumeKeys) handle(p volPress) {
	if v.stopRing() {
		v.mu.Lock()
		if v.swallowed == nil {
			v.swallowed = map[volKey]time.Time{}
		}
		v.swallowed[p.key] = p.at
		v.mu.Unlock()
		slog.Info("timer: volume button stops the ring")
		return
	}
	v.mu.Lock()
	at, ok := v.swallowed[p.key]
	v.mu.Unlock()
	if ok && at.Equal(p.at) {
		return // the rest of the press that stopped a ring
	}
	if p.repeat && (p.both || !p.down) {
		return // both held, or a repeat that slipped out after the release
	}
	now := v.now()
	if p.repeat && now.Sub(p.at) > volumeHoldCap {
		return // a release that never arrived
	}
	delta := 1
	if p.key == volDown {
		delta = -1
	}
	if p.repeat {
		if l := v.level(); (delta > 0 && l >= music.MaxLevel) || (delta < 0 && l <= 0) {
			return
		}
	}
	v.mu.Lock()
	if v.stepped == nil {
		v.stepped = map[volKey]time.Time{}
	}
	if last, ok := v.stepped[p.key]; p.repeat && ok && now.Sub(last) < volumeRepeatGap {
		v.mu.Unlock()
		return
	}
	v.stepped[p.key] = now
	v.mu.Unlock()
	level := v.step(delta)
	slog.Info("volume button", "delta", delta, "repeat", p.repeat, "level", level)
	v.indicate(level)
}

// indicate shows level until volumeShowFor from now. The new indicator goes up before the last one
// comes down, so the screen does not flash to what is underneath in between.
func (v *volumeKeys) indicate(level int) {
	closeNew := v.show(display.NewVolume(level, v.now().Add(volumeShowFor)))
	v.mu.Lock()
	closeOld := v.closeLast
	v.closeLast = closeNew
	v.mu.Unlock()
	if closeOld != nil {
		closeOld()
	}
}

// retryPart runs run until ctx ends, starting it again after it returned, with a pause from first
// doubling up to most (reset after a run that lasted longer than most): the buttons come back after
// an input node failed, as under TECHO5's supervisor.
func retryPart(ctx context.Context, name string, run func(context.Context) error, first, most time.Duration) error {
	pause := first
	for {
		started := time.Now()
		err := run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) > most {
			pause = first
		}
		slog.Warn("part stopped, starting it again", "part", name, "err", err, "in", pause.String())
		t := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
		pause = min(2*pause, most)
	}
}
