package mic

import (
	"testing"
	"time"
)

func TestStandoutHold(t *testing.T) {
	s := New()
	if s.standoutIsHeld() {
		t.Error("held from the start")
	}
	s.HoldStandout()
	s.ReleaseStandout(time.Hour)
	if !s.standoutIsHeld() || s.standout.fresh.Load() {
		t.Error("the settle does not hold, or the kept floor is forgotten")
	}
	s.HoldStandout()
	s.ReleaseStandout(0)
	if s.standoutIsHeld() {
		t.Error("held after the release")
	}
	s.ReleaseStandout(0) // no hold before: cut from the start
	if !s.standout.fresh.Load() {
		t.Error("a floor learned from silence is kept")
	}
}
