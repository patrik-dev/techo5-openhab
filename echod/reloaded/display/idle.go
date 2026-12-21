package display

import (
	"fmt"
	"image"
	"time"

	"golang.org/x/image/font"
)

// German names, independent of the device's locale.
var (
	weekdays = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	months   = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August",
		"September", "Oktober", "November", "Dezember"}
)

// germanDate is t's date as "Samstag, 19. Dezember", in t's own location.
func germanDate(t time.Time) string {
	return fmt.Sprintf("%s, %d. %s", weekdays[t.Weekday()], t.Day(), months[t.Month()-1])
}

type idle struct {
	timeFace, dateFace font.Face
}

// NewIdle is the idle clock (the idle picture while no control panel is set with SetIdle): the time
// large, the German date under it, on the glass background, in the device's local time zone. It redraws once a minute; taps do nothing.
func NewIdle() Scene { return &idle{} }

func (*idle) Priority() Priority { return Idle }

func (*idle) Tap(image.Point) bool { return false }

func (s *idle) Draw(cv *image.RGBA, now time.Time) time.Duration {
	if s.timeFace == nil {
		s.timeFace = Face(true, 180)
		s.dateFace = Face(false, 44)
	}
	now = now.In(time.Local)
	Background(cv)
	drawCentered(cv, s.timeFace, TextColor, now.Format("15:04"), 270)
	drawCentered(cv, s.dateFace, SubTextColor, germanDate(now), 360)
	return now.Truncate(time.Minute).Add(time.Minute).Sub(now)
}
