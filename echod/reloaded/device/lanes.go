package device

import (
	"context"
	"time"
)

// deviceSteps is the speaker's volume scale (speaker.VolumeSteps; checked in music_linux.go).
const deviceSteps = 30

// followSettle is how long the voice lane must have been empty before the follow-up window opens: the
// tail of the reply is still in the hardware buffer.
const followSettle = 300 * time.Millisecond

// voiceQueue is the speaker's queue for replies, chimes and announcements (speaker.Player.Queued).
// The music's bed is apart from it and does not count.
type voiceQueue interface{ Queued() int }

// voiceBusy reports whether the voice lane still has something to play. It is what "quiet" means for
// the follow-up window, the timer ring and announcements: music playing on is quiet
// (speaker.Player.Sounding would count the music and wait for as long as it plays).
func voiceBusy(q voiceQueue) func() bool {
	return func() bool { return q.Queued() > 0 }
}

// waitVoiceQuiet waits until busy reports false, polling every poll, or returns ctx's error.
func waitVoiceQuiet(ctx context.Context, busy func() bool, poll time.Duration) error {
	if busy == nil {
		return nil
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for busy() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// settle tells when the voice lane has been quiet for followSettle: the follow-up window waits for it.
type settle struct{ since time.Time }

func (s *settle) reset() { s.since = time.Time{} }

// done is fed the voice lane's state now and reports whether it has been quiet long enough.
func (s *settle) done(now time.Time, busy bool) bool {
	switch {
	case busy:
		s.since = time.Time{}
	case s.since.IsZero():
		s.since = now
	case now.Sub(s.since) >= followSettle:
		return true
	}
	return false
}
