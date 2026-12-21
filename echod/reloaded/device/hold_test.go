package device

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitQuietReturnsOnceIdle(t *testing.T) {
	var n atomic.Int32
	busy := func() bool { return n.Add(1) < 4 }
	start := time.Now()
	if !waitQuiet(context.Background(), busy, time.Millisecond, time.Minute) {
		t.Fatal("waitQuiet = false, want true once idle")
	}
	if n.Load() != 4 || time.Since(start) > 5*time.Second {
		t.Errorf("polls %d after %v", n.Load(), time.Since(start))
	}
}

func TestWaitQuietGivesUpAfterWithin(t *testing.T) {
	start := time.Now()
	if waitQuiet(context.Background(), func() bool { return true }, time.Millisecond, 30*time.Millisecond) {
		t.Fatal("waitQuiet = true while busy")
	}
	if d := time.Since(start); d < 30*time.Millisecond || d > 5*time.Second {
		t.Errorf("gave up after %v", d)
	}
}

func TestWaitQuietStopsWithCtx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitQuiet(ctx, func() bool { return true }, time.Millisecond, time.Minute) {
		t.Fatal("waitQuiet = true after ctx ended")
	}
}

func TestFloorIdle(t *testing.T) {
	f := newFloor(nil, nil, nil)
	if !f.Idle() {
		t.Fatal("new floor not idle")
	}
	f.setRing(true)
	if f.Idle() {
		t.Error("idle while a timer rings")
	}
	f.setRing(false)
	if !f.startVoice() || f.Idle() {
		t.Error("idle during a voice round")
	}
}

// Under the boot supervisor the hold is its to release: a failing reloaded only exits, and the
// supervisor starts it again or hands back to TECHO5.
func TestReleaseHoldNoopWhenSupervised(t *testing.T) {
	p := tempHold(t)
	t.Setenv("RELOADED_SUPERVISED", "1")
	releaseHold(errors.New("microphone: gone"))
	if _, err := os.Stat(p); err != nil {
		t.Errorf("hold gone under the supervisor: %v", err)
	}
}
