// Package boot runs reloaded at boot under a supervisor of its own (reloaded -supervise, started
// by /data/techo5-linux/rc.local, which tools/install.ps1 writes). The supervisor stops TECHO5,
// starts reloaded and starts it again after it ended, and hands the Show back to TECHO5 (by
// removing the hold file techo5-run waits on) whenever reloaded should not run: TECHO5 tries out a
// new slot or kernel, reloaded keeps crashing, or the Show keeps rebooting before reloaded has run
// for 10 minutes. docs/en/operation.md (docs/de/betrieb.md) describes it for users.
package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// SupervisedEnv is set to "1" in the environment of the reloaded the supervisor starts; such a
// reloaded leaves the hold to the supervisor.
const SupervisedEnv = "RELOADED_SUPERVISED"

const (
	settled       = 10 * time.Minute // a run this long resets the boot counter
	crashWindow   = 10 * time.Minute // crashLimit ends within it hand back to TECHO5
	crashLimit    = 5
	crashDelay    = 2 * time.Second // before a start after a crash
	cleanLimit    = 20              // clean ends within crashWindow (a start that ends at once with 0)
	techo5Within  = 15 * time.Second
	networkWithin = 60 * time.Second
	termWithin    = 10 * time.Second // after SIGTERM, before SIGKILL
	killWithin    = 5 * time.Second  // after SIGKILL, before the hold goes anyway
	poll          = time.Second
	logCheck      = 10 * time.Minute // how often the running reloaded's log is checked against logLimit
)

// logLimit is the size above which reloaded's log is moved to .1 (at a start) or copied there and
// emptied (while it runs, checked every logCheck); superviseLogLimit the same for the supervisor's
// own log, at its start. Variables for the tests.
var (
	logLimit          int64 = 5_000_000
	superviseLogLimit int64 = 1 << 20
)

// superviseLog is the supervisor's own log (rc.local sends its output there).
const superviseLog = "/data/techo-reloaded/supervise.log"

// RotateSuperviseLog is called at the supervisor's start: its own log (its stderr, opened by rc.local
// for appending) over 1 MiB is copied to supervise.log.1 and emptied.
func RotateSuperviseLog() { copyTruncate(superviseLog, superviseLogLimit) }

// Options say where things are and, for tests, how time passes and children start. A zero field
// takes its default (DefaultOptions).
type Options struct {
	Bin, Log, StateDir, Hold, SlotFile, SlotsDir, KernelState, Proc string

	// IgnoreBoots leaves the boot counter out of Preflight: a deploy by hand is not a boot.
	IgnoreBoots bool

	Now   func() time.Time
	Start func(ctx context.Context, bin string, env []string, out io.Writer) (Child, error)
	After func(time.Duration) <-chan time.Time

	signalPID func(pid int, sig os.Signal) error // signals TECHO5's daemon
	hasIPv4   func() bool                        // wlan0 has an IPv4 address
	ssh       sshEnv                             // TECHO5's SSH, kept by the supervisor (ssh.go)
	tries     *triesStore                        // TECHO5's count of unhealthy boots (tries.go)
}

// Child is a started reloaded.
type Child interface {
	// Wait waits for it to end and reports its exit code (-1: ended by a signal).
	Wait() (code int, err error)
	Signal(os.Signal) error
}

// DefaultOptions are the paths on the Show.
func DefaultOptions() Options {
	return Options{
		Bin:         "/data/techo-reloaded/reloaded",
		Log:         "/data/techo-reloaded/reloaded.log",
		StateDir:    "/data/techo-reloaded",
		Hold:        "/run/techo5/hold",
		SlotFile:    "/run/techo5/slot",
		SlotsDir:    board.SlotsDir,
		KernelState: "/data/techo5-linux/kernel/state",
		Proc:        "/proc",
		Now:         time.Now,
		Start:       start,
		After:       time.After,
		signalPID:   signalPID,
		hasIPv4:     hasIPv4,
		tries:       &triesStore{board.TriesPath, board.TriesBlock, board.TriesHealthy},
	}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions()
	for _, f := range []struct{ v, d *string }{
		{&o.Bin, &d.Bin}, {&o.Log, &d.Log}, {&o.StateDir, &d.StateDir}, {&o.Hold, &d.Hold},
		{&o.SlotFile, &d.SlotFile}, {&o.SlotsDir, &d.SlotsDir}, {&o.KernelState, &d.KernelState}, {&o.Proc, &d.Proc},
	} {
		if *f.v == "" {
			*f.v = *f.d
		}
	}
	if o.Now == nil {
		o.Now = d.Now
	}
	if o.Start == nil {
		o.Start = d.Start
	}
	if o.After == nil {
		o.After = d.After
	}
	if o.signalPID == nil {
		o.signalPID = d.signalPID
	}
	if o.hasIPv4 == nil {
		o.hasIPv4 = d.hasIPv4
	}
	if o.tries == nil {
		o.tries = d.tries
	}
	return o
}

// SuperviseGuarded is Supervise for -supervise: a panic in the supervisor itself (the reloaded it
// runs is stopped first, in runOnce) still hands back to TECHO5: the hold goes and fallback names
// the panic's type, never its value. It then returns an error, so the process exits non-zero.
func SuperviseGuarded(ctx context.Context, o Options) (err error) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		err = fmt.Errorf("Aufpasser abgestürzt (%T)", v)
		slog.Error("Aufpasser abgestürzt, TECHO5 übernimmt", "panic_type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
		fallBack(o.withDefaults(), time.Now(), fmt.Sprintf("Der Aufpasser ist abgestürzt (%T) – TECHO5 übernimmt.", v))
	}()
	return Supervise(ctx, o)
}

// Supervise runs reloaded until ctx ends (SIGTERM to the supervisor) or it hands back to TECHO5.
// Every way it ends removes the hold, so TECHO5 starts (techo5-run waits for the hold to go); only
// while it runs is the hold kept, and a reloaded it started leaves it alone. The exception is ErrAgain: the
// program was changed (trial.go), and the hold stays for the supervisor that follows at once.
func Supervise(ctx context.Context, o Options) error {
	o = o.withDefaults()
	if begin(o) {
		return ErrAgain
	}
	if ok, why := Preflight(o); !ok {
		fallBack(o, o.Now(), why) // the boot counter stays: until install.ps1, every boot stays with TECHO5
		return nil
	}
	boots := readBoots(o) + 1
	writeBoots(o, boots)
	slog.Info("Aufpasser: reloaded startet", "boot", boots)

	stopped, ok := stopTECHO5(ctx, o)
	if ctx.Err() != nil {
		releaseHold(o, "Aufpasser beendet")
		return nil
	}
	if !ok {
		fallBack(o, o.Now(), "TECHO5 ließ sich nicht innerhalb von 15 Sekunden beenden – TECHO5 läuft weiter.")
		return nil
	}
	// TECHO5's daemon no longer runs, so SSH is the supervisor's from here on, before reloaded and
	// whatever reloaded does (P5-R26). Each way back to TECHO5 leaves it to TECHO5 again.
	ssh := newSSHKeeper(o)
	ssh.check()
	ssh.due = o.Now().Add(sshRecheck)
	// TECHO5 waits for the network before it starts (techo5-run), so after stopping it there is
	// nothing to wait for; the network is waited for only when TECHO5 was not running.
	if !stopped {
		waitNetwork(ctx, o)
	}
	if ctx.Err() != nil {
		releaseHold(o, "Aufpasser beendet")
		return nil
	}
	return run(ctx, o, ssh)
}

// run starts reloaded again and again until ctx ends or it ends too often.
func run(ctx context.Context, o Options, ssh *sshKeeper) error {
	env := append(withoutSupervised(os.Environ()), SupervisedEnv+"=1")
	var crashes, cleans []time.Time
	for {
		code, err := runOnce(ctx, o, env, ssh)
		if ctx.Err() != nil {
			releaseHold(o, "Aufpasser beendet")
			return nil
		}
		now := o.Now()
		t := ReadTrial(o.StateDir)
		if t.Phase == Staged && activate(o, t) == nil {
			return ErrAgain
		}
		if code == 0 && err == nil {
			// A deploy or a restart: start again at once. One that ends at once again and again is
			// a loop all the same.
			cleans = within(append(cleans, now), now)
			if len(cleans) >= cleanLimit {
				if t.Phase == OnTrial && undo(o, t, "beendet sich immer wieder") {
					return ErrAgain
				}
				fallBack(o, now, fmt.Sprintf("reloaded hat sich %d-mal in 10 Minuten beendet – TECHO5 übernimmt.", len(cleans)))
				return nil
			}
			slog.Info("Aufpasser: reloaded hat sich beendet, startet neu")
			continue
		}
		crashes = within(append(crashes, now), now)
		slog.Warn("Aufpasser: reloaded abgestürzt", "code", code, "err", err, "in_10_min", len(crashes))
		if t.Phase == OnTrial && len(crashes) >= trialCrashes && undo(o, t, fmt.Sprintf("%d Abstürze", len(crashes))) {
			return ErrAgain
		}
		if len(crashes) >= crashLimit {
			fallBack(o, now, fmt.Sprintf("reloaded ist %d-mal in 10 Minuten abgestürzt (zuletzt Code %d) – TECHO5 übernimmt.", len(crashes), code))
			return nil
		}
		select {
		case <-ctx.Done():
			releaseHold(o, "Aufpasser beendet")
			return nil
		case <-o.After(crashDelay):
		}
	}
}

// within keeps the times less than crashWindow before now.
func within(ts []time.Time, now time.Time) []time.Time {
	keep := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < crashWindow {
			keep = append(keep, t)
		}
	}
	return keep
}

type ended struct {
	code int
	err  error
}

// runOnce starts reloaded once and waits for it to end; when ctx ends first, it stops it. Every
// sshRecheck it keeps SSH as TECHO5 would.
func runOnce(ctx context.Context, o Options, env []string, ssh *sshKeeper) (int, error) {
	out, err := openLog(o.Log)
	if err != nil {
		slog.Error("Aufpasser: Log nicht geöffnet, reloaded schreibt ins Aufpasser-Log", "err", err)
		out = nil
	}
	var w io.Writer = os.Stderr
	if out != nil {
		defer out.Close()
		w = out
		fmt.Fprintf(out, "techo-reloaded Aufpasser: Start %s\n", o.Now().Format(time.RFC3339))
	}
	c, err := o.Start(ctx, o.Bin, env, w)
	if err != nil {
		return -1, fmt.Errorf("start: %w", err)
	}
	done := make(chan ended, 1)
	safego.Go("boot: wait for reloaded", func() {
		r := ended{-1, errors.New("wait panicked")}
		defer func() { done <- r }()
		r.code, r.err = c.Wait()
	})
	// A panic from here on (the supervisor's own bug) stops reloaded before it goes up to
	// SuperviseGuarded, which then removes the hold: TECHO5 must not start beside it. Real time: the
	// panic may have come from o.After itself.
	defer func() {
		if v := recover(); v != nil {
			stopChild(time.After, c, done)
			panic(v)
		}
	}()
	healthy := o.After(healthyAfter)
	settle := o.After(settled)
	check := o.After(logCheck)
	// The re-check keeps its deadline across starts of reloaded: one that restarts more often than
	// once a minute must not put it off for ever.
	sshTick := o.After(max(0, ssh.due.Sub(o.Now())))
	for {
		select {
		case r := <-done:
			return r.code, r.err
		case <-healthy:
			healthy = nil
			markHealthy(o)
		case <-settle:
			settle = nil
			writeBoots(o, 0)
			settleTrial(o)
			slog.Info("Aufpasser: reloaded läuft seit 10 Minuten, Startzähler 0")
		case <-sshTick:
			ssh.check()
			ssh.due = o.Now().Add(sshRecheck)
			sshTick = o.After(sshRecheck)
		case <-check:
			check = o.After(logCheck)
			if out != nil {
				copyTruncate(o.Log, logLimit) // reloaded keeps writing to the emptied file (append mode)
			}
		case <-ctx.Done():
			stopChild(o.After, c, done)
			return 0, nil
		}
	}
}

// stopChild ends reloaded: SIGTERM, after termWithin SIGKILL, and waits at most killWithin more.
func stopChild(after func(time.Duration) <-chan time.Time, c Child, done <-chan ended) {
	if err := c.Signal(syscall.SIGTERM); err != nil {
		slog.Warn("Aufpasser: SIGTERM an reloaded", "err", err)
	}
	select {
	case <-done:
		return
	case <-after(termWithin):
	}
	slog.Warn("Aufpasser: reloaded endet nicht, SIGKILL")
	if err := c.Signal(os.Kill); err != nil {
		slog.Warn("Aufpasser: SIGKILL an reloaded", "err", err)
	}
	select {
	case <-done:
	case <-after(killWithin):
		slog.Error("Aufpasser: reloaded endet auch nach SIGKILL nicht")
	}
}

// stopTECHO5 stops TECHO5's daemon if it runs. stopped: it ran; ok: it is gone.
//
// At boot rc.local and init's techo5-run start at about the same time, so techo5-run may have looked
// for the hold before rc.local made it; it then waits for the network and becomes TECHO5. So a
// techo5-run is stopped first (it has not touched the watchdog yet): init starts it again, and the
// new one waits for the hold to go. Then TECHO5's daemon, if it already started.
func stopTECHO5(ctx context.Context, o Options) (stopped, ok bool) {
	for _, pid := range findProcs(o.Proc, isTECHO5Run) {
		slog.Info("Aufpasser: techo5-run beendet, init startet es neu und es wartet auf den Hold", "pid", pid)
		if err := o.signalPID(pid, syscall.SIGTERM); err != nil {
			slog.Warn("Aufpasser: SIGTERM an techo5-run", "pid", pid, "err", err)
		}
	}
	pids := findProcs(o.Proc, isTECHO5)
	if len(pids) == 0 {
		return false, true
	}
	slog.Info("Aufpasser: TECHO5 läuft, wird beendet", "pids", pids)
	for _, pid := range pids {
		if err := o.signalPID(pid, syscall.SIGTERM); err != nil {
			slog.Warn("Aufpasser: SIGTERM an TECHO5", "pid", pid, "err", err)
		}
	}
	gone := func() bool { return len(findProcs(o.Proc, isTECHO5)) == 0 }
	for i := 0; i < int(techo5Within/poll); i++ {
		if gone() {
			return true, true
		}
		select {
		case <-ctx.Done():
			return true, gone()
		case <-o.After(poll):
		}
	}
	return true, gone()
}

// waitNetwork waits up to networkWithin for an IPv4 address on wlan0.
func waitNetwork(ctx context.Context, o Options) {
	for i := 0; i < int(networkWithin/poll) && !o.hasIPv4(); i++ {
		select {
		case <-ctx.Done():
			return
		case <-o.After(poll):
		}
	}
}

// fallBack hands the Show to TECHO5: the reason with the time to StateDir/fallback, then the hold
// goes.
func fallBack(o Options, now time.Time, why string) {
	slog.Warn("Aufpasser: TECHO5 übernimmt", "why", why)
	line := now.Format(time.RFC3339) + " " + why + "\n"
	if err := writeFile(filepath.Join(o.StateDir, FallbackFile), line); err != nil {
		slog.Error("Aufpasser: fallback nicht geschrieben", "err", err)
	}
	releaseHold(o, why)
}

// FallbackFile is the record in the state directory of why TECHO5 took over last.
const FallbackFile = "fallback"

// ClearFallback deletes the fallback record in stateDir (and nothing else there); one that is not
// there counts as deleted.
func ClearFallback(stateDir string) error {
	if err := os.Remove(filepath.Join(stateDir, FallbackFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Release removes the hold when the supervisor that should have followed did not start.
func Release(o Options, why string) { releaseHold(o.withDefaults(), why) }

func releaseHold(o Options, why string) {
	err := os.Remove(o.Hold)
	switch {
	case err == nil:
		slog.Info("Aufpasser: Hold entfernt, TECHO5 startet", "why", why)
	case errors.Is(err, os.ErrNotExist):
	default:
		slog.Error("Aufpasser: Hold nicht entfernt – Gerät neu starten, dann läuft TECHO5", "err", err)
	}
}

// openLog opens reloaded's log for appending, moving one over logLimit to .1 first.
func openLog(path string) (*os.File, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > logLimit {
		if err := os.Rename(path, path+".1"); err != nil {
			slog.Warn("Aufpasser: Log nicht rotiert", "err", err)
		}
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
}

// copyTruncate keeps a log that a running process appends to from growing without end: if it is over
// limit, it is copied to path.1 (replacing that) and emptied. The process's writes go on at the
// start of the emptied file (it was opened for appending); a line written between copy and
// emptying is lost. Failures are logged only.
func copyTruncate(path string, limit int64) {
	st, err := os.Stat(path)
	if err != nil || st.Size() <= limit {
		return
	}
	if err := copyFile(path, path+".1"); err != nil {
		slog.Warn("Aufpasser: Log nicht rotiert", "log", filepath.Base(path), "err", err)
		return
	}
	if err := os.Truncate(path, 0); err != nil {
		slog.Warn("Aufpasser: Log nicht geleert", "log", filepath.Base(path), "err", err)
	}
}

// copyFile copies src to dst (mode 0600, replacing it).
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func withoutSupervised(env []string) []string {
	out := env[:0:0]
	for _, e := range env {
		if len(e) >= len(SupervisedEnv)+1 && e[:len(SupervisedEnv)+1] == SupervisedEnv+"=" {
			continue
		}
		out = append(out, e)
	}
	return out
}
