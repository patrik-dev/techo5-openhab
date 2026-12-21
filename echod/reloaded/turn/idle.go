package turn

import (
	"context"
	"sync"
)

// activity counts the turns being handled, so others (announcements) can wait
// until none runs. The zero value is ready to use.
type activity struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n drops to 0; nil while n is 0
}

func (a *activity) begin() {
	a.mu.Lock()
	if a.n == 0 {
		a.idle = make(chan struct{})
	}
	a.n++
	a.mu.Unlock()
}

func (a *activity) end() {
	a.mu.Lock()
	a.n--
	if a.n == 0 {
		close(a.idle)
		a.idle = nil
	}
	a.mu.Unlock()
}

// Busy reports whether a turn is being handled now (Handle or HandlePrepared
// has not returned yet).
func (r *Runner) Busy() bool {
	r.act.mu.Lock()
	defer r.act.mu.Unlock()
	return r.act.n > 0
}

// WaitIdle returns nil once no turn is being handled, at once if none is, or
// ctx's error if ctx ends first.
func (r *Runner) WaitIdle(ctx context.Context) error {
	for {
		r.act.mu.Lock()
		ch := r.act.idle
		r.act.mu.Unlock()
		if ch == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
