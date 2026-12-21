package device

import (
	"testing"
	"time"
)

// feedScores runs a score sequence (one per 20 ms frame, no detection) and returns the near misses
// reported, as peaks.
func feedScores(n *nearMiss, now *time.Time, cutoff float64, scores ...float64) []float64 {
	var got []float64
	for _, s := range scores {
		*now = now.Add(20 * time.Millisecond)
		if peak, ok := n.score(s, s >= cutoff, *now); ok {
			got = append(got, peak)
		}
	}
	return got
}

func TestNearMissOneLinePerEpisode(t *testing.T) {
	n := nearMiss{cutoff: 0.85}
	now := time.Unix(0, 0)
	got := feedScores(&n, &now, 0.85, 0.1, 0.3, 0.55, 0.71234, 0.6, 0.52, 0.4, 0.2)
	if len(got) != 1 || got[0] != 0.712 {
		t.Fatalf("near misses %v, want [0.712]", got)
	}
	if n.count != 1 {
		t.Errorf("count %d", n.count)
	}
	// Below 0.5 throughout: no episode.
	if got := feedScores(&n, &now, 0.85, 0.2, 0.49, 0.3); len(got) != 0 {
		t.Errorf("near misses %v below 0.5", got)
	}
	// An episode that reaches the cutoff is a detection, not a near miss.
	if got := feedScores(&n, &now, 0.85, 0.6, 0.9, 0.95, 0.7, 0.3); len(got) != 0 {
		t.Errorf("near misses %v for a detection", got)
	}
	// Two episodes, two lines.
	if got := feedScores(&n, &now, 0.85, 0.6, 0.3, 0.8, 0.2); len(got) != 2 {
		t.Errorf("near misses %v, want two", got)
	}
	if n.count != 3 {
		t.Errorf("count %d, want 3", n.count)
	}
}

// At most nearMissLines lines per nearMissPer; the rest are still counted.
func TestNearMissRateLimit(t *testing.T) {
	n := nearMiss{cutoff: 0.85}
	now := time.Unix(0, 0)
	lines := 0
	for range 50 {
		lines += len(feedScores(&n, &now, 0.85, 0.7, 0.1))
	}
	if lines != nearMissLines || n.count != 50 {
		t.Errorf("%d lines, count %d", lines, n.count)
	}
	now = now.Add(nearMissPer)
	if got := feedScores(&n, &now, 0.85, 0.7, 0.1); len(got) != 1 {
		t.Errorf("after the limit's period: %v", got)
	}
}
