package device

import (
	"testing"
	"time"
)

// At night with Wake off the wake word model is not run on the microphone's frames (P5-R27); by
// day, at night with Wake on, and while a timer rings (the wake word stops it at night too) it is.
func TestWakeModelSleepsAtNightWhenOff(t *testing.T) {
	g := &wakeGate{allowed: nightSchedule(false).WakeAllowed}
	if run, changed := g.run(lateNight, false); run || !changed {
		t.Fatalf("night, wake off: run=%v changed=%v; want the model paused, and said so", run, changed)
	}
	if run, changed := g.run(lateNight.Add(20*time.Millisecond), false); run || changed {
		t.Fatalf("next frame: run=%v changed=%v; want still paused, nothing new to log", run, changed)
	}
	if run, _ := g.run(lateNight.Add(40*time.Millisecond), true); !run {
		t.Fatal("a timer rings at night: the model must run so the wake word can stop it")
	}

	on := &wakeGate{allowed: nightSchedule(true).WakeAllowed}
	if run, _ := on.run(lateNight, false); !run {
		t.Fatal("night with Wake on: the model must run")
	}
	always := &wakeGate{}
	if run, _ := always.run(lateNight, false); !run {
		t.Fatal("no schedule: the model must run")
	}
}

// The model resumes at the night's end, within wakeGateEvery.
func TestWakeModelResumesAtNightEnd(t *testing.T) {
	g := &wakeGate{allowed: nightSchedule(false).WakeAllowed}
	end := time.Date(2026, 12, 20, 6, 59, 59, 500_000_000, time.Local)
	if run, _ := g.run(end, false); run {
		t.Fatal("before 07:00: want paused")
	}
	morning := end.Add(wakeGateEvery)
	if run, changed := g.run(morning, false); !run || !changed {
		t.Fatalf("at 07:00: run=%v changed=%v; want the model back, and said so", run, changed)
	}
}

// The schedule is asked at most once per wakeGateEvery, not on every 20 ms frame.
func TestWakeGateAsksScheduleSparingly(t *testing.T) {
	asked := 0
	g := &wakeGate{allowed: func(time.Time) bool { asked++; return false }}
	for i := 0; i < 50; i++ { // one second of frames
		g.run(lateNight.Add(time.Duration(i)*20*time.Millisecond), false)
	}
	if asked != 1 {
		t.Fatalf("schedule asked %d times in a second of frames, want 1", asked)
	}
}
