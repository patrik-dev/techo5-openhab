package mic

import (
	"math"
	"testing"
	"time"
)

// In a quiet room a converter that reads 9 dB louder scores the same voice no higher.
func TestALouderConverterDoesNotScoreHigher(t *testing.T) {
	defer func(f func() float64) { boardLouderDB = f }(boardLouderDB)
	score := func(louder float64) float64 {
		boardLouderDB = func() float64 { return louder }
		var s standout
		s.on.Store(true)
		amp := 60 * math.Pow(10, louder/20)
		frame := make([]int16, FrameSamples)
		for range 100 { // a silent room
			s.add(frame, standoutLeastHere(16), false)
		}
		for n := range 25 {
			for i := range frame {
				frame[i] = int16(amp * math.Sin(2*math.Pi*1000*float64(n*FrameSamples+i)/Rate))
			}
			s.add(frame, standoutLeastHere(16), false)
		}
		return s.best(time.Second)
	}
	plain, loud := score(0), score(9)
	if plain < 10 || math.Abs(plain-loud) > 0.5 {
		t.Errorf("score %.1f dB, on the louder converter %.1f dB", plain, loud)
	}
}
