package panel

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// EventSource is what Watch needs of openHAB. Events calls opened (if not nil) once the stream is
// accepted, before the first event.
type EventSource interface {
	Items(ctx context.Context) ([]openhab.Item, error)
	Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error
}

const (
	backoffStart = time.Second
	backoffMax   = 30 * time.Second
	stableAfter  = 60 * time.Second
	logEvery     = 5 * time.Minute
)

// errEventsPanic is the event reader's error when it panicked (logged by safego).
var errEventsPanic = errors.New("panel: event reader panicked")

// Watch keeps s current. Each round it opens the event stream first, buffers what arrives, reads
// every state, applies them, replays the buffered events (the last per item wins) and only then
// reports the connection as up, so a change between the read and the subscription is not lost.
// Whenever the stream ends or fails it waits 1, 2, 4 ... 30 s (back to 1 s once a connection lasted
// 60 s) and starts over, which reads every state again. Failures are logged by kind only and not
// more than every 5 minutes per kind; a stream ended for being idle is no failure (Debug only). Watch returns only when ctx ends.
func Watch(ctx context.Context, c EventSource, s *Store) error {
	return watch(ctx, c, s, realClock{})
}

func watch(ctx context.Context, c EventSource, s *Store, clk clock) error {
	wait := backoffStart
	lastLog := map[string]time.Time{}
	for {
		upSince, err := round(ctx, c, s, clk)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := clk.Now()
		s.SetConnected(false, now) // keeps the time of the first drop while it stays down
		if !upSince.IsZero() && now.Sub(upSince) >= stableAfter {
			wait = backoffStart
		}
		switch kind := errKind(err); {
		case kind == "idle":
			// A quiet house: the stream is reopened, which is no failure.
			slog.Debug("panel: openHAB event stream idle, reopening", "retry_in", wait)
		case kind != "":
			if t, ok := lastLog[kind]; !ok || now.Sub(t) >= logEvery {
				lastLog[kind] = now
				slog.Warn("panel: openHAB state not followed", "reason", kind, "retry_in", wait)
			}
		}
		if err := clk.Sleep(ctx, wait); err != nil {
			return err
		}
		if wait *= 2; wait > backoffMax {
			wait = backoffMax
		}
	}
}

// errKind names a failure without its text, which could carry an address.
func errKind(err error) string {
	switch {
	case err == nil:
		return "stream ended"
	case errors.Is(err, openhab.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, openhab.ErrUnreachable):
		return "unreachable"
	case errors.Is(err, openhab.ErrEventsIdle):
		return "idle"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ""
	}
	return "error"
}

// round runs one connection until it ends. upSince is when it was up and in sync (zero if never).
func round(ctx context.Context, c EventSource, s *Store, clk clock) (upSince time.Time, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu   sync.Mutex
		live bool                  // buffer replayed: events go straight to the store
		buf  = map[string]string{} // last buffered state per item
	)
	opened := make(chan struct{})
	done := make(chan error, 1)
	var once sync.Once
	safego.Go("panel events", func() {
		err := errEventsPanic // if the reader panics: the watch reconnects instead of waiting
		defer func() { done <- err }()
		err = c.Events(ctx, func() { once.Do(func() { close(opened) }) }, func(e openhab.StateEvent) {
			mu.Lock()
			defer mu.Unlock()
			if live {
				s.Set(e.Item, e.State)
			} else {
				buf[e.Item] = e.State
			}
		})
	})

	select {
	case <-opened:
	case err = <-done: // never opened
		return time.Time{}, err
	}
	items, ierr := c.Items(ctx)
	if ierr != nil {
		cancel()
		<-done
		return time.Time{}, ierr
	}
	for _, it := range items {
		s.Set(it.Name, it.State)
	}
	mu.Lock()
	for name, state := range buf {
		s.Set(name, state)
	}
	buf, live = nil, true
	mu.Unlock()
	upSince = clk.Now()
	s.SetConnected(true, upSince)
	return upSince, <-done
}

// Tap is c with fn called for each change event of its stream (on the stream's reader, before the
// event goes on; fn must not block), so another reader of the changes, such as the cameras'
// trigger items, needs no second connection. The states read at the start of a round (Items) are
// no events and do not reach fn.
func Tap(c EventSource, fn func(openhab.StateEvent)) EventSource {
	if fn == nil {
		return c
	}
	return tap{c, fn}
}

type tap struct {
	EventSource
	fn func(openhab.StateEvent)
}

func (t tap) Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
	return t.EventSource.Events(ctx, opened, func(e openhab.StateEvent) {
		t.fn(e)
		fn(e)
	})
}
