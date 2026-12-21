package night

import (
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // Europe/Berlin on a host without a zone database

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

func cfg(from, to string) config.Night {
	return config.Night{Enabled: true, From: from, To: to, Screen: config.NightClock, Brightness: 8}
}

func at(h, m int) time.Time { return time.Date(2026, 12, 19, h, m, 0, 0, time.Local) }

func TestActiveOverMidnight(t *testing.T) {
	s := New(cfg("23:00", "07:00"))
	for _, c := range []struct {
		h, m int
		want bool
	}{{22, 59, false}, {23, 0, true}, {0, 0, true}, {3, 15, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}} {
		if got := s.Active(at(c.h, c.m)); got != c.want {
			t.Errorf("%02d:%02d: active=%v, want %v", c.h, c.m, got, c.want)
		}
	}
}

func TestActiveSameDay(t *testing.T) {
	s := New(cfg("13:00", "15:00"))
	for _, c := range []struct {
		h, m int
		want bool
	}{{12, 59, false}, {13, 0, true}, {14, 59, true}, {15, 0, false}, {23, 30, false}, {3, 0, false}} {
		if got := s.Active(at(c.h, c.m)); got != c.want {
			t.Errorf("%02d:%02d: active=%v, want %v", c.h, c.m, got, c.want)
		}
	}
}

func TestFromEqualsToNever(t *testing.T) {
	s := New(cfg("07:00", "07:00"))
	for h := range 24 {
		if s.Active(at(h, 0)) || s.Active(at(h, 30)) {
			t.Fatalf("active at %02d:xx with from == to", h)
		}
		if !s.WakeAllowed(at(h, 0)) {
			t.Fatalf("wake not allowed at %02d:00 with from == to", h)
		}
	}
}

func TestDisabledNever(t *testing.T) {
	c := cfg("23:00", "07:00")
	c.Enabled = false
	s := New(c)
	for h := range 24 {
		if s.Active(at(h, 15)) {
			t.Fatalf("active at %02d:15 while disabled", h)
		}
	}
}

// The schedule follows the wall clock on the days the clocks change: what counts is the local
// time shown, not hours since midnight.
func TestDSTDays(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Local
	time.Local = berlin
	defer func() { time.Local = old }()
	s := New(cfg("23:00", "07:00"))
	for _, c := range []struct {
		name string
		t    time.Time
		want bool
	}{
		// 29.03.2026: 02:00 CET becomes 03:00 CEST.
		{"28.03. 23:30", time.Date(2026, 3, 28, 23, 30, 0, 0, berlin), true},
		{"29.03. 23:30", time.Date(2026, 3, 29, 23, 30, 0, 0, berlin), true},
		{"29.03. 02:30 (none: 03:30)", time.Date(2026, 3, 29, 2, 30, 0, 0, berlin), true},
		{"29.03. 01:30 UTC = 03:30 CEST", time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC), true},
		{"29.03. 06:30", time.Date(2026, 3, 29, 6, 30, 0, 0, berlin), true},
		{"29.03. 05:00 UTC = 07:00 CEST", time.Date(2026, 3, 29, 5, 0, 0, 0, time.UTC), false},
		{"29.03. 06:30 UTC = 08:30 CEST", time.Date(2026, 3, 29, 6, 30, 0, 0, time.UTC), false},
		{"29.03. 21:30 UTC = 23:30 CEST", time.Date(2026, 3, 29, 21, 30, 0, 0, time.UTC), true},
		// 25.10.2026: 03:00 CEST becomes 02:00 CET, 02:30 comes twice.
		{"25.10. 23:30", time.Date(2026, 10, 25, 23, 30, 0, 0, berlin), true},
		{"25.10. 00:30 UTC = 02:30 CEST", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), true},
		{"25.10. 01:30 UTC = 02:30 CET", time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), true},
		{"25.10. 06:30", time.Date(2026, 10, 25, 6, 30, 0, 0, berlin), true},
		{"25.10. 05:30 UTC = 06:30 CET", time.Date(2026, 10, 25, 5, 30, 0, 0, time.UTC), true},
		{"25.10. 06:00 UTC = 07:00 CET", time.Date(2026, 10, 25, 6, 0, 0, 0, time.UTC), false},
		{"25.10. 21:30 UTC = 22:30 CET", time.Date(2026, 10, 25, 21, 30, 0, 0, time.UTC), false},
		{"25.10. 22:30 UTC = 23:30 CET", time.Date(2026, 10, 25, 22, 30, 0, 0, time.UTC), true},
	} {
		if got := s.Active(c.t); got != c.want {
			t.Errorf("%s: active=%v, want %v", c.name, got, c.want)
		}
	}
}

func TestSetTakesEffect(t *testing.T) {
	s := New(cfg("23:00", "07:00"))
	if s.Active(at(14, 0)) {
		t.Fatal("active at 14:00")
	}
	if !s.Active(at(23, 30)) || s.WakeAllowed(at(23, 30)) {
		t.Fatal("23:30: want active, wake not allowed")
	}
	c := cfg("13:00", "15:00")
	c.Screen, c.Brightness, c.Wake = config.NightDim, 20, true
	s.Set(c)
	if !s.Active(at(14, 0)) || s.Active(at(23, 30)) {
		t.Fatal("Set did not move the window")
	}
	if !s.WakeAllowed(at(14, 0)) {
		t.Fatal("wake not allowed at night with Wake")
	}
	if mode, level := s.Screen(); mode != config.NightDim || level != 20 {
		t.Fatalf("Screen = %q %d", mode, level)
	}
	c.Screen = config.NightOff
	s.Set(c)
	if mode, level := s.Screen(); mode != config.NightOff || level != 0 {
		t.Fatalf("Screen off = %q %d, want level 0", mode, level)
	}
}

func TestWakeAllowedByDay(t *testing.T) {
	s := New(cfg("23:00", "07:00"))
	if !s.WakeAllowed(at(12, 0)) {
		t.Fatal("wake not allowed by day")
	}
}

func TestBadTimesNeverActive(t *testing.T) {
	s := New(cfg("25:00", "07:00"))
	if s.Active(at(1, 0)) {
		t.Fatal("active with an invalid from")
	}
}

func TestConcurrentUse(t *testing.T) {
	s := New(cfg("23:00", "07:00"))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 200 {
				s.Set(cfg("22:00", "06:00"))
				s.Set(cfg("23:00", "07:00"))
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				s.Active(at(i, 0))
				s.WakeAllowed(at(i, 0))
				s.Screen()
			}
		}()
	}
	wg.Wait()
}
