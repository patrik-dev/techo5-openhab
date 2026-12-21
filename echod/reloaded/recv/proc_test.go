package recv

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProc is a started program; it ignores SIGTERM unless dieOnTerm.
type fakeProc struct {
	dieOnTerm bool
	mu        sync.Mutex
	terms     int
	kills     int
	once      sync.Once
	exited    chan struct{}
	err       error
}

func newFakeProc() *fakeProc       { return &fakeProc{exited: make(chan struct{})} }
func (p *fakeProc) exit(err error) { p.once.Do(func() { p.err = err; close(p.exited) }) }
func (p *fakeProc) Terminate() error {
	p.mu.Lock()
	p.terms++
	p.mu.Unlock()
	if p.dieOnTerm {
		p.exit(nil)
	}
	return nil
}
func (p *fakeProc) Kill() error {
	p.mu.Lock()
	p.kills++
	p.mu.Unlock()
	p.exit(errors.New("killed"))
	return nil
}
func (p *fakeProc) Exited() <-chan struct{} { return p.exited }
func (p *fakeProc) Err() error              { return p.err }

// clock is a fake time: after advances it and fires at once.
type clock struct {
	now   time.Time
	waits []time.Duration
}

func (c *clock) Now() time.Time { return c.now }
func (c *clock) after(d time.Duration) <-chan time.Time {
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- time.Time{}
	return ch
}

// exiting is a Start whose programs stop at once; run says how long (fake time) the n-th one ran.
func exiting(c *clock, starts *int, run func(n int) time.Duration) func(Spec) (Process, error) {
	return func(Spec) (Process, error) {
		*starts++
		if run != nil {
			c.now = c.now.Add(run(*starts))
		}
		p := newFakeProc()
		p.exit(errors.New("exit status 1"))
		return p, nil
	}
}

func TestRunBackoff(t *testing.T) {
	c := &clock{now: time.Unix(1000, 0)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	starts := 0
	sup := Supervisor{
		Start: exiting(c, &starts, func(n int) time.Duration {
			if n == 10 {
				return RanLong + time.Second // the 10th run lasts long
			}
			return 0
		}),
		Now: c.Now,
	}
	sup.After = func(d time.Duration) <-chan time.Time {
		ch := c.after(d)
		if len(c.waits) == 11 {
			cancel()
			return make(chan time.Time)
		}
		return ch
	}
	var errs []error
	sup.Run(ctx, Spec{Name: "x"}, func(err error) { errs = append(errs, err) })
	s := time.Second
	want := []time.Duration{2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s, 60 * s, 60 * s, 2 * s, 4 * s}
	if !reflect.DeepEqual(c.waits, want) {
		t.Fatalf("waits = %v, want %v", c.waits, want)
	}
	if len(errs) != 11 || errs[0] == nil {
		t.Fatalf("onExit calls = %v", errs)
	}
}

func TestRunStopsTermThenKill(t *testing.T) {
	c := &clock{now: time.Unix(1000, 0)}
	p := newFakeProc()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	sup := Supervisor{Start: func(Spec) (Process, error) { close(started); return p, nil }, After: c.after, Now: c.Now}
	done := make(chan struct{})
	go func() { sup.Run(ctx, Spec{Name: "x"}, nil); close(done) }()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return")
	}
	if p.terms != 1 || p.kills != 1 || !reflect.DeepEqual(c.waits, []time.Duration{TermWait}) || TermWait != 3*time.Second {
		t.Fatalf("terms=%d kills=%d waits=%v", p.terms, p.kills, c.waits)
	}
	// One that dies on TERM is not killed.
	q := newFakeProc()
	q.dieOnTerm = true
	ctx2, cancel2 := context.WithCancel(context.Background())
	st := make(chan struct{})
	sup.Start = func(Spec) (Process, error) { close(st); return q, nil }
	sup.After = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	d2 := make(chan struct{})
	go func() { sup.Run(ctx2, Spec{Name: "x"}, nil); close(d2) }()
	<-st
	cancel2()
	<-d2
	if q.terms != 1 || q.kills != 0 {
		t.Fatalf("terms=%d kills=%d", q.terms, q.kills)
	}
}

func TestRunTriesFailsFastAfterThree(t *testing.T) {
	c := &clock{now: time.Unix(1000, 0)}
	starts := 0
	sup := Supervisor{Start: exiting(c, &starts, nil), After: c.after, Now: c.Now}
	if !sup.RunTries(context.Background(), Spec{Name: "x"}, 3) {
		t.Fatal("did not fail fast")
	}
	if starts != 3 {
		t.Fatalf("%d starts, want 3", starts)
	}
}

func TestRunTriesResetsAfterLongRun(t *testing.T) {
	c := &clock{now: time.Unix(1000, 0)}
	starts := 0
	sup := Supervisor{
		Start: exiting(c, &starts, func(n int) time.Duration {
			if n == 3 {
				return RanLong + time.Second
			}
			return 0
		}),
		After: c.after, Now: c.Now,
	}
	if !sup.RunTries(context.Background(), Spec{Name: "x"}, 3) {
		t.Fatal("did not fail fast")
	}
	if starts != 6 { // two quick, one long (count starts over), three quick
		t.Fatalf("%d starts, want 6", starts)
	}
}

func TestRunTriesCancelIsNotFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if (Supervisor{}).RunTries(ctx, Spec{Name: "x"}, 3) {
		t.Fatal("failed fast on a cancelled context")
	}
}

func TestAmbientCapsNeedReceiver(t *testing.T) {
	_, err := Start(Spec{Name: "x", Path: "/bin/true", AmbientCaps: []uintptr{12}})
	if err == nil || !strings.Contains(err.Error(), "Receiver") {
		t.Fatalf("err = %v", err)
	}
}

func TestLogLinesKeepsDedupesAndScrubs(t *testing.T) {
	var seen []string
	w := LogLines("x", func(l string) bool {
		if !Worth(l) {
			return false
		}
		seen = append(seen, l)
		return true
	})
	_, _ = w.Write([]byte("INFO fine\n[t] ERROR boom for \"someone\"\npartial"))
	_, _ = w.Write([]byte(" WARN rest\n"))
	if len(seen) != 2 || strings.Contains(seen[0], "INFO") {
		t.Fatalf("seen = %q", seen)
	}
}
