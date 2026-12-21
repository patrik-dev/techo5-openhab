// Package night is the night mode's schedule: one daily window that darkens the screen, keeps the
// wake word from answering (unless allowed) and makes announcements banner only.
package night

import (
	"log/slog"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// Schedule says whether it is night. Safe for concurrent use; Set replaces the settings at once.
type Schedule struct {
	mu       sync.RWMutex
	cfg      config.Night
	on       bool // Enabled, both times valid and From != To
	from, to int  // minutes after midnight
}

// New returns a schedule for cfg (see Set).
func New(cfg config.Night) *Schedule {
	s := &Schedule{}
	s.Set(cfg)
	return s
}

// Set takes cfg as the schedule from now on. Times that are not "HH:MM" (config validates them) are
// logged and make it never night.
func (s *Schedule) Set(cfg config.Night) {
	from, ferr := minuteOfDay(cfg.From)
	to, terr := minuteOfDay(cfg.To)
	if cfg.Enabled && (ferr != nil || terr != nil) {
		slog.Error("night: times not HH:MM, no night", "from", cfg.From, "to", cfg.To)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	s.on = cfg.Enabled && ferr == nil && terr == nil && from != to
	s.from, s.to = from, to
}

func minuteOfDay(v string) (int, error) {
	t, err := time.Parse("15:04", v)
	if err != nil {
		return 0, err
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Active reports whether t is in the night window [From, To), judged by the local wall clock
// (time.Local), over midnight when From is later than To. Never when disabled or From == To.
func (s *Schedule) Active(t time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activeLocked(t)
}

func (s *Schedule) activeLocked(t time.Time) bool {
	if !s.on {
		return false
	}
	t = t.In(time.Local)
	m := t.Hour()*60 + t.Minute()
	if s.from < s.to {
		return m >= s.from && m < s.to
	}
	return m >= s.from || m < s.to
}

// WakeAllowed reports whether the wake word may start a round at t: by day always, at night only
// with Wake.
func (s *Schedule) WakeAllowed(t time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Wake || !s.activeLocked(t)
}

// Screen is the night screen: its mode (config.NightClock, NightDim or NightOff) and backlight
// level, 0 for NightOff.
func (s *Schedule) Screen() (mode string, level int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cfg.Screen == config.NightOff {
		return s.cfg.Screen, 0
	}
	return s.cfg.Screen, s.cfg.Brightness
}
