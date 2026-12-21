package device

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// quietPoll is how often Acquire looks whether the speaker has gone quiet.
const quietPoll = 50 * time.Millisecond

// idler is the turn runner as the floor sees it (turn.Runner).
type idler interface {
	WaitIdle(ctx context.Context) error
	Busy() bool
}

// floor decides who may use the speaker: a voice round (from the wake word until the round and its
// follow-up window are over) or an announcement. An announcement waits until no voice round runs and
// then holds the floor until it has been spoken; while it does, a wake word starts no round (P2-R7).
// It is the Gate (and Floor) of the announcer. It also ducks the music: for a voice round (from the
// wake word until the round is over and its reply has played), for an announcement while it holds
// the floor and for a ringing timer. Safe for concurrent use.
type floor struct {
	runner idler // may be nil
	// sounding reports that the voice lane still plays something (a reply's tail); music in the
	// speaker's bed does not count. May be nil.
	sounding func() bool
	duck     func(why string, on bool) // the music player's Duck; may be nil

	mu         sync.Mutex
	voice      bool            // the voice loop is in a round
	ringing    bool            // a timer rings
	announcing bool            // an announcement holds the floor
	ducked     map[string]bool // what duck was last told, per reason
	changed    chan struct{}   // closed and replaced on every change
}

// Reasons the music is ducked for (music.Player.Duck).
const (
	duckVoice    = "voice"
	duckAnnounce = "announce"
	duckRing     = "ring"
)

func newFloor(r idler, sounding func() bool, duck func(why string, on bool)) *floor {
	return &floor{runner: r, sounding: sounding, duck: duck, ducked: map[string]bool{}, changed: make(chan struct{})}
}

// setDuck tells duck about a change for why. Caller holds mu; duck must not call back into the floor
// (music.Player.Duck does not).
func (f *floor) setDuck(why string, on bool) {
	if f.duck == nil || f.ducked[why] == on {
		return
	}
	f.ducked[why] = on
	slog.Info("music: duck", "why", why, "on", on)
	f.duck(why, on)
}

// signal wakes the waiters. Caller holds mu.
func (f *floor) signal() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// startVoice marks a voice round as started, unless an announcement holds the floor: then it
// reports false and the round must not start.
func (f *floor) startVoice() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.announcing {
		return false
	}
	f.setDuck(duckVoice, true) // before the chime
	if !f.voice {
		f.voice = true
		f.signal()
	}
	return true
}

// setVoice records whether the voice loop is in a round. The voice loop calls it on every frame, so
// the music, ducked during the round, comes back up on the first one after the round is over and the
// voice lane has gone quiet.
func (f *floor) setVoice(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.voice != on {
		f.voice = on
		f.signal()
	}
	f.settleDuck(duckVoice, on)
}

// settleDuck ducks for why while on, and lets go once it is off and the voice lane is quiet. Caller
// holds mu.
func (f *floor) settleDuck(why string, on bool) {
	switch {
	case on:
		f.setDuck(why, true)
	case f.ducked[why] && (f.sounding == nil || !f.sounding()):
		f.setDuck(why, false)
	}
}

// setRing records whether a timer rings; an announcement waits until it has stopped. The voice loop
// calls it on every frame: the music comes back up once the ring is over and its last phrase played.
func (f *floor) setRing(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ringing != on {
		f.ringing = on
		f.signal()
	}
	f.settleDuck(duckRing, on)
}

// isAnnouncing reports whether an announcement holds the floor.
func (f *floor) isAnnouncing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.announcing
}

// Busy reports whether a voice round runs, a turn is still being handled or an announcement speaks
// (announce.Busier: Warm pauses then).
func (f *floor) Busy() bool {
	f.mu.Lock()
	b := f.voice || f.announcing
	f.mu.Unlock()
	return b || (f.runner != nil && f.runner.Busy())
}

// waitFor waits until ok holds (checked under mu), then runs take under mu, or returns ctx's error.
func (f *floor) waitFor(ctx context.Context, ok func() bool, take func()) error {
	for {
		f.mu.Lock()
		if ok() {
			take()
			f.mu.Unlock()
			return nil
		}
		ch := f.changed
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// WaitIdle returns nil once no voice round runs and no turn is being handled, or ctx's error.
func (f *floor) WaitIdle(ctx context.Context) error {
	if err := f.waitFor(ctx, func() bool { return !f.voice }, func() {}); err != nil {
		return err
	}
	if f.runner != nil {
		return f.runner.WaitIdle(ctx)
	}
	return nil
}

// Idle reports whether the floor is free: no voice round, no ringing timer, no announcement and no
// turn still being handled. A restart waits for it.
func (f *floor) Idle() bool {
	f.mu.Lock()
	free := f.free()
	f.mu.Unlock()
	return free && (f.runner == nil || !f.runner.Busy())
}

// free reports whether nothing keeps an announcement from starting. Caller holds mu.
func (f *floor) free() bool { return !f.voice && !f.ringing && !f.announcing }

// Acquire waits until no voice round runs, no timer rings, no turn is being handled (one a wake word
// interrupted may still finish) and the voice lane has gone quiet (the tail of a reply is still queued
// after its turn ended), then takes the floor; the last check and the taking are one step. Until
// release is called, startVoice refuses. On an error (ctx, bounded by the announcer) the floor is
// not held.
func (f *floor) Acquire(ctx context.Context) (release func(), err error) {
	for {
		if err := f.waitFor(ctx, f.free, func() {}); err != nil {
			return nil, err
		}
		if f.runner != nil {
			if err := f.runner.WaitIdle(ctx); err != nil {
				return nil, err
			}
		}
		if err := f.waitQuiet(ctx); err != nil {
			return nil, err
		}
		f.mu.Lock()
		if f.free() {
			f.announcing = true
			f.setDuck(duckAnnounce, true)
			f.signal()
			f.mu.Unlock()
			break
		}
		f.mu.Unlock() // a round or a ring started meanwhile: wait again
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			f.announcing = false
			f.setDuck(duckAnnounce, false)
			f.signal()
			f.mu.Unlock()
		})
	}, nil
}

// waitQuiet waits until the voice lane plays nothing (music playing on is quiet), or ctx's error.
func (f *floor) waitQuiet(ctx context.Context) error {
	return waitVoiceQuiet(ctx, f.sounding, quietPoll)
}

// wakeAction is what a wake word does.
type wakeAction struct {
	stopRing bool // stop the ringing timer (and nothing else)
	drain    bool // drop what the speaker has queued
	listen   bool // chime and start listening
	night    bool // ignored: night, and the wake word may not answer at night (P5-R3)
}

// decideWake decides what a wake word does: it stops a ringing timer, dropping its sound unless an
// announcement is speaking (its audio is in the same queue); during an announcement it starts no
// round (P2-R7); otherwise it drains the speaker and listens. Only the voice loop calls it.
func (f *floor) decideWake(ringing bool) wakeAction {
	if ringing {
		return wakeAction{stopRing: true, drain: !f.isAnnouncing()}
	}
	if !f.startVoice() {
		return wakeAction{}
	}
	return wakeAction{drain: true, listen: true}
}

// wakeAt is decideWake by the night schedule; allowed is the schedule's WakeAllowed now. A ringing
// timer is stopped at night as well (the stop plays nothing). Otherwise, at night without Wake, the
// wake word does nothing at all: no chime, no round, the music not ducked (P5-R3).
func (f *floor) wakeAt(ringing, allowed bool) wakeAction {
	if !ringing && !allowed {
		return wakeAction{night: true}
	}
	return f.decideWake(ringing)
}
