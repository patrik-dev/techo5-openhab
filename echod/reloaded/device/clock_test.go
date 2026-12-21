package device

import (
	"testing"
	"time"
)

// A panic in a timer's callback is recovered (the test process would end otherwise) and the
// callback after it still runs.
func TestRealClockAfterFuncRecoversPanic(t *testing.T) {
	done := make(chan struct{})
	realClock{}.AfterFunc(time.Millisecond, func() { panic("timer callback") })
	realClock{}.AfterFunc(20*time.Millisecond, func() { close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("second timer did not fire")
	}
	var c realClock
	if stop := c.AfterFunc(time.Hour, func() {}); !stop() {
		t.Fatal("Stop of a pending timer: want true")
	}
}
