//go:build linux

package device

import (
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/speaker"
)

// The lane's format and volume scale are the speaker's: a compile error here if they part.
const (
	_ = uint(musicRate-speaker.Rate) + uint(speaker.Rate-musicRate)
	_ = uint(musicChannels-speaker.Channels) + uint(speaker.Channels-musicChannels)
	_ = uint(deviceSteps-speaker.VolumeSteps) + uint(speaker.VolumeSteps-deviceSteps)
)

var _ speaker.Producer = (*bedProducer)(nil)

// arbiter joins the music lane to the speaker's backgrounds (speaker.Sound().Backgrounds()).
type arbiter struct{ a *speaker.Arbiter }

func (a arbiter) Took(o *musicOut) { a.a.Took(o.prod) }
func (a arbiter) Gave(o *musicOut) { a.a.Gave(o.prod) }

// newMusicOut is the music lane on the device speaker: its bed, its volume lanes and the speaker's
// backgrounds.
func newMusicOut(sp *speaker.Player) *musicOut {
	o := newMusicOutWith(sp.Bed(), speakerLanes{sp}, arbiter{speaker.Sound().Backgrounds()}, musicAhead, musicPace)
	o.latency = speaker.OutputLatency
	return o
}

// speakerLanes are the speaker's volume lanes (laneLevels): the media step, and the queue played as
// voice at an offset from it for an announcement, or as the device's own sound at it.
type speakerLanes struct{ sp *speaker.Player }

func (l speakerLanes) SetVolume(step int) { l.sp.SetVolume(step) }

func (l speakerLanes) SetVoiceOffset(off int) {
	if off == 0 {
		l.sp.SetLaneOffsets(0, 0)
		l.sp.SetRole(speaker.RoleMedia)
		return
	}
	l.sp.SetLaneOffsets(off, 0)
	l.sp.SetRole(speaker.RoleVoice)
}
