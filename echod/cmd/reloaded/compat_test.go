package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/compat"
)

func release(t *testing.T, version string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "techo5-release")
	if version == "" { // the tested one
		version = board.TestedTECHO5[0]
	}
	line := "techo5 rootfs " + version + " built 2026-12-19T13:55Z, daemon echod version " + version + " (ef8ee67, 2026-12-19T13:48:44Z)\n"
	switch board.Name {
	case "biscuit":
		line = "techo5-dot " + version + " (ff8bd2f)\n"
	case "cannoli":
		line = "techo5-cannoli " + version + " (ff8bd2f)\n"
	case "donut":
		line = "techo5-donut " + version + " (ec7e97e)\n"
	case "brownie":
		line = "techo5-brownie " + version + " (ec7e97e)\n"
	}
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCompatCheckFlagExitCode(t *testing.T) {
	var out bytes.Buffer
	if code := checkCompat(release(t, ""), &out); code != 0 || out.Len() != 0 {
		t.Errorf("supported: exit %d, printed %q; want 0 and nothing", code, out.String())
	}
	out.Reset()
	want := "TECHO5 v9.9.8 is not tested with this reloaded (tested: " + board.TestedTECHO5[0] + ")"
	if code := checkCompat(release(t, "v9.9.8"), &out); code != 3 || strings.TrimSpace(out.String()) != want {
		t.Errorf("unsupported: exit %d, printed %q; want 3 and %q", code, out.String(), want)
	}
	out.Reset()
	if code := checkCompat(filepath.Join(t.TempDir(), "none"), &out); code != 1 {
		t.Errorf("no file: exit %d, want 1", code)
	}
}

// A TECHO5 update must never make the supervisor hand back to TECHO5: -preflight does not look at
// the TECHO5 version.
func TestPreflightIgnoresTECHO5Version(t *testing.T) {
	old := compat.ReleasePath
	compat.ReleasePath = release(t, "v9.9.9")
	t.Cleanup(func() { compat.ReleasePath = old })
	root := t.TempDir()
	o := boot.Options{
		StateDir:    filepath.Join(root, "state"),
		SlotFile:    filepath.Join(root, "slot"),
		SlotsDir:    filepath.Join(root, "slots"),
		KernelState: filepath.Join(root, "kernel-state"),
	}
	if err := os.MkdirAll(o.SlotsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(o.SlotFile, []byte("b\n"), 0o600)
	os.WriteFile(filepath.Join(o.SlotsDir, "b.state"), []byte("good\n"), 0o600)
	var out bytes.Buffer
	if code := preflight(o, &out); code != 0 || out.Len() != 0 {
		t.Errorf("exit %d, printed %q; want 0 and nothing", code, out.String())
	}
}
