package device

import "time"

// wakeGateEvery is how often the gate asks the night schedule; the model resumes at most this
// late after the night ends.
const wakeGateEvery = time.Second

// wakeGate says whether the wake word model runs on a microphone frame (P5-R27). At night without
// Wake a wake word does nothing but stop a ringing timer (floor.wakeAt, P5-R3), so the model, most
// of the daemon's CPU, is not run then; the microphone is still read and its frames still go to a
// capture, the pre-roll and the stats. Only the voice loop uses it.
type wakeGate struct {
	allowed func(time.Time) bool // the schedule's WakeAllowed; nil: always
	paused  bool
	next    time.Time // when allowed is asked again
}

// run reports whether the model runs on the frame at now (ringing: a timer rings, which the wake
// word stops at night too), and changed whether the pause began or ended with this frame.
func (g *wakeGate) run(now time.Time, ringing bool) (run, changed bool) {
	if g.allowed != nil && !now.Before(g.next) {
		was := g.paused
		g.paused = !g.allowed(now)
		g.next = now.Add(wakeGateEvery)
		changed = was != g.paused
	}
	return ringing || !g.paused, changed
}
