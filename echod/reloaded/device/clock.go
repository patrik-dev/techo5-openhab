package device

import (
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// realClock is the wall clock for the timers.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// AfterFunc runs f through safego.Run: a panic in a timer's callback is logged by its type and
// does not end the daemon.
func (realClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, func() { safego.Run("timer", f) }).Stop
}
