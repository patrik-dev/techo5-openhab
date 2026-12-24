package boot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// stagedRig is a rig with version "old" installed and "new" checked and waiting.
func stagedRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.o.Bin = filepath.Join(r.o.StateDir, "reloaded")
	r.put(t, "reloaded", "old")
	r.put(t, NewFile, "new")
	if err := Stage(r.o.StateDir, "v1.0.0", "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) put(t *testing.T, name, s string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.o.StateDir, name), []byte(s), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) none(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(r.o.StateDir, n)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there (%v)", n, err)
		}
	}
}

// again waits for Supervise to ask for a fresh supervisor, and hands out a rig that is one.
func (r *rig) again(t *testing.T) *rig {
	t.Helper()
	select {
	case <-r.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("Supervise did not end")
	}
	if !errors.Is(r.err, ErrAgain) {
		t.Fatalf("Supervise = %v, want ErrAgain", r.err)
	}
	r.holdThere(t)
	n := newRig(t)
	start := n.o.Start
	n.o, n.clk = r.o, r.clk
	n.o.Start = start // n's own children
	return n
}

// activated is a rig right after the swap.
func activated(t *testing.T) *rig {
	t.Helper()
	r := stagedRig(t)
	if err := ClearTrial(r.o.StateDir); err != nil {
		t.Fatal(err)
	}
	r.run(t)
	c := r.child(t) // checks and stages, as the running reloaded does
	if err := Stage(r.o.StateDir, "v1.0.0", "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	if r.file(t, "reloaded") != "old" {
		t.Fatal("swapped while reloaded still runs")
	}
	c.exit(0)
	n := r.again(t)
	if n.file(t, "reloaded") != "new" || n.file(t, oldFile) != "old" || ReadTrial(n.o.StateDir).Phase != OnTrial {
		t.Fatalf("not swapped: %+v", ReadTrial(n.o.StateDir))
	}
	n.none(t, NewFile)
	return n
}

func TestUpdateSettles(t *testing.T) {
	r := activated(t)
	r.run(t)
	r.child(t)
	r.clk.waitFor(t, settled)
	done := logged(t, "Startzähler 0") // not by reading: on Windows that gets in the supervisor's way
	r.clk.Advance(settled)
	done()
	if r.file(t, "reloaded") != "new" || r.file(t, "boots") != "0" {
		t.Error("the new program is gone, or its start still counts")
	}
	r.none(t, trialFile, oldFile)
}

func TestUpdateCrashesAndIsUndone(t *testing.T) {
	r := activated(t)
	r.run(t)
	for i := range trialCrashes {
		r.child(t).exit(2)
		if i < trialCrashes-1 {
			r.clk.waitFor(t, crashDelay)
			r.clk.Advance(crashDelay)
		}
	}
	n := r.again(t)
	if n.file(t, "reloaded") != "old" || ReadTrial(n.o.StateDir) != (Trial{Phase: Undone, From: "v1.0.0", To: "v1.1.0"}) {
		t.Errorf("not undone: %+v", ReadTrial(n.o.StateDir))
	}
	n.none(t, oldFile, FallbackFile)
	// The old one runs as ever, and the note of what happened stays.
	n.run(t)
	n.child(t)
	n.holdThere(t)
	if ReadTrial(n.o.StateDir).Phase != Undone {
		t.Error("the note is gone")
	}
}

func TestUpdateThatRebootsIsUndone(t *testing.T) {
	r := activated(t)
	for range trialStarts {
		if begin(r.o) {
			t.Fatal("undone too early")
		}
	}
	if !begin(r.o) || r.file(t, "reloaded") != "old" || r.file(t, "boots") != "0" {
		t.Error("not undone")
	}
	if begin(r.o) {
		t.Error("undone twice")
	}
}

func TestPowerCutBeforeSwap(t *testing.T) {
	r := stagedRig(t)
	if !begin(r.o) || r.file(t, "reloaded") != "new" || ReadTrial(r.o.StateDir).Phase != OnTrial {
		t.Error("not swapped at the start")
	}
}

func TestStagedWithoutProgramKeepsOld(t *testing.T) {
	r := stagedRig(t)
	if err := os.Remove(filepath.Join(r.o.StateDir, NewFile)); err != nil {
		t.Fatal(err)
	}
	r.run(t)
	r.child(t).exit(0)
	r.child(t) // the same one again
	if r.file(t, "reloaded") != "old" || ReadTrial(r.o.StateDir).Phase != Undone {
		t.Errorf("%+v", ReadTrial(r.o.StateDir))
	}
	r.none(t, oldFile)
}

func TestUpdateWithoutOldFallsBackToTECHO5(t *testing.T) {
	r := activated(t)
	if err := os.Remove(filepath.Join(r.o.StateDir, oldFile)); err != nil {
		t.Fatal(err)
	}
	r.run(t)
	for i := range crashLimit {
		r.child(t).exit(2)
		if i < crashLimit-1 {
			r.clk.waitFor(t, crashDelay)
			r.clk.Advance(crashDelay)
		}
	}
	r.waitEnd(t)
	r.holdGone(t)
}
