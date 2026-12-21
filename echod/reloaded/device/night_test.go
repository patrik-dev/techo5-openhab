package device

import (
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/night"
)

// half past eleven at night, by the local clock
var lateNight = time.Date(2026, 12, 19, 23, 30, 0, 0, time.Local)

func nightSchedule(wake bool) *night.Schedule {
	return night.New(config.Night{Enabled: true, From: "23:00", To: "07:00", Screen: config.NightClock, Brightness: 8, Wake: wake})
}

// At night without Wake the wake word starts nothing: no capture, no chime, no duck, no round.
func TestWakeIgnoredAtNight(t *testing.T) {
	d := &duckLog{}
	f := newFloor(&fakeRunner{}, nil, d.duck)
	do := f.wakeAt(false, nightSchedule(false).WakeAllowed(lateNight))
	if do.listen || do.drain || do.stopRing || !do.night {
		t.Fatalf("at night: %+v, want ignored for the night", do)
	}
	if !f.Idle() {
		t.Fatal("a voice round started at night")
	}
	if d.got() != "" {
		t.Fatalf("music ducked at night: %q", d.got())
	}
	// By day the same schedule lets it through.
	noon := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	if do := f.wakeAt(false, nightSchedule(false).WakeAllowed(noon)); !do.listen || do.night {
		t.Fatalf("by day: %+v", do)
	}
}

// A ringing timer is stopped by the wake word at night too, and nothing else happens.
func TestWakeStopsRingAtNight(t *testing.T) {
	f := newFloor(&fakeRunner{}, nil, nil)
	do := f.wakeAt(true, nightSchedule(false).WakeAllowed(lateNight))
	if !do.stopRing || do.listen || do.night {
		t.Fatalf("ring at night: %+v, want the ring stopped", do)
	}
	if !do.drain {
		t.Fatal("ring's queued sound not dropped")
	}
}

func TestWakeAtNightWhenAllowed(t *testing.T) {
	f := newFloor(&fakeRunner{}, nil, nil)
	do := f.wakeAt(false, nightSchedule(true).WakeAllowed(lateNight))
	if !do.listen || !do.drain || do.night {
		t.Fatalf("at night with Wake: %+v, want a round", do)
	}
}
