package turn

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitIdleWaitsForRunningTurn(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}}
	e := newEnv(t, b, house(), nil)
	e.r.timeout = 5 * time.Second
	if e.r.Busy() {
		t.Fatal("busy before any turn")
	}
	if err := e.r.WaitIdle(context.Background()); err != nil {
		t.Fatalf("WaitIdle without a turn: %v", err)
	}

	speaking := make(chan struct{})
	gate := make(chan struct{})
	b.stream = func(ctx context.Context, chunk func([]int16, int) error) error {
		close(speaking)
		<-gate
		return chunk([]int16{42}, 24000)
	}
	done := make(chan struct{})
	go func() {
		e.r.Handle(context.Background(), wav, Meta{})
		close(done)
	}()
	<-speaking
	if !e.r.Busy() {
		t.Fatal("not busy during a turn")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := e.r.WaitIdle(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitIdle during a turn = %v", err)
	}

	waited := make(chan error, 1)
	go func() { waited <- e.r.WaitIdle(context.Background()) }()
	close(gate)
	select {
	case err := <-waited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitIdle did not return after the turn")
	}
	<-done
	if e.r.Busy() {
		t.Fatal("busy after the turn")
	}
}
