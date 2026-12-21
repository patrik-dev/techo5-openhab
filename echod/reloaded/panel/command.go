package panel

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

// Toasts: the reasons a tap did not switch, shown under the tiles.
const (
	ToastNotAllowed  = "Nicht freigegeben"
	ToastUnreachable = "openHAB nicht erreichbar"
	ToastRefused     = "openHAB verweigert den Zugriff"
	ToastNoItem      = "Item fehlt in openHAB"
	ToastFailed      = "Schalten fehlgeschlagen"
	ToastNoAnswer    = "Keine Rückmeldung von openHAB"
)

const (
	debounce     = 700 * time.Millisecond // a second command to the same tile sooner is dropped
	pendingFor   = 3 * time.Second        // how long a tile waits for openHAB's answer ("…")
	triggeredFor = 2 * time.Second        // how long a scene tile reads "Ausgelöst"
	allowedFor   = 10 * time.Minute       // how long a CanSwitch answer is kept for the lock icon
	toastMaxAge  = 5 * time.Second        // an older toast is not shown any more
)

// Switcher is what the panel needs to switch an item, by the voice system's rules
// (turn.Runner): CanSwitch says whether the item may be switched at all (the lock icon), CanSend
// whether this command may be sent to it (also: it fits the item's type) and, if so, the command as
// it is to be sent (norm); known is false when that cannot be said now (openHAB or its permissions
// unreadable). Send is openhab.Client.Send.
type Switcher interface {
	CanSwitch(ctx context.Context, name string) (ok, known bool)
	CanSend(ctx context.Context, name, cmd string) (norm string, ok, known bool)
	Send(ctx context.Context, name, cmd string) error
}

// TapCommand is the command a tap on tile t sends while its state is raw: a switch toggles (ON
// gives OFF, anything else ON), a scene is triggered with ON. Other kinds are not switched by a tap
// (ok is false): a rollershutter's tap zones carry their own commands, and a dimmer's tap opens its
// sheet (Aus, An with the last brightness, steps), since ON would send it to 100 %.
func TapCommand(t Tile, raw string) (cmd string, ok bool) {
	switch t.Kind {
	case KindSwitch:
		if t.On(raw) {
			return "OFF", true
		}
		return "ON", true
	case KindScene:
		return "ON", true
	}
	return "", false
}

// On reports whether tile t is on in state raw (drawn bright): a switch that is ON, a dimmer above
// 0. Other kinds are never on.
func (t Tile) On(raw string) bool {
	raw = strings.TrimSpace(raw)
	switch t.Kind {
	case KindSwitch:
		return strings.EqualFold(raw, "ON")
	case KindDimmer:
		if strings.EqualFold(raw, "ON") {
			return true
		}
		v, _, ok := splitNumber(raw)
		return ok && v > 0
	}
	return false
}

// Result is what came of a command: Sent when openHAB took it; Toast is the reason when it was
// not ("" when a repeated tap was dropped).
type Result struct {
	Sent  bool
	Toast string
}

type allowed struct {
	ok bool
	at time.Time
}

// Commander sends the panel's commands: it drops a repeated tap, asks whether the item may be
// switched, sends, marks the tile as waiting for openHAB's answer and, when none comes in time,
// says so. Do may be called from several goroutines; Run watches the deadlines.
type Commander struct {
	sw    Switcher
	store *Store
	now   func() time.Time
	after func(time.Duration) <-chan time.Time // tests replace it

	changed chan struct{} // buffer of one: something drawn may differ
	wake    chan struct{} // buffer of one: a new deadline for Run

	mu        sync.Mutex
	last      map[string]time.Time // item and command → when it was last asked for
	allowed   map[string]allowed   // item → last CanSwitch answer
	pending   map[string]time.Time // item → when its answer is overdue
	triggered map[string]time.Time // scene item → until when it reads "Ausgelöst"
	toast     string               // the newest reason not yet taken
	toastAt   time.Time            // when it was set
}

// NewCommander sends through sw, marks pending tiles in s and reads the time from now.
func NewCommander(sw Switcher, s *Store, now func() time.Time) *Commander {
	return &Commander{
		sw: sw, store: s, now: now, after: time.After,
		changed:   make(chan struct{}, 1),
		wake:      make(chan struct{}, 1),
		last:      map[string]time.Time{},
		allowed:   map[string]allowed{},
		pending:   map[string]time.Time{},
		triggered: map[string]time.Time{},
	}
}

// poke sends on ch without blocking (ch has a buffer of one: a pending signal says it already).
func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Changed signals (buffer of one) that a toast, a lock or a deadline changed what is drawn.
func (c *Commander) Changed() <-chan struct{} { return c.changed }

// Do sends cmd to tile t's item. The same command to the same tile less than 700 ms after the
// last one does nothing (Sent false, no toast); STOP is never held back. An item that may not be
// switched, or a command that does not fit it, is not sent ("Nicht freigegeben"; "openHAB nicht
// erreichbar" when that cannot be told now). A failed send names its reason (sendToast). A sent
// command that should change the state marks the tile pending for 3 s ("Keine Rückmeldung von
// openHAB" if the state does not change by then); a scene is not marked but reads "Ausgelöst" for
// 2 s. A toast is returned and also kept for TakeToast.
func (c *Commander) Do(ctx context.Context, t Tile, cmd string) Result {
	now := c.now()
	if cmd != "STOP" {
		key := t.Item + "\x00" + cmd
		c.mu.Lock()
		if last, ok := c.last[key]; ok && now.Sub(last) < debounce {
			c.mu.Unlock()
			return Result{}
		}
		c.last[key] = now
		c.mu.Unlock()
	}

	ok, known := c.sw.CanSwitch(ctx, t.Item)
	if known {
		c.mu.Lock()
		c.allowed[t.Item] = allowed{ok: ok, at: now}
		c.mu.Unlock()
	}
	if ok && known {
		cmd, ok, known = c.sw.CanSend(ctx, t.Item, cmd)
		ok = ok && cmd != ""
	}
	switch {
	case !known:
		return c.finish(Result{Toast: ToastUnreachable})
	case !ok:
		return c.finish(Result{Toast: ToastNotAllowed})
	}
	was, had := c.store.Get(t.Item)
	if err := c.sw.Send(ctx, t.Item, cmd); err != nil {
		return c.finish(Result{Toast: sendToast(err)})
	}
	now = c.now()
	if t.Kind == KindScene {
		c.mu.Lock()
		c.triggered[t.Item] = now.Add(triggeredFor)
		c.mu.Unlock()
		poke(c.wake)
		return c.finish(Result{Sent: true})
	}
	if !changes(t, was, had, cmd) {
		return c.finish(Result{Sent: true})
	}
	until := now.Add(pendingFor)
	if c.store.markPendingIfUnchanged(t.Item, was, had, until) {
		c.mu.Lock()
		c.pending[t.Item] = until
		c.mu.Unlock()
		poke(c.wake)
	}
	return c.finish(Result{Sent: true})
}

// sendToast names why a send failed, as the voice answers do (P4-R13).
func sendToast(err error) string {
	switch {
	case errors.Is(err, openhab.ErrUnreachable):
		return ToastUnreachable
	case errors.Is(err, openhab.ErrUnauthorized):
		return ToastRefused
	case errors.Is(err, openhab.ErrNoItem):
		return ToastNoItem
	}
	return ToastFailed
}

// changes reports whether cmd should change the state openHAB reports for t, so that its answer
// is waited for: not STOP, not UP on an open or DOWN on a closed shutter, not a command equal to
// the state it already has. Numbers are compared as numbers ("50" is "50.0", "21.5" is "21.5 °C"),
// and ON to a dimmer above 0 (or OFF to one at 0) is no change.
func changes(t Tile, raw string, have bool, cmd string) bool {
	if cmd == "STOP" {
		return false
	}
	if !have {
		return true
	}
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, cmd) {
		return false
	}
	v, _, isNum := splitNumber(raw)
	n, err := strconv.ParseFloat(cmd, 64)
	cmdNum := err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	switch t.Kind {
	case KindRollershutter:
		if isNum && (cmd == "UP" && v == 0 || cmd == "DOWN" && v == 100) {
			return false
		}
	case KindDimmer:
		if strings.EqualFold(raw, "OFF") {
			v, isNum = 0, true
		}
		if isNum && (strings.EqualFold(cmd, "ON") && v > 0 || strings.EqualFold(cmd, "OFF") && v == 0) {
			return false
		}
	case KindNumber, KindSetpoint:
	default:
		return true
	}
	return !(isNum && cmdNum && n == v)
}

// finish keeps r's toast for TakeToast and signals a redraw.
func (c *Commander) finish(r Result) Result {
	if r.Toast != "" {
		c.mu.Lock()
		c.toast, c.toastAt = r.Toast, c.now()
		c.mu.Unlock()
	}
	poke(c.changed)
	return r
}

// TakeToast returns the newest toast not taken yet; one older than 5 s is dropped (it was not shown
// in time, e.g. while the panel was covered).
func (c *Commander) TakeToast() (string, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.toast
	c.toast = ""
	if t == "" || now.Sub(c.toastAt) > toastMaxAge {
		return "", false
	}
	return t, true
}

// Allowed is the last answer to whether item may be switched; known is false before the first
// command to it and once that answer is 10 minutes old.
func (c *Commander) Allowed(item string, now time.Time) (ok, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, have := c.allowed[item]
	if !have || now.Sub(a.at) >= allowedFor {
		return false, false
	}
	return a.ok, true
}

// Triggered reports whether the scene item was triggered less than 2 s before now.
func (c *Commander) Triggered(item string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.triggered[item]
	return ok && now.Before(until)
}

// Run ends pending marks and "Ausgelöst" at their time until ctx ends. The Store does not signal
// when a pending mark runs out, so Run does: with "Keine Rückmeldung von openHAB" when the mark
// was still set (an event with a new state clears it in the Store). It reads only its own
// deadlines, not Store.Changed, which belongs to the panel's drawing (a channel with a buffer of
// one has a single reader).
func (c *Commander) Run(ctx context.Context) error {
	for {
		var tick <-chan time.Time
		if due := c.nextDue(); !due.IsZero() {
			tick = c.after(max(due.Sub(c.now()), 0))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.wake:
		case <-tick:
		}
		c.expire()
	}
}

// nextDue is the earliest deadline Run waits for, zero when there is none.
func (c *Commander) nextDue() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	var due time.Time
	for _, m := range []map[string]time.Time{c.pending, c.triggered} {
		for _, t := range m {
			if due.IsZero() || t.Before(due) {
				due = t
			}
		}
	}
	return due
}

// expire ends what is due at now.
func (c *Commander) expire() {
	now := c.now()
	changed := false
	c.mu.Lock()
	for item, until := range c.pending {
		if now.Before(until) {
			continue
		}
		delete(c.pending, item)
		changed = true
		// Still marked just before its end: no event changed the state in time.
		if c.store.Pending(item, until.Add(-time.Nanosecond)) {
			c.toast, c.toastAt = ToastNoAnswer, now
		}
	}
	for item, until := range c.triggered {
		if !now.Before(until) {
			delete(c.triggered, item)
			changed = true
		}
	}
	for key, last := range c.last {
		if now.Sub(last) >= debounce {
			delete(c.last, key)
		}
	}
	c.mu.Unlock()
	if changed {
		poke(c.changed)
	}
}
