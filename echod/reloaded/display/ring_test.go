package display

import (
	"image"
	"strings"
	"testing"
	"time"
)

func TestRingingStopButton(t *testing.T) {
	stops := 0
	s := NewRinging("Nudeln", func() { stops++ })
	if s.Priority() != Banner {
		t.Fatal(s.Priority())
	}
	if _, ok := s.(Expirer); ok {
		t.Fatal("the ring scene ends with the ring, not by itself")
	}
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	if next := s.Draw(cv, time.Now()); next > 0 {
		t.Fatalf("asks for redraws: %v", next)
	}
	// The button is white with dark text.
	if c := cv.RGBAAt(ringStop.Min.X+12, ringStop.Min.Y+ringStop.Dy()/2); c.R < 220 {
		t.Fatalf("button not white: %v", c)
	}
	for _, p := range []image.Point{{100, 100}, {480, 200}, {ringStop.Min.X - 1, ringStop.Min.Y + 5}, {ringStop.Max.X, ringStop.Max.Y - 1}} {
		if s.Tap(p) {
			t.Fatalf("tap at %v closes", p)
		}
	}
	if stops != 0 {
		t.Fatalf("stop called %d times by taps beside the button", stops)
	}
	if !s.Tap(image.Pt(480, 376)) {
		t.Fatal("tap on Stopp does not close")
	}
	if stops != 1 {
		t.Fatalf("stop called %d times", stops)
	}
}

func TestRingingNameCleanedAndFits(t *testing.T) {
	now := time.Now()
	a := image.NewRGBA(image.Rect(0, 0, 960, 480))
	b := image.NewRGBA(a.Bounds())
	NewRinging("Nu\u202edeln", func() {}).Draw(a, now)
	NewRinging("Nudeln", func() {}).Draw(b, now)
	if string(a.Pix) != string(b.Pix) {
		t.Fatal("direction mark reaches the screen")
	}
	// A very long name stays on the screen, with nothing drawn at its edges.
	NewRinging(strings.Repeat("W", 300), func() {}).Draw(a, now)
	bg := image.NewRGBA(a.Bounds())
	Background(bg)
	for y := 0; y < 480; y++ {
		for _, x := range []int{0, 1, 958, 959} {
			if a.RGBAAt(x, y) != bg.RGBAAt(x, y) {
				t.Fatalf("drawn at the edge (%d,%d)", x, y)
			}
		}
	}
}
