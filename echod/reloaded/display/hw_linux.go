//go:build linux && !dot

package display

import (
	"context"
	"errors"
	"image"
	"log/slog"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/screen"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/touch"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// Screen is the Echo Show's framebuffer and touch panel, as Hardware.
type Screen struct {
	dev      *screen.Device
	ts       *touch.Screen // nil when the touch panel failed to open
	touchErr error
	gestures chan Gesture // also fed by InjectGestures, so there even without touch
	unlisten func()
}

// touchKinds maps the touch panel's gestures to the display's; others (drags, vertical swipes) are
// not passed on.
var touchKinds = map[touch.Kind]GestureKind{
	touch.Tap:        GestureTap,
	touch.Hold:       GestureHold,
	touch.Release:    GestureRelease,
	touch.SwipeLeft:  GestureSwipeLeft,
	touch.SwipeRight: GestureSwipeRight,
}

var _ Hardware = (*Screen)(nil)

// Open opens the framebuffer and the touch panel. A framebuffer that fails to open is an error, with
// nothing left open. A touch panel that fails does not cost the screen: Open returns the Screen,
// which then shows scenes without touch, and TouchErr says why. Holds are reported (a finger that
// stays put is a Hold, then a Release, not a tap). Run RunTouch for gestures; Close when done.
func Open(ctx context.Context) (*Screen, error) {
	dev, err := screen.Open()
	if err != nil {
		return nil, err
	}
	gestures := make(chan Gesture, 8)
	ts := touch.Get()
	if err := ts.Start(ctx); err != nil {
		return &Screen{dev: dev, touchErr: err, gestures: gestures}, nil
	}
	ts.SetHolds(true)
	s := &Screen{dev: dev, ts: ts, gestures: gestures}
	s.unlisten = ts.Gestures.Listen(func(g touch.Gesture) {
		k, ok := touchKinds[g.Kind]
		if !ok {
			return
		}
		select { // the reader must not block: a gesture the display has no room for is dropped
		case s.gestures <- Gesture{Kind: k, At: image.Pt(g.X, g.Y)}:
		default:
		}
	})
	return s, nil
}

// TouchErr is why the touch panel could not be opened, or nil when it is open.
func (s *Screen) TouchErr() error { return s.touchErr }

// RunTouch reads the touch panel until ctx ends, and gestures written to GesturePath (InjectGestures).
// Without a touch panel it logs that once and waits for ctx, so it is never the part that stops the
// daemon.
func (s *Screen) RunTouch(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	injected := make(chan struct{})
	safego.Go("gesture inject", func() { defer close(injected); InjectGestures(ctx, GesturePath, s.gestures) })
	defer func() { cancel(); <-injected }()
	if s.ts == nil {
		slog.Warn("display: no touch panel, touches are ignored", "err", s.touchErr)
		<-ctx.Done()
		return nil
	}
	return s.ts.Run(ctx)
}

// Close stops listening and closes the touch panel and the framebuffer; the last picture stays on
// the panel. Safe on a Screen without touch and on a nil Screen.
func (s *Screen) Close() error {
	if s == nil {
		return nil
	}
	if s.unlisten != nil {
		s.unlisten()
	}
	var errTouch error
	if s.ts != nil {
		errTouch = s.ts.Close()
	}
	var errDev error
	if s.dev != nil {
		errDev = s.dev.Close()
	}
	return errors.Join(errTouch, errDev)
}

// PixFmt is ffmpeg's name for the framebuffer's byte order, which frames for PresentFrame must have
// ("bgra" on the Show 5).
func (s *Screen) PixFmt() string { return s.dev.PixFmt() }

func (s *Screen) Canvas() *image.RGBA { return s.dev.Canvas() }
func (s *Screen) Present() error      { return s.dev.Present() }
func (s *Screen) PresentFrame(frame []byte, over image.Rectangle) error {
	return s.dev.PresentFrame(frame, over)
}
func (s *Screen) Settle() error                { return s.dev.Settle() }
func (s *Screen) SetBacklight(level int) error { return screen.SetBacklight(level) }
func (s *Screen) Gestures() <-chan Gesture     { return s.gestures }
