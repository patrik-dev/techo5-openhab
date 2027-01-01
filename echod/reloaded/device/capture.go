package device

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/endpoint"
)

const (
	captureRate = 16000 // Hz, mono, 16 bit: what the microphone hands out and Gemini gets

	// speechWindow is how much audio one speech decision looks at (100 ms).
	speechWindow = captureRate / 10
	// speechFloor is the RMS a window must reach to count as someone speaking.
	// The end detector works relative to the loudest window and counts even
	// digital silence as speech, so the silence check needs an absolute floor:
	// about -40 dBFS, well above an idle microphone and below speech near the device.
	speechFloor = 300
)

// Capture collects the frames of one question until the speaker has finished
// (end reports true) or maxListen of audio is reached.
type Capture struct {
	max  int // samples
	end  func([]int16) bool
	pcm  []int16
	done bool

	speech int     // windows at or above speechFloor
	winSum float64 // squares in the window being filled
	winN   int

	track   [trackMax]uint16 // level (RMS) of each 100 ms window, the first trackMax, for the log
	tracked int
}

// trackMax is how many 100 ms windows the log's level track holds (8 s).
const trackMax = 80

// NewCapture starts a capture. end gets every frame added and reports whether
// the speaker has finished; nil means only maxListen ends the capture.
func NewCapture(maxListen time.Duration, end func([]int16) bool) *Capture {
	n := int(maxListen.Seconds() * captureRate)
	return &Capture{max: n, end: end, pcm: make([]int16, 0, n)}
}

// AddPre appends audio from before the question (the wake word's pre-roll):
// it goes into the WAV but is not measured as speech and not shown to the
// end detector, as the tail of the wake word would count as the request.
func (c *Capture) AddPre(frame []int16) (done bool) {
	if c.done {
		return true
	}
	if room := c.max - len(c.pcm); len(frame) > room {
		frame = frame[:room]
	}
	c.pcm = append(c.pcm, frame...)
	if len(c.pcm) >= c.max {
		c.done = true
	}
	return c.done
}

// Add appends a frame and reports whether the capture is complete. Frames
// added after that are ignored; a frame that would pass maxListen is cut.
func (c *Capture) Add(frame []int16) (done bool) {
	if c.done {
		return true
	}
	if room := c.max - len(c.pcm); len(frame) > room {
		frame = frame[:room]
	}
	c.pcm = append(c.pcm, frame...)
	c.measure(frame)
	if c.end != nil && c.end(frame) {
		c.done = true
	}
	if len(c.pcm) >= c.max {
		c.done = true
	}
	return c.done
}

func (c *Capture) measure(frame []int16) {
	for _, v := range frame {
		c.winSum += float64(v) * float64(v)
		c.winN++
		if c.winN == speechWindow {
			rms := math.Sqrt(c.winSum / speechWindow)
			if rms >= speechFloor {
				c.speech++
			}
			if c.tracked < trackMax {
				c.track[c.tracked] = uint16(min(rms, math.MaxUint16))
				c.tracked++
			}
			c.winSum, c.winN = 0, 0
		}
	}
}

// Ms is how much audio was captured.
func (c *Capture) Ms() int { return len(c.pcm) * 1000 / captureRate }

// SpeechMs is how much of the capture was loud enough to be speech.
func (c *Capture) SpeechMs() int { return c.speech * speechWindow * 1000 / captureRate }

// In a quiet room someone soft-spoken, or heard right after an unmute while the microphone's gain is still
// low, stays below speechFloor and yet stands far above the room: quietSpeechOver times the quietest
// window. quietSpeechLeast is the least a window must reach all the same.
const (
	quietSpeechOver  = 10 // 20 dB
	quietSpeechLeast = 100
)

// QuietSpeechMs is how much of the capture after the chime was speech measured against the room's quietest
// window (floor, or noRoom), never stricter than speechFloor.
func (c *Capture) QuietSpeechMs(floor int) int {
	if floor < 0 {
		return 0
	}
	least := min(max(floor*quietSpeechOver, quietSpeechLeast), speechFloor)
	n := 0
	for i := int(afterChime.Milliseconds()) / windowMs; i < c.tracked; i++ {
		if int(c.track[i]) >= least {
			n++
		}
	}
	return n * windowMs
}

// windowMs is how long a speech window is.
const windowMs = speechWindow * 1000 / captureRate

// Track is the level (RMS) of each 100 ms window the capture measured, the
// first trackMax of them, comma separated: numbers only, for tuning from the log.
func (c *Capture) Track() string {
	b := make([]byte, 0, c.tracked*5)
	for i := range c.tracked {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendUint(b, uint64(c.track[i]), 10)
	}
	return string(b)
}

// Full reports whether the capture reached maxListen.
func (c *Capture) Full() bool { return len(c.pcm) >= c.max }

// WAV returns the capture as a RIFF/WAVE file: PCM, 16 kHz, mono, 16 bit.
func (c *Capture) WAV() []byte { return EncodeWAV(c.pcm) }

// afterChime is how long after a capture opens the end detector stays deaf:
// the wake chime plus the playback latency. The detector measures against the
// loudest thing it heard, so the chime (or what the echo canceller leaves of
// it) would set that level and the pause of someone waiting for the chime
// would end the turn.
const afterChime = 500 * time.Millisecond

// Why a capture ended, for the log.
const (
	endRelative  = "relative"   // the endpoint detector: well below the speaker's own peak
	endRoom      = "room"       // the room rule: back near the room's level (room.go)
	endMaxListen = "max_listen" // the capture reached MaxListen
	endFollowUp  = "follow_up"  // the follow-up window passed with nothing said
	endInject    = "inject"     // the injected WAV was fed to its end (dev hook)
	endOther     = "other"      // none of these
)

// captureEnd is the end detector a capture opens with. Both kinds stay deaf
// for afterChime (the chime, or the tail of the reply before a follow-up) and
// then run a fresh endpoint detector, so the turn ends after the speaker's
// pause, and the room rule for room (the room's level before the capture, or
// noRoom). A follow-up's detector also cannot end the capture before someone
// was heard above speechFloor: until then the FollowUp window (and
// MaxListen) decide, and a click in the quiet does not close the window.
func captureEnd(follow bool, room int) *turnEnd { return newTurnEnd(afterChime, follow, room) }

// turnEnd decides when a capture's speaker has finished: deaf for the first
// deaf of audio, then a fresh endpoint detector and the room rule, whichever
// ends first. With untilHeard neither can end (the detector is held: it learns
// the levels) until a speechWindow of audio reaches speechFloor.
type turnEnd struct {
	left  int // samples still to be deaf for
	ep    *endpoint.Detector
	room  roomRule
	heard bool
	// deafArms says the deaf part's windows may arm the room rule: after the wake word they may be
	// the speaker, said with the chime; before a follow-up they are the tail of the Show's reply.
	deafArms bool
	sum      float64 // squares in the speech window being filled
	n        int
	why      string // endRelative or endRoom once ended
}

func newTurnEnd(deaf time.Duration, untilHeard bool, room int) *turnEnd {
	t := &turnEnd{left: int(deaf.Seconds() * captureRate), ep: endpoint.New(endpoint.Default), room: newRoomRule(room),
		heard: !untilHeard, deafArms: !untilHeard}
	t.ep.Hold(!t.heard)
	return t
}

// Feed takes a frame of the capture and reports whether the speaker has
// finished; once it has said so it goes on saying so.
func (t *turnEnd) Feed(frame []int16) bool {
	if t.why != "" {
		return true
	}
	if t.left > 0 {
		k := min(t.left, len(frame))
		t.left -= k
		if t.deafArms {
			t.deaf(frame[:k])
		}
		frame = frame[k:]
		if t.left == 0 {
			t.sum, t.n = 0, 0 // a window cut short by the deaf part's end is not judged
		}
		if len(frame) == 0 {
			return false
		}
	}
	for _, v := range frame {
		t.sum += float64(v) * float64(v)
		t.n++
		if t.n < speechWindow {
			continue
		}
		rms := math.Sqrt(t.sum / speechWindow)
		t.sum, t.n = 0, 0
		if !t.heard && rms >= speechFloor {
			t.heard = true
			t.ep.Hold(false)
		}
		if t.room.window(rms) && t.heard && t.why == "" {
			t.why = endRoom
		}
	}
	if t.ep.Feed(frame) && t.why == "" {
		t.why = endRelative
	}
	return t.why != ""
}

// deaf measures the deaf part's speech windows for the room rule (roomRule.deafWindow).
func (t *turnEnd) deaf(frame []int16) {
	for _, v := range frame {
		t.sum += float64(v) * float64(v)
		t.n++
		if t.n == speechWindow {
			t.room.deafWindow(math.Sqrt(t.sum / speechWindow))
			t.sum, t.n = 0, 0
		}
	}
}

// Armed is how the room rule was armed at the end (armedNone, armedSpeech, armedDeaf).
func (t *turnEnd) Armed() string { return t.room.Armed() }

// Reason is the rule that ended the capture (endRelative, endRoom), or "".
func (t *turnEnd) Reason() string { return t.why }

// Room is the room level the capture started with, or noRoom.
func (t *turnEnd) Room() int { return t.room.room }

// Floor is the quietest window after the deaf part, or noRoom.
func (t *turnEnd) Floor() int { return t.room.Floor() }

// Peak is the loudest speech window the endpoint detector heard (after the deaf part).
func (t *turnEnd) Peak() int {
	peak, _, _ := t.ep.Heard()
	return int(peak)
}

// EncodeWAV returns mono 16 kHz 16-bit PCM as a RIFF/WAVE file.
func EncodeWAV(pcm []int16) []byte {
	n := 2 * len(pcm)
	b := make([]byte, 44+n)
	le := binary.LittleEndian
	copy(b[0:], "RIFF")
	le.PutUint32(b[4:], uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1) // PCM
	le.PutUint16(b[22:], 1) // mono
	le.PutUint32(b[24:], captureRate)
	le.PutUint32(b[28:], captureRate*2)
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(n))
	for i, s := range pcm {
		le.PutUint16(b[44+2*i:], uint16(s))
	}
	return b
}

// ParseWAV reads the samples of a RIFF/WAVE file that is PCM, 16 kHz, mono,
// 16 bit; anything else is refused.
func ParseWAV(b []byte) ([]int16, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("wav: no RIFF/WAVE header")
	}
	le := binary.LittleEndian
	haveFmt := false
	for rest := b[12:]; len(rest) >= 8; {
		id, size := string(rest[:4]), uint64(le.Uint32(rest[4:8]))
		rest = rest[8:]
		if size > uint64(len(rest)) {
			return nil, fmt.Errorf("wav: chunk %q is cut short", id)
		}
		body := rest[:size]
		rest = rest[min(size+size%2, uint64(len(rest))):]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, errors.New("wav: fmt chunk too short")
			}
			format, ch, rate, bits := le.Uint16(body[0:]), le.Uint16(body[2:]), le.Uint32(body[4:]), le.Uint16(body[14:])
			if format != 1 || ch != 1 || rate != captureRate || bits != 16 {
				return nil, fmt.Errorf("wav: need PCM 16 kHz mono 16 bit, got format %d, %d ch, %d Hz, %d bit", format, ch, rate, bits)
			}
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, errors.New("wav: data before fmt")
			}
			pcm := make([]int16, len(body)/2)
			for i := range pcm {
				pcm[i] = int16(le.Uint16(body[2*i:]))
			}
			return pcm, nil
		}
	}
	return nil, errors.New("wav: no data chunk")
}
