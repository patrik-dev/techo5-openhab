package display

import (
	"image"
	"time"
)

// Priority orders scenes: the highest one shown is the one on the screen (Spec 5.1).
type Priority int

const (
	Idle      Priority = iota // the idle picture (clock, or the control panel once set with SetIdle)
	Player                    // the music player, opened from the panel
	Indicator                 // the volume indicator: above panel and player, below everything else
	Banner                    // an announcement banner
	Voice                     // a running voice answer
	Camera                    // the doorbell's live picture
)

// Scene is something the screen can show.
//
// Draw paints the whole landscape canvas (960x480, RGBA) for now and says how long until it wants to
// be drawn again (0 or less: only when something changes). Tap gets a tap in canvas coordinates
// while the scene is on top; true closes the scene. Draw and Tap are only called from Display.Run.
type Scene interface {
	Priority() Priority
	Draw(cv *image.RGBA, now time.Time) (next time.Duration)
	Tap(p image.Point) bool
}

// FrameScene is a scene that shows video frames.
//
// Frame returns the newest frame not yet returned, and ok=false when there is none. A frame is
// panel-shaped, already turned for the panel: 480x960 (portrait), row after row of 4-byte pixels in
// the framebuffer's byte order. On the Show 5 that is ffmpeg's "bgra" (B,G,R,A per pixel; screen's
// PixFmt, internal/hardware/screen/frame.go), so a decoder fed with -pix_fmt bgra and a transpose to
// 480x960 produces it as is. It is shown with PresentFrame. While there is no frame, Draw's canvas is
// shown instead (a placeholder), with Present.
//
// To be drawn as often as frames come, a FrameScene may also implement Notifier; otherwise it is
// polled at the interval its Draw returns.
type FrameScene interface {
	Scene
	Frame() ([]byte, bool)
}

// Notifier is an optional interface: a scene that signals on Ready when it has something new to show
// is drawn right away rather than at the interval its Draw returned.
//
// Ready must be a channel with a buffer of 1, and the producer sends without blocking
// (select { case ready <- struct{}{}: default: }): the display may be busy or showing another scene,
// and a pending signal already says "something new" for every frame that arrives meanwhile.
type Notifier interface {
	Ready() <-chan struct{}
}

// notify sends on ch without blocking (ch has a buffer of one: a pending signal says it already).
func notify(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Gesturer is an optional interface: a scene that takes gestures other than taps (hold, release,
// sideways swipes) while it is on top. Taps still go to Scene.Tap. true closes the scene. Like Tap,
// Gesture is only called from Display.Run.
type Gesturer interface {
	Gesture(g Gesture) (close bool)
}

// Expirer is an optional interface: a scene that reports Expired is removed by the display, as if
// its close function had been called.
type Expirer interface {
	Expired(now time.Time) bool
}

// WakeTaker is an optional interface: a scene whose taps are never only waking the screen at night
// (Light.Wake). The ringing timer's "Stopp" must stop it with one tap, at night too (P5-R13); the
// camera needs none, as it is lit at full brightness at night. The method does nothing.
type WakeTaker interface {
	TakesWakeTap()
}

// Animator is an optional interface: a scene that slides between pictures of its own (the control
// panel's pages). Run calls Animate right before every Draw: ok says the canvas still holds what the
// scene drew last and it was shown on a lit screen (the scene stayed on top since, and the light is
// on, by day or after a touch, with neither the night picture nor Wake). Only then may Draw start or
// go on with an animation; otherwise it draws its final picture. Like Draw, Animate is only called
// from Display.Run.
type Animator interface {
	Animate(ok bool)
}
