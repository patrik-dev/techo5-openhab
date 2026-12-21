package device

import "math"

// note is one tone of a chime; a zero frequency is a rest.
type note struct {
	hz float64
	ms int
}

// The wake chime is a short rising pair: the device is listening.
var wakeNotes = []note{{880, 70}, {0, 20}, {1318.5, 90}}

// The timer chime is three bright beeps, repeated while a timer rings.
var timerNotes = []note{{1568, 120}, {0, 80}, {1568, 120}, {0, 80}, {1568, 120}, {0, 250}}

// chimeLevel is the peak of a chime as a fraction of full scale; replies
// from Gemini peak near -6 dBFS, so the chime stays clearly below them.
const chimeLevel = 0.25

// synthChime renders notes as mono 16-bit PCM at captureRate. Each tone gets
// a 5 ms fade in and out so the joins do not click.
func synthChime(notes []note, level float64) []int16 {
	var out []int16
	fade := captureRate * 5 / 1000
	for _, n := range notes {
		k := captureRate * n.ms / 1000
		for i := range k {
			if n.hz == 0 {
				out = append(out, 0)
				continue
			}
			env := 1.0
			if i < fade {
				env = float64(i) / float64(fade)
			} else if k-i < fade {
				env = float64(k-i) / float64(fade)
			}
			v := level * env * math.MaxInt16 * math.Sin(2*math.Pi*n.hz*float64(i)/captureRate)
			out = append(out, int16(v))
		}
	}
	return out
}
