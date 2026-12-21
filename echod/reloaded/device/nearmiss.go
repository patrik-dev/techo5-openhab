package device

import (
	"math"
	"time"
)

const (
	// nearMissFloor is the wake score from which a rise counts as an episode: the model heard
	// something close to "Alexa".
	nearMissFloor = 0.5
	// nearMissLines and nearMissPer limit the "wake near miss" lines (every one is still counted).
	nearMissLines = 30
	nearMissPer   = 10 * time.Minute
)

// nearMiss follows the wake score for episodes that rise above nearMissFloor but end below the
// cutoff without a detection: an "Alexa" that was said but not taken, or a sound that came close.
// Numbers only, for tuning the cutoff from the log.
type nearMiss struct {
	cutoff float64

	in   bool    // an episode runs
	peak float64 // its highest score
	hit  bool    // it was a detection

	count int // near misses since the last stats line

	since time.Time // start of the current rate-limit period
	lines int       // lines logged in it
}

// score takes the score of one frame and whether a detection started on it. When an episode ends
// as a near miss it reports its peak (rounded to 3 decimals) and whether to log it.
func (n *nearMiss) score(s float64, hit bool, now time.Time) (peak float64, log bool) {
	if s >= nearMissFloor || hit {
		if !n.in {
			n.in, n.peak, n.hit = true, 0, false
		}
		n.peak = max(n.peak, s)
		n.hit = n.hit || hit || s >= n.cutoff
		return 0, false
	}
	if !n.in {
		return 0, false
	}
	n.in = false
	if n.hit {
		return 0, false
	}
	n.count++
	if now.Sub(n.since) >= nearMissPer {
		n.since, n.lines = now, 0
	}
	if n.lines >= nearMissLines {
		return 0, false
	}
	n.lines++
	return math.Round(n.peak*1000) / 1000, true
}
