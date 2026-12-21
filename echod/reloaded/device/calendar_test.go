package device

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

func TestTimeTreeStatusMapping(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	synced := time.Date(2026, 12, 21, 9, 10, 0, 0, time.UTC)
	got := apiTimeTree(timetree.Status{Available: true, Connected: true, Calendars: 2, Synced: synced}, loc)
	want := api.TimeTree{Available: true, Connected: true, Calendars: 2, Synced: "2026-12-21T10:10:00+01:00"}
	if got == nil || *got != want {
		t.Fatalf("ok: got %+v, want %+v", got, want)
	}

	got = apiTimeTree(timetree.Status{Available: true, Error: timetree.ErrTextCredentials}, loc)
	want = api.TimeTree{Available: true, Error: timetree.ErrTextCredentials}
	if got == nil || *got != want {
		t.Fatalf("error: got %+v, want %+v", got, want)
	}

	if got := apiTimeTree(timetree.Status{}, loc); got == nil || *got != (api.TimeTree{}) {
		t.Fatalf("not set up: got %+v, want the zero TimeTree", got)
	}
}

// testTimeTree is a service whose client cannot reach anything (the guarded client refuses any
// host but timetreeapp.com), fed by a section that follows in.
func testTimeTree(t *testing.T, initial config.TimeTree, in <-chan config.Config) (*timetree.Service, *ttSection) {
	t.Helper()
	dir := t.TempDir()
	sec := newTTSection(initial)
	tt := timetree.New(timetree.Options{
		Config:      sec.Get,
		Changed:     sec.Changed(),
		Client:      timetree.NewClient(timetree.ClientOptions{BaseV1: "https://show.local/api/v1"}),
		SessionPath: filepath.Join(dir, "timetree-session.json"),
		CachePath:   filepath.Join(dir, "timetree-cache.json"),
		Now:         time.Now,
		Loc:         time.Local,
	})
	return tt, sec
}

func TestTimeTreeStatusNotSetUp(t *testing.T) {
	tt, _ := testTimeTree(t, config.TimeTree{}, nil)
	if got := timetreeStatus(tt)(); got == nil || *got != (api.TimeTree{}) {
		t.Fatalf("got %+v, want the zero TimeTree", got)
	}
}

func TestCalendarModelFollowsService(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := make(chan config.Config, 1)
	tt, sec := testTimeTree(t, config.TimeTree{}, in)
	go sec.follow(ctx, in)
	m := calendarModel(tt)
	if m.Changed != tt.Changed() {
		t.Fatal("the model's Changed is not the service's")
	}
	if m.Available() {
		t.Fatal("available while not set up")
	}
	if a := m.Agenda(time.Now(), 5); a.Next != nil || len(a.Running)+len(a.Later) != 0 {
		t.Fatalf("agenda while not set up: %+v", a)
	}
	done := make(chan struct{})
	go func() { _ = tt.Run(ctx); close(done) }()

	in <- config.Config{TimeTree: config.TimeTree{Enabled: true, Email: "someone@example.invalid", Password: "x"}}
	select {
	case <-m.Changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no signal after TimeTree was set up")
	}
	if !m.Available() {
		t.Fatal("not available after TimeTree was set up")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end with ctx")
	}
}

func TestTTSectionNewestWins(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := make(chan config.Config)
	sec := newTTSection(config.TimeTree{Email: "a@example.invalid"})
	go sec.follow(ctx, in)
	if got := sec.Get().Email; got != "a@example.invalid" {
		t.Fatalf("initial: %q", got)
	}
	in <- config.Config{TimeTree: config.TimeTree{Email: "b@example.invalid"}}
	in <- config.Config{TimeTree: config.TimeTree{Email: "c@example.invalid"}}
	// Both were taken (in is unbuffered) while nobody read the forwarded side: the follower did not
	// block on it, and the newest arrives (an older one may still be read first).
	deadline := time.After(5 * time.Second)
	for {
		select {
		case c := <-sec.Changed():
			if c.TimeTree.Email != "c@example.invalid" {
				continue
			}
		case <-deadline:
			t.Fatal("the newest was not forwarded")
		}
		break
	}
	// Get has it before the service hears of it.
	if got := sec.Get().Email; got != "c@example.invalid" {
		t.Fatalf("Get: %q", got)
	}
}
