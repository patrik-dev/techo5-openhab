package boot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// layout is a device in a temp dir: /run/techo5, /store/slots, /data/techo5-linux/kernel, /proc and
// /data/techo-reloaded, as Options names them.
func layout(t *testing.T) Options {
	t.Helper()
	root := t.TempDir()
	o := Options{
		StateDir:    filepath.Join(root, "data", "techo-reloaded"),
		Hold:        filepath.Join(root, "run", "techo5", "hold"),
		SlotFile:    filepath.Join(root, "run", "techo5", "slot"),
		SlotsDir:    filepath.Join(root, "store", "slots"),
		KernelState: filepath.Join(root, "data", "techo5-linux", "kernel", "state"),
		Proc:        filepath.Join(root, "proc"),
	}
	o.ssh = sshEnv{state: func() sshState { return sshState{} }} // never the real TECHO5's SSH; a test gives its own
	o.Bin = filepath.Join(o.StateDir, "reloaded")
	o.Log = filepath.Join(o.StateDir, "reloaded.log")
	for _, d := range []string{o.StateDir, filepath.Dir(o.Hold), o.SlotsDir, o.Proc} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, o.Hold, "")
	put(t, o.SlotFile, "a\n")
	put(t, filepath.Join(o.SlotsDir, "a.state"), "good\n")
	return o
}

func put(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPreflightGood(t *testing.T) {
	o := layout(t)
	put(t, o.KernelState, "good 1234\n")
	put(t, filepath.Join(o.StateDir, "boots"), "2\n")
	if ok, why := Preflight(o); !ok {
		t.Fatalf("Preflight = no (%q), want yes", why)
	}
}

func TestPreflightSlotTrial(t *testing.T) {
	o := layout(t)
	put(t, filepath.Join(o.SlotsDir, "a.state"), "trial 2\n")
	ok, why := Preflight(o)
	if ok || why == "" {
		t.Fatalf("Preflight = %v, %q; want no with a reason", ok, why)
	}
	// No slot named, or no state for it: not known to be good, so TECHO5 runs.
	o = layout(t)
	if err := os.Remove(o.SlotFile); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Preflight(o); ok {
		t.Error("Preflight = yes without /run/techo5/slot")
	}
	o = layout(t)
	if err := os.Remove(filepath.Join(o.SlotsDir, "a.state")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Preflight(o); ok {
		t.Error("Preflight = yes without the slot's state")
	}
}

func TestPreflightKernelTrial(t *testing.T) {
	o := layout(t)
	put(t, o.KernelState, "trial 1 abcdef\n")
	ok, why := Preflight(o)
	if ok || !strings.Contains(why, "Kernel") {
		t.Fatalf("Preflight = %v, %q; want no naming the kernel", ok, why)
	}
}

func TestPreflightBootLoop(t *testing.T) {
	o := layout(t)
	put(t, filepath.Join(o.StateDir, "boots"), "3\n")
	ok, why := Preflight(o)
	// The owner reads it on the page: plain words, no developer tool (M7).
	if ok || !strings.Contains(why, "Startschleife") || !strings.Contains(why, "TECHO5 läuft, bis reloaded neu eingerichtet wird.") || strings.Contains(why, ".ps1") {
		t.Fatalf("Preflight = %v, %q; want no, a start loop in the owner's words", ok, why)
	}
}

// A deploy by hand asks the preflight without the boot counter; the trial checks still apply.
func TestPreflightIgnoreBoots(t *testing.T) {
	o := layout(t)
	put(t, filepath.Join(o.StateDir, "boots"), "x\n")
	o.IgnoreBoots = true
	if ok, why := Preflight(o); !ok {
		t.Fatalf("Preflight = no (%q), want yes with IgnoreBoots", why)
	}
	put(t, o.KernelState, "trial 1 abcdef\n")
	if ok, _ := Preflight(o); ok {
		t.Fatal("Preflight = yes for a kernel on trial with IgnoreBoots")
	}
}

func TestPreflightUnreadableBootsIsLoop(t *testing.T) {
	o := layout(t)
	put(t, filepath.Join(o.StateDir, "boots"), "x\n")
	if ok, why := Preflight(o); ok || !strings.Contains(why, "Startschleife") {
		t.Fatalf("Preflight = %v, %q; want no (boot loop)", ok, why)
	}
}
