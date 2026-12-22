package device

import (
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/led"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
)

type fakeClaim struct {
	p        led.Priority
	c        led.Content
	left     time.Duration
	released int
}

func (f *fakeClaim) Show(c led.Content)                     { f.c = c }
func (f *fakeClaim) ShowFor(c led.Content, d time.Duration) { f.c, f.left = c, d }
func (f *fakeClaim) Release()                               { f.released++ }

func TestLights(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	night := false
	var last *fakeClaim
	l := &lights{claim: func(p led.Priority) ringClaim { last = &fakeClaim{p: p}; return last },
		dim: func(time.Time) bool { return night }, now: func() time.Time { return now }}

	done := l.Show(display.NewVoice(display.VoiceListening))
	if last.p != led.PriorityTurn || last.c.Base != lightListening || last.left != 0 {
		t.Errorf("listening = %+v", last)
	}
	done()
	done()
	if last.released != 1 {
		t.Errorf("released %d times", last.released)
	}
	listening := last.c.Effect
	l.Show(display.NewVoice(display.VoiceThinking))
	if last.c.Effect == listening {
		t.Error("thinking looks like listening")
	}
	l.Show(display.NewRinging("Nudeln", nil))
	if last.p != led.PriorityAlarm {
		t.Errorf("ringing = %+v", last)
	}
	l.Show(display.NewVolume(10, now.Add(time.Second)))
	if last.p != led.PriorityNotice || last.left != time.Second || len(last.c.Frame) != led.Segments || last.c.Frame[0] == (led.Color{}) {
		t.Errorf("volume = %+v", last)
	}

	last = nil
	l.Show(display.NewVolume(5, now))
	l.Show(display.NewExchange("a", "b", now.Add(time.Second)))
	if last != nil {
		t.Errorf("an expired scene or one that needs a screen was lit: %+v", last)
	}

	night = true
	l.Show(display.NewVoice(display.VoiceListening))
	if last.c.Base.B >= lightListening.B/2 || last.c.Base.B == 0 {
		t.Errorf("night light = %+v", last.c.Base)
	}
}

// Every effect used exists by that name.
func TestLightEffectsExist(t *testing.T) {
	known := map[string]bool{}
	for _, n := range led.EffectNames() {
		known[n] = true
	}
	for _, n := range []string{led.EffectPulse, led.EffectComet} {
		if !known[n] {
			t.Errorf("no effect %q", n)
		}
	}
}
