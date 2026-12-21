//go:build linux

package device

import (
	"context"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/speaker"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
)

// The announcement gong: a falling ding-dong, a little louder than the wake chime.
var gongNotes = []note{{659.25, 350}, {0, 40}, {523.25, 550}}

const gongLevel = 0.3

// playedSlack is how long past the length of its audio an announcement may still be sounding
// before the player stops waiting for it.
const playedSlack = 3 * time.Second

// announcePlayer plays announcements on the device speaker (announce.Player and VoiceStreamer).
// Each call puts the voice lane at the announcement's volume (0-10 on the speaker's 30 steps) beside
// the music's (musicOut.announce: audible at a music volume of 0 too), returns once the voice lane
// has played it and puts the lanes back. The music's level never changes for it. The announcer plays one
// announcement at a time.
type announcePlayer struct {
	sp   *speaker.Player
	vol  *musicOut   // sets the announcement's level beside the music's
	busy func() bool // the voice lane still plays (music does not count)
}

func newAnnouncePlayer(sp *speaker.Player, vol *musicOut) *announcePlayer {
	return &announcePlayer{sp: sp, vol: vol, busy: voiceBusy(sp)}
}

var (
	_ announce.Player        = (*announcePlayer)(nil)
	_ announce.VoiceStreamer = (*announcePlayer)(nil)
)

func (p *announcePlayer) setVolume(volume int) { p.vol.announce(volume) }

// played waits until the voice lane is quiet (at most limit), then takes the volume offset away. If
// ctx ends first the rest is dropped.
func (p *announcePlayer) played(ctx context.Context, limit time.Duration) error {
	defer p.vol.endAnnounce()
	t := time.NewTimer(limit)
	defer t.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for p.busy() {
		select {
		case <-ctx.Done():
			p.sp.Drain()
			return ctx.Err()
		case <-t.C:
			return nil
		case <-tick.C:
		}
	}
	return nil
}

func ms(samples, rate int) time.Duration {
	if rate <= 0 {
		return 0
	}
	return time.Duration(int64(samples) * int64(time.Second) / int64(rate))
}

func (p *announcePlayer) Chime(ctx context.Context, volume int) error {
	pcm := synthChime(gongNotes, gongLevel)
	p.setVolume(volume)
	p.sp.PlayVoiceAt(pcm, captureRate)
	return p.played(ctx, ms(len(pcm), captureRate)+playedSlack)
}

func (p *announcePlayer) PlayVoice(ctx context.Context, pcm []int16, rate, volume int) error {
	if rate <= 0 || len(pcm) == 0 {
		return nil
	}
	p.setVolume(volume)
	p.sp.PlayVoiceAt(pcm, rate)
	return p.played(ctx, ms(len(pcm), rate)+playedSlack)
}

func (p *announcePlayer) StreamVoice(ctx context.Context, volume int) announce.VoiceStream {
	p.setVolume(volume)
	return &announceStream{p: p, ctx: ctx, s: &speakerStream{p: p.sp, start: time.Now()}}
}

// announceStream is speech played while it is still being made; Close waits until it is played.
type announceStream struct {
	p   *announcePlayer
	ctx context.Context
	s   *speakerStream
}

func (a *announceStream) Write(pcm []int16, rate int) { a.s.Write(pcm, rate) }

func (a *announceStream) Close() {
	a.s.Close()
	_ = a.p.played(a.ctx, time.Duration(a.s.ms)*time.Millisecond+playedSlack)
}
