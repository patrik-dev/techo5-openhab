package device

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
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
}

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
			if math.Sqrt(c.winSum/speechWindow) >= speechFloor {
				c.speech++
			}
			c.winSum, c.winN = 0, 0
		}
	}
}

// Ms is how much audio was captured.
func (c *Capture) Ms() int { return len(c.pcm) * 1000 / captureRate }

// SpeechMs is how much of the capture was loud enough to be speech.
func (c *Capture) SpeechMs() int { return c.speech * speechWindow * 1000 / captureRate }

// WAV returns the capture as a RIFF/WAVE file: PCM, 16 kHz, mono, 16 bit.
func (c *Capture) WAV() []byte { return EncodeWAV(c.pcm) }

// afterChime is how long after a capture opens the end detector stays deaf:
// the wake chime plus the playback latency. The detector measures against the
// loudest thing it heard, so the chime (or what the echo canceller leaves of
// it) would set that level and the pause of someone waiting for the chime
// would end the turn.
const afterChime = 500 * time.Millisecond

// captureEnd is the end detector a capture opens with. Both kinds stay deaf
// for afterChime (the chime, or the tail of the reply before a follow-up) and
// then run a fresh endpoint detector, so the turn ends after the speaker's
// pause. A follow-up's detector also cannot end the capture before someone
// was heard above speechFloor: until then the FollowUp window (and
// MaxListen) decide, and a click in the quiet does not close the window.
func captureEnd(follow bool) func([]int16) bool { return heldEnd(afterChime, follow) }

// heldEnd is deaf for the first deaf of audio, then feeds a fresh endpoint
// detector. With untilHeard the detector is held (it learns the levels but
// cannot end) until a speechWindow of audio reaches speechFloor.
func heldEnd(deaf time.Duration, untilHeard bool) func([]int16) bool {
	left := int(deaf.Seconds() * captureRate)
	ep := endpoint.New(endpoint.Default)
	heard := !untilHeard
	ep.Hold(!heard)
	var sum float64
	n := 0
	return func(frame []int16) bool {
		if left > 0 {
			k := min(left, len(frame))
			left -= k
			frame = frame[k:]
			if len(frame) == 0 {
				return false
			}
		}
		if !heard {
			for _, v := range frame {
				sum += float64(v) * float64(v)
				n++
				if n == speechWindow {
					if math.Sqrt(sum/speechWindow) >= speechFloor {
						heard = true
					}
					sum, n = 0, 0
				}
			}
			if heard {
				ep.Hold(false)
			}
		}
		return ep.Feed(frame)
	}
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
