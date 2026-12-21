package device

import (
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// The music lane's format (speaker.Rate, speaker.Channels; checked against them in music_linux.go).
const (
	musicRate     = 48000
	musicChannels = 2
)

const (
	// musicAhead is how much music may wait in the speaker's bed, in frames: about a second. It covers
	// a pause in the download, and it is what the arbiter's duck or a mute has to rescale at once.
	musicAhead = musicRate
	// musicPace is how often a waiting write looks whether the bed has room.
	musicPace = 50 * time.Millisecond
	// rampSamples is how many interleaved samples a move between two levels takes: 60 ms, long
	// enough not to click (as TECHO5's media stream does it).
	rampSamples = musicRate * musicChannels * 60 / 1000
)

// floorStep is the least step the timer ring and the wake chime play at (level 3 of 10, P3-R14):
// a music volume of 0 mutes music and replies, not the alarm.
const floorStep = 3 * deviceSteps / 10

var errMusicClosed = errors.New("music lane closed")

// bedLane is the speaker's queue for a track (speaker.Bed), apart from the one replies use.
type bedLane interface {
	Play(samples []int16)
	Queued() int // frames
	Adjust(rewrite func([]int16))
	Take() []int16
	Drain()
}

// backgrounds is the speaker's arbiter for long sounds (speaker.Arbiter), as the music lane joins and
// leaves it. nil in tests.
type backgrounds interface {
	Took(o *musicOut)
	Gave(o *musicOut)
}

// laneLevels are the speaker's volume lanes (speaker.Player): the media step the music, the replies
// and the device's own sounds play at, and the voice lane's offset from it for an announcement.
type laneLevels interface {
	SetVolume(step int)
	SetVoiceOffset(off int) // 0: the voice lane follows the media step
}

// musicOut is the music player's output on the device speaker (music.Out): it writes the music into
// the speaker's bed about a second ahead, at real-time pace, and sets the media volume. The music
// player's duck sets the media step to the duck's step while it holds, with replies, chimes and
// announcements kept at their own step through the voice lane's offset; the speaker moves the level
// over one period, so what is already queued is quieter at once. A mute and the arbiter's duck are a
// gain on the music with a 60 ms ramp, what is already queued included. It joins the speaker's
// backgrounds while it has music to play (bedProducer is its speaker.Producer). It also puts an
// announcement at its own volume (announce, endAnnounce). Its methods never call back into the music
// player and never wait for the speaker beyond its own short locks.
type musicOut struct {
	bed   bedLane
	lanes laneLevels
	bg    backgrounds // may be nil
	ahead int
	pace  time.Duration
	prod  *bedProducer
	// latency is how long a frame taken off the bed takes to be heard (speaker.OutputLatency).
	latency time.Duration

	bgMu sync.Mutex // serializes joining and leaving the backgrounds, so they happen in order

	// volMu serializes the volume: the music's step, the duck, an announcement's and the sound floors.
	volMu     sync.Mutex
	musicStep int             // the step the music player set
	ducks     map[string]int  // the music player's duck reasons on, with the step each holds the music at
	annStep   int             // the step of the announcement speaking now, -1 for none
	floors    map[uint64]bool // raised sound floors (timer ring, wake chime), by id
	floorID   uint64

	mu     sync.Mutex
	gen    uint64        // counts flushes: a write waiting from before one returns without queuing
	wake   chan struct{} // closed and replaced on a flush, a resume and close
	held   int           // the arbiter stood the music down (Suspend) this many times
	rewind []int16       // what was queued when it was stood down, played again on Resume
	joined bool          // in the arbiter's backgrounds
	closed bool

	// write is held while samples go into the bed and while the bed is flushed or rescaled, so a
	// flush cannot be followed by a write that passed its check before it.
	write        sync.Mutex
	gain, target float32
	// hist is the gain each frame written was scaled by, the last frame written last; the queued
	// frames are its tail. A duck rescales them by the new gain over the one they carry.
	hist  []float32
	arbDB int  // the arbiter's duck, in dB under full
	muted bool // the music is silent while the media step is raised for the voice lane (applyVolume)
}

var _ music.Out = (*musicOut)(nil)

func newMusicOutWith(bed bedLane, lanes laneLevels, bg backgrounds, ahead int, pace time.Duration) *musicOut {
	o := &musicOut{bed: bed, lanes: lanes, bg: bg, ahead: ahead, pace: pace, annStep: -1, floors: map[uint64]bool{},
		ducks: map[string]int{}, wake: make(chan struct{}), gain: 1, target: 1}
	o.prod = &bedProducer{o: o}
	return o
}

// signal wakes waiting writes. Caller holds mu.
func (o *musicOut) signal() {
	close(o.wake)
	o.wake = make(chan struct{})
}

// WritePCM queues pcm (48 kHz stereo) once the bed holds less than a second, scaled by the gain. It
// returns without queuing if Flush is called while it waits, waits on while the music is stood down
// and fails once the lane is closed.
func (o *musicOut) WritePCM(pcm []int16) error {
	o.mu.Lock()
	gen := o.gen
	o.mu.Unlock()
	o.join()
	t := time.NewTicker(o.pace)
	defer t.Stop()
	for {
		o.mu.Lock()
		closed, flushed := o.closed, o.gen != gen
		ready := o.held == 0 && o.bed.Queued() < o.ahead
		ch := o.wake
		o.mu.Unlock()
		switch {
		case closed:
			return errMusicClosed
		case flushed:
			return nil
		case !ready:
			select {
			case <-ch:
			case <-t.C:
			}
			continue
		}

		o.write.Lock()
		o.mu.Lock()
		stale := o.closed || o.gen != gen || o.held > 0
		o.mu.Unlock()
		if stale {
			o.write.Unlock()
			continue // the top of the loop says what to do: return, or wait while stood down
		}
		samples := append([]int16(nil), pcm...)
		o.attenuate(samples)
		o.bed.Play(samples)
		o.trimHist()
		o.write.Unlock()
		return nil
	}
}

// Pending is how long the music queued and not yet heard takes to play: the bed, what a stand-down
// keeps aside to play again, and the card's latency. The AirPlay 2 receiver keeps in step with it.
func (o *musicOut) Pending() time.Duration {
	o.mu.Lock()
	aside := len(o.rewind) / musicChannels
	o.mu.Unlock()
	frames := o.bed.Queued() + aside
	return time.Duration(frames)*time.Second/musicRate + o.latency
}

// Flush drops the queued music and lets a waiting write return. The lane leaves the speaker's
// backgrounds until the next write.
func (o *musicOut) Flush() {
	o.mu.Lock()
	o.gen++
	o.rewind = nil
	o.signal()
	o.mu.Unlock()

	o.write.Lock()
	o.bed.Drain()
	o.write.Unlock()
	o.leave()
}

// join enters the speaker's backgrounds unless the lane is in them or closed.
func (o *musicOut) join() {
	o.bgMu.Lock()
	defer o.bgMu.Unlock()
	o.mu.Lock()
	join := !o.joined && !o.closed
	o.joined = o.joined || join
	o.mu.Unlock()
	if join && o.bg != nil {
		o.bg.Took(o)
	}
}

// leave lets go of the speaker's backgrounds if the lane is in them.
func (o *musicOut) leave() {
	o.bgMu.Lock()
	defer o.bgMu.Unlock()
	o.mu.Lock()
	leave := o.joined
	o.joined = false
	o.mu.Unlock()
	if leave && o.bg != nil {
		o.bg.Gave(o)
	}
}

// Close drops the queued music and fails every write from now on.
func (o *musicOut) Close() {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
	o.Flush()
}

// SetVolume sets the music's step: the media step, which the music, the replies and the device's own
// sounds play at. An announcement speaking keeps its own level, and while the music player's duck
// holds the music stays at the duck's step (applyVolume).
func (o *musicOut) SetVolume(step int) {
	o.volMu.Lock()
	defer o.volMu.Unlock()
	o.musicStep = max(0, min(step, deviceSteps))
	o.applyVolume()
}

// announce puts the voice lane at an announcement's volume (0-10) until endAnnounce, against the
// music's step as it is now and as it changes meanwhile; the music keeps its own level.
func (o *musicOut) announce(volume int) {
	o.volMu.Lock()
	defer o.volMu.Unlock()
	o.annStep = max(0, min(volume, 10)) * deviceSteps / 10
	o.applyVolume()
	o.logLanes("announcement")
}

// endAnnounce puts the voice lane back on the media step.
func (o *musicOut) endAnnounce() {
	o.volMu.Lock()
	defer o.volMu.Unlock()
	o.annStep = -1
	o.applyVolume()
	o.logLanes("announcement over")
}

// raiseFloor keeps the voice lane at floorStep at least, whatever the music's volume, until the
// returned release is called (P3-R14: the timer ring and the wake chime stay audible at volume 0,
// with the mechanism announcements use). Release may be called more than once.
func (o *musicOut) raiseFloor() (release func()) {
	o.volMu.Lock()
	o.floorID++
	id := o.floorID
	o.floors[id] = true
	o.applyVolume()
	o.logLanes("sound floor")
	o.volMu.Unlock()
	return func() {
		o.volMu.Lock()
		defer o.volMu.Unlock()
		if !o.floors[id] {
			return
		}
		delete(o.floors, id)
		o.applyVolume()
		o.logLanes("sound floor over")
	}
}

// heardStep is the step the music plays at: its own, or the duck's while a duck holds it lower (the
// lowest of the reasons on). Caller holds volMu.
func (o *musicOut) heardStep() int {
	s := o.musicStep
	for _, d := range o.ducks {
		s = min(s, d)
	}
	return s
}

// voiceStep is the step the voice lane plays at: an announcement's own, the music's own step while a
// duck holds the music under it (replies and chimes do not go down with the music), at least
// floorStep while a floor is raised, or -1 when it follows the music's step. Caller holds volMu.
func (o *musicOut) voiceStep() int {
	v := o.annStep
	if v < 0 && o.heardStep() < o.musicStep {
		v = o.musicStep
	}
	if len(o.floors) > 0 {
		v = max(v, o.musicStep, floorStep)
	}
	return v
}

// logLanes logs what applyVolume set. Caller holds volMu.
func (o *musicOut) logLanes(what string) {
	o.write.Lock()
	muted := o.muted
	o.write.Unlock()
	heard := o.heardStep()
	media, off := heard, 0
	switch v := o.voiceStep(); {
	case v < 0:
	case heard == 0:
		media = v
	default:
		off = v - heard
	}
	slog.Info("music: lanes", "what", what, "music_step", o.musicStep, "duck_step", heard, "media_step", media, "voice_offset", off, "music_muted", muted)
}

// applyVolume sets the lanes. The music plays at heardStep; an announcement, a sound floor or the
// replies under a duck sit at an offset from it. But the speaker keeps every lane silent while the
// media step is 0, so when the music is to be silent (a music volume of 0, or a duck to 0) and the
// voice lane is not, the media step is raised to the voice lane's and the music is muted here
// instead, with the 60 ms ramp. Caller holds volMu.
func (o *musicOut) applyVolume() {
	heard := o.heardStep()
	switch v := o.voiceStep(); {
	case v < 0:
		o.lanes.SetVolume(heard)
		o.lanes.SetVoiceOffset(0)
		o.setMute(false)
	case heard == 0:
		o.setMute(true) // before the step goes up
		o.lanes.SetVolume(v)
		o.lanes.SetVoiceOffset(0)
	default:
		o.lanes.SetVolume(heard)
		o.lanes.SetVoiceOffset(v - heard)
		o.setMute(false)
	}
}

func (o *musicOut) setMute(on bool) {
	o.write.Lock()
	defer o.write.Unlock()
	if o.muted != on {
		o.muted = on
		o.retarget()
	}
}

// Duck is the music player's: while any reason is on the music plays at step at most (the lowest of
// the reasons'), and the music's own step, which SetVolume keeps moving, is where it goes back to.
func (o *musicOut) Duck(why string, step int, on bool) {
	o.volMu.Lock()
	defer o.volMu.Unlock()
	if on {
		o.ducks[why] = max(0, min(step, deviceSteps))
	} else if _, ok := o.ducks[why]; ok {
		delete(o.ducks, why)
	} else {
		return
	}
	o.applyVolume()
	if on {
		o.logLanes("duck " + why)
	} else {
		o.logLanes("duck " + why + " over")
	}
}

// retarget sets the level the gain moves to (the arbiter's duck, nothing while muted) and rescales
// what is queued when it goes down: up to a second of music the room would otherwise hear at full
// volume under the chime. Coming back up is left to drain. Caller holds write.
func (o *musicOut) retarget() {
	was := o.target
	o.target = dbGain(o.arbDB)
	if o.muted {
		o.target = 0
	}
	if o.target < was {
		o.requeue()
	}
}

// dbGain is db under full as a gain, 1 for none.
func dbGain(db int) float32 {
	if db >= 0 {
		return 1
	}
	return float32(math.Pow(10, float64(db)/20))
}

// rampFrames is rampSamples in frames; rampStep is the gain change per frame.
const (
	rampFrames = rampSamples / musicChannels
	rampStep   = float32(1.0) / rampFrames
)

// toward moves g one frame's step toward t.
func toward(g, t float32) float32 {
	if g < t {
		return min(g+rampStep, t)
	}
	return max(g-rampStep, t)
}

// attenuate scales samples in place, moving the gain toward the target over rampFrames, and records
// each frame's gain. Caller holds write.
func (o *musicOut) attenuate(samples []int16) {
	for i := 0; i < len(samples); i += musicChannels {
		o.gain = toward(o.gain, o.target)
		if o.gain != 1 {
			for c := i; c < min(i+musicChannels, len(samples)); c++ {
				samples[c] = int16(float32(samples[c]) * o.gain)
			}
		}
		o.hist = append(o.hist, o.gain)
	}
}

// trimHist keeps hist to the frames still queued once it has grown. Caller holds write.
func (o *musicOut) trimHist() {
	if len(o.hist) <= 4*max(o.ahead, rampFrames) {
		return
	}
	n := min(o.bed.Queued(), len(o.hist))
	o.hist = append([]float32(nil), o.hist[len(o.hist)-n:]...)
}

// requeue rescales the queued frames from the gain each was written at to one moving from the gain
// of the frame playing now toward the target, so a duck soon after an unduck, or a deeper one, lands
// at the target and not below it. Frames written silent stay silent. Caller holds write.
func (o *musicOut) requeue() {
	o.bed.Adjust(func(q []int16) {
		n := len(q) / musicChannels
		if n == 0 {
			return
		}
		if len(o.hist) < n { // queued without a record (not expected): taken as full level
			pad := make([]float32, n-len(o.hist))
			for i := range pad {
				pad[i] = 1
			}
			o.hist = append(pad, o.hist...)
		}
		h := o.hist[len(o.hist)-n:]
		g := h[0]
		for f := range n {
			g = toward(g, o.target)
			old := h[f]
			if old <= 0 {
				continue // nothing left to scale
			}
			k := g / old
			for c := f * musicChannels; c < (f+1)*musicChannels; c++ {
				q[c] = int16(max(-32768, min(32767, float32(q[c])*k)))
			}
			h[f] = g
		}
		o.gain = g
	})
}

// level reports the gain the music is heading for (1 is full).
func (o *musicOut) level() float32 {
	o.write.Lock()
	defer o.write.Unlock()
	return o.target
}

// bedProducer is the music lane as the speaker's arbiter sees it (speaker.Producer). It is a type of
// its own because music.Out has a Duck of its own.
type bedProducer struct{ o *musicOut }

// Suspend stands the music down: what is queued is kept aside and writes wait.
func (p *bedProducer) Suspend() {
	o := p.o
	o.mu.Lock()
	o.held++
	first := o.held == 1
	o.mu.Unlock()
	if !first {
		return
	}
	o.write.Lock()
	kept := o.bed.Take()
	o.write.Unlock()
	o.mu.Lock()
	still := o.held > 0
	if still {
		o.rewind = append(kept, o.rewind...)
	}
	o.mu.Unlock()
	if !still && len(kept) > 0 { // resumed meanwhile: put it straight back
		o.write.Lock()
		o.bed.Play(kept)
		o.write.Unlock()
	}
}

// Resume plays what was kept aside and lets writes go on.
func (p *bedProducer) Resume() {
	o := p.o
	o.mu.Lock()
	if o.held == 0 {
		o.mu.Unlock()
		return
	}
	o.held--
	var back []int16
	if o.held == 0 {
		back, o.rewind = o.rewind, nil
		o.signal()
	}
	o.mu.Unlock()
	if len(back) > 0 {
		o.write.Lock()
		o.bed.Play(back)
		o.write.Unlock()
	}
}

// Duck is the arbiter's duck, in dB under full (0 for none).
func (p *bedProducer) Duck(db int) {
	p.o.write.Lock()
	defer p.o.write.Unlock()
	p.o.arbDB = min(db, 0)
	p.o.retarget()
}

// Requeue does nothing: Duck already rescaled what is queued on the way down (retarget), and doing it
// again would scale the same samples twice.
func (p *bedProducer) Requeue() {}
