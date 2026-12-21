package device

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// followUpOnRing decides what a timer ring that starts does to an open follow-up window (ruling
// P3-R12: "Stopp" while a timer rings ends only the ring). A follow-up listens without wake word,
// so a "Stopp" said into it would reach the model as a question and stop the music while the timer
// rang on. The ring therefore closes the window: an open follow-up capture is dropped and a
// pending one is not opened. A capture started by the wake word stays (it was asked for).
func followUpOnRing(captureOpen, captureIsFollowUp, followPending bool) (dropCapture, cancelPending bool) {
	return captureOpen && captureIsFollowUp, followPending
}

// followUpAfterTurn decides whether a finished turn that asks for a follow-up window gets one: not
// while a timer rings (P3-R12), for the same reason the ring closes an open window.
func followUpAfterTurn(wantFollowUp, ringing bool) bool {
	return wantFollowUp && !ringing
}

// openFollowUpNow decides whether a pending follow-up window opens on this frame (its voice lane
// having settled): only with no turn running and no timer ringing.
func openFollowUpNow(pending, turnBusy, ringing, settled bool) bool {
	return pending && !turnBusy && !ringing && settled
}

// ringer is a finished timer's ring: its sound, held audible by the sound floor (P3-R14/R15), and
// its scene with the "Stopp" button. Only the voice loop calls start, stop and ended
// and reads ringing, current and doneC; requestStop, which the scene's button calls, and
// requestStopCurrent, which the volume buttons call, are safe from any goroutine: they hand the stop
// to the loop through stopReq.
type ringer struct {
	show       func(display.Scene) func()
	soundFloor func() (release func())
	sound      func(ctx context.Context) // rings until ctx ends
	limit      time.Duration             // a ring ends by itself after this
	// onRing, if set, hears a ring start (true, before its scene is shown) and end (false, after
	// its scene is gone): the voice view takes its scenes down for the ring (P4-R14).
	onRing func(on bool)

	// stopReq carries a touch stop to the loop: the number of the ring it was for.
	stopReq chan uint64

	gen uint64 // number of the ring now or last
	// live is the number of the ring now, 0 while none rings; read from other goroutines.
	live       atomic.Uint64
	cancel     context.CancelFunc
	done       chan struct{}
	closeScene func()
}

func newRinger(show func(display.Scene) func(), soundFloor func() func(), sound func(context.Context), limit time.Duration) *ringer {
	return &ringer{show: show, soundFloor: soundFloor, sound: sound, limit: limit, stopReq: make(chan uint64, 1)}
}

func (r *ringer) ringing() bool { return r.cancel != nil }

// doneC is closed when the ring's sound has ended (nil, blocking, while none rings).
func (r *ringer) doneC() <-chan struct{} { return r.done }

// start rings for the timer name, unless one already rings (false then).
func (r *ringer) start(ctx context.Context, name string) bool {
	if r.ringing() {
		return false
	}
	r.gen++
	gen := r.gen
	select { // a stop for an earlier ring left over
	case <-r.stopReq:
	default:
	}
	rctx, cancel := context.WithTimeout(ctx, r.limit)
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	r.live.Store(gen)
	if r.onRing != nil {
		r.onRing(true)
	}
	r.closeScene = r.show(display.NewRinging(name, func() { r.requestStop(gen) }))
	safego.Go("ring", func() {
		defer close(done)
		defer cancel()
		release := r.soundFloor() // audible at music volume 0 too (P3-R14)
		defer release()
		r.sound(rctx)
	})
	return true
}

// stop ends the ring now and waits for its sound to end (the floor is let go then); it takes the
// scene down. Without a ring it does nothing.
func (r *ringer) stop(why string) {
	if !r.ringing() {
		return
	}
	slog.Info("timer: stopping ring", "why", why)
	r.cancel()
	<-r.done
	r.ended()
}

// ended clears a ring whose sound has ended (doneC closed) and takes its scene down.
func (r *ringer) ended() {
	if r.closeScene != nil {
		r.closeScene()
	}
	r.cancel, r.done, r.closeScene = nil, nil, nil
	r.live.Store(0)
	if r.onRing != nil {
		r.onRing(false)
	}
}

// endRingNow is the wake word's or a touch's stop of a ring: stop (its sound, sound floor and
// scene) first, then the speaker's queue (the ring's last phrase) drained, unless drain is false
// because an announcement's audio is queued there (decideWake).
func endRingNow(stop func(why string), drainQueue func(), why string, drain bool) {
	stop(why)
	if drain {
		drainQueue()
	}
}

// requestStop asks the loop to stop ring gen (the scene's "Stopp"); it never blocks.
func (r *ringer) requestStop(gen uint64) {
	select {
	case r.stopReq <- gen:
	default:
	}
}

// requestStopCurrent asks the loop to stop the ring sounding now and reports whether one was (a
// volume button over a ringing timer stops it, as under TECHO5). It never blocks.
func (r *ringer) requestStopCurrent() bool {
	gen := r.live.Load()
	if gen == 0 {
		return false
	}
	r.requestStop(gen)
	return true
}

// current is whether ring gen (from stopReq) is the one ringing now: a stop meant for an earlier
// ring does nothing.
func (r *ringer) current(gen uint64) bool { return r.ringing() && gen == r.gen }
