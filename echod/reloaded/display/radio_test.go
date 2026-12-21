package display

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

// fakeRadio is a radio model whose answers the test sets and whose calls it reads from calls.
type fakeRadio struct {
	mu       sync.Mutex
	favs     []config.RadioStation
	recent   []config.RadioStation
	last     config.RadioStation
	hasLast  bool
	playing  config.RadioStation
	title    string
	on       bool
	saveErr  error
	logo     func(string) (image.Image, bool)
	opens    []bool
	calls    chan string
	changed  chan struct{}
	volLevel int
}

func newFakeRadio(favs ...config.RadioStation) *fakeRadio {
	return &fakeRadio{favs: favs, calls: make(chan string, 16), changed: make(chan struct{}, 1), volLevel: 3}
}

func station(name string) config.RadioStation {
	return config.RadioStation{Name: name, URL: "http://radio.example/" + strings.ReplaceAll(name, " ", "_")}
}

func stations(names ...string) []config.RadioStation {
	var out []config.RadioStation
	for _, n := range names {
		out = append(out, station(n))
	}
	return out
}

func (f *fakeRadio) set(fn func(f *fakeRadio)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

func (f *fakeRadio) model() *RadioModel {
	return &RadioModel{
		Favorites: func() []config.RadioStation {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]config.RadioStation(nil), f.favs...)
		},
		Recent: func() []config.RadioStation {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]config.RadioStation(nil), f.recent...)
		},
		Last: func() (config.RadioStation, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.last, f.hasLast
		},
		Playing: func() (config.RadioStation, string, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.playing, f.title, f.on
		},
		Play: func(_ context.Context, st config.RadioStation) error {
			f.calls <- "play " + st.Name
			return nil
		},
		Stop: func(context.Context) error { f.calls <- "stop"; return nil },
		Step: func(d int) int {
			f.calls <- fmt.Sprintf("step %+d", d)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.volLevel += d
			return f.volLevel
		},
		Save: func(slot int, was string, st config.RadioStation) error {
			f.calls <- fmt.Sprintf("save %d %q %s", slot, was, st.Name)
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.saveErr
		},
		Remove: func(slot int, was string) error {
			f.calls <- fmt.Sprintf("remove %d %q", slot, was)
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.saveErr
		},
		Logo: func(u string) (image.Image, bool) {
			f.mu.Lock()
			l := f.logo
			f.mu.Unlock()
			if l == nil {
				return nil, false
			}
			return l(u)
		},
		Changed: f.changed,
		OnOpen: func(open bool) {
			f.mu.Lock()
			f.opens = append(f.opens, open)
			f.mu.Unlock()
		},
	}
}

func (f *fakeRadio) opened() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.opens...)
}

func (f *fakeRadio) wait(t *testing.T) string {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("no radio call")
	}
	return ""
}

func (f *fakeRadio) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-f.calls:
		t.Fatalf("radio call %q, want none", c)
	case <-time.After(100 * time.Millisecond):
	}
}

type radioEnv struct {
	*homeEnv
	r *fakeRadio
}

// newRadioEnv is a panel with 20 tiles (three pages) and the radio model r, drawn once.
func newRadioEnv(t *testing.T, r *fakeRadio) *radioEnv {
	t.Helper()
	e := newHomeEnv(t, switchTiles(20), func(m *HomeModel) { m.Radio = r.model() })
	e.h.Draw(e.cv, e.clk.Now())
	return &radioEnv{e, r}
}

// open swipes to the right on page 1 and draws the view.
func (e *radioEnv) open(t *testing.T) {
	t.Helper()
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	if e.h.radio == nil {
		t.Fatal("radio view not open")
	}
	e.draw()
}

func (e *radioEnv) draw() time.Duration { return e.h.Draw(e.cv, e.clk.Now()) }

func (e *radioEnv) hold(p image.Point) { e.h.Gesture(Gesture{Kind: GestureHold, At: p}) }

// waitToast draws until the toast reads want.
func (e *radioEnv) waitToast(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		e.draw()
		if e.h.toast == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("toast %q, want %q", e.h.toast, want)
}

func TestRadioOpensOnlyFromFirstPage(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	e := newRadioEnv(t, r)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	if e.h.page != 1 {
		t.Fatal("no page 2")
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	if e.h.page != 0 || e.h.radio != nil {
		t.Fatalf("swipe right on page 2: page %d, radio %v", e.h.page+1, e.h.radio != nil)
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	if e.h.radio == nil {
		t.Fatal("swipe right on page 1 did not open the radio")
	}
	if got := r.opened(); len(got) != 1 || !got[0] {
		t.Fatalf("OnOpen calls %v, want [true]", got)
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeRight}) // already open: nothing new
	if got := r.opened(); len(got) != 1 {
		t.Fatalf("OnOpen calls %v", got)
	}

	// With a detail or settings sheet open a swipe does nothing.
	for _, open := range []func(h *home){
		func(h *home) { h.openSheetAt(center(h.geom.Tiles[0])) },
		func(h *home) { h.settings = &settingsState{} },
	} {
		f := newRadioEnv(t, newFakeRadio())
		open(f.h)
		f.h.Gesture(Gesture{Kind: GestureSwipeRight})
		if f.h.radio != nil || len(f.r.opened()) != 0 {
			t.Fatal("radio opened over a sheet")
		}
	}
	// OpenRadio from another goroutine: at the next draw, on page 1, sheets closed.
	g := newRadioEnv(t, newFakeRadio())
	g.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	g.h.openSheetAt(center(g.h.geom.Tiles[0]))
	done := make(chan struct{})
	go func() { g.h.OpenRadio(); close(done) }()
	<-done
	g.draw()
	if g.h.radio == nil || g.h.page != 0 || g.h.sheet != nil {
		t.Fatalf("after OpenRadio: radio %v, page %d, sheet %v", g.h.radio != nil, g.h.page+1, g.h.sheet != nil)
	}
	// Without a radio model OpenRadio does nothing.
	n := newHomeEnv(t, switchTiles(2), nil)
	n.h.OpenRadio()
	n.h.Draw(n.cv, n.clk.Now())
	if n.h.radio != nil {
		t.Fatal("radio view without a model")
	}
}

func TestRadioCloses(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	e := newRadioEnv(t, r)
	e.open(t)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	if e.h.radio != nil || e.h.page != 0 {
		t.Fatalf("swipe left: radio %v, page %d", e.h.radio != nil, e.h.page+1)
	}
	if got := r.opened(); len(got) != 2 || got[1] {
		t.Fatalf("OnOpen calls %v, want [true false]", got)
	}
	e.open(t)
	if next := e.draw(); next <= 0 || next > 60*time.Second {
		t.Fatalf("next draw in %v while open, want at most 60 s", next)
	}
	e.clk.add(59 * time.Second)
	e.draw()
	if e.h.radio == nil {
		t.Fatal("closed before 60 s")
	}
	e.clk.add(time.Second)
	e.draw()
	if e.h.radio != nil || e.h.page != 0 {
		t.Fatal("still open 60 s after the last touch")
	}
	if got := r.opened(); len(got) != 4 || got[3] {
		t.Fatalf("OnOpen calls %v", got)
	}
	// New tiles (openHAB down, every 30 s) leave the view alone (P8-PF4).
	e.open(t)
	e.hold(center(radioSlotRect(0)))
	e.h.SetTiles(switchTiles(3))
	e.draw()
	if e.h.radio == nil || e.h.radio.hold == nil {
		t.Fatal("SetTiles closed the radio view or its sheet")
	}
}

func TestRadioTapPlays(t *testing.T) {
	favs := stations("SWR3", "89.0 RTL", "DLF", "1LIVE", "Antenne", "FFH", "Bayern 3", "hr3")
	r := newFakeRadio(favs...)
	r.recent = stations("radioeins")
	e := newRadioEnv(t, r)
	e.open(t)
	if len(e.h.radio.slots) != RadioSlots {
		t.Fatalf("%d buttons, want 6", len(e.h.radio.slots))
	}
	e.h.Tap(center(radioSlotRect(1)))
	if got := r.wait(t); got != "play 89.0 RTL" {
		t.Fatalf("%s, want play 89.0 RTL", got)
	}
	e.h.Tap(center(radioChipRect(0)))
	if got := r.wait(t); got != "play radioeins" {
		t.Fatalf("%s, want play radioeins", got)
	}
	e.h.Tap(center(radioSlotRect(5)))
	if got := r.wait(t); got != "play FFH" {
		t.Fatalf("%s, want play FFH", got)
	}
	// Between the buttons nothing.
	e.h.Tap(image.Pt(radioSlotRect(0).Max.X+6, center(radioSlotRect(0)).Y))
	r.none(t)
}

func lit(cv *image.RGBA, p image.Point) bool {
	c := cv.RGBAAt(p.X, p.Y)
	return c.R > 200 && c.G > 200 && c.B > 200
}

func TestRadioHighlightsPlaying(t *testing.T) {
	favs := stations("SWR3", "DLF", "1LIVE")
	r := newFakeRadio(favs...)
	r.playing, r.on = favs[2], true
	e := newRadioEnv(t, r)
	e.open(t)
	at := func(i int) image.Point { s := radioSlotRect(i); return image.Pt(s.Min.X+6, s.Max.Y-6) }
	if !lit(e.cv, at(2)) {
		t.Errorf("button 3 (playing) not lit: %v", e.cv.RGBAAt(at(2).X, at(2).Y))
	}
	if lit(e.cv, at(0)) {
		t.Error("button 1 lit")
	}
}

func TestRadioRecentLeavesOutFavorites(t *testing.T) {
	favs := stations("SWR3", "DLF")
	r := newFakeRadio(favs...)
	r.recent = append(stations("A", "B"), favs[1], station("C"), favs[0])
	e := newRadioEnv(t, r)
	e.open(t)
	var got []string
	for _, c := range e.h.radio.chips {
		got = append(got, c.st.Name)
	}
	if strings.Join(got, ",") != "A,B,C" {
		t.Fatalf("chips %v, want A,B,C", got)
	}
	r.set(func(f *fakeRadio) { f.recent = stations("1", "2", "3", "4", "5", "6") })
	e.draw()
	if len(e.h.radio.chips) != RadioRecent {
		t.Fatalf("%d chips, want 4", len(e.h.radio.chips))
	}
}

func TestRadioHoldEmptySlotSavesPlaying(t *testing.T) {
	r := newFakeRadio(stations("SWR3", "DLF", "1LIVE")...)
	x := station("X")
	r.playing, r.on = x, true
	e := newRadioEnv(t, r)
	e.open(t)
	e.hold(center(radioSlotRect(4)))
	if got := r.wait(t); got != `save 3 "" X` {
		t.Fatalf("%s, want save 3 \"\" X", got)
	}
	e.waitToast(t, "Gespeichert")
	r.set(func(f *fakeRadio) { f.on = false })
	e.draw()
	e.hold(center(radioSlotRect(4)))
	r.none(t)
	e.waitToast(t, "Erst einen Sender spielen")
}

func TestRadioHoldOccupiedAsks(t *testing.T) {
	favs := stations("SWR3", "DLF")
	x := station("X")
	labels := func(e *radioEnv) string {
		if e.h.radio.hold == nil {
			return "<none>"
		}
		var l []string
		for _, row := range e.h.radio.hold.rows {
			l = append(l, row.label)
		}
		return strings.Join(l, "|")
	}
	for _, c := range []struct {
		name string
		set  func(f *fakeRadio)
		want string
	}{
		{"other playing", func(f *fakeRadio) { f.playing, f.on = x, true }, "Durch X ersetzen|Entfernen|Abbrechen"},
		{"nothing playing", func(f *fakeRadio) {}, "Entfernen|Abbrechen"},
		{"it plays", func(f *fakeRadio) { f.playing, f.on = favs[0], true }, "Entfernen|Abbrechen"},
		{"a favorite plays", func(f *fakeRadio) { f.playing, f.on = favs[1], true }, "Entfernen|Abbrechen"},
	} {
		r := newFakeRadio(favs...)
		r.set(c.set)
		e := newRadioEnv(t, r)
		e.open(t)
		e.hold(center(radioSlotRect(0)))
		r.none(t)
		if got := labels(e); got != c.want {
			t.Errorf("%s: sheet %q, want %q", c.name, got, c.want)
		}
		e.draw()
	}

	r := newFakeRadio(favs...)
	r.playing, r.on = x, true
	e := newRadioEnv(t, r)
	e.open(t)
	row := func(label string) image.Point {
		t.Helper()
		for _, rw := range e.h.radio.hold.rows {
			if rw.label == label {
				return center(rw.r)
			}
		}
		t.Fatalf("no row %q", label)
		return image.Point{}
	}
	e.hold(center(radioSlotRect(0)))
	e.draw()
	e.h.Tap(row("Durch X ersetzen"))
	if got := r.wait(t); got != `save 0 "`+favs[0].URL+`" X` {
		t.Fatalf("%s", got)
	}
	if e.h.radio.hold != nil {
		t.Fatal("sheet still open after replacing")
	}
	e.hold(center(radioSlotRect(0)))
	e.h.Tap(row("Entfernen"))
	if got := r.wait(t); got != `remove 0 "`+favs[0].URL+`"` {
		t.Fatalf("%s", got)
	}
	e.hold(center(radioSlotRect(0)))
	e.h.Tap(row("Abbrechen"))
	if e.h.radio.hold != nil {
		t.Fatal("sheet open after Abbrechen")
	}
	e.hold(center(radioSlotRect(0)))
	e.h.Tap(image.Pt(100, 100)) // beside the sheet
	if e.h.radio.hold != nil || e.h.radio == nil {
		t.Fatal("tap beside the sheet did not close only the sheet")
	}
	r.none(t)
	// While the sheet is open swipes do nothing; it closes after 20 s without a touch.
	e.hold(center(radioSlotRect(1)))
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	if e.h.radio == nil || e.h.radio.hold == nil {
		t.Fatal("swipe acted under the sheet")
	}
	if next := e.draw(); next > sheetIdleAfter {
		t.Fatalf("next draw in %v with the sheet open", next)
	}
	e.clk.add(sheetIdleAfter)
	e.draw()
	if e.h.radio == nil || e.h.radio.hold != nil {
		t.Fatal("sheet not closed after 20 s, or the view closed with it")
	}
	r.none(t)
}

func TestRadioHoldRecentSaves(t *testing.T) {
	r := newFakeRadio(stations("SWR3", "DLF")...)
	r.recent = stations("hr3")
	e := newRadioEnv(t, r)
	e.open(t)
	e.hold(center(radioChipRect(0)))
	if got := r.wait(t); got != `save 2 "" hr3` {
		t.Fatalf("%s", got)
	}
}

func TestRadioFavoriteButton(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	e := newRadioEnv(t, r)
	e.open(t)
	if e.h.radio.favButton {
		t.Fatal("favorite button with nothing playing")
	}
	r.set(func(f *fakeRadio) { f.playing, f.on = f.favs[0], true })
	e.draw()
	if e.h.radio.favButton {
		t.Fatal("favorite button for a favorite")
	}
	x := station("X")
	r.set(func(f *fakeRadio) { f.playing = x })
	before := image.NewRGBA(e.cv.Bounds())
	copy(before.Pix, e.cv.Pix)
	e.draw()
	if !e.h.radio.favButton || changedIn(before, e.cv, radioFavButton) == 0 {
		t.Fatal("no favorite button for a station that is none")
	}
	e.h.Tap(center(radioFavButton))
	if got := r.wait(t); got != `save 1 "" X` {
		t.Fatalf("%s", got)
	}
	e.waitToast(t, "Gespeichert")

	six := newFakeRadio(stations("1", "2", "3", "4", "5", "6")...)
	six.playing, six.on = x, true
	f := newRadioEnv(t, six)
	f.open(t)
	f.h.Tap(center(radioFavButton))
	if got := six.wait(t); got != `save 6 "" X` {
		t.Fatalf("%s", got)
	}
	f.waitToast(t, "Gespeichert – Platz 7, nur per Sprache")
}

func TestRadioDuplicateFavorites(t *testing.T) {
	a := station("SWR3")
	b := a
	b.Name = "SWR3 doppelt"
	r := newFakeRadio(a, station("DLF"), b)
	r.playing, r.on = a, true
	e := newRadioEnv(t, r)
	e.open(t)
	for _, i := range []int{0, 2} {
		s := radioSlotRect(i)
		if !lit(e.cv, image.Pt(s.Min.X+6, s.Max.Y-6)) {
			t.Errorf("button %d not lit", i+1)
		}
	}
	if e.h.radio.favButton {
		t.Error("favorite button for a favorite")
	}
	e.hold(center(radioSlotRect(4)))
	r.none(t)
	e.waitToast(t, "Schon Favorit")
}

func TestRadioCardIdle(t *testing.T) {
	r := newFakeRadio()
	r.last, r.hasLast = station("Y"), true
	e := newRadioEnv(t, r)
	e.open(t)
	e.h.Tap(center(radioPlay))
	if got := r.wait(t); got != "play Y" {
		t.Fatalf("%s", got)
	}

	n := newFakeRadio()
	f := newRadioEnv(t, n)
	f.open(t)
	empty := background()
	FillRound(empty, radioCard, radioCardRadius, GlassColor)
	if changedIn(empty, f.cv, image.Rect(radioCard.Min.X, radioPlay.Min.Y, radioCard.Max.X, radioCard.Max.Y)) != 0 {
		t.Error("buttons on the card without a station")
	}
	for _, p := range []image.Point{center(radioPlay), center(radioMinus), center(radioPlus), center(radioFavButton), center(radioLogoAt)} {
		f.h.Tap(p)
	}
	n.none(t)
	if !strings.Contains(radioHint, "Sag: „Alexa, spiele SWR3“") {
		t.Errorf("hint %q", radioHint)
	}
	if changedIn(empty, f.cv, image.Rect(radioCard.Min.X, radioNameBase-24, radioCard.Max.X, radioNameBase+40)) == 0 {
		t.Error("no hint on the card")
	}
}

func TestRadioCardControls(t *testing.T) {
	r := newFakeRadio()
	r.playing, r.on = station("SWR3"), true
	e := newRadioEnv(t, r)
	e.open(t)
	e.h.Tap(center(radioPlay))
	if got := r.wait(t); got != "stop" {
		t.Fatalf("%s", got)
	}
	e.h.Tap(center(radioMinus))
	if got := r.wait(t); got != "step -1" {
		t.Fatalf("%s", got)
	}
	e.waitToast(t, "Lautstärke 2")
	e.h.Tap(center(radioPlus))
	if got := r.wait(t); got != "step +1" {
		t.Fatalf("%s", got)
	}
}

func TestRadioSaveOutcomeToast(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("wrapped: %w", ErrRadioChanged), "Die Favoriten wurden inzwischen geändert"},
		{ErrRadioDuplicate, "Schon Favorit"},
		{errors.New("disk full"), "Nicht gespeichert"},
		{nil, "Gespeichert"},
	} {
		r := newFakeRadio(stations("SWR3")...)
		r.recent, r.saveErr = stations("hr3"), c.err
		e := newRadioEnv(t, r)
		e.open(t)
		e.hold(center(radioChipRect(0)))
		r.wait(t)
		e.waitToast(t, c.want)
	}
	r := newFakeRadio(stations("SWR3")...)
	e := newRadioEnv(t, r)
	e.open(t)
	e.hold(center(radioSlotRect(0)))
	e.h.Tap(center(e.h.radio.hold.rows[0].r)) // Entfernen
	r.wait(t)
	e.waitToast(t, "Entfernt")
	r.set(func(f *fakeRadio) { f.saveErr = ErrRadioChanged })
	e.hold(center(radioSlotRect(0)))
	e.h.Tap(center(e.h.radio.hold.rows[0].r))
	r.wait(t)
	e.waitToast(t, "Die Favoriten wurden inzwischen geändert")
}

func TestRadioHostileText(t *testing.T) {
	hostile := strings.Repeat("Ä\u202e\x07😀\n", 1000) // 5000 runes: bidi override, bell, emoji, line breaks
	one := image.NewRGBA(image.Rect(0, 0, 1, 1))
	one.Set(0, 0, color.White)
	render := func(name string, logo func(string) (image.Image, bool), hold bool) *image.RGBA {
		var favs []config.RadioStation
		for i := range 6 {
			favs = append(favs, config.RadioStation{Name: name, URL: fmt.Sprintf("http://radio.example/%d", i), Logo: "http://radio.example/logo.png"})
		}
		r := newFakeRadio(favs...)
		r.logo = logo
		r.playing = config.RadioStation{Name: name, URL: "http://radio.example/x", Logo: "http://radio.example/logo.png"}
		r.on, r.title = true, ""
		for i := range 4 {
			r.recent = append(r.recent, config.RadioStation{Name: name, URL: fmt.Sprintf("http://radio.example/r%d", i)})
		}
		e := newRadioEnv(t, r)
		e.open(t)
		if hold {
			e.hold(center(radioSlotRect(0)))
			e.draw()
		}
		return e.cv
	}
	for _, logo := range []func(string) (image.Image, bool){
		nil,
		func(string) (image.Image, bool) { return nil, true },
		func(string) (image.Image, bool) { return image.NewRGBA(image.Rectangle{}), true },
		func(string) (image.Image, bool) { return one, true },
	} {
		for _, hold := range []bool{false, true} {
			plain := render("", logo, hold)
			full := render(hostile, logo, hold)
			boxes := []image.Rectangle{radioCard, radioToast}
			for i := range RadioSlots {
				boxes = append(boxes, radioSlotRect(i))
			}
			for i := range RadioRecent {
				boxes = append(boxes, radioChipRect(i))
			}
			if hold {
				boxes = append(boxes, radioSheet)
			}
			for y := 0; y < canvasH; y++ {
				for x := 0; x < canvasW; x++ {
					p := image.Pt(x, y)
					in := false
					for _, b := range boxes {
						if p.In(b) {
							in = true
						}
					}
					if !in && full.RGBAAt(x, y) != plain.RGBAAt(x, y) {
						t.Fatalf("pixel (%d,%d) outside every box changed by hostile names (hold %v)", x, y, hold)
					}
				}
			}
		}
	}
}

func TestInitials(t *testing.T) {
	for in, want := range map[string]string{
		"SWR3": "SW", "89.0 RTL": "8R", "Deutschlandfunk": "DE", "  ": "?", "": "?", "ö3": "Ö3",
		"radio eins": "RE", "  hr3  ": "HR", "a\u00a0b": "AB", "\ufeffx": "X", "ßa": "SSA", "😀 Welle": "😀W",
	} {
		if got := initials(in); got != want {
			t.Errorf("initials(%q) = %q, want %q", in, got, want)
		}
	}
}

// A logo is scaled to the size drawn, its corners rounded, and kept: the model is asked once.
func TestRadioLogoKept(t *testing.T) {
	asked := 0
	red := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for i := range red.Pix {
		red.Pix[i] = 0xff
		if i%4 == 1 || i%4 == 2 {
			red.Pix[i] = 0
		}
	}
	r := newFakeRadio(config.RadioStation{Name: "SWR3", URL: "http://radio.example/swr3", Logo: "http://radio.example/l.png"})
	r.logo = func(string) (image.Image, bool) { asked++; return red, true }
	e := newRadioEnv(t, r)
	e.open(t)
	e.draw()
	if asked != 1 {
		t.Fatalf("logo asked %d times", asked)
	}
	lr := radioSlotRect(0)
	c := e.cv.RGBAAt(center(lr).X, lr.Min.Y+radioSlotLogoY+radioSlotLogo/2)
	if c.R < 200 || c.G > 60 {
		t.Fatalf("logo not drawn: %v", c)
	}
	if corner := e.cv.RGBAAt(center(lr).X-radioSlotLogo/2, lr.Min.Y+radioSlotLogoY); corner.R > 200 && corner.G < 60 {
		t.Fatal("logo corner not rounded")
	}
}

// With a long name only the name is cut on the replace row: the verb stays, and the row fits.
func TestRadioHoldReplaceKeepsVerb(t *testing.T) {
	favs := stations("SWR3")
	long := station("Deutschlandfunk Kultur – Das Feuilleton im Radio mit Musik und Gespräch")
	r := newFakeRadio(favs...)
	r.playing, r.on = long, true
	e := newRadioEnv(t, r)
	e.open(t)
	e.hold(center(radioSlotRect(0)))
	r.none(t)
	if e.h.radio.hold == nil || len(e.h.radio.hold.rows) != 3 {
		t.Fatal("no sheet with a replace row")
	}
	row := e.h.radio.hold.rows[0]
	if !strings.HasPrefix(row.label, "Durch Deutschland") || !strings.HasSuffix(row.label, "… ersetzen") {
		t.Errorf("label %q", row.label)
	}
	if w := fonts.MeasureString(Face(true, 20), row.label).Ceil(); w > row.r.Dx()-24 {
		t.Errorf("label %d px wide, row has %d", w, row.r.Dx()-24)
	}
	e.draw()
	e.h.Tap(center(row.r))
	if got := r.wait(t); got != `save 0 "`+favs[0].URL+`" `+long.Name {
		t.Fatalf("%s", got)
	}
}

// Running timers count down in the radio view's head as they do on the tile pages (the same pills),
// between the title and the clock, and the view is drawn again as their seconds change.
func TestRadioShowsTimers(t *testing.T) {
	var timers []timer.Timer
	r := newFakeRadio(stations("SWR3")...)
	e := &radioEnv{newHomeEnv(t, switchTiles(20), func(m *HomeModel) {
		m.Radio = r.model()
		m.Timers = func() []timer.Timer { return timers }
	}), r}
	e.draw()
	e.open(t)
	now := e.clk.Now()
	if next := e.draw(); next <= time.Second {
		t.Fatalf("no timer: next draw in %v", next)
	}
	without := image.NewRGBA(e.cv.Bounds())
	copy(without.Pix, e.cv.Pix)
	clockX := radioRight - fonts.MeasureString(Face(false, 22), now.Format("15:04")).Ceil()
	titleX := radioLeft + fonts.MeasureString(Face(true, 24), radioTitle).Ceil()

	all := []timer.Timer{
		{Name: "Nudeln", Ends: now.Add(4*time.Minute + 59*time.Second + 300*time.Millisecond)},
		{Name: "Tee", Ends: now.Add(3 * time.Minute)},
		{Name: "Wäsche", Ends: now.Add(time.Hour + 2*time.Minute)},
		{Name: "Vierter", Ends: now.Add(2 * time.Hour)},
	}
	pf := Face(true, 18)
	for _, n := range []int{1, maxTimerPills, len(all)} {
		timers = all[:n]
		if next := e.draw(); next <= 0 || next > time.Second {
			t.Errorf("%d timers: next draw in %v, want at most 1 s", n, next)
		}
		shown := min(n, maxTimerPills)
		rects := radioTimerRects(shown, titleX, clockX)
		if len(rects) != shown {
			t.Fatalf("%d timers: %d pills", n, len(rects))
		}
		want := image.NewRGBA(e.cv.Bounds())
		Background(want)
		for i, pr := range rects {
			if pr.Min.X <= titleX || pr.Max.X >= clockX || pr.Min.Y < 0 || pr.Max.Y > radioCard.Min.Y || pr.Dy() != timerPillH {
				t.Errorf("%d timers: pill %d at %v not in the head between title and clock", n, i, pr)
			}
			if i > 0 && pr.Min.X <= rects[i-1].Max.X {
				t.Errorf("%d timers: pills %d and %d overlap", n, i-1, i)
			}
			if shown == 1 && pr.Dx() != sidebarRight-homeMargin {
				t.Errorf("a single pill %d wide, want the sidebar's %d", pr.Dx(), sidebarRight-homeMargin)
			}
			text := timerText(all[i], now)
			if w := fonts.MeasureString(pf, text).Ceil(); w > pr.Dx()-pr.Dy()-pr.Dy()/8-pr.Dy()/2 {
				t.Errorf("%d timers: %q does not fit its pill (%d px)", n, text, pr.Dx())
			}
			Pill(want, pr, "timer-outline", text, pf)
			if same(e.cv, without, pr) || !same(e.cv, want, pr) {
				t.Errorf("%d timers: pill %d not drawn as on the tile pages", n, i)
			}
		}
	}
}

// same says whether a and b have the same pixels in r.
func same(a, b *image.RGBA, r image.Rectangle) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}

// The hold sheet is laid out for the rows it has: without the replace row it is shorter (no gap
// above "Entfernen"), the title as far from the first row as with three, centred where the sheet with
// three rows is; a tap on each drawn row does what it says, and a tap above it closes it.
func TestRadioHoldSheetFitsRows(t *testing.T) {
	favs := stations("SWR3", "DLF")
	for _, c := range []struct {
		name string
		set  func(f *fakeRadio)
		rows int
	}{
		{"other playing", func(f *fakeRadio) { f.playing, f.on = station("X"), true }, 3},
		{"nothing playing", func(f *fakeRadio) {}, 2},
		{"a favorite plays", func(f *fakeRadio) { f.playing, f.on = favs[1], true }, 2},
	} {
		r := newFakeRadio(favs...)
		r.set(c.set)
		e := newRadioEnv(t, r)
		e.open(t)
		e.hold(center(radioSlotRect(0)))
		hs := e.h.radio.hold
		if hs == nil || len(hs.rows) != c.rows {
			t.Fatalf("%s: sheet %v, want %d rows", c.name, hs, c.rows)
		}
		sh := hs.sheet
		if c.rows == 3 && sh != radioSheet {
			t.Errorf("%s: sheet %v, want %v", c.name, sh, radioSheet)
		}
		if sh.Min.X != radioSheet.Min.X || sh.Max.X != radioSheet.Max.X {
			t.Errorf("%s: sheet %v not as wide as %v", c.name, sh, radioSheet)
		}
		if mid, want := (sh.Min.Y+sh.Max.Y)/2, (radioSheet.Min.Y+radioSheet.Max.Y)/2; mid-want > 1 || want-mid > 1 {
			t.Errorf("%s: sheet centred on y %d, want %d", c.name, mid, want)
		}
		if got := hs.rows[0].r.Min.Y - sh.Min.Y; got != 72 {
			t.Errorf("%s: first row %d below the sheet's top, want 72 (as with three rows)", c.name, got)
		}
		for k, row := range hs.rows {
			if !row.r.In(sh) || row.r.Dy() != radioRowH {
				t.Errorf("%s: row %d %v not in the sheet %v", c.name, k, row.r, sh)
			}
			if k > 0 && row.r.Min.Y-hs.rows[k-1].r.Max.Y != radioRowGap {
				t.Errorf("%s: rows %d and %d %d apart", c.name, k-1, k, row.r.Min.Y-hs.rows[k-1].r.Max.Y)
			}
		}
		if got := sh.Max.Y - hs.rows[len(hs.rows)-1].r.Max.Y; got != 16 {
			t.Errorf("%s: last row %d above the sheet's bottom, want 16", c.name, got)
		}
		e.draw()
		// Drawn where it is: glass just inside the sheet's top, the shade just above it.
		x := sh.Min.X + 60
		if in, out := e.cv.RGBAAt(x, sh.Min.Y+4), e.cv.RGBAAt(x, sh.Min.Y-4); in.R <= out.R+20 {
			t.Errorf("%s: sheet not drawn at %v (inside %v, above %v)", c.name, sh, in, out)
		}
		r.none(t)

		// A tap on each drawn row.
		rows := append([]radioRow(nil), hs.rows...)
		for _, row := range rows {
			if e.h.radio.hold == nil {
				e.hold(center(radioSlotRect(0)))
				e.draw()
			}
			e.h.Tap(center(row.r))
			switch row.act {
			case radioReplace:
				if got := r.wait(t); !strings.HasPrefix(got, "save 0 ") {
					t.Errorf("%s: %q tapped: %s", c.name, row.label, got)
				}
			case radioRemove:
				if got := r.wait(t); got != `remove 0 "`+favs[0].URL+`"` {
					t.Errorf("%s: %q tapped: %s", c.name, row.label, got)
				}
			case radioCancel:
				r.none(t)
			}
			if e.h.radio.hold != nil {
				t.Errorf("%s: sheet open after %q", c.name, row.label)
			}
		}
		if c.rows == 2 {
			// The top of the sheet with three rows is beside this shorter one.
			e.hold(center(radioSlotRect(0)))
			e.draw()
			e.h.Tap(image.Pt(center(radioSheet).X, radioSheet.Min.Y+10))
			if e.h.radio.hold != nil {
				t.Errorf("%s: a tap above the sheet kept it open", c.name)
			}
			r.none(t)
		}
	}
}
