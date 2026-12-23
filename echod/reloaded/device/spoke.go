package device

import (
	"sync/atomic"
	"time"
)

// spokeFor is how long after its last sound a device still counts as speaking: the others notice a
// wake word in it a moment later.
const spokeFor = 500 * time.Millisecond

// lastSpoke is when this device last spoke; safe from any goroutine.
type lastSpoke struct{ at atomic.Int64 }

func (l *lastSpoke) mark(now time.Time) { l.at.Store(now.UnixNano()) }

func (l *lastSpoke) within(now time.Time, d time.Duration) bool {
	at := l.at.Load()
	return at != 0 && now.UnixNano()-at <= int64(d)
}
