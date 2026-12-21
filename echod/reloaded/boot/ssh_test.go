package boot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSSH stands in for TECHO5's SSH state and for running dropbear.
type fakeSSH struct {
	mu    sync.Mutex
	st    sshState
	runs  [][]string
	err   error
	onRun func() // after a run: what dropbear does (e.g. it now runs)
}

func (f *fakeSSH) state() sshState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeSSH) set(st sshState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st = st
}

func (f *fakeSSH) run(name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.runs = append(f.runs, append([]string{name}, args...))
	err, on := f.err, f.onRun
	f.mu.Unlock()
	if on != nil && err == nil {
		on()
	}
	if err != nil {
		return []byte("bind failed"), err
	}
	return nil, nil
}

func (f *fakeSSH) gotRuns() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.runs...)
}

// onReady is TECHO5's SSH switch on, on a slot boot with dropbear, a key and an encrypted link.
var onReady = sshState{Available: true, On: true, Keys: 1, Encrypted: true}

func newKeeper(t *testing.T, f *fakeSSH) *sshKeeper {
	t.Helper()
	root := t.TempDir()
	return &sshKeeper{env: sshEnv{
		state:    f.state,
		run:      f.run,
		keysDir:  filepath.Join(root, "data", "misc", "techo5", "ssh"),
		homeDir:  filepath.Join(root, "root", ".ssh"),
		hostKeys: filepath.Join(root, "data", "techo5-linux", "dropbear"),
	}}
}

// The switch on: dropbear is started with TECHO5's command line (keys only), its host keys'
// directory made, and the line "ssh: started" logged.
func TestSSHStartedAsTECHO5Would(t *testing.T) {
	f := &fakeSSH{st: onReady}
	k := newKeeper(t, f)
	if got := k.settle(); got != "ssh: started" {
		t.Fatalf("settle = %q, want ssh: started", got)
	}
	runs := f.gotRuns()
	want := "dropbear -R -s -p 22 -P /run/dropbear.pid"
	if len(runs) != 1 || strings.Join(runs[0], " ") != want {
		t.Fatalf("ran %q, want once %q", runs, want)
	}
	if fi, err := os.Stat(k.env.hostKeys); err != nil || !fi.IsDir() {
		t.Fatalf("host keys dir not made: %v", err)
	}
}

// The switch off: never started, and "ssh: off in TECHO5 settings" logged.
func TestSSHNotStartedWhenOff(t *testing.T) {
	st := onReady
	st.On = false
	f := &fakeSSH{st: st}
	k := newKeeper(t, f)
	if got := k.settle(); got != "ssh: off in TECHO5 settings" {
		t.Fatalf("settle = %q", got)
	}
	if runs := f.gotRuns(); len(runs) != 0 {
		t.Fatalf("dropbear started with the switch off: %q", runs)
	}
}

// Every other case where TECHO5's settleSSH does not start it: no slot boot or no dropbear,
// already running, no authorized key, Home Assistant's link without a device key.
func TestSSHNotStartedWhereTECHO5WouldNot(t *testing.T) {
	for name, mod := range map[string]func(*sshState){
		"not available": func(s *sshState) { s.Available = false },
		"running":       func(s *sshState) { s.Running = true },
		"no keys":       func(s *sshState) { s.Keys = 0 },
		"not encrypted": func(s *sshState) { s.Encrypted = false },
	} {
		t.Run(name, func(t *testing.T) {
			st := onReady
			mod(&st)
			f := &fakeSSH{st: st}
			k := newKeeper(t, f)
			got := k.settle()
			if got == "ssh: started" || got == "" {
				t.Fatalf("settle = %q", got)
			}
			if runs := f.gotRuns(); len(runs) != 0 {
				t.Fatalf("dropbear started: %q", runs)
			}
		})
	}
}

// A failed start is reported and tried again at the next check.
func TestSSHStartFailureRetried(t *testing.T) {
	f := &fakeSSH{st: onReady, err: errors.New("exit status 1")}
	k := newKeeper(t, f)
	if got := k.settle(); !strings.HasPrefix(got, "ssh: start failed") {
		t.Fatalf("settle = %q", got)
	}
	f.mu.Lock()
	f.err = nil
	f.mu.Unlock()
	if got := k.settle(); got != "ssh: started" {
		t.Fatalf("second settle = %q", got)
	}
}

// The same state is logged once, not every minute.
func TestSSHLogsOnlyChanges(t *testing.T) {
	st := onReady
	st.On = false
	k := newKeeper(t, &fakeSSH{st: st})
	if !k.check() {
		t.Fatal("first check not logged")
	}
	if k.check() {
		t.Fatal("unchanged state logged again")
	}
}

// The supervisor starts SSH once TECHO5 is stopped, before reloaded, and checks again every
// minute: a dropbear that died comes back as under TECHO5.
func TestSuperviseStartsSSHAndKeepsIt(t *testing.T) {
	r := newRig(t)
	f := &fakeSSH{st: onReady}
	f.onRun = func() { f.set(sshState{Available: true, On: true, Keys: 1, Encrypted: true, Running: true}) }
	r.o.ssh = newKeeper(t, f).env
	r.run(t)
	r.child(t)
	if n := len(f.gotRuns()); n != 1 {
		t.Fatalf("dropbear started %d times before reloaded ran, want 1", n)
	}
	// dropbear dies; within a minute it is started again.
	f.set(onReady)
	r.clk.step(t, sshRecheck)
	deadline := time.Now().Add(5 * time.Second)
	for len(f.gotRuns()) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := len(f.gotRuns()); n != 2 {
		t.Fatalf("dropbear started %d times after it died, want 2", n)
	}
}

// When reloaded may not start, TECHO5 runs and starts SSH itself: the supervisor does nothing.
func TestSuperviseLeavesSSHToTECHO5OnFallback(t *testing.T) {
	r := newRig(t)
	put(t, filepath.Join(r.o.SlotsDir, "a.state"), "trial\n")
	f := &fakeSSH{st: onReady}
	r.o.ssh = newKeeper(t, f).env
	r.run(t)
	r.waitEnd(t)
	if runs := f.gotRuns(); len(runs) != 0 {
		t.Fatalf("dropbear started by the supervisor on a fallback: %q", runs)
	}
}

// symlinkOK reports whether this system lets the test make symlinks (Windows needs a privilege).
func symlinkOK(t *testing.T) bool {
	dir := t.TempDir()
	return os.Symlink(dir, filepath.Join(dir, "probe")) == nil
}

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ6t3a2kq0x2vq1p0hYb2o4m8bH2vB8lPq3l0m9u2x7Y test"

// Root's .ssh missing: linked to TECHO5's keys directory, as TECHO5's repair does.
func TestDropbearSeesLinksMissingHome(t *testing.T) {
	if !symlinkOK(t) {
		t.Skip("no symlinks on this system")
	}
	k := newKeeper(t, &fakeSSH{})
	put(t, filepath.Join(k.env.keysDir, "authorized_keys"), testKey+"\n")
	ensureDropbearSees(k.env.keysDir, k.env.homeDir)
	target, err := os.Readlink(k.env.homeDir)
	if err != nil || filepath.Clean(target) != filepath.Clean(k.env.keysDir) {
		t.Fatalf("home = %q, %v; want a link to %s", target, err, k.env.keysDir)
	}
}

// Root's .ssh a symlink elsewhere: relinked (a link is no data).
func TestDropbearSeesRelinksWrongLink(t *testing.T) {
	if !symlinkOK(t) {
		t.Skip("no symlinks on this system")
	}
	k := newKeeper(t, &fakeSSH{})
	put(t, filepath.Join(k.env.keysDir, "authorized_keys"), testKey+"\n")
	other := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(filepath.Dir(k.env.homeDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, k.env.homeDir); err != nil {
		t.Fatal(err)
	}
	ensureDropbearSees(k.env.keysDir, k.env.homeDir)
	target, _ := os.Readlink(k.env.homeDir)
	if filepath.Clean(target) != filepath.Clean(k.env.keysDir) {
		t.Fatalf("home links to %q, want %s", target, k.env.keysDir)
	}
}

// A real directory is somebody else's (the rescue image's key): it is never rewritten here.
func TestDropbearSeesLeavesRealDirectory(t *testing.T) {
	k := newKeeper(t, &fakeSSH{})
	put(t, filepath.Join(k.env.keysDir, "authorized_keys"), testKey+"\n")
	home := filepath.Join(k.env.homeDir, "authorized_keys")
	put(t, home, "ssh-ed25519 AAAAOTHER image\n")
	ensureDropbearSees(k.env.keysDir, k.env.homeDir)
	b, _ := os.ReadFile(home)
	if string(b) != "ssh-ed25519 AAAAOTHER image\n" {
		t.Fatalf("root's own file changed: %q", b)
	}
}

// Keys already where dropbear reads them: nothing is touched.
func TestDropbearSeesNothingToDo(t *testing.T) {
	k := newKeeper(t, &fakeSSH{})
	put(t, filepath.Join(k.env.keysDir, "authorized_keys"), testKey+"\n")
	put(t, filepath.Join(k.env.homeDir, "authorized_keys"), "  "+strings.ReplaceAll(testKey, " ", "  ")+"\n")
	if missingFromHome(k.env.keysDir, k.env.homeDir) != 0 {
		t.Fatal("key reported missing although it is in root's file")
	}
	home := filepath.Join(k.env.homeDir, "authorized_keys")
	before, _ := os.ReadFile(home)
	ensureDropbearSees(k.env.keysDir, k.env.homeDir)
	if after, _ := os.ReadFile(home); string(after) != string(before) {
		t.Fatalf("root's file changed: %q", after)
	}
	if fi, err := os.Lstat(k.env.homeDir); err != nil || !fi.IsDir() {
		t.Fatalf("root's .ssh no longer the directory it was: %v", err)
	}
}

// The minute's re-check is not put off by reloaded starting again: with clean restarts every 45 s
// it still runs a minute after the last one (review: a reloaded restarting faster than once a
// minute kept a dead dropbear dead).
func TestSSHRecheckSurvivesFastRestarts(t *testing.T) {
	r := newRig(t)
	f := &fakeSSH{st: onReady}
	f.onRun = func() { f.set(sshState{Available: true, On: true, Keys: 1, Encrypted: true, Running: true}) }
	r.o.ssh = newKeeper(t, f).env
	r.run(t)
	c := r.child(t)
	r.clk.waitFor(t, sshRecheck) // the first start's re-check waits, a minute after the first check
	f.set(onReady)               // dropbear died
	r.clk.Advance(45 * time.Second)
	c.exit(0) // a clean end: reloaded starts again at once
	r.child(t)
	// A minute after the first check, not a minute after this start. The first start's re-check
	// still waits for that same moment, so wait for the second start's too before moving the clock:
	// otherwise the clock can move first and the second start's wait begins after it.
	r.clk.waitForN(t, 15*time.Second, 2)
	r.clk.Advance(15 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for len(f.gotRuns()) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := len(f.gotRuns()); n != 2 {
		t.Fatalf("dropbear started %d times, want 2 (the re-check must run within the minute)", n)
	}
}

// SSHComesBack answers install.ps1 before anything is changed: yes only when the supervisor would
// start SSH (or finds it running) after a reboot; otherwise a German reason.
func TestSSHComesBack(t *testing.T) {
	if ok, why := sshComesBack(onReady); !ok || why != "" {
		t.Fatalf("ready: %v %q", ok, why)
	}
	running := onReady
	running.Running = true
	if ok, _ := sshComesBack(running); !ok {
		t.Fatal("running: want yes")
	}
	for name, mod := range map[string]func(*sshState){
		"not available": func(s *sshState) { s.Available = false },
		"off":           func(s *sshState) { s.On = false },
		"no keys":       func(s *sshState) { s.Keys = 0 },
		"not encrypted": func(s *sshState) { s.Encrypted = false },
	} {
		st := onReady
		mod(&st)
		if ok, why := sshComesBack(st); ok || why == "" {
			t.Errorf("%s: %v %q, want no with a reason", name, ok, why)
		}
	}
}
