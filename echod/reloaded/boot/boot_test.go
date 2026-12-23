package boot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// fakeClock is a clock that moves only when the test advances it.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 { // as time.After: already due, fires at once rather than at the next Advance
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, waiter{c.now.Add(d), ch})
	return ch
}

// Advance moves the clock by d and fires every waiter that is due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	keep := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			w.ch <- c.now
			continue
		}
		keep = append(keep, w)
	}
	c.waiters = keep
}

// waitFor waits (in real time) until someone waits for d from now.
func (c *fakeClock) waitFor(t *testing.T, d time.Duration) {
	t.Helper()
	c.waitForN(t, d, 1)
}

// waitForN waits (in real time) until n waits end d from now. A wait whose select was left (a
// runOnce that returned) stays here until it is due, so a new wait for the same moment is only
// known to be there once the count has grown past the old ones.
func (c *fakeClock) waitForN(t *testing.T, d time.Duration, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		got := 0
		for _, w := range c.waiters {
			if w.at.Equal(c.now.Add(d)) {
				got++
			}
		}
		c.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fewer than %d wait for %v", n, d)
}

// step waits for a wait of d and lets it pass.
func (c *fakeClock) step(t *testing.T, d time.Duration) {
	t.Helper()
	c.waitFor(t, d)
	c.Advance(d)
}

// fakeChild is a started reloaded that ends when the test says so (or on a signal, if told to).
type fakeChild struct {
	env  []string
	out  io.Writer
	done chan int

	mu      sync.Mutex
	signals []os.Signal
	onTerm  bool // ends with code 0 on SIGTERM
}

func (c *fakeChild) Wait() (int, error) {
	code := <-c.done
	if code != 0 {
		return code, errors.New("exit status")
	}
	return 0, nil
}

func (c *fakeChild) Signal(s os.Signal) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signals = append(c.signals, s)
	if c.onTerm && s == syscall.SIGTERM {
		c.exit(0)
	}
	if s == os.Kill {
		c.exit(-1)
	}
	return nil
}

func (c *fakeChild) exit(code int) {
	select {
	case c.done <- code:
	default:
	}
}

func (c *fakeChild) gotSignals() []os.Signal {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]os.Signal(nil), c.signals...)
}

// rig runs Supervise on a temp layout with a fake clock and fake children.
type rig struct {
	o      Options
	clk    *fakeClock
	starts chan *fakeChild
	ended  chan struct{} // closed when Supervise returned
	err    error
	cancel context.CancelFunc

	mu       sync.Mutex
	events   []string // "kill <pid> <sig>", "start"
	children []*fakeChild
	onTerm   bool
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{o: layout(t), clk: newFakeClock(), starts: make(chan *fakeChild, 16), ended: make(chan struct{})}
	r.o.Now, r.o.After = r.clk.Now, r.clk.After
	r.o.hasIPv4 = func() bool { return true }
	r.o.tries = &triesStore{} // never the test machine's own
	r.o.signalPID = func(pid int, s os.Signal) error {
		r.note("kill " + itoa(pid) + " " + s.String())
		return nil
	}
	r.o.Start = func(_ context.Context, bin string, env []string, out io.Writer) (Child, error) {
		if bin != r.o.Bin {
			t.Errorf("started %q, want %q", bin, r.o.Bin)
		}
		r.note("start")
		r.mu.Lock()
		c := &fakeChild{env: env, out: out, done: make(chan int, 1), onTerm: r.onTerm}
		r.children = append(r.children, c)
		r.mu.Unlock()
		r.starts <- c
		return c, nil
	}
	return r
}

func itoa(n int) string {
	var b []byte
	if n == 0 {
		return "0"
	}
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (r *rig) note(e string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *rig) gotEvents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func (r *rig) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() { r.err = Supervise(ctx, r.o); close(r.ended) }()
	// Supervise must be gone before the temp dir is removed (it holds the log open).
	t.Cleanup(func() {
		cancel()
		r.mu.Lock()
		for _, c := range r.children {
			c.exit(0)
		}
		r.mu.Unlock()
		select {
		case <-r.ended:
		case <-time.After(5 * time.Second):
			t.Error("Supervise did not end at cleanup")
		}
	})
}

func (r *rig) child(t *testing.T) *fakeChild {
	t.Helper()
	select {
	case c := <-r.starts:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no child started")
		return nil
	}
}

func (r *rig) noChild(t *testing.T) {
	t.Helper()
	select {
	case <-r.starts:
		t.Fatal("a child started, want none")
	case <-time.After(50 * time.Millisecond):
	}
}

func (r *rig) waitEnd(t *testing.T) {
	t.Helper()
	select {
	case <-r.ended:
		if r.err != nil {
			t.Fatalf("Supervise = %v", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Supervise did not end")
	}
}

func (r *rig) holdGone(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(r.o.Hold); !os.IsNotExist(err) {
		t.Errorf("hold still there (%v): TECHO5 would not start", err)
	}
}

func (r *rig) holdThere(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(r.o.Hold); err != nil {
		t.Errorf("hold gone (%v): TECHO5 would start", err)
	}
}

func (r *rig) file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.o.StateDir, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

// eventually waits (in real time) until f holds.
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// logged returns a wait until a log line with want was written. What the supervisor logs after it
// wrote a file says when to read it: polling the file itself fails now and then on Windows, where a
// file that is open cannot be replaced.
func logged(t *testing.T, want string) func() {
	t.Helper()
	old := slog.Default()
	w := &logWatch{want: want, seen: make(chan struct{})}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return func() {
		t.Helper()
		select {
		case <-w.seen:
		case <-time.After(5 * time.Second):
			t.Fatalf("never logged: %s", want)
		}
	}
}

type logWatch struct {
	want string
	once sync.Once
	seen chan struct{}
}

func (w *logWatch) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.want) {
		w.once.Do(func() { close(w.seen) })
	}
	return len(p), nil
}

func TestPreflightNoReleasesHoldAndWritesFallback(t *testing.T) {
	r := newRig(t)
	put(t, filepath.Join(r.o.StateDir, "boots"), "3\n")
	r.run(t)
	r.waitEnd(t)
	r.noChild(t)
	r.holdGone(t)
	if f := r.file(t, "fallback"); !strings.Contains(f, "Startschleife") || !strings.Contains(f, "2026-12-21") {
		t.Errorf("fallback = %q, want the time and the reason", f)
	}
	if b := r.file(t, "boots"); b != "3" {
		t.Errorf("boots = %q, want 3 (kept)", b)
	}
}

func TestBootCounterResetAfter10Min(t *testing.T) {
	r := newRig(t)
	put(t, filepath.Join(r.o.StateDir, "boots"), "2\n")
	wait := logged(t, "läuft seit 10 Minuten")
	r.run(t)
	r.child(t)
	if b := r.file(t, "boots"); b != "3" {
		t.Fatalf("boots = %q after the start, want 3", b)
	}
	r.clk.waitFor(t, 10*time.Minute)
	r.clk.Advance(10*time.Minute - time.Second)
	time.Sleep(20 * time.Millisecond)
	if b := r.file(t, "boots"); b != "3" {
		t.Fatalf("boots = %q before 10 min, want 3", b)
	}
	r.clk.Advance(time.Second)
	wait()
	if b := r.file(t, "boots"); b != "0" {
		t.Fatalf("boots = %q after 10 min, want 0", b)
	}
}

func TestCleanExitRestartsAtOnce(t *testing.T) {
	r := newRig(t)
	r.run(t)
	r.child(t).exit(0)
	r.child(t) // no time passed
	r.holdThere(t)
}

func TestCrashRestartsAfter2s(t *testing.T) {
	r := newRig(t)
	r.run(t)
	r.child(t).exit(2)
	r.clk.waitFor(t, 2*time.Second)
	r.noChild(t)
	r.clk.Advance(2 * time.Second)
	r.child(t)
	r.holdThere(t)
}

func TestFiveCrashesFallBack(t *testing.T) {
	r := newRig(t)
	r.run(t)
	for i := 0; i < 5; i++ {
		r.child(t).exit(1)
		if i < 4 {
			r.clk.step(t, 2*time.Second)
		}
	}
	r.waitEnd(t)
	r.noChild(t)
	r.holdGone(t)
	if f := r.file(t, "fallback"); !strings.Contains(f, "abgestürzt") {
		t.Errorf("fallback = %q, want the reason", f)
	}
}

func TestCrashesSpreadOutKeepRunning(t *testing.T) {
	r := newRig(t)
	r.run(t)
	for i := 0; i < 5; i++ {
		c := r.child(t)
		r.clk.Advance(165 * time.Second) // 5 crashes over more than 11 min
		c.exit(1)
		r.clk.step(t, 2*time.Second)
	}
	r.child(t)
	r.holdThere(t)
}

func TestStopsTECHO5First(t *testing.T) {
	r := newRig(t)
	r.o.hasIPv4 = func() bool { return false } // after TECHO5 is stopped the network is not waited for
	put(t, filepath.Join(r.o.Proc, "412", "cmdline"), board.TECHO5Daemon+"\x00run\x00")
	put(t, filepath.Join(r.o.Proc, "77", "cmdline"), "/usr/local/sbin/techo5-console\x00")
	put(t, filepath.Join(r.o.Proc, "self", "cmdline"), "x\x00")
	r.o.signalPID = func(pid int, s os.Signal) error {
		r.note("kill " + itoa(pid) + " " + s.String())
		return os.RemoveAll(filepath.Join(r.o.Proc, itoa(pid))) // it stops
	}
	r.run(t)
	r.child(t)
	ev := r.gotEvents()
	if len(ev) != 2 || ev[0] != "kill 412 "+syscall.SIGTERM.String() || ev[1] != "start" {
		t.Errorf("events = %q, want TECHO5 (only) stopped, then the child started", ev)
	}
}

// A techo5-run that may have missed the hold (rc.local and it start together at boot) is stopped
// before it becomes TECHO5: init starts it again, and the new one waits for the hold. It has not fed
// the watchdog yet, so the network is still waited for.
func TestStopsTECHO5RunThatMissedTheHold(t *testing.T) {
	r := newRig(t)
	var up bool
	var mu sync.Mutex
	r.o.hasIPv4 = func() bool { mu.Lock(); defer mu.Unlock(); return up }
	put(t, filepath.Join(r.o.Proc, "77", "cmdline"), "/bin/sh\x00/usr/local/sbin/techo5-run\x00")
	r.run(t)
	r.clk.waitFor(t, time.Second) // waiting for the network
	if ev := r.gotEvents(); len(ev) != 1 || ev[0] != "kill 77 "+syscall.SIGTERM.String() {
		t.Errorf("events = %q, want techo5-run stopped", ev)
	}
	mu.Lock()
	up = true
	mu.Unlock()
	r.clk.Advance(time.Second)
	r.child(t)
}

func TestTECHO5WontStopFallsBack(t *testing.T) {
	r := newRig(t)
	put(t, filepath.Join(r.o.Proc, "412", "cmdline"), board.TECHO5Daemon+"\x00run\x00")
	r.run(t)
	for i := 0; i < 15; i++ {
		r.clk.step(t, time.Second)
	}
	r.waitEnd(t)
	r.noChild(t)
	r.holdGone(t)
	if f := r.file(t, "fallback"); !strings.Contains(f, "TECHO5") {
		t.Errorf("fallback = %q, want the reason", f)
	}
}

func TestWaitsForNetworkWhenTECHO5WasNotRunning(t *testing.T) {
	r := newRig(t)
	var up bool
	var mu sync.Mutex
	r.o.hasIPv4 = func() bool { mu.Lock(); defer mu.Unlock(); return up }
	r.run(t)
	r.clk.step(t, time.Second)
	r.noChild(t)
	mu.Lock()
	up = true
	mu.Unlock()
	r.clk.step(t, time.Second)
	r.child(t)
}

func TestTermStopsChildAndReleasesHold(t *testing.T) {
	r := newRig(t)
	r.onTerm = true
	r.run(t)
	c := r.child(t)
	r.cancel()
	r.waitEnd(t)
	if s := c.gotSignals(); len(s) != 1 || s[0] != syscall.SIGTERM {
		t.Errorf("signals = %v, want SIGTERM", s)
	}
	r.noChild(t)
	r.holdGone(t)
}

func TestTermKillsChildThatDoesNotStop(t *testing.T) {
	r := newRig(t)
	r.run(t)
	c := r.child(t)
	r.cancel()
	r.clk.step(t, 10*time.Second)
	r.waitEnd(t)
	if s := c.gotSignals(); len(s) != 2 || s[0] != syscall.SIGTERM || s[1] != os.Kill {
		t.Errorf("signals = %v, want SIGTERM, then SIGKILL after 10 s", s)
	}
	r.holdGone(t)
}

func TestChildEnvSupervised(t *testing.T) {
	r := newRig(t)
	r.run(t)
	c := r.child(t)
	n := 0
	for _, e := range c.env {
		if e == "RELOADED_SUPERVISED=1" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("RELOADED_SUPERVISED=1 %d times in the child's environment, want once", n)
	}
}

func TestLogRotates(t *testing.T) {
	r := newRig(t)
	old := bytes.Repeat([]byte("x"), 5_000_001)
	if err := os.WriteFile(r.o.Log, old, 0o600); err != nil {
		t.Fatal(err)
	}
	r.run(t)
	c := r.child(t)
	if _, err := io.WriteString(c.out, "hallo\n"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(r.o.Log + ".1"); err != nil || st.Size() != int64(len(old)) {
		t.Fatalf("%s.1 = %v, %v; want the old log", r.o.Log, st, err)
	}
	b, err := os.ReadFile(r.o.Log)
	if err != nil || len(b) > 1000 || !strings.Contains(string(b), "hallo") {
		t.Errorf("new log = %d bytes, %v; want a fresh log with the child's output", len(b), err)
	}
	// A small log is appended to, not rotated.
	c.exit(0)
	c = r.child(t)
	if _, err := io.WriteString(c.out, "wieder\n"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(r.o.Log)
	if !strings.Contains(string(b), "hallo") || !strings.Contains(string(b), "wieder") {
		t.Errorf("log = %q, want both starts' output", b)
	}
}

func TestCleanExitLoopFallsBack(t *testing.T) {
	r := newRig(t)
	r.run(t)
	for i := 0; i < cleanLimit; i++ {
		r.child(t).exit(0)
	}
	r.waitEnd(t)
	r.noChild(t)
	r.holdGone(t)
	if f := r.file(t, "fallback"); !strings.Contains(f, "beendet") {
		t.Errorf("fallback = %q, want the reason", f)
	}
}

// A panic in the supervisor itself must not leave the hold behind (TECHO5 would never start): the
// running reloaded is stopped, the hold removed and the reason written, without the panic's value.
func TestPanicInSupervisorReleasesHold(t *testing.T) {
	r := newRig(t)
	r.onTerm = true
	clkAfter := r.o.After
	r.o.After = func(d time.Duration) <-chan time.Time {
		if d == settled {
			panic("secret-value")
		}
		return clkAfter(d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := SuperviseGuarded(ctx, r.o)
	if err == nil {
		t.Fatal("SuperviseGuarded = nil after a panic, want an error")
	}
	c := r.child(t)
	if s := c.gotSignals(); len(s) != 1 || s[0] != syscall.SIGTERM {
		t.Errorf("signals = %v, want the running reloaded stopped", s)
	}
	r.holdGone(t)
	f := r.file(t, "fallback")
	if !strings.Contains(f, "Aufpasser") || strings.Contains(f, "secret-value") || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("fallback = %q, err = %v; want the reason without the panic value", f, err)
	}
}

// rc.local (tools/rc.local, written by install.ps1) checks that reloaded runs at all before it makes
// the hold: a broken binary must never keep TECHO5 from starting, not even through a hold left from
// a deploy or install that swapped it in (the failed check removes the hold).
func TestRcLocalChecksBinaryBeforeHold(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "tools", "rc.local"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if len(lines) < 2 || lines[0] != "#!/bin/sh" || lines[1] != "# techo-reloaded (tools/install.ps1)" {
		t.Fatalf("rc.local starts %q, want the shebang and the marker", lines[:2])
	}
	check, hold := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "/data/techo-reloaded/reloaded -version") && strings.Contains(l, "|| { rm -f /run/techo5/hold; exit 0; }") {
			check = i
		}
		if strings.Contains(l, ": > /run/techo5/hold") {
			hold = i
		}
	}
	if check < 0 || hold < 0 || check > hold {
		t.Errorf("version check at line %d, hold at line %d; want the check first", check, hold)
	}
}

// While reloaded runs, its log is checked every 10 minutes: over the limit it is copied to .1 and
// emptied, and reloaded's further writes land in the emptied file.
func TestRunningLogCopyTruncated(t *testing.T) {
	old := logLimit
	logLimit = 100
	// A cleanup, registered before the rig's: it runs after the rig has stopped Supervise.
	t.Cleanup(func() { logLimit = old })
	r := newRig(t)
	r.run(t)
	c := r.child(t)
	if _, err := c.out.Write([]byte(strings.Repeat("x", 200) + "\n")); err != nil {
		t.Fatal(err)
	}
	r.clk.step(t, logCheck)
	eventually(t, "log copied to .1 and emptied", func() bool {
		b1, err1 := os.ReadFile(r.o.Log + ".1")
		st, err := os.Stat(r.o.Log)
		return err1 == nil && strings.Contains(string(b1), strings.Repeat("x", 200)) && err == nil && st.Size() == 0
	})
	if _, err := c.out.Write([]byte("after\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(r.o.Log); string(b) != "after\n" {
		t.Fatalf("log after emptying = %q, want only the new line", b)
	}
	// Below the limit nothing is touched.
	r.clk.step(t, logCheck)
	time.Sleep(20 * time.Millisecond)
	if b, _ := os.ReadFile(r.o.Log); string(b) != "after\n" {
		t.Fatalf("log under the limit changed: %q", b)
	}
}

// The supervisor's own log is copied to .1 and emptied at its start when it is over the limit, and
// left alone under it.
func TestCopyTruncate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supervise.log")
	put(t, path, "small\n")
	copyTruncate(path, 100)
	if b, _ := os.ReadFile(path); string(b) != "small\n" {
		t.Fatalf("small log changed: %q", b)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatal(".1 made for a small log")
	}
	big := strings.Repeat("y", 150)
	put(t, path, big)
	copyTruncate(path, 100)
	if b, _ := os.ReadFile(path + ".1"); string(b) != big {
		t.Fatalf(".1 = %d bytes, want the old log", len(b))
	}
	if st, err := os.Stat(path); err != nil || st.Size() != 0 {
		t.Fatalf("log not emptied: %v", err)
	}
}

// ClearFallback removes the fallback record and nothing else in the state directory; a record that
// is not there is cleared already.
func TestClearFallbackRemovesOnlyTheRecord(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, FallbackFile)
	other := filepath.Join(dir, "boots")
	for _, p := range []string{rec, other} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := ClearFallback(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rec); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record still there: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("another file went with it: %v", err)
	}
	if err := ClearFallback(dir); err != nil {
		t.Fatalf("a missing record is success: %v", err)
	}
}

// The record the supervisor writes is the one ClearFallback removes.
func TestClearFallbackClearsWhatFallBackWrote(t *testing.T) {
	r := newRig(t)
	fallBack(r.o, r.o.Now(), "grund")
	r.file(t, FallbackFile)
	if err := ClearFallback(r.o.StateDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.o.StateDir, FallbackFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record still there: %v", err)
	}
}
