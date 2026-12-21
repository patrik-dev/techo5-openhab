package display

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// injectRun runs InjectGestures on path until stop is called; gestures land in the returned channel.
func injectRun(t *testing.T, path string) (chan Gesture, func()) {
	t.Helper()
	out := make(chan Gesture, 8)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { InjectGestures(ctx, path, out); close(done) }()
	return out, func() { cancel(); <-done }
}

func gone(path string) func() bool {
	return func() bool { _, err := os.Lstat(path); return os.IsNotExist(err) }
}

func TestInjectGestures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gesture")
	out, stop := injectRun(t, path)
	defer stop()
	if err := os.WriteFile(path, []byte("tap 480 240\nwave 1 2\nhold 10 20\nswipe_left\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file removed", gone(path))
	want := []Gesture{
		{Kind: GestureTap, At: image.Pt(480, 240)},
		{Kind: GestureHold, At: image.Pt(10, 20)},
		{Kind: GestureSwipeLeft},
	}
	for i, w := range want {
		select {
		case g := <-out:
			if g != w {
				t.Fatalf("gesture %d = %+v, want %+v", i, g, w)
			}
		case <-time.After(time.Second):
			t.Fatalf("gesture %d missing", i)
		}
	}
	select {
	case g := <-out:
		t.Fatalf("extra gesture %+v", g)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestInjectGesturesLimits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gesture")
	out, stop := injectRun(t, path)
	defer stop()

	// Too big: ignored and removed.
	if err := os.WriteFile(path, []byte(strings.Repeat("tap 1 1\n", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "big file removed", gone(path))
	expectNone(t, out)

	// A symlink: ignored and removed, its target left alone.
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("tap 1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Logf("no symlink here (%v); symlink case skipped", err)
	} else {
		waitFor(t, "symlink removed", gone(path))
		expectNone(t, out)
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("target touched: %v", err)
		}
	}

	// More than 8 lines: the first 8 count. Out of range and bad numbers are skipped.
	lines := "tap 1 1\ntap 960 10\ntap -1 3\nrelease 3 x\nswipe_right\n" + strings.Repeat("release 2 2\n", 9)
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "file removed", gone(path))
	n := 0
	for {
		select {
		case <-out:
			n++
			continue
		case <-time.After(50 * time.Millisecond):
		}
		break
	}
	// Of the first 8 lines: tap 1 1, swipe_right and 3 releases are good.
	if n != 5 {
		t.Fatalf("%d gestures, want 5", n)
	}
}

func expectNone(t *testing.T, out chan Gesture) {
	t.Helper()
	select {
	case g := <-out:
		t.Fatalf("gesture %+v from a refused file", g)
	case <-time.After(50 * time.Millisecond):
	}
}
