package device

import (
	"context"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/led"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// The ring's colors: listening and thinking as a voice assistant's lights usually are, orange where
// the device waits for its owner (a timer, the setup).
var (
	lightListening = led.Color{R: 0, G: 150, B: 255}
	lightThinking  = led.Color{R: 0, G: 90, B: 255}
	lightRinging   = led.Color{R: 255, G: 120, B: 0}
	lightBanner    = led.Color{R: 160, G: 60, B: 255}
	lightSetup     = led.Color{R: 255, G: 70, B: 0}
	lightNotice    = led.Color{R: 255, G: 140, B: 0}
)

// nightLight is how much of the light is left during the night.
const nightLight = 6

// ringClaim is a place on the ring (*led.Claim).
type ringClaim interface {
	Show(led.Content)
	ShowFor(led.Content, time.Duration)
	Release()
}

// lights shows scenes on the Dot's ring: what a screen would say in words, as a color and a motion.
type lights struct {
	claim func(led.Priority) ringClaim
	dim   func(time.Time) bool // the night; nil: never
	now   func() time.Time
}

func newLights(d *led.Driver, dim func(time.Time) bool) *lights {
	return &lights{claim: func(p led.Priority) ringClaim { return d.Claim(p) }, dim: dim, now: time.Now}
}

// Show puts s on the ring until the returned close or, for a scene with an end, until then. A scene
// that means nothing without a screen shows nothing.
func (l *lights) Show(s display.Scene) func() {
	cue := display.CueOf(s)
	p, c, ok := l.content(cue)
	if !ok {
		return func() {}
	}
	left := time.Duration(0)
	if !cue.Until.IsZero() {
		if left = cue.Until.Sub(l.now()); left <= 0 {
			return func() {}
		}
	}
	cl := l.claim(p)
	if left > 0 {
		cl.ShowFor(c, left)
	} else {
		cl.Show(c)
	}
	return sync.OnceFunc(cl.Release)
}

func (l *lights) content(cue display.Cue) (led.Priority, led.Content, bool) {
	switch cue.Kind {
	case display.CueListening:
		return led.PriorityTurn, led.Content{Effect: led.EffectPulse, Base: l.shade(lightListening)}, true
	case display.CueThinking:
		return led.PriorityTurn, led.Content{Effect: led.EffectComet, Base: l.shade(lightThinking)}, true
	case display.CueRinging:
		return led.PriorityAlarm, led.Content{Effect: led.EffectPulse, Base: l.shade(lightRinging)}, true
	case display.CueBanner:
		return led.PriorityBusy, led.Content{Effect: led.EffectPulse, Base: l.shade(lightBanner)}, true
	case display.CueVolume:
		f := led.Volume(float64(cue.Level) / music.MaxLevel)
		for i := range f {
			f[i] = l.shade(f[i])
		}
		return led.PriorityNotice, led.Content{Frame: f}, true
	}
	return 0, led.Content{}, false
}

// setup breathes orange under everything else: the device waits to be set up on its page.
func (l *lights) setup() {
	l.claim(led.PriorityBase).Show(led.Content{Effect: led.EffectPulse, Base: l.shade(lightSetup)})
}

// notice breathes orange under everything else while there is a message.
func (l *lights) notice() func(on bool) {
	var (
		mu sync.Mutex
		cl ringClaim
	)
	return func(on bool) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case on && cl == nil:
			cl = l.claim(led.PriorityBase)
			cl.Show(led.Content{Effect: led.EffectPulse, Base: lightNotice})
		case !on && cl != nil:
			cl.Release()
			cl = nil
		}
	}
}

// shade is c, darker during the night.
func (l *lights) shade(c led.Color) led.Color {
	if l.dim == nil || !l.dim(l.now()) {
		return c
	}
	return led.Color{R: c.R / nightLight, G: c.G / nightLight, B: c.B / nightLight}
}

// runRing drives the ring until ctx ends and leaves it dark.
func runRing(d *led.Driver) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := d.Start(ctx); err != nil {
			return err
		}
		defer func() { _ = d.Close() }()
		return d.Run(ctx)
	}
}
