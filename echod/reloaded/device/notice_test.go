package device

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

type noticeEnv struct {
	*notices
	mu     sync.Mutex
	sent   []string
	fail   error
	said   []announce.Request
	scenes []display.Scene
	open   int
	lit    bool
	night  bool
}

func newNoticeEnv(speak bool) *noticeEnv {
	e := &noticeEnv{}
	n := newNotices("Meldung", speak)
	n.house, n.screen = e, true
	n.say = func(r announce.Request) error { e.said = append(e.said, r); return nil }
	n.show = func(s display.Scene) func() {
		e.scenes = append(e.scenes, s)
		e.open++
		return func() { e.open-- }
	}
	n.light = func(on bool) { e.lit = on }
	n.night = func(time.Time) bool { return e.night }
	e.notices = n
	return e
}

func (e *noticeEnv) Send(_ context.Context, name, cmd string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, name+"="+cmd)
	return e.fail
}

func (e *noticeEnv) count() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.sent) }

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	for range 200 {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("not in time")
}

func TestNoticeText(t *testing.T) {
	for in, want := range map[string]string{"": "", "NULL": "", "UNDEF": "", " - ": "", " Fertig \n": "Fertig"} {
		if got := noticeText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := noticeText(strings.Repeat("ä", 600)); len([]rune(got)) != noticeMax+2 {
		t.Errorf("%d runes", len([]rune(got)))
	}
}

func TestNoticeUntilRead(t *testing.T) {
	e := newNoticeEnv(false)
	e.set("NULL")
	if e.lit || e.open != 0 || e.ReadAny() {
		t.Fatal("nothing there yet")
	}
	e.set("Die Waschmaschine ist fertig")
	if !e.lit || e.open != 1 || len(e.said) != 0 || e.Text() == "" {
		t.Fatalf("lit %t open %d said %d", e.lit, e.open, len(e.said))
	}
	// The left button reads it; a second press does not queue it twice.
	e.scenes[0].Tap(image.Pt(200, 380))
	if !e.ReadAny() || len(e.said) != 1 || !e.said[0].Asked {
		t.Fatalf("%+v", e.said)
	}
	e.said[0].Done(false) // no speech: it stays
	if e.count() != 0 || !e.lit {
		t.Error("gone without being heard")
	}
	e.ReadAny()
	e.said[1].Done(true)
	waitFor(t, func() bool { return e.count() == 1 && e.Text() == "" })
	if e.sent[0] != "Meldung=" || e.lit || e.open != 0 {
		t.Errorf("%v lit %t open %d", e.sent, e.lit, e.open)
	}
}

func TestNoticeDismissAndFailure(t *testing.T) {
	e := newNoticeEnv(false)
	e.set("")
	e.set("Eins")
	e.fail = errors.New("down")
	if e.Clear(context.Background()) == nil || e.Text() != "Eins" || !e.lit {
		t.Error("gone though the item was not emptied")
	}
	e.fail = nil
	e.scenes[0].Tap(image.Pt(700, 380)) // "Erledigt"
	waitFor(t, func() bool { return e.Text() == "" })
	if len(e.said) != 0 {
		t.Error("read out")
	}
	// Another message that came while the old one was read stays.
	e.set("Zwei")
	if err := e.empty(context.Background(), "Eins"); err != nil || e.Text() != "Zwei" {
		t.Error("the new one was dismissed")
	}
	// Emptied by a rule, or on another device.
	e.set("UNDEF")
	if e.lit || e.open != 0 {
		t.Error("still shown")
	}
}

func TestNoticeSpeakNightAndStart(t *testing.T) {
	e := newNoticeEnv(true)
	e.set("War schon da")
	if len(e.said) != 0 || e.open != 0 || !e.lit {
		t.Error("a restart is no news")
	}
	e.set("Neu")
	if len(e.said) != 1 || e.said[0].Asked || e.open != 1 {
		t.Errorf("%+v", e.said)
	}
	e.night = true
	e.set("Nachts")
	if len(e.said) != 1 || e.open != 0 || e.lit {
		t.Errorf("at night: said %d open %d lit %t", len(e.said), e.open, e.lit)
	}
	e.night = false
	e.relight()
	if !e.lit {
		t.Error("dark in the morning")
	}
}

// fakeItems is openHAB with one item that changes once.
type fakeItems struct{ ev chan openhab.StateEvent }

func (f fakeItems) Items(context.Context) ([]openhab.Item, error) {
	return []openhab.Item{{Name: "Meldung", State: "NULL"}}, nil
}

func (f fakeItems) Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
	opened()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-f.ev:
			fn(e)
		}
	}
}

func TestNoticeFollowsItem(t *testing.T) {
	e := newNoticeEnv(false)
	e.screen = false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := fakeItems{make(chan openhab.StateEvent)}
	go func() { _ = e.Run(ctx, src) }()
	waitFor(t, func() bool { e.notices.mu.Lock(); defer e.notices.mu.Unlock(); return e.known })
	src.ev <- openhab.StateEvent{Item: "Meldung", State: "Fenster offen"}
	waitFor(t, func() bool { return e.Text() == "Fenster offen" })
	src.ev <- openhab.StateEvent{Item: "Meldung", State: ""}
	waitFor(t, func() bool { return e.Text() == "" })
}
