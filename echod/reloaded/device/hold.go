package device

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
)

// holdPath is the file that keeps TECHO5's techo5-run from starting TECHO5
// while reloaded runs (tools/deploy.ps1 creates it).
var holdPath = "/run/techo5/hold"

// teardownWithin bounds Run's teardown after an error (closing speaker and
// microphone, stopping the watchdog feed), which a broken device could hang.
var teardownWithin = 5 * time.Second

// releaseHold removes the hold file after an error exit, as tools/restore.ps1
// does: techo5-run then starts TECHO5 again within a few seconds, so the
// Show is not left with neither daemon running. It must only be called by a
// process that exits right after (ExitOnError, boundTeardown, supervise's
// bounded wait): TECHO5 must not start while reloaded still holds the audio
// devices or feeds the watchdog. A clean exit (a signal, e.g. a deploy
// replacing reloaded) keeps the hold. why is logged. Under the boot supervisor
// (RELOADED_SUPERVISED=1, echod/reloaded/boot) it does nothing: the
// supervisor starts reloaded again or releases the hold itself.
func releaseHold(why error) {
	if os.Getenv(boot.SupervisedEnv) == "1" {
		slog.Warn("hold kept after an error exit: the boot supervisor decides", "why", why)
		return
	}
	err := os.Remove(holdPath)
	switch {
	case err == nil:
		slog.Warn("hold released after an error exit: TECHO5 starts again", "hold", holdPath, "why", why)
	case errors.Is(err, fs.ErrNotExist):
	default:
		slog.Error("hold not released: reboot the device to get TECHO5 back", "hold", holdPath, "err", err)
	}
}

// ExitOnError ends the process after Run (or the start before it) failed:
// it releases the hold and exits with code 1. Run has returned, so its
// devices are closed and the watchdog feed is stopped. A nil err does
// nothing.
func ExitOnError(err error) {
	if err == nil {
		return
	}
	slog.Error("reloaded stopped", "err", err)
	releaseHold(err)
	exit(1)
}

// boundTeardown starts the bound on the teardown after err: if the process
// is still running after teardownWithin, the hold is released and the
// process exits, whatever the teardown is stuck in.
func boundTeardown(err error) {
	time.AfterFunc(teardownWithin, func() {
		slog.Error("reloaded: teardown after a failure takes too long, exiting", "within", teardownWithin.String(), "err", err)
		releaseHold(err)
		exit(1)
	})
}

// ErrRestart is what Run returns when a saved change needs the daemon to start again; main then
// replaces the process with a fresh one (the hold stays, TECHO5 does not start in between).
var ErrRestart = errors.New("restart")

// A requested restart waits for the floor (no voice round, timer ring or announcement) and the
// camera to be free, checking every restartPoll, but at most restartWithin.
var (
	restartWithin = 60 * time.Second
	restartPoll   = 500 * time.Millisecond
	// restartStopWithin bounds the stop for a restart (parts, then teardown): past it the hold is
	// released and the process exits, so TECHO5 takes over instead of a hung daemon.
	restartStopWithin = 15 * time.Second
)

// waitQuiet waits until busy reports false, checking every poll, for at most within. It reports
// whether that happened (false: within passed or ctx ended).
func waitQuiet(ctx context.Context, busy func() bool, poll, within time.Duration) bool {
	deadline := time.NewTimer(within)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return false
		}
		if !busy() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
		}
	}
}
