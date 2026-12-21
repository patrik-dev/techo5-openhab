package display

import (
	"image"
	"strconv"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
)

// The volume indicator: a glass card with the speaker icon, the level as ten segments (the player's
// style) and the level as a number. Shown for a moment after a volume button on the device.
var volumeCard = image.Rect(180, 170, 780, 310)

const (
	volumeRadius   = 28
	volumeIconX    = 240 // center of the speaker icon
	volumeIconSize = 56
	volumeSegLeft  = 300 // first segment's left edge
	volumeSegWidth = 36  // each segment's slot; the bar is 8 px narrower
	volumeNumberX  = 715 // center of the number
	volumeNumSize  = 40
)

type volumeScene struct {
	level int
	until time.Time
}

// NewVolume shows the music volume level (0-10, clamped) until the given time. It has priority
// Indicator: above the panel and the player, below an announcement banner, a ringing timer, a voice
// answer and the camera, so it never covers one of them. A tap closes it early.
func NewVolume(level int, until time.Time) Scene {
	return &volumeScene{level: min(max(level, 0), volumeSegments), until: until}
}

func (*volumeScene) Priority() Priority { return Indicator }

func (*volumeScene) Tap(image.Point) bool { return true }

func (v *volumeScene) Expired(now time.Time) bool { return !now.Before(v.until) }

// volumeSeg is the slot of segment i (0-9); segment i is lit when the level is above i.
func volumeSeg(i int) image.Rectangle {
	x := volumeSegLeft + i*volumeSegWidth
	return image.Rect(x, volumeCard.Min.Y, x+volumeSegWidth, volumeCard.Max.Y)
}

func (v *volumeScene) Draw(cv *image.RGBA, now time.Time) time.Duration {
	Background(cv)
	Glass(cv, volumeCard, volumeRadius)
	mid := center(volumeCard).Y
	icon := "volume-high"
	if v.level == 0 {
		icon = "volume-off"
	}
	Icon(cv, icon, image.Pt(volumeIconX, mid), volumeIconSize, TextColor)
	for i := range volumeSegments {
		c := segOffColor
		if i < v.level {
			c = TextColor
		}
		r := volumeSeg(i)
		FillRound(cv, image.Rect(r.Min.X+4, mid-8, r.Max.X-4, mid+8), 6, c)
	}
	f := Face(true, volumeNumSize)
	s := strconv.Itoa(v.level)
	w := fonts.MeasureString(f, s).Ceil()
	DrawText(cv, f, TextColor, s, volumeNumberX-w/2, mid+f.Metrics().Ascent.Ceil()/2-2)
	return v.until.Sub(now)
}
