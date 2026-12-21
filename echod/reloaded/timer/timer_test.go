package timer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"
)

type fakeEntry struct {
	at      time.Time
	f       func()
	stopped bool
	fired   bool
}

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	entries []*fakeEntry
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := &fakeEntry{at: c.now.Add(d), f: f}
	c.entries = append(c.entries, e)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if e.stopped || e.fired {
			return false
		}
		e.stopped = true
		return true
	}
}

// Advance moves time forward and runs due callbacks in order.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeEntry
	for _, e := range c.entries {
		if !e.stopped && !e.fired && !e.at.After(c.now) {
			e.fired = true
			due = append(due, e)
		}
	}
	c.mu.Unlock()
	sort.SliceStable(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	for _, e := range due {
		e.f()
	}
}

type rings struct {
	mu  sync.Mutex
	got []Timer
}

func (r *rings) ring(t Timer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, t)
}

func (r *rings) all() []Timer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Timer(nil), r.got...)
}

func TestRingsAtEnd(t *testing.T) {
	c, r := newFakeClock(), &rings{}
	ts := New(c, r.ring)
	tm, err := ts.Start("Nudeln", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !tm.Ends.Equal(c.Now().Add(10 * time.Minute)) {
		t.Fatalf("Ends = %v", tm.Ends)
	}
	c.Advance(9 * time.Minute)
	if len(r.all()) != 0 {
		t.Fatal("rang zu früh")
	}
	c.Advance(time.Minute)
	got := r.all()
	if len(got) != 1 || got[0].Name != "Nudeln" {
		t.Fatalf("rings = %+v", got)
	}
	if len(ts.List()) != 0 {
		t.Fatal("abgelaufener Timer noch in der Liste")
	}
	// name is free again
	if _, err := ts.Start("Nudeln", time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestCancelStopsRing(t *testing.T) {
	c, r := newFakeClock(), &rings{}
	ts := New(c, r.ring)
	if _, err := ts.Start("Ei", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := ts.Cancel("Ei"); err != nil {
		t.Fatal(err)
	}
	c.Advance(time.Hour)
	if len(r.all()) != 0 {
		t.Fatal("abgebrochener Timer hat geklingelt")
	}
	if err := ts.Cancel("Ei"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestExistsAndCaseInsensitive(t *testing.T) {
	ts := New(newFakeClock(), func(Timer) {})
	if _, err := ts.Start("Pizza", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Start("pizza", time.Minute); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	if err := ts.Cancel("PIZZA"); err != nil {
		t.Fatal(err)
	}
}

func TestUnnamedGetNumbered(t *testing.T) {
	ts := New(newFakeClock(), func(Timer) {})
	a, _ := ts.Start("", time.Minute)
	b, _ := ts.Start("", time.Minute)
	c, _ := ts.Start("  ", time.Minute)
	if a.Name != "Timer" || b.Name != "Timer 2" || c.Name != "Timer 3" {
		t.Fatalf("names = %q %q %q", a.Name, b.Name, c.Name)
	}
}

func TestRejectsZeroAndTooLong(t *testing.T) {
	ts := New(newFakeClock(), func(Timer) {})
	for _, d := range []time.Duration{0, -time.Second, time.Second - 1, 24*time.Hour + 1} {
		if _, err := ts.Start("x", d); !errors.Is(err, ErrDuration) {
			t.Errorf("d=%v err=%v", d, err)
		}
	}
	for _, d := range []time.Duration{time.Second, 24 * time.Hour} {
		if _, err := ts.Start("x"+d.String(), d); err != nil {
			t.Errorf("d=%v err=%v", d, err)
		}
	}
}

func TestListSortedByEnd(t *testing.T) {
	ts := New(newFakeClock(), func(Timer) {})
	ts.Start("c", 30*time.Minute)
	ts.Start("a", 5*time.Minute)
	ts.Start("b", 10*time.Minute)
	l := ts.List()
	if len(l) != 3 || l[0].Name != "a" || l[1].Name != "b" || l[2].Name != "c" {
		t.Fatalf("list = %+v", l)
	}
}

func TestPersistRestoresAndRingsOverdue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "timers.json")
	c, r := newFakeClock(), &rings{}
	ts := New(c, r.ring)
	if err := ts.Persist(path); err != nil {
		t.Fatal(err)
	}
	ts.Start("kurz", time.Minute)
	ts.Start("lang", time.Hour)
	ts.Start("weg", time.Hour)
	ts.Cancel("weg")

	// "reboot" 5 minutes later: kurz is overdue, lang still pending.
	c2, r2 := newFakeClock(), &rings{}
	c2.now = c.now.Add(5 * time.Minute)
	ts2 := New(c2, r2.ring)
	if err := ts2.Persist(path); err != nil {
		t.Fatal(err)
	}
	c2.Advance(0)
	if g := r2.all(); len(g) != 1 || g[0].Name != "kurz" {
		t.Fatalf("overdue rings = %+v", g)
	}
	if l := ts2.List(); len(l) != 1 || l[0].Name != "lang" {
		t.Fatalf("list = %+v", l)
	}
	c2.Advance(time.Hour)
	if len(r2.all()) != 2 {
		t.Fatalf("rings = %+v", r2.all())
	}
	// ring removal persisted
	ts3 := New(newFakeClock(), func(Timer) {})
	if err := ts3.Persist(path); err != nil {
		t.Fatal(err)
	}
	if len(ts3.List()) != 0 {
		t.Fatalf("list = %+v", ts3.List())
	}
	if m, _ := filepath.Glob(path + ".tmp*"); len(m) != 0 {
		t.Fatalf("temp files left: %v", m)
	}
}

func TestPersistCorruptFileIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timers.json")
	os.WriteFile(path, []byte("{not json"), 0o644)
	ts := New(newFakeClock(), func(Timer) {})
	if err := ts.Persist(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Start("a", time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestPersistFailureKeepsTimersRunning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	path := filepath.Join(dir, "timers.json")
	c, r := newFakeClock(), &rings{}
	ts := New(c, r.ring)
	if err := ts.Persist(path); err != nil {
		t.Fatal(err)
	}
	// Make saving impossible: the parent directory becomes a plain file.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Start("a", time.Minute); err != nil {
		t.Fatal(err)
	}
	if l := ts.List(); len(l) != 1 {
		t.Fatalf("list = %+v", l)
	}
	c.Advance(time.Minute)
	if g := r.all(); len(g) != 1 || g[0].Name != "a" {
		t.Fatalf("rings = %+v", g)
	}
	if err := ts.Cancel("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestPersistClampsFarFutureEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timers.json")
	c := newFakeClock()
	far := c.now.Add(1000 * time.Hour)
	b, _ := json.Marshal([]Timer{{Name: "weit", Ends: far}})
	os.WriteFile(path, b, 0o644)
	ts := New(c, func(Timer) {})
	if err := ts.Persist(path); err != nil {
		t.Fatal(err)
	}
	l := ts.List()
	if len(l) != 1 || !l[0].Ends.Equal(c.now.Add(24*time.Hour)) {
		t.Fatalf("list = %+v", l)
	}
}

func TestPersistWritesPrivateFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not enforced on Windows")
	}
	path := filepath.Join(t.TempDir(), "timers.json")
	// A leftover temp file with a wider mode must not widen the result.
	if err := os.WriteFile(path+".tmp", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ts := New(newFakeClock(), func(Timer) {})
	if err := ts.Persist(path); err != nil {
		t.Fatal(err)
	}
	ts.Start("tee", time.Minute)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}
