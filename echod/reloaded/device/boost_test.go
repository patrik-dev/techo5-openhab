package device

import (
	"slices"
	"testing"
)

func TestBoost(t *testing.T) {
	f := []int16{0, 100, -100, 7000, -7000}
	if got := boost(nil, f, 5); !slices.Equal(got, []int16{0, 500, -500, 32767, -32768}) {
		t.Errorf("boost 5 = %v", got)
	}
	if !slices.Equal(f, []int16{0, 100, -100, 7000, -7000}) {
		t.Error("the microphone's own frame was changed")
	}
	if got := boost(nil, f, 1); &got[0] != &f[0] {
		t.Error("a gain of 1 copies the frame")
	}
}
