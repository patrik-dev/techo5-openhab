package mic

import (
	"math"
	"time"
)

// Not TECHO5's: its commit 5c4acb482, which standout.go is from, holds the standout's floor together with
// the leveler's gain (HoldLevel), and the vendored version has no such hold. This one is for the standout alone.

// heldWhileCut is standoutHeld with no end yet.
const heldWhileCut = math.MaxInt64

// holdEpoch is what standoutHeld counts from: a span from it carries the monotonic clock, so the clock being
// set after a start moves no end.
var holdEpoch = time.Now()

// HoldStandout keeps the standout's floor where the room had it while the microphones are cut.
func (s *Source) HoldStandout() { s.standoutHeld.Store(heldWhileCut) }

// ReleaseStandout ends HoldStandout in settle. If nothing was held (the microphones were cut from the start,
// which nothing tells of), the floor may have been learned from the silence and is learned again.
func (s *Source) ReleaseStandout(settle time.Duration) {
	if s.standoutHeld.Swap(int64(time.Since(holdEpoch)+settle)) != heldWhileCut {
		s.standout.fresh.Store(true)
	}
}

// standoutIsHeld is whether HoldStandout, or the settle after it, is on now.
func (s *Source) standoutIsHeld() bool { return int64(time.Since(holdEpoch)) < s.standoutHeld.Load() }

// usualLouderDB is how much higher the devices read the same sound than the Echo Dot 4 at the same gain.
// Fire OS brings them to one level with 20 dB on an Echo Dot 2 and with 14 and 12 dB on the Dot 4 (the
// converter, and MicBoostdB in AFE.cfg). The Dot 4 is the exception: the others did well against each other
// before it came, so they all get the same and keep their balance.
const usualLouderDB = 6

// boardLouderDB is that for this board, in dB; the Echo Dots 4 and 5 have their own (standout_ak5704.go).
var boardLouderDB = func() float64 { return usualLouderDB }

// standoutLeastHere is standoutLeast at this board's level. In a quiet room every device's floor rests on
// its least, and there the louder converter would win over a nearer device.
func standoutLeastHere(least float32) float32 {
	return standoutLeast(least) * float32(math.Pow(10, boardLouderDB()/20))
}

// StandoutFloor is the floor the standout is measured over, in dBFS; for the log.
func (s *Source) StandoutFloor() float64 {
	return 20 * math.Log10(max(float64(math.Float32frombits(s.standout.floorNow.Load())), 1)/fullScale)
}
