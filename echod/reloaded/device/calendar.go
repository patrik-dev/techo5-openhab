package device

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// calendarModel is the calendar page's view of the TimeTree service. Its Changed is the service's,
// which also fires when TimeTree is switched on or off, so the page dot follows at once.
func calendarModel(s *timetree.Service) *display.CalendarModel {
	return &display.CalendarModel{Agenda: s.Agenda, Available: s.Available, Changed: s.Changed()}
}

// timetreeStatus is the TimeTree state for the settings page (api.Options.TimeTree).
func timetreeStatus(s *timetree.Service) func() *api.TimeTree {
	return func() *api.TimeTree { return apiTimeTree(s.Status(), time.Local) }
}

// apiTimeTree maps the service's status to the page's: not set up is the zero TimeTree, Synced is
// RFC 3339 in loc ("" before the first sync), Error the service's text unchanged (P9-R13).
func apiTimeTree(st timetree.Status, loc *time.Location) *api.TimeTree {
	if !st.Available {
		return &api.TimeTree{}
	}
	t := &api.TimeTree{Available: true, Connected: st.Connected, Calendars: st.Calendars, Error: st.Error}
	if !st.Synced.IsZero() {
		t.Synced = st.Synced.In(loc).Format(time.RFC3339)
	}
	return t
}

// ttSection holds the TimeTree section of the configuration for the service, so that its
// Available (asked by the display on every draw of the panel) reads an atomic value and never waits
// for the settings store's lock, which a save to flash holds. follow takes each change from the
// store, sets the section first and only then tells the service, so the service reads the new one.
type ttSection struct {
	cur atomic.Pointer[config.TimeTree]
	out chan config.Config
}

func newTTSection(initial config.TimeTree) *ttSection {
	s := &ttSection{out: make(chan config.Config, 1)}
	s.cur.Store(&initial)
	return s
}

// Get is the current TimeTree section (timetree.Options.Config).
func (s *ttSection) Get() config.TimeTree { return *s.cur.Load() }

// Changed gets a value after each change (timetree.Options.Changed); like the store's, it holds
// one value and the newest wins.
func (s *ttSection) Changed() <-chan config.Config { return s.out }

// follow passes the store's changes on until ctx ends or in is closed.
func (s *ttSection) follow(ctx context.Context, in <-chan config.Config) {
	for {
		select {
		case <-ctx.Done():
			return
		case c, ok := <-in:
			if !ok {
				return
			}
			tt := c.TimeTree
			s.cur.Store(&tt)
			select {
			case <-s.out:
			default:
			}
			s.out <- c
		}
	}
}
