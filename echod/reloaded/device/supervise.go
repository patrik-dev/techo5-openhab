package device

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// stopWithin is how long supervise waits for the other parts to stop after
// one failed; exit ends the process when they do not.
var (
	stopWithin = 5 * time.Second
	exit       = os.Exit
)

// frameGapLimit is how long the microphone may deliver no frame while the
// daemon runs before it counts as dead.
const frameGapLimit = 10 * time.Second

// part is one long-running piece of the daemon (speaker, microphone, voice
// loop). It runs until ctx ends; returning before that, with or without an
// error, means it died.
type part struct {
	name string
	run  func(ctx context.Context) error
}

// supervise runs all parts until ctx ends or one of them stops. The first
// part to stop ends the others (their context is cancelled) and its error is
// returned; Run's caller then releases the hold (ExitOnError), so techo5-run
// starts TECHO5 again, and the process exits non-zero. If the others do not
// stop within stopWithin, the hold is released here and the process exits
// at once. A part that stops without an error after ctx ended is a clean
// shutdown (nil).
func supervise(ctx context.Context, parts ...part) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu    sync.Mutex
		done  bool
		first error
		wg    sync.WaitGroup
	)
	firstErr := func() error {
		mu.Lock()
		defer mu.Unlock()
		return first
	}
	for _, p := range parts {
		wg.Add(1)
		// A bare go on purpose (safego guard test): a vital part's panic ends the process, so the
		// supervisor starts it again; Crash keeps the panic's value out of the crash report.
		go func(p part) {
			defer wg.Done()
			var err error
			safego.Crash("part "+p.name, func() { err = p.run(ctx) })
			if ctx.Err() != nil && err == nil {
				return // shut down
			}
			mu.Lock()
			if !done {
				done = true
				switch {
				case err != nil && ctx.Err() == nil:
					first = fmt.Errorf("%s: %w", p.name, err)
				case err == nil && ctx.Err() == nil:
					first = fmt.Errorf("%s stopped", p.name)
				}
			}
			mu.Unlock()
			cancel()
		}(p)
	}
	failed := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(failed)
	}()
	stopped := make(chan struct{})
	go func() {
		wg.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
		return firstErr()
	case <-failed:
	}
	first = firstErr()
	if first == nil { // the parent ended: a clean shutdown, wait for it
		<-stopped
		return nil
	}
	t := time.NewTimer(stopWithin)
	defer t.Stop()
	select {
	case <-stopped:
		return first
	case <-t.C:
		err := fmt.Errorf("%w; parts did not stop within %s", first, stopWithin)
		slog.Error("reloaded: stopping after a failure takes too long, exiting", "err", err)
		releaseHold(err)
		exit(1)
		return err
	}
}

// gapWatch notices when the microphone has stopped delivering frames.
type gapWatch struct {
	limit time.Duration
	last  time.Time
}

func newGapWatch(now time.Time, limit time.Duration) *gapWatch {
	return &gapWatch{limit: limit, last: now}
}

// frame notes a frame at now.
func (g *gapWatch) frame(now time.Time) { g.last = now }

// check returns an error when no frame came for longer than the limit.
func (g *gapWatch) check(now time.Time) error {
	if d := now.Sub(g.last); d > g.limit {
		return fmt.Errorf("no microphone frames for %s", d.Round(time.Second))
	}
	return nil
}
