package device

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// untilDone runs until its context ends and reports whether it was ended.
func untilDone(ended chan<- string, name string) part {
	return part{name, func(ctx context.Context) error {
		<-ctx.Done()
		ended <- name
		return nil
	}}
}

func TestSuperviseEndsAllWhenOnePartFails(t *testing.T) {
	ended := make(chan string, 4)
	boom := errors.New("device gone")
	done := make(chan error, 1)
	go func() {
		done <- supervise(context.Background(),
			untilDone(ended, "speaker"),
			part{"microphone", func(context.Context) error { time.Sleep(20 * time.Millisecond); return boom }},
			untilDone(ended, "voice loop"))
	}()
	select {
	case err := <-done:
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "microphone") {
			t.Errorf("err %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("supervise did not return after a part failed")
	}
	if len(ended) != 2 {
		t.Errorf("%d other parts ended, want 2", len(ended))
	}
}

func TestSupervisePartStoppingWithoutErrorIsAnError(t *testing.T) {
	ended := make(chan string, 4)
	err := supervise(context.Background(),
		untilDone(ended, "voice loop"),
		part{"speaker", func(context.Context) error { return nil }})
	if err == nil || !strings.Contains(err.Error(), "speaker stopped") {
		t.Errorf("err %v", err)
	}
}

func TestSuperviseCleanShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan string, 4)
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := supervise(ctx, untilDone(ended, "a"), untilDone(ended, "b")); err != nil {
		t.Errorf("err %v on shutdown", err)
	}
}

func TestGapWatch(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	g := newGapWatch(t0, frameGapLimit)
	if err := g.check(t0.Add(9 * time.Second)); err != nil {
		t.Errorf("9 s: %v", err)
	}
	g.frame(t0.Add(9 * time.Second))
	if err := g.check(t0.Add(18 * time.Second)); err != nil {
		t.Errorf("9 s after a frame: %v", err)
	}
	if err := g.check(t0.Add(20 * time.Second)); err == nil {
		t.Error("11 s without frames not noticed")
	}
}

// tempHold points holdPath at a hold file in a temp dir for the test.
func tempHold(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hold")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := holdPath
	holdPath = p
	t.Cleanup(func() { holdPath = old })
	return p
}

func TestReleaseHoldRemovesHoldFile(t *testing.T) {
	p := tempHold(t)
	releaseHold(errors.New("microphone: gone"))
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("hold still there: %v", err)
	}
	releaseHold(errors.New("again")) // no hold: nothing to do, no panic
}

// A part that does not stop after another failed: supervise waits at most
// stopWithin, then releases the hold and exits.
func TestSuperviseBoundedWaitReleasesHoldAndExits(t *testing.T) {
	p := tempHold(t)
	oldWithin, oldExit := stopWithin, exit
	t.Cleanup(func() { stopWithin, exit = oldWithin, oldExit })
	stopWithin = 100 * time.Millisecond
	exited := make(chan int, 1)
	exit = func(code int) { exited <- code }
	stuck := make(chan struct{})
	defer close(stuck)
	t0 := time.Now()
	err := supervise(context.Background(),
		part{"speaker", func(context.Context) error { <-stuck; return nil }}, // ignores ctx
		part{"microphone", func(context.Context) error { return errors.New("device gone") }})
	if d := time.Since(t0); d > time.Second {
		t.Errorf("supervise took %v", d)
	}
	select {
	case code := <-exited:
		if code != 1 {
			t.Errorf("exit code %d", code)
		}
	default:
		t.Fatal("no exit after the bounded wait")
	}
	if err == nil || !strings.Contains(err.Error(), "microphone") {
		t.Errorf("err %v", err)
	}
	if _, serr := os.Stat(p); !os.IsNotExist(serr) {
		t.Errorf("hold still there: %v", serr)
	}
}

// A clean shutdown keeps the hold and does not exit.
func TestSuperviseCleanShutdownKeepsHold(t *testing.T) {
	p := tempHold(t)
	oldExit := exit
	t.Cleanup(func() { exit = oldExit })
	exit = func(int) { t.Error("exit on a clean shutdown") }
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	ended := make(chan string, 2)
	if err := supervise(ctx, untilDone(ended, "a")); err != nil {
		t.Errorf("err %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("hold gone after a clean shutdown: %v", err)
	}
}

// fakeExit replaces exit for the test and reports the codes.
func fakeExit(t *testing.T) <-chan int {
	t.Helper()
	old := exit
	t.Cleanup(func() { exit = old })
	codes := make(chan int, 4)
	exit = func(code int) { codes <- code }
	return codes
}

// A teardown that hangs after an error: the hold stays while it runs and is
// released, with exit(1), only when the bound is over.
func TestHangingTeardownExitsWithinBound(t *testing.T) {
	p := tempHold(t)
	codes := fakeExit(t)
	old := teardownWithin
	t.Cleanup(func() { teardownWithin = old })
	teardownWithin = 150 * time.Millisecond
	t0 := time.Now()
	boundTeardown(errors.New("microphone: gone"))
	time.Sleep(50 * time.Millisecond) // the teardown hangs
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("hold released while the teardown still runs: %v", err)
	}
	select {
	case code := <-codes:
		if code != 1 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no exit after the bound")
	}
	if d := time.Since(t0); d < teardownWithin {
		t.Errorf("exit after %v, before the bound", d)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("hold still there after the bound: %v", err)
	}
}

// After Run returned with an error the hold is released and the process exits
// 1; a nil error does neither.
func TestExitOnError(t *testing.T) {
	p := tempHold(t)
	codes := fakeExit(t)
	ExitOnError(nil)
	if _, err := os.Stat(p); err != nil || len(codes) != 0 {
		t.Fatalf("nil error: hold %v, exits %d", err, len(codes))
	}
	ExitOnError(errors.New("speaker: gone"))
	if code := <-codes; code != 1 {
		t.Errorf("exit code %d", code)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("hold still there: %v", err)
	}
}
