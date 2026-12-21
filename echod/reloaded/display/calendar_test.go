package display

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// berlin is the zone of the text tests (the device's); Draw itself works on time.Local.
func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// calNow is Monday, 21 December 2026, 14:30 in loc.
func calNow(loc *time.Location) time.Time { return time.Date(2026, 12, 21, 14, 30, 0, 0, loc) }

func day(loc *time.Location, m time.Month, d int) time.Time {
	y := 2026
	if m == time.January {
		y = 2027
	}
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func at(loc *time.Location, m time.Month, d, hh, mm int) time.Time {
	return day(loc, m, d).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

func TestRelText(t *testing.T) {
	loc := berlin(t)
	now := calNow(loc)
	for _, c := range []struct {
		start  time.Time
		allDay bool
		want   string
	}{
		{now.Add(30 * time.Second), false, "jetzt"},
		{now.Add(25 * time.Minute), false, "in 25 Min."},
		{now.Add(3 * time.Hour), false, "in 3 Std."},
		{now.Add(2*time.Hour + 40*time.Minute), false, "in 3 Std."},
		{now.Add(time.Hour + 10*time.Minute), false, "in 1 Std."},
		{at(loc, 12, 22, 8, 15), false, "morgen"},
		{day(loc, 12, 22), true, "morgen"},
		{at(loc, 12, 23, 9, 0), false, "übermorgen"},
		{day(loc, 12, 23), true, "übermorgen"},
		{day(loc, 12, 26), true, "in 5 Tagen"},
		{at(loc, 12, 26, 10, 0), false, "in 5 Tagen"},
		{now.AddDate(0, 0, 20), false, "in 2 Wochen"},
		{now.AddDate(0, 0, 70), false, "in 2 Monaten"},
	} {
		if got := relText(c.start, now, c.allDay); got != c.want {
			t.Errorf("relText(%v, all day %v) = %q, want %q", c.start, c.allDay, got, c.want)
		}
	}
}

func TestWhenText(t *testing.T) {
	loc := berlin(t)
	now := calNow(loc)
	for _, c := range []struct {
		o    timetree.Occurrence
		want string
	}{
		{timetree.Occurrence{Start: at(loc, 12, 21, 17, 30), End: at(loc, 12, 21, 19, 30)}, "Heute, 17:30"},
		{timetree.Occurrence{Start: day(loc, 12, 22), End: day(loc, 12, 23), AllDay: true}, "Morgen, ganztägig"},
		{timetree.Occurrence{Start: at(loc, 12, 23, 9, 0), End: at(loc, 12, 23, 10, 0)}, "Mi, 23.12., 09:00"},
		{timetree.Occurrence{Start: day(loc, 12, 23), End: day(loc, 12, 31), AllDay: true}, "Mi, 23.12. – Mi, 30.12."},
		{timetree.Occurrence{Start: at(loc, 12, 23, 9, 0), End: at(loc, 12, 25, 18, 0)}, "Mi, 23.12., 09:00 – Fr, 25.12."},
	} {
		if got := whenText(c.o, now); got != c.want {
			t.Errorf("whenText(%v – %v) = %q, want %q", c.o.Start, c.o.End, got, c.want)
		}
	}
}

func TestListTimeText(t *testing.T) {
	loc := berlin(t)
	now := calNow(loc)
	for _, c := range []struct {
		o       timetree.Occurrence
		running bool
		want    string
	}{
		{timetree.Occurrence{Start: at(loc, 12, 21, 14, 0), End: at(loc, 12, 21, 18, 0)}, true, "läuft bis 18:00"},
		{timetree.Occurrence{Start: day(loc, 12, 21), End: day(loc, 12, 22), AllDay: true}, true, "heute"},
		{timetree.Occurrence{Start: day(loc, 12, 18), End: day(loc, 12, 26), AllDay: true}, true, "läuft bis Fr"},
		{timetree.Occurrence{Start: day(loc, 12, 20), End: day(loc, 12, 23), AllDay: true}, true, "läuft bis morgen"},
		{timetree.Occurrence{Start: day(loc, 12, 20), End: day(loc, 1, 9), AllDay: true}, true, "läuft bis 08.01."},
		{timetree.Occurrence{Start: at(loc, 12, 21, 19, 0), End: at(loc, 12, 21, 20, 0)}, false, "Heute 19:00"},
		{timetree.Occurrence{Start: day(loc, 12, 22), End: day(loc, 12, 23), AllDay: true}, false, "Morgen"},
		{timetree.Occurrence{Start: at(loc, 12, 22, 8, 15), End: at(loc, 12, 22, 9, 0)}, false, "Morgen 08:15"},
		{timetree.Occurrence{Start: at(loc, 1, 8, 10, 0), End: at(loc, 1, 8, 11, 0)}, false, "Fr 08.01. 10:00"},
		{timetree.Occurrence{Start: day(loc, 12, 23), End: day(loc, 12, 31), AllDay: true}, false, "Mi 23. – 30.12."},
	} {
		if got := listTimeText(c.o, now, c.running); got != c.want {
			t.Errorf("listTimeText(%v – %v, running %v) = %q, want %q", c.o.Start, c.o.End, c.running, got, c.want)
		}
	}
}

// fakeCal is a calendar model whose agenda and availability the test sets.
type fakeCal struct {
	mu        sync.Mutex
	agenda    timetree.Agenda
	available bool
	asked     []int // n of every Agenda call
	changed   chan struct{}
}

func newFakeCal(a timetree.Agenda) *fakeCal {
	return &fakeCal{agenda: a, available: true, changed: make(chan struct{}, 1)}
}

func (f *fakeCal) model() *CalendarModel {
	return &CalendarModel{
		Agenda: func(_ time.Time, n int) timetree.Agenda {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.asked = append(f.asked, n)
			return f.agenda
		},
		Available: func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.available },
		Changed:   f.changed,
	}
}

func (f *fakeCal) set(fn func(f *fakeCal)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

func (f *fakeCal) calls() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.asked...)
}

// newCalEnv is a panel with n tiles and the calendar model c (nil: none), on Monday 21.12. 14:30,
// drawn once.
func newCalEnv(t *testing.T, n int, c *fakeCal) *homeEnv {
	t.Helper()
	e := newHomeEnv(t, switchTiles(n), func(m *HomeModel) {
		if c != nil {
			m.Calendar = c.model()
		}
	})
	e.clk.t = calNow(time.Local)
	e.h.Draw(e.cv, e.clk.Now())
	return e
}

func swipe(e *homeEnv, k GestureKind) {
	e.h.Gesture(Gesture{Kind: k})
	e.h.Draw(e.cv, e.clk.Now())
}

// testAgenda is the agenda of the design (like timetree's TestAgenda): next the birthday party at
// 17:30, running a holiday and a day, then the evening, a birthday, the garage and the doctor.
func testAgenda() timetree.Agenda {
	loc := time.Local
	next := timetree.Occurrence{Title: "Geburtstag Anna", Start: at(loc, 12, 21, 17, 30), End: at(loc, 12, 21, 20, 0),
		Color: color.NRGBA{R: 0xff, G: 0x37, B: 0x5f, A: 255}}
	return timetree.Agenda{
		Next: &next,
		Running: []timetree.Occurrence{
			{Title: "Heute frei", Start: day(loc, 12, 21), End: day(loc, 12, 22), AllDay: true, Color: color.NRGBA{R: 0x30, G: 0xd1, B: 0x58, A: 255}},
			{Title: "Urlaub", Start: day(loc, 12, 18), End: day(loc, 12, 26), AllDay: true, Color: color.NRGBA{R: 0xbf, G: 0x5a, B: 0xf2, A: 255}},
		},
		Later: []timetree.Occurrence{
			{Title: "Elternabend", Start: at(loc, 12, 21, 19, 0), End: at(loc, 12, 21, 20, 0), Color: color.NRGBA{R: 0x64, G: 0xd2, B: 0xff, A: 255}},
			{Title: "Oma Inge", Start: day(loc, 12, 22), End: day(loc, 12, 23), AllDay: true, Birthday: true, Color: color.NRGBA{R: 0xff, G: 0x9f, B: 0x0a, A: 255}},
			{Title: "Werkstatt Auto", Start: at(loc, 12, 22, 8, 15), End: at(loc, 12, 22, 9, 0), Color: color.NRGBA{R: 0xff, G: 0x9f, B: 0x0a, A: 255}},
			{Title: "Kinderarzt", Start: at(loc, 1, 8, 10, 0), End: at(loc, 1, 8, 11, 0)},
		},
		Synced: at(loc, 12, 21, 14, 20),
		Loaded: true,
	}
}

func TestCalendarOpensBehindLastPage(t *testing.T) {
	c := newFakeCal(testAgenda())
	e := newCalEnv(t, 10, c) // two pages
	swipe(e, GestureSwipeLeft)
	if e.h.page != 1 || e.h.cal != nil {
		t.Fatalf("after one swipe left: page %d, calendar %v", e.h.page+1, e.h.cal != nil)
	}
	swipe(e, GestureSwipeLeft)
	if e.h.cal == nil {
		t.Fatal("swipe left on the last page did not open the calendar")
	}
	swipe(e, GestureSwipeLeft)
	if e.h.cal == nil {
		t.Fatal("swipe left on the calendar closed it")
	}
	e.h.Gesture(Gesture{Kind: GestureHold, At: image.Pt(600, 200)})
	if e.h.Tap(image.Pt(600, 200)) || e.h.Tap(image.Pt(100, 200)) || e.h.cal == nil || e.h.sheet != nil {
		t.Fatal("a tap or hold on the calendar did something")
	}
	swipe(e, GestureSwipeRight)
	if e.h.cal != nil || e.h.page != 1 {
		t.Fatalf("after swipe right on the calendar: calendar %v, page %d", e.h.cal != nil, e.h.page+1)
	}

	// No tiles (a single page): a swipe left opens it.
	for _, n := range []int{0, 5} {
		o := newCalEnv(t, n, newFakeCal(testAgenda()))
		swipe(o, GestureSwipeLeft)
		if o.h.cal == nil {
			t.Fatalf("%d tiles: swipe left did not open the calendar", n)
		}
		swipe(o, GestureSwipeRight)
		if o.h.cal != nil || o.h.page != 0 {
			t.Fatalf("%d tiles: not closed", n)
		}
	}

	// Not available, or no model: nothing behind the last page.
	off := newFakeCal(testAgenda())
	off.available = false
	for _, c := range []*fakeCal{off, nil} {
		o := newCalEnv(t, 10, c)
		swipe(o, GestureSwipeLeft)
		swipe(o, GestureSwipeLeft)
		if o.h.cal != nil || o.h.page != 1 {
			t.Fatalf("calendar %v, page %d without a calendar", o.h.cal != nil, o.h.page+1)
		}
	}

	// Open, and then it goes away (TimeTree switched off): closed at the next draw.
	g := newCalEnv(t, 5, newFakeCal(testAgenda()))
	cal := g.h.m.Calendar
	swipe(g, GestureSwipeLeft)
	f := newFakeCal(testAgenda())
	f.available = false
	g.h.m.Calendar = &CalendarModel{Agenda: cal.Agenda, Available: f.model().Available}
	g.h.Draw(g.cv, g.clk.Now())
	if g.h.cal != nil {
		t.Fatal("calendar still open after it went away")
	}
}

func TestCalendarDots(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	e := newCalEnv(t, 10, newFakeCal(testAgenda()))
	e.h.m.Radio = r.model()
	e.h.Draw(e.cv, e.clk.Now())
	if got, want := drawnDots(t, e.cv, 4), filled(4, 1); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("page 1: dots %v, want %v", got, want)
	}
	swipe(e, GestureSwipeLeft)
	swipe(e, GestureSwipeLeft)
	if e.h.cal == nil {
		t.Fatal("calendar not open")
	}
	if got, want := drawnDots(t, e.cv, 4), filled(4, 3); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calendar: dots %v, want %v", got, want)
	}

	one := newCalEnv(t, 5, newFakeCal(testAgenda()))
	if got, want := drawnDots(t, one.cv, 2), filled(2, 0); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("one page and the calendar: dots %v, want %v", got, want)
	}
	swipe(one, GestureSwipeLeft)
	if got, want := drawnDots(t, one.cv, 2), filled(2, 1); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("one page, calendar open: dots %v, want %v", got, want)
	}

	off := newFakeCal(testAgenda())
	off.available = false
	n := newCalEnv(t, 5, off)
	noDots(t, n.cv)
	two := newCalEnv(t, 10, off)
	if got, want := drawnDots(t, two.cv, 2), filled(2, 0); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calendar not available: dots %v, want %v", got, want)
	}
}

func TestCalendarBackToFirstPage(t *testing.T) {
	e := newCalEnv(t, 10, newFakeCal(testAgenda()))
	swipe(e, GestureSwipeLeft)
	swipe(e, GestureSwipeLeft)
	next := e.h.Draw(e.cv, e.clk.Now())
	if next <= 0 || next > 60*time.Second {
		t.Errorf("next draw in %v on the calendar, want at most 60 s", next)
	}
	e.h.SetTiles(switchTiles(12)) // the tiles come again: the page stays open (P9-R12)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.cal == nil {
		t.Fatal("new tiles closed the calendar")
	}
	e.clk.add(59 * time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.cal == nil {
		t.Fatal("closed before 60 s")
	}
	e.clk.add(time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.cal != nil || e.h.page != 0 {
		t.Fatalf("60 s after the last touch: calendar %v, page %d", e.h.cal != nil, e.h.page+1)
	}
}

func openCal(t *testing.T, a timetree.Agenda) (*homeEnv, *fakeCal) {
	t.Helper()
	c := newFakeCal(a)
	e := newCalEnv(t, 5, c)
	swipe(e, GestureSwipeLeft)
	if e.h.cal == nil {
		t.Fatal("calendar not open")
	}
	return e, c
}

func TestCalendarDraw(t *testing.T) {
	e, c := openCal(t, testAgenda())
	for _, n := range c.calls() {
		if n != calRows {
			t.Fatalf("Agenda asked for %d, want %d", n, calRows)
		}
	}
	if len(c.calls()) == 0 {
		t.Fatal("Agenda never asked")
	}
	d := e.h.cal.drawn
	if got := strings.Join(d.title, " "); got != "Geburtstag Anna" {
		t.Errorf("title %q", got)
	}
	if d.when != "Heute, 17:30" || d.rel != "in 3 Std." || d.state != "" {
		t.Errorf("when %q, pill %q, state %q", d.when, d.rel, d.state)
	}
	want := []calRowDrawn{
		{time: "heute", title: "Heute frei", dot: color.NRGBA{R: 0x30, G: 0xd1, B: 0x58, A: 255}},
		{time: "läuft bis Fr", title: "Urlaub", dot: color.NRGBA{R: 0xbf, G: 0x5a, B: 0xf2, A: 255}},
		{time: "Heute 19:00", title: "Elternabend", dot: color.NRGBA{R: 0x64, G: 0xd2, B: 0xff, A: 255}},
		{time: "Morgen", title: "Oma Inge", icon: "cake-variant"},
		{time: "Morgen 08:15", title: "Werkstatt Auto", dot: color.NRGBA{R: 0xff, G: 0x9f, B: 0x0a, A: 255}},
		{time: "Fr 08.01. 10:00", title: "Kinderarzt", dot: dotColor},
	}
	if fmt.Sprint(d.rows) != fmt.Sprint(want) {
		t.Errorf("rows\n%v\nwant\n%v", d.rows, want)
	}
	if d.footer != "" {
		t.Errorf("footer %q without an error", d.footer)
	}
	// The left card and the list are glass, and the cake is drawn in the birthday's row.
	bg := background()
	if changedIn(e.cv, bg, calCard) == 0 || changedIn(e.cv, bg, calList) == 0 {
		t.Error("card or list not drawn")
	}
	writePNG(t, e.cv, "calendar.png")
}

// writePNG keeps cv for a look when CALENDAR_PNG names a folder.
func writePNG(t *testing.T, cv *image.RGBA, name string) {
	dir := os.Getenv("CALENDAR_PNG")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, cv); err != nil {
		t.Fatal(err)
	}
}

func TestCalendarStates(t *testing.T) {
	loading, _ := openCal(t, timetree.Agenda{})
	if d := loading.h.cal.drawn; d.state != calLoading || len(d.rows) != 0 || d.footer != "" {
		t.Errorf("loading: %+v", d)
	}
	empty, _ := openCal(t, timetree.Agenda{Loaded: true, Synced: at(time.Local, 12, 21, 13, 10)})
	if d := empty.h.cal.drawn; d.state != calEmpty || len(d.rows) != 0 {
		t.Errorf("empty: %+v", d)
	}
	a := testAgenda()
	a.Synced, a.Error = at(time.Local, 12, 21, 13, 10), timetree.ErrTextUnreachable
	stale, _ := openCal(t, a)
	if d := stale.h.cal.drawn; d.footer != "Stand 13:10 – "+timetree.ErrTextUnreachable || len(d.rows) != 6 || d.state != "" {
		t.Errorf("stale: footer %q, %d rows, state %q", d.footer, len(d.rows), d.state)
	}
	long := testAgenda()
	long.Synced, long.Error = at(time.Local, 12, 20, 13, 10), strings.Repeat("kaputt ", 200)
	cut, _ := openCal(t, long)
	if d := cut.h.cal.drawn; !strings.HasPrefix(d.footer, "Stand 20.12. 13:10 – kaputt") || !strings.HasSuffix(d.footer, "…") {
		t.Errorf("long error: footer %q", d.footer)
	}
	failed, _ := openCal(t, timetree.Agenda{Error: timetree.ErrTextCredentials})
	if d := failed.h.cal.drawn; strings.Join(d.message, " ") != timetree.ErrTextCredentials || d.footer != "" {
		t.Errorf("error without data: %+v", d)
	}
}

func TestCalendarRefreshesOnChange(t *testing.T) {
	c := newFakeCal(testAgenda())
	e := newCalEnv(t, 5, c)
	select { // drain what the start left
	case <-e.h.Ready():
	default:
	}
	c.changed <- struct{}{}
	select {
	case <-e.h.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("a calendar change did not ask for a redraw")
	}
}

func TestCalendarHostileText(t *testing.T) {
	hostile := strings.Repeat("Ä\u202e\x07😀\n", 1000) // 5000 runes: bidi override, bell, emoji, line breaks
	render := func(title, errText string) *image.RGBA {
		a := testAgenda()
		a.Next.Title = title
		for i := range a.Running {
			a.Running[i].Title = title
		}
		for i := range a.Later {
			a.Later[i].Title = title
		}
		a.Later = append(a.Later, a.Later[0], a.Later[1]) // more than the rows
		a.Error = errText
		e, _ := openCal(t, a)
		return e.cv
	}
	for _, errText := range []string{"", "x"} {
		plain := render("", errText)
		for _, title := range []string{hostile, strings.Repeat("W", 5000), "\u202e\u2066", ""} {
			full := render(title, errText)
			for y := 0; y < canvasH; y++ {
				for x := 0; x < canvasW; x++ {
					p := image.Pt(x, y)
					if !p.In(calCard) && !p.In(calList) && full.RGBAAt(x, y) != plain.RGBAAt(x, y) {
						t.Fatalf("pixel (%d,%d) outside the card and the list changed by a title", x, y)
					}
				}
			}
		}
	}
	// A hostile error: only in the card (no data) or the footer strip.
	for _, loaded := range []bool{false, true} {
		a := testAgenda()
		a.Loaded = loaded
		if !loaded {
			a = timetree.Agenda{}
		}
		a.Error = "x"
		plain, _ := openCal(t, a)
		a.Error = hostile
		full, _ := openCal(t, a)
		for y := 0; y < canvasH; y++ {
			for x := 0; x < canvasW; x++ {
				p := image.Pt(x, y)
				if !p.In(calCard) && !p.In(calFooter) && full.cv.RGBAAt(x, y) != plain.cv.RGBAAt(x, y) {
					t.Fatalf("pixel (%d,%d) outside the card and the footer changed by an error (loaded %v)", x, y, loaded)
				}
			}
		}
	}
}
