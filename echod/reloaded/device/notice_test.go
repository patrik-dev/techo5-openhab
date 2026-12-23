package device

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

// noticeEnv is what a message reaches. A dismissal runs on a goroutine of its own, so everything is
// read and written under mu.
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
	n.say = func(r announce.Request) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.said = append(e.said, r)
		return nil
	}
	n.show = func(s display.Scene) func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.scenes = append(e.scenes, s)
		e.open++
		return func() { e.mu.Lock(); defer e.mu.Unlock(); e.open-- }
	}
	n.light = func(on bool) { e.mu.Lock(); defer e.mu.Unlock(); e.lit = on }
	n.night = func(time.Time) bool { e.mu.Lock(); defer e.mu.Unlock(); return e.night }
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

// now is what can be seen and what was said so far.
func (e *noticeEnv) now() (lit bool, open int, said []announce.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lit, e.open, slices.Clone(e.said)
}

// gone reports that the message is over, its light and its scene too.
func (e *noticeEnv) gone() bool {
	lit, open, _ := e.now()
	return e.Text() == "" && !lit && open == 0
}

func (e *noticeEnv) setFail(err error) { e.mu.Lock(); defer e.mu.Unlock(); e.fail = err }
func (e *noticeEnv) setNight(on bool)  { e.mu.Lock(); defer e.mu.Unlock(); e.night = on }

func (e *noticeEnv) tap(x, y int) {
	e.mu.Lock()
	s := e.scenes[0]
	e.mu.Unlock()
	s.Tap(image.Pt(x, y))
}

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
	if !e.gone() || e.ReadAny() {
		t.Fatal("nothing there yet")
	}
	e.set("Die Waschmaschine ist fertig")
	if lit, open, said := e.now(); !lit || open != 1 || len(said) != 0 || e.Text() == "" {
		t.Fatalf("lit %t open %d said %d", lit, open, len(said))
	}
	// The left button reads it; a second press does not queue it twice.
	e.tap(200, 380)
	again := e.ReadAny()
	_, _, said := e.now()
	if !again || len(said) != 1 || !said[0].Asked {
		t.Fatalf("%+v", said)
	}
	said[0].Done(false) // no speech: it stays
	if lit, _, _ := e.now(); e.count() != 0 || !lit {
		t.Error("gone without being heard")
	}
	e.ReadAny()
	_, _, said = e.now()
	said[1].Done(true)
	waitFor(t, func() bool { return e.count() == 1 && e.gone() })
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sent[0] != "Meldung=" {
		t.Errorf("%v", e.sent)
	}
}

func TestNoticeDismissAndFailure(t *testing.T) {
	e := newNoticeEnv(false)
	e.set("")
	e.set("Eins")
	e.setFail(errors.New("down"))
	err := e.Clear(context.Background())
	if lit, _, _ := e.now(); err == nil || e.Text() != "Eins" || !lit {
		t.Error("gone though the item was not emptied")
	}
	e.setFail(nil)
	e.tap(700, 380) // "Erledigt"
	waitFor(t, e.gone)
	if _, _, said := e.now(); len(said) != 0 {
		t.Error("read out")
	}
	// Another message that came while the old one was read stays.
	e.set("Zwei")
	if err := e.empty(context.Background(), "Eins"); err != nil || e.Text() != "Zwei" {
		t.Error("the new one was dismissed")
	}
	// Emptied by a rule, or on another device.
	e.set("UNDEF")
	if !e.gone() {
		t.Error("still shown")
	}
}

func TestNoticeSpeakNightAndStart(t *testing.T) {
	e := newNoticeEnv(true)
	e.set("War schon da")
	if lit, open, said := e.now(); len(said) != 0 || open != 0 || !lit {
		t.Error("a restart is no news")
	}
	e.set("Neu")
	if _, open, said := e.now(); len(said) != 1 || said[0].Asked || open != 1 {
		t.Errorf("%+v", said)
	}
	e.setNight(true)
	e.set("Nachts")
	if lit, open, said := e.now(); len(said) != 1 || open != 0 || lit {
		t.Errorf("at night: said %d open %d lit %t", len(said), open, lit)
	}
	e.setNight(false)
	e.relight()
	if lit, _, _ := e.now(); !lit {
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
