package display

import (
	"image"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// The ringing timer: its icon, "Timer abgelaufen", its name and a white "Stopp" button.
const (
	ringIconSize  = 96
	ringIconY     = 104 // center of the icon
	ringTitleSize = 40
	ringTitleBase = 216
	ringNameSize  = 28
	ringNameBase  = 268
	ringNameWidth = 800
	ringStopSize  = 30
	ringTitle     = "Timer abgelaufen"
	ringStopText  = "Stopp"
)

var ringStop = image.Rect(380, 340, 580, 412)

type ringing struct {
	name string
	stop func()
}

// NewRinging is the scene of a timer that rings: name is the timer's (cleaned; may be empty). A tap
// on "Stopp" calls stop and closes the scene; a tap beside it does nothing. The voice loop closes it
// when the ring ends otherwise.
func NewRinging(name string, stop func()) Scene { return &ringing{name: CleanText(name), stop: stop} }

func (*ringing) Priority() Priority { return Banner }

// TakesWakeTap: one tap on "Stopp" stops the ring at night too (P5-R13).
func (*ringing) TakesWakeTap() {}

func (r *ringing) Tap(p image.Point) bool {
	if !p.In(ringStop) {
		return false
	}
	if r.stop != nil {
		r.stop()
	}
	return true
}

func (r *ringing) Draw(cv *image.RGBA, _ time.Time) time.Duration {
	Background(cv)
	b := cv.Bounds()
	cx := b.Min.X + b.Dx()/2
	Icon(cv, "timer-outline", image.Pt(cx, b.Min.Y+ringIconY), ringIconSize, TextColor)
	drawCentered(cv, Face(true, ringTitleSize), TextColor, i18n.T(ringTitle), b.Min.Y+ringTitleBase)
	if r.name != "" {
		nf := Face(false, ringNameSize)
		drawCentered(cv, nf, SubTextColor, Ellipsize(nf, r.name, ringNameWidth), b.Min.Y+ringNameBase)
	}
	GlassOn(cv, ringStop, ringStop.Dy()/2)
	sf := Face(true, ringStopSize)
	m := sf.Metrics()
	w := fonts.MeasureString(sf, i18n.T(ringStopText)).Ceil()
	base := ringStop.Min.Y + (ringStop.Dy()-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
	DrawText(cv, sf, OnTextColor, i18n.T(ringStopText), ringStop.Min.X+(ringStop.Dx()-w)/2, base)
	return 0
}
