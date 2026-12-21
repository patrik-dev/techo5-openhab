package display

import (
	"image"
	"image/color"
	"image/draw"
	"time"

	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// The night clock's colors: dim gray on black, so the room stays dark.
var (
	nightGround   = color.RGBA{A: 255}                             // #000000
	nightTimeText = color.NRGBA{R: 0x8a, G: 0x8a, B: 0x8a, A: 255} // #8a8a8a
	nightDateText = color.NRGBA{R: 0x5a, G: 0x5a, B: 0x5a, A: 255} // #5a5a5a
)

type nightClock struct {
	clock              func() time.Time
	timeFace, dateFace font.Face
}

// NewNightClock is the night picture (SetNightIdle): the time in Inter Regular 160 px #8a8a8a,
// centered with its baseline at y 280, and the German date in 28 px #5a5a5a at y 330, on black, in
// the local time zone. clock gives the time when Draw is called without one. It redraws once a
// minute; taps do nothing (the display does not hand it any).
func NewNightClock(clock func() time.Time) Scene {
	if clock == nil {
		clock = time.Now
	}
	return &nightClock{clock: clock}
}

func (*nightClock) Priority() Priority { return Idle }

func (*nightClock) Tap(image.Point) bool { return false }

func (s *nightClock) Draw(cv *image.RGBA, now time.Time) time.Duration {
	if s.timeFace == nil {
		s.timeFace = Face(false, 160)
		s.dateFace = Face(false, 28)
	}
	if now.IsZero() {
		now = s.clock()
	}
	now = now.In(time.Local)
	draw.Draw(cv, cv.Bounds(), image.NewUniform(nightGround), image.Point{}, draw.Src)
	drawCentered(cv, s.timeFace, nightTimeText, now.Format("15:04"), 280)
	drawCentered(cv, s.dateFace, nightDateText, germanDate(now), 330)
	return now.Truncate(time.Minute).Add(time.Minute).Sub(now)
}

// NightSchedule is the night mode's schedule as the display policy sees it (night.Schedule).
type NightSchedule interface {
	// Active reports whether it is night at t.
	Active(t time.Time) bool
	// Screen is the night screen's mode (config.NightClock, NightDim, NightOff) and level.
	Screen() (mode string, level int)
}

// NightPolicy is the light by the night schedule, with the day levels from levels (read on every
// call, so changed settings apply at once):
//   - by day DayLevel (P4-R16);
//   - at night, with only the idle picture on top and no touch for 30 s: the night level, and the
//     night picture unless the mode is NightDim (then the panel at that level);
//   - at night otherwise IdleBrightness, but Brightness for the camera;
//   - at night, with no touch for 30 s and anything but the camera on top: Wake, so the first
//     gesture only wakes the screen in every night mode, dim included (P5-R4, P5-R11). The camera is
//     lit at full brightness, so a tap on it (closing it) goes through.
func NightPolicy(n NightSchedule, levels func() config.Display) Policy {
	return func(now time.Time, top Priority, sinceTouch time.Duration) Light {
		cfg := levels()
		if !n.Active(now) {
			return Light{Level: DayLevel(cfg, top, sinceTouch)}
		}
		dark := sinceTouch >= touchBright
		switch {
		case top == Camera:
			return Light{Level: cfg.Brightness}
		case top == Idle && dark:
			mode, level := n.Screen()
			return Light{Level: level, Night: mode != config.NightDim, Wake: true}
		}
		return Light{Level: cfg.IdleBrightness, Wake: dark}
	}
}
