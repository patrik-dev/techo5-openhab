package display

import (
	"image"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"
)

func TestVolumeIndicator(t *testing.T) {
	now := time.Now()
	s := NewVolume(4, now.Add(1500*time.Millisecond))
	if s.Priority() != Indicator {
		t.Fatal(s.Priority())
	}
	e, ok := s.(Expirer)
	if !ok {
		t.Fatal("the indicator does not end by itself")
	}
	if e.Expired(now.Add(1499*time.Millisecond)) || !e.Expired(now.Add(1500*time.Millisecond)) {
		t.Fatal("not shown for 1.5 s")
	}
	cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
	if next := s.Draw(cv, now); next != 1500*time.Millisecond {
		t.Fatalf("next draw %v, want at the end", next)
	}
	// Four of ten segments lit (white), the rest dim.
	for i := range volumeSegments {
		c := cv.RGBAAt(center(volumeSeg(i)).X, center(volumeSeg(i)).Y)
		lit := c.R > 220 && c.G > 220 && c.B > 220
		if lit != (i < 4) {
			t.Fatalf("segment %d lit=%v (%v)", i, lit, c)
		}
	}
	if !s.Tap(image.Pt(10, 10)) {
		t.Fatal("a tap does not close the indicator")
	}
}

func TestVolumeIndicatorClampsAndDiffers(t *testing.T) {
	now := time.Now()
	draw := func(level int) *image.RGBA {
		cv := image.NewRGBA(image.Rect(0, 0, 960, 480))
		NewVolume(level, now.Add(time.Second)).Draw(cv, now)
		return cv
	}
	if string(draw(-3).Pix) != string(draw(0).Pix) || string(draw(99).Pix) != string(draw(10).Pix) {
		t.Fatal("level not clamped to 0-10")
	}
	if string(draw(3).Pix) == string(draw(4).Pix) {
		t.Fatal("levels 3 and 4 look the same")
	}
	// Level 10: every segment lit; the card stays inside the canvas, away from its edges.
	cv := draw(10)
	for i := range volumeSegments {
		if c := cv.RGBAAt(center(volumeSeg(i)).X, center(volumeSeg(i)).Y); c.R < 220 {
			t.Fatalf("segment %d not lit at 10", i)
		}
	}
	if !volumeCard.In(image.Rect(40, 40, 920, 440)) {
		t.Fatal("card too large")
	}
}

func TestVolumeIconsExist(t *testing.T) {
	for _, n := range []string{"volume-high", "volume-off"} {
		if _, ok := mdi.Rune(n); !ok {
			t.Fatalf("icon %q missing", n)
		}
	}
}

// The indicator never covers an announcement banner, a ring, a voice answer or the camera: it has
// its own slot above the panel and the player and below everything else.
func TestVolumeIndicatorBelowBanner(t *testing.T) {
	if !(Player < Indicator && Indicator < Banner && Banner < Voice && Voice < Camera) {
		t.Fatal("priority order")
	}
	d, _ := start(t)
	closeB := d.Show(NewBanner("Die Waschmaschine ist fertig", time.Now().Add(time.Hour)))
	d.Show(NewVolume(5, time.Now().Add(time.Hour)))
	if d.Top() != Banner {
		t.Fatalf("top %v with a banner and a newer indicator", d.Top())
	}
	closeB()
	if d.Top() != Indicator {
		t.Fatalf("top %v after the banner", d.Top())
	}
}
