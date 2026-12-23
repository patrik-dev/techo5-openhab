// Package timer implements named local countdown timers. A timer rings once
// through the callback given to New; timers can optionally survive restarts
// via Persist.
package timer

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

const (
	minDuration = time.Second
	maxDuration = 24 * time.Hour
	defaultName = "Timer"
)

var (
	ErrExists   = errors.New("timer: name already in use")
	ErrNotFound = errors.New("timer: not found")
	ErrDuration = errors.New("timer: duration must be between 1 s and 24 h")
)

// Timer is a running countdown.
type Timer struct {
	Name string
	Ends time.Time
}

// Clock abstracts time so tests need no real waiting.
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type entry struct {
	Timer
	stop func() bool
}

// Timers is a set of running timers. Safe for concurrent use.
type Timers struct {
	clock Clock
	ring  func(Timer)

	mu      sync.Mutex
	running map[string]*entry // key: lower-cased name
	path    string            // persistence file; "" = none
}

// New returns an empty set. ring is called (without internal locks held)
// from the clock's callback goroutine when a timer ends.
func New(clock Clock, ring func(Timer)) *Timers {
	return &Timers{clock: clock, ring: ring, running: map[string]*entry{}}
}

func key(name string) string { return strings.ToLower(name) }

// Start begins a timer. An empty name becomes "Timer", "Timer 2", ...
func (t *Timers) Start(name string, d time.Duration) (Timer, error) {
	if d < minDuration || d > maxDuration {
		return Timer{}, ErrDuration
	}
	name = strings.TrimSpace(name)
	t.mu.Lock()
	defer t.mu.Unlock()
	if name == "" {
		name = t.freeName()
	} else if _, ok := t.running[key(name)]; ok {
		return Timer{}, ErrExists
	}
	tm := Timer{Name: name, Ends: t.clock.Now().Add(d)}
	t.arm(tm, d)
	t.saveLocked()
	return tm, nil
}

// Cancel stops the named timer without ringing.
func (t *Timers) Cancel(name string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.running[key(strings.TrimSpace(name))]
	if !ok {
		return ErrNotFound
	}
	e.stop()
	delete(t.running, key(e.Name))
	t.saveLocked()
	return nil
}

// List returns the running timers sorted by end time.
func (t *Timers) List() []Timer {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Timer, 0, len(t.running))
	for _, e := range t.running {
		out = append(out, e.Timer)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Ends.Equal(out[j].Ends) {
			return out[i].Ends.Before(out[j].Ends)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Persist loads timers saved at path (overdue ones ring immediately) and
// from then on saves every change there atomically (failures are logged). A missing or corrupt
// file is treated as empty. Call once, before the first Start.
func (t *Timers) Persist(path string) error {
	var saved []Timer
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &saved) != nil {
			saved = nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.path = path
	now := t.clock.Now()
	for _, tm := range saved {
		tm.Name = strings.TrimSpace(tm.Name)
		if tm.Name == "" {
			continue
		}
		if _, ok := t.running[key(tm.Name)]; ok {
			continue
		}
		// A wrong boot clock must not leave timers far in the future.
		if max := now.Add(maxDuration); tm.Ends.After(max) {
			tm.Ends = max
		}
		t.arm(tm, tm.Ends.Sub(now))
	}
	t.saveLocked()
	return nil
}

// freeName returns "Timer", "Timer 2", ... — the first unused. Caller holds mu.
func (t *Timers) freeName() string {
	name := i18n.T(defaultName)
	n := name
	for i := 2; ; i++ {
		if _, ok := t.running[key(n)]; !ok {
			return n
		}
		n = fmt.Sprintf("%s %d", name, i)
	}
}

// arm registers tm and schedules its ring. Caller holds mu.
func (t *Timers) arm(tm Timer, d time.Duration) {
	if d < 0 {
		d = 0
	}
	e := &entry{Timer: tm}
	e.stop = t.clock.AfterFunc(d, func() { t.fire(e) })
	t.running[key(tm.Name)] = e
}

func (t *Timers) fire(e *entry) {
	t.mu.Lock()
	// Ignore if cancelled (or replaced) in the meantime.
	if cur, ok := t.running[key(e.Name)]; !ok || cur != e {
		t.mu.Unlock()
		return
	}
	delete(t.running, key(e.Name))
	t.saveLocked()
	t.mu.Unlock()
	if t.ring != nil {
		t.ring(e.Timer)
	}
}

// saveLocked persists the running set; a failure is logged and timers keep
// running in memory. Caller holds mu.
func (t *Timers) saveLocked() {
	if t.path == "" {
		return
	}
	if err := t.save(); err != nil {
		slog.Warn("timer: persist failed", "err", err)
	}
}

// save writes the running set atomically (temp file + fsync + rename).
func (t *Timers) save() error {
	list := make([]Timer, 0, len(t.running))
	for _, e := range t.running {
		list = append(list, e.Timer)
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// O_CREATE's mode does not apply to a leftover temp file.
	werr := f.Chmod(0o600)
	if werr == nil {
		_, werr = f.Write(b)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, t.path)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}
