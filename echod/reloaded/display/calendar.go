package display

import (
	"image"
	"image/color"
	"image/draw"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// The calendar page (design C of the calendar-page sketch): behind the last tile page a swipe to the
// left lays it over the panel: on the left, large, the next event that has not begun, with how soon
// it comes ("in 3 Std.", "morgen"); on the right the ones running and the ones after the next, each
// with its time, its colour (a cake for birthdays) and its title. Like the radio view it is a state
// of the control panel, not a scene of its own (P9-R12): everything more important stays above it.
// A swipe to the right closes it (back on the last tile page), 60 s without a touch back on page 1;
// taps do nothing on it.
const (
	calTitle   = "Als Nächstes"
	calRows    = 7 // rows of the list on the right
	calLoading = "Kalender wird geladen …"
	calEmpty   = "Keine Termine im nächsten Jahr"

	calLabel     = "NÄCHSTER TERMIN"
	calRadius    = 26
	calPad       = 24
	calLabelBase = 96  // "NÄCHSTER TERMIN"
	calNameBase  = 140 // the next event's title, first line
	calNameStep  = 40
	calNameSize  = 34
	calWhenGap   = 38 // from the title's last line to the time
	calPillGap   = 18 // from the time's baseline to the pill
	calPillH     = 36
	calMsgStep   = 30 // a state's or error's lines in the card
	calMsgLines  = 7
	calRowPad    = 12 // the list's top and bottom inside
	calRowX      = 20 // the list's text from its edges
	calTimeW     = 150
	calDotSize   = 10
	calCakeSize  = 22
	calRowFont   = 19
)

var (
	calCard   = image.Rect(24, 56, 324, 428)
	calList   = image.Rect(348, 56, 936, 428)
	calFooter = image.Rect(24, 434, 936, 458) // "Stand 13:10 – <error>", above the page dots

	calLineColor = color.NRGBA{R: 255, G: 255, B: 255, A: 20}
)

// CalendarModel is what the calendar page shows (the TimeTree service). Agenda is called on the
// drawing goroutine while the page is open and must not block; Available says whether there is a page
// at all (TimeTree set up). Changed, which may be nil, signals that the agenda changed.
type CalendarModel struct {
	Agenda    func(now time.Time, n int) timetree.Agenda
	Available func() bool
	Changed   <-chan struct{}
}

// calState is the open calendar page and what it showed last.
type calState struct {
	until time.Time // when what is shown changes by itself (the next begins, a running one ends)
	drawn calDrawn
}

// calDrawn is what the page drew last (texts as drawn), for tests.
type calDrawn struct {
	state   string   // calLoading or calEmpty in the card, else ""
	message []string // the error in the card when there is no data
	title   []string // the next event's title, its lines
	when    string
	rel     string
	rows    []calRowDrawn
	footer  string
}

type calRowDrawn struct {
	time, title string
	icon        string      // "cake-variant" for a birthday, else ""
	dot         color.NRGBA // the dot's colour (none with an icon)
}

// calAvailable says whether the panel has a calendar page now.
func (h *home) calAvailable() bool {
	c := h.m.Calendar
	return c != nil && c.Agenda != nil && c.Available != nil && c.Available()
}

// openCal opens the page. Display.Run only.
func (h *home) openCal() {
	h.cal = &calState{}
	h.poke()
}

// calGesture is a gesture while the page is open: only a swipe to the right counts; it closes the
// page, back on the last tile page.
func (h *home) calGesture(g Gesture) {
	if g.Kind == GestureSwipeRight {
		h.cal, h.page = nil, h.pages()-1
		h.poke()
	}
}

// drawCalendar draws the page over the whole canvas and returns the running timers it showed.
func (h *home) drawCalendar(cv *image.RGBA, now time.Time) []timer.Timer {
	cs := h.cal
	a := h.m.Calendar.Agenda(now, calRows)
	cs.drawn = calDrawn{}
	cs.until = time.Time{}
	Background(cv)

	tf := Face(true, 24)
	DrawText(cv, tf, TextColor, i18n.T(calTitle), radioLeft, radioTitleBase)
	cf := Face(false, 22)
	clock := now.Format("15:04")
	clockX := radioRight - fonts.MeasureString(cf, clock).Ceil()
	DrawText(cv, cf, SubTextColor, clock, clockX, radioTitleBase)
	timers := h.timers(maxTimerPills)
	drawTimers(cv, radioTimerRects(len(timers), radioLeft+fonts.MeasureString(tf, i18n.T(calTitle)).Ceil(), clockX), timers, now)

	FillRoundOnBackground(cv, calCard, calRadius, GlassColor)
	FillRoundOnBackground(cv, calList, calRadius, GlassColor)
	lf := Face(true, 16)
	DrawText(cv, lf, SubTextColor, i18n.T(calLabel), calCard.Min.X+calPad, calLabelBase)

	switch {
	case !a.Loaded && a.Error != "":
		h.drawCalMessage(cv, CleanText(i18n.T(a.Error)), false)
	case !a.Loaded:
		h.drawCalMessage(cv, i18n.T(calLoading), true)
	default:
		if a.Next != nil {
			h.drawCalNext(cv, *a.Next, now)
			cs.soon(a.Next.Start, now)
		} else {
			h.drawCalMessage(cv, i18n.T(calEmpty), true)
		}
		rows := make([]timetree.Occurrence, 0, calRows)
		for _, o := range a.Running {
			cs.soon(o.End, now)
		}
		rows = append(rows, a.Running...)
		rows = append(rows, a.Later...)
		for i, o := range rows[:min(len(rows), calRows)] {
			h.drawCalRow(cv, i, o, now, i < len(a.Running))
		}
		if a.Error != "" {
			h.drawCalFooter(cv, a, now)
		}
	}
	h.drawPageDots(cv)
	return timers
}

// soon keeps t as the time the page changes by itself if it is the earliest after now.
func (cs *calState) soon(t, now time.Time) {
	if t.After(now) && (cs.until.IsZero() || t.Before(cs.until)) {
		cs.until = t
	}
}

// drawCalMessage draws a state (loading, nothing ahead) or an error in the card, under its label.
func (h *home) drawCalMessage(cv *image.RGBA, s string, state bool) {
	f := Face(false, 22)
	lines := titleLines(f, s, calCard.Dx()-2*calPad, calMsgLines)
	for i, l := range lines {
		DrawText(cv, f, SubTextColor, l, calCard.Min.X+calPad, calNameBase+i*calMsgStep)
	}
	if state {
		h.cal.drawn.state = s
	} else {
		h.cal.drawn.message = lines
	}
}

// drawCalNext draws the next event in the card: its title (up to two lines), when, and how soon.
func (h *home) drawCalNext(cv *image.RGBA, o timetree.Occurrence, now time.Time) {
	d := &h.cal.drawn
	x, w := calCard.Min.X+calPad, calCard.Dx()-2*calPad
	nf := Face(true, calNameSize)
	d.title = titleLines(nf, CleanText(o.Title), w, 2)
	base := calNameBase
	for i, l := range d.title {
		base = calNameBase + i*calNameStep
		DrawText(cv, nf, TextColor, l, x, base)
	}
	wf := Face(false, 22)
	d.when = Ellipsize(wf, whenText(o, now), w)
	base += calWhenGap
	DrawText(cv, wf, TextColor, d.when, x, base)

	pf := Face(true, 18)
	d.rel = Ellipsize(pf, relText(o.Start, now, o.AllDay), w-32)
	top := base + calPillGap
	r := image.Rect(x, top, x+fonts.MeasureString(pf, d.rel).Ceil()+32, top+calPillH)
	FillRound(cv, r, r.Dy()/2, PillColor)
	DrawText(cv, pf, TextColor, d.rel, x+16, baselineIn(pf, r))
}

// calRowRect is row i of the list.
func calRowRect(i int) image.Rectangle {
	h := (calList.Dy() - 2*calRowPad) / calRows
	y := calList.Min.Y + calRowPad + i*h
	return image.Rect(calList.Min.X, y, calList.Max.X, y+h)
}

// drawCalRow draws o in row i: its time, its dot (a cake for a birthday) and its title.
func (h *home) drawCalRow(cv *image.RGBA, i int, o timetree.Occurrence, now time.Time, running bool) {
	r := calRowRect(i)
	if i > 0 {
		draw.Draw(cv, image.Rect(r.Min.X+calRowX, r.Min.Y, r.Max.X-calRowX, r.Min.Y+1),
			image.NewUniform(calLineColor), image.Point{}, draw.Over)
	}
	row := calRowDrawn{}
	tf, tc := Face(false, calRowFont), SubTextColor
	if o.AllDay {
		tf, tc = Face(true, calRowFont), TextColor
	}
	x := r.Min.X + calRowX
	row.time = Ellipsize(tf, listTimeText(o, now, running), calTimeW)
	DrawText(cv, tf, tc, row.time, x, baselineIn(tf, r))

	mid := image.Pt(x+calTimeW+8+calCakeSize/2, center(r).Y)
	if o.Birthday {
		row.icon = "cake-variant"
		Icon(cv, row.icon, mid, calCakeSize, TextColor)
	} else {
		row.dot = o.Color
		if row.dot.A == 0 {
			row.dot = dotColor
		}
		d := image.Rect(mid.X-calDotSize/2, mid.Y-calDotSize/2, mid.X+calDotSize/2, mid.Y+calDotSize/2)
		FillRound(cv, d, calDotSize/2, row.dot)
	}
	nx := mid.X + calCakeSize/2 + 12
	nf := Face(false, calRowFont)
	row.title = Ellipsize(nf, CleanText(o.Title), r.Max.X-calRowX-nx)
	DrawText(cv, nf, TextColor, row.title, nx, baselineIn(nf, r))
	h.cal.drawn.rows = append(h.cal.drawn.rows, row)
}

// drawCalFooter tells, under the card and the list, since when the page shows what it shows and why
// it is not newer: "Stand 13:10 – TimeTree ist gerade nicht erreichbar."
func (h *home) drawCalFooter(cv *image.RGBA, a timetree.Agenda, now time.Time) {
	s := CleanText(i18n.T(a.Error))
	if !a.Synced.IsZero() {
		at := a.Synced.In(now.Location())
		stamp := at.Format("15:04")
		if civil(at) != civil(now) {
			stamp = at.Format(i18n.T("02.01. 15:04"))
		}
		s = i18n.F("Stand %s – %s", stamp, s)
	}
	f := Face(false, 16)
	s = Ellipsize(f, s, calFooter.Dx())
	DrawText(cv, f, SubTextColor, s, calFooter.Min.X, baselineIn(f, calFooter))
	h.cal.drawn.footer = s
}

// German short weekdays, Sunday first.
var shortDays = [...]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}

// dayMonth is t's date as "02.01.".
func dayMonth(t time.Time) string { return t.Format(i18n.T("02.01.")) }

// civil is t's date (on t's clock) as midnight UTC, so dates can be counted apart without changes of
// clocks in between.
func civil(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// daysApart is how many dates b is after a (both civil).
func daysApart(a, b time.Time) int { return int(b.Sub(a) / (24 * time.Hour)) }

// firstDate is the date o begins on now's clock (an all-day event's own date).
func firstDate(o timetree.Occurrence, loc *time.Location) time.Time {
	if o.AllDay {
		return civil(o.Start)
	}
	return civil(o.Start.In(loc))
}

// lastDate is the last date o touches (its end is exclusive), never before firstDate.
func lastDate(o timetree.Occurrence, loc *time.Location) time.Time {
	first := firstDate(o, loc)
	var last time.Time
	if o.AllDay {
		last = civil(o.End).AddDate(0, 0, -1)
	} else if o.End.After(o.Start) {
		last = civil(o.End.In(loc).Add(-time.Nanosecond))
	}
	if last.Before(first) {
		return first
	}
	return last
}

// relText is how soon start comes, seen at now: "jetzt", "in 25 Min.", "in 3 Std." (the same day,
// rounded), "morgen", "übermorgen", "in 5 Tagen", "in 2 Wochen", "in 2 Monaten" (rounded down).
func relText(start, now time.Time, allDay bool) string {
	loc := now.Location()
	var days int
	if allDay {
		days = daysApart(civil(now), civil(start))
	} else {
		days = daysApart(civil(now), civil(start.In(loc)))
		mins := int(start.Sub(now) / time.Minute)
		switch {
		case mins < 1:
			return i18n.T("jetzt")
		case mins < 60:
			return i18n.F("in %d Min.", mins)
		case days <= 0:
			return i18n.F("in %d Std.", (mins+30)/60)
		}
	}
	switch {
	case days <= 0:
		return i18n.T("heute")
	case days == 1:
		return i18n.T("morgen")
	case days == 2:
		return i18n.T("übermorgen")
	case days < 14:
		return i18n.F("in %d Tagen", days)
	case days < 60:
		return i18n.F("in %d Wochen", days/7)
	}
	return i18n.F("in %d Monaten", days/30)
}

// dayLabel is "Heute", "Morgen" or "Mi, 23.12.".
func dayLabel(d, today time.Time) string {
	switch daysApart(today, d) {
	case 0:
		return i18n.T("Heute")
	case 1:
		return i18n.T("Morgen")
	}
	return i18n.T(shortDays[d.Weekday()]) + ", " + dayMonth(d)
}

// whenText is when o is, for the card: "Heute, 17:30", "Morgen, ganztägig", "Mi, 23.12., 09:00",
// "Mi, 23.12. – Mi, 30.12." (all day), "Mi, 23.12., 09:00 – Fr, 25.12.".
func whenText(o timetree.Occurrence, now time.Time) string {
	loc := now.Location()
	today := civil(now)
	first, last := firstDate(o, loc), lastDate(o, loc)
	if o.AllDay {
		if last.Equal(first) {
			return dayLabel(first, today) + ", " + i18n.T("ganztägig")
		}
		return dayLabel(first, today) + " – " + dayLabel(last, today)
	}
	s := dayLabel(first, today) + ", " + o.Start.In(loc).Format("15:04")
	if last.After(first) {
		s += " – " + dayLabel(last, today)
	}
	return s
}

// listTimeText is o's time in the list. Running: "läuft bis 18:00" (ends today), "heute" (all day,
// today only), "läuft bis morgen", "läuft bis Fr" (this week), "läuft bis 08.01.". Coming: "Heute
// 19:00", "Morgen", "Morgen 08:15", "Fr 08.01. 10:00", "Mi 23. – 30.12." (all day, several days).
func listTimeText(o timetree.Occurrence, now time.Time, running bool) string {
	loc := now.Location()
	today := civil(now)
	first, last := firstDate(o, loc), lastDate(o, loc)
	if running {
		n := daysApart(today, last)
		switch {
		case n <= 0 && o.AllDay:
			return i18n.T("heute")
		case n <= 0:
			end := o.End.In(loc)
			if civil(end).After(last) { // ends at midnight
				return i18n.F("läuft bis %s", "24:00")
			}
			return i18n.F("läuft bis %s", end.Format("15:04"))
		case n == 1:
			return i18n.T("läuft bis morgen")
		case n < 7:
			return i18n.F("läuft bis %s", i18n.T(shortDays[last.Weekday()]))
		}
		return i18n.F("läuft bis %s", dayMonth(last))
	}
	var label string
	switch n := daysApart(today, first); n {
	case 0:
		label = i18n.T("Heute")
	case 1:
		label = i18n.T("Morgen")
	default:
		label = i18n.T(shortDays[first.Weekday()]) + " " + dayMonth(first)
		if o.AllDay && last.After(first) {
			if first.Year() == last.Year() && first.Month() == last.Month() {
				return i18n.T(shortDays[first.Weekday()]) + " " + first.Format(i18n.T("02.")) + " – " + dayMonth(last)
			}
			return label + " – " + dayMonth(last)
		}
	}
	if o.AllDay {
		if last.After(first) {
			return label + " – " + dayMonth(last)
		}
		return label
	}
	return label + " " + o.Start.In(loc).Format("15:04")
}
