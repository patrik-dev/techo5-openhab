package airplay

import "context"

// FeedSession and FeedAudio do what shairport-sync's metadata (a session beginning) and its audio pipe
// do. They are for tests in the packages that drive the receiver (the device's music control), so those
// run against the real receiver rather than a fake of it; the daemon never calls them.
func (r *Receiver) FeedSession() { r.begin() }

// FeedAudio hands chunk (44.1 kHz stereo, 16 bit little endian) to the receiver as its pump does; it
// says whether the AirPlay source took it.
func (r *Receiver) FeedAudio(ctx context.Context, chunk []byte) bool { return r.deliver(ctx, chunk) }
