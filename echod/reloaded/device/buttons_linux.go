//go:build linux

package device

import (
	"context"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/buttons"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// The buttons part is started again after an input node failed, with a pause from buttonsRetry
// doubling up to buttonsRetryMax (TECHO5's supervisor: 1 s to 30 s).
const (
	buttonsRetry    = time.Second
	buttonsRetryMax = 30 * time.Second
)

// deviceButtons reads the device's buttons with TECHO5's reader (internal/hardware/buttons) and hands
// the volume buttons' taps and repeats to v and the action button (the Dot's; the Show has none): a
// tap to action, a hold to hold. The mute button is not claimed: its latch cuts the
// microphones in hardware on this board. It returns the part that reads the buttons.
func deviceButtons(v *volumeKeys, action, hold func()) part {
	c := buttons.Get()
	keepFrom(&c.Events, func(e buttons.Event) bool { return e.Name == buttons.VolumeUp || e.Name == buttons.VolumeDown })
	c.Events.Listen(func(e buttons.Event) {
		if e.Name == buttons.Action {
			switch e.Kind {
			case buttons.Tap:
				safego.Run("action button", action)
			case buttons.Hold:
				safego.Run("action button held", hold)
			}
			return
		}
		p, ok := volPressOf(c, e)
		if !ok {
			return
		}
		// A panic must not end the reader: the buttons would be dead until a restart.
		safego.Run("volume button", func() { v.handle(p) })
	})
	return soft("buttons", func(ctx context.Context) error {
		return retryPart(ctx, "buttons", func(ctx context.Context) error {
			if err := c.Start(ctx); err != nil {
				return err
			}
			defer c.Close()
			return c.Run(ctx)
		}, buttonsRetry, buttonsRetryMax)
	})
}

// volPressOf translates a button event into a volume press: the tap and the repeats of a volume
// button (a hold is reported beside the repeats and is not a step of its own).
func volPressOf(c *buttons.Controller, e buttons.Event) (volPress, bool) {
	var key volKey
	switch e.Name {
	case buttons.VolumeUp:
		key = volUp
	case buttons.VolumeDown:
		key = volDown
	default:
		return volPress{}, false
	}
	if e.Kind != buttons.Tap && e.Kind != buttons.Repeat {
		return volPress{}, false
	}
	// Pressed still reads down while the tap's listeners run, and up once the release was read, so a
	// repeat that slips out after the release is seen as one.
	isDown, at := c.Pressed(e.Name)
	up, _ := c.Pressed(buttons.VolumeUp)
	down, _ := c.Pressed(buttons.VolumeDown)
	return volPress{key: key, repeat: e.Kind == buttons.Repeat, both: up && down, down: isDown, at: at}, true
}
