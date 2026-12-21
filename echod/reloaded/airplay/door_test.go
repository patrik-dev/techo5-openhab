package airplay

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// fakeTables is iptables with rules in a map: -C finds a rule, -I adds one, -D takes one out.
type fakeTables struct {
	mu    sync.Mutex
	rules map[string]int
	ran   []string
	fail  bool // every command fails
	failD bool // -D fails without touching the rules (the lock, a timeout)
}

// exitErr is how a program's exit status comes back (as *exec.ExitError does).
type exitErr int

func (e exitErr) Error() string { return "exit status" }
func (e exitErr) ExitCode() int { return int(e) }

func newFakeTables() *fakeTables { return &fakeTables{rules: map[string]int{}} }

func (f *fakeTables) run(tool string, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, tool+" "+strings.Join(args, " "))
	if f.fail {
		return errors.New("iptables failed")
	}
	if f.failD && len(args) > 1 && args[1] == "-D" {
		return exitErr(4)
	}
	if len(args) < 2 || args[0] != "-w" {
		return errors.New("no -w")
	}
	op, rest := args[1], args[2:]
	switch op {
	case "-C", "-D":
		key := tool + " " + strings.Join(rest, " ")
		if f.rules[key] == 0 {
			return exitErr(1) // iptables: no such rule
		}
		if op == "-D" {
			f.rules[key]--
		}
	case "-I":
		// -I chain pos match... : the rule is the chain and what follows the position.
		f.rules[tool+" "+rest[0]+" "+strings.Join(rest[2:], " ")]++
	}
	return nil
}

func (f *fakeTables) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ran...)
}

func writeJump(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "jump")
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Exactly TECHO5's commands: -w; -C before -I, -I only where -C found nothing; -D until it fails, at
// most four times, then -C to see the rule is gone; IPv4 and IPv6 alike.
func TestDoorCommandsMatchTECHO5(t *testing.T) {
	jump := writeJump(t, "INPUT 2 -i wlan0\n")
	f := newFakeTables()
	if err := door(true, f.run, jump); err != nil {
		t.Fatal(err)
	}
	if err := door(true, f.run, jump); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"iptables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
		"iptables-legacy -w -I INPUT 2 -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -I INPUT 2 -i wlan0 -j TECHO5-AP2",
		"iptables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
	}
	if got := f.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("open ran\n%q\nwant\n%q", got, want)
	}
	// A second copy put in by someone else goes too; then -D fails and the next tool is done.
	f.rules["iptables-legacy INPUT -i wlan0 -j TECHO5-AP2"]++
	f.ran = nil
	if err := door(false, f.run, jump); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"iptables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2",
		"iptables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2",
		"iptables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2",
		"iptables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2",
		"ip6tables-legacy -w -C INPUT -i wlan0 -j TECHO5-AP2",
	}
	if got := f.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("close ran\n%q\nwant\n%q", got, want)
	}
	for k, n := range f.rules {
		if n != 0 {
			t.Errorf("%s left in %d times", k, n)
		}
	}
	// -D that never fails stops after four; -C still finding the rule is an error.
	f.ran = nil
	always := func(tool string, args ...string) error { f.ran = append(f.ran, args[1]); return nil }
	if err := door(false, always, jump); err == nil {
		t.Error("a rule -C still finds counts as closed")
	}
	if want := []string{"-D", "-D", "-D", "-D", "-C", "-D", "-D", "-D", "-D", "-C"}; !reflect.DeepEqual(f.ran, want) {
		t.Errorf("ran %q, want %q", f.ran, want)
	}
	// Without a match: chain and position only (the Show's own chain).
	f = newFakeTables()
	if err := door(true, f.run, writeJump(t, "TECHO5-IN 1")); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); got[1] != "iptables-legacy -w -I TECHO5-IN 1 -j TECHO5-AP2" {
		t.Errorf("insert without match: %q", got)
	}
	// A failing insert is an error.
	f = newFakeTables()
	f.fail = true
	if err := door(true, f.run, jump); err == nil {
		t.Error("a failed insert is not reported")
	}
}

// A -D that fails (the lock, a timeout) or a -C that cannot say the rule is gone is not a closed door.
func TestDoorCloseVerifiedByCheck(t *testing.T) {
	jump := writeJump(t, "INPUT 2 -i wlan0\n")
	f := newFakeTables()
	if err := door(true, f.run, jump); err != nil {
		t.Fatal(err)
	}
	f.failD = true
	if err := door(false, f.run, jump); err == nil {
		t.Error("a failed -D counts as closed")
	}
	cannot := func(tool string, args ...string) error {
		if args[1] == "-C" {
			return exitErr(-1) // killed by the timeout
		}
		return exitErr(1)
	}
	if err := door(false, cannot, jump); err == nil {
		t.Error("a -C that could not run counts as closed")
	}
	f.failD = false
	if err := door(false, f.run, jump); err != nil {
		t.Errorf("closed for real: %v", err)
	}
}

// The marker stays while the rule is still there, and the close is tried again at the next start.
func TestDoorMarkerKeptUntilRuleGone(t *testing.T) {
	w := newWorld(t, Options{Enabled: true}, true)
	w.tables.mu.Lock()
	w.tables.failD = true
	w.tables.mu.Unlock()
	stop := w.run()
	waitFor(t, "AirPlay 2 receiver", func() bool { return w.started("shairport-sync") })
	stop()
	if !w.markerThere() {
		t.Fatal("marker gone with the rule still in")
	}
	w.tables.mu.Lock()
	w.tables.failD = false
	w.tables.mu.Unlock()
	w.r.o.Enabled = false
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.r.Run(ctx) }()
	waitFor(t, "marker gone", func() bool { return !w.markerThere() })
	cancel()
	<-done
	for k, n := range w.tables.rules {
		if n != 0 {
			t.Errorf("%s left in", k)
		}
	}
}

// Anything but chain, position and at most "-i <ifname>" in the jump file: nothing is run, an error.
func TestDoorRejectsOddJumpFile(t *testing.T) {
	for _, s := range []string{
		"", "INPUT", "INPUT 0", "INPUT 100", "INPUT 02", "INPUT x", "INPUT -1",
		"IN;PUT 1", "INPUT 1 -i", "INPUT 1 -i wlan0 -s 1.2.3.4", "INPUT 1 -s 1.2.3.4", "INPUT 1 -i WLAN0",
		"INPUT 1 -i wlan0123456789abc", "INPUT 1 -o wlan0", "INPUT 1 -i wl/an",
		strings.Repeat("A", 29) + " 1", "INPUT\n1", "INPUT 1\n-i wlan0", "INPUT 1 -i wlan0\nFORWARD 1",
		"INPUT 1 --jump ACCEPT", "-F 1", "INPUT 1 -i wlan0 -j ACCEPT",
	} {
		f := newFakeTables()
		for _, open := range []bool{true, false} {
			if err := door(open, f.run, writeJump(t, s)); err == nil {
				t.Errorf("%q (open %v) taken", s, open)
			}
		}
		if got := f.calls(); len(got) != 0 {
			t.Errorf("%q ran %q", s, got)
		}
	}
	f := newFakeTables()
	if err := door(true, f.run, filepath.Join(t.TempDir(), "none")); !errors.Is(err, errNoJump) {
		t.Errorf("missing jump file: %v", err)
	}
	if err := door(true, f.run, writeJump(t, strings.Repeat("INPUT 1 ", 100))); err == nil {
		t.Error("an overlong jump file is taken")
	}
	if len(f.calls()) != 0 {
		t.Errorf("ran %q", f.calls())
	}
	// The longest chain name and position, and the longest interface name, are taken.
	if err := door(true, f.run, writeJump(t, strings.Repeat("A", 28)+" 99 -i "+strings.Repeat("a", 15)+"\n")); err != nil {
		t.Errorf("limits refused: %v", err)
	}
}
