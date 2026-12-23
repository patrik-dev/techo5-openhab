package turn

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// Calendar is the shared TimeTree calendar as the voice tool reads it (timetree.Service): a search
// over the synced occurrences, so a question costs no network call.
type Calendar interface {
	Available() bool
	Search(q timetree.Query, now time.Time) timetree.Result
}

// SetCalendar gives the runner the calendar tool's source. The tool and its prompt line are offered
// only while c is available (TimeTree set up, P9-R8).
func (r *Runner) SetCalendar(c Calendar) { r.calendar = c }

// calendarRule is the prompt line for calendar_search, there only while the tool is offered.
const calendarRule = "Für Termine aus dem gemeinsamen Kalender (TimeTree) nutze calendar_search; nenne nur Termine aus dem Ergebnis und erfinde keine. „Wann war …“ heißt direction past, „wann ist/kommt …“ future, „was steht heute/morgen/am Samstag an“ ein Zeitraum ohne text. Termine eintragen oder ändern kannst du noch nicht; sage das, statt so zu tun."

const (
	calendarToolName = "calendar_search"
	calendarStale    = time.Hour // older data comes with a hinweis of when it was synced
	dateArg          = "2006-01-02"
)

var calendarTool = gemini.Tool{
	Name: calendarToolName,
	Description: "Sucht Termine im gemeinsamen Kalender (TimeTree), nur lesend: nach einem Wort im Titel, in einem Zeitraum " +
		"(from und to als JJJJ-MM-TT, to einschließlich) oder beides, ohne Zeitraum vorwärts, rückwärts oder um jetzt herum. " +
		"Liefert höchstens 8 Termine mit Titel, Datum, Uhrzeit, Ende und ob es ein Geburtstag ist.",
	Parameters: object(nil, map[string]any{
		"text": strParam("Ein Wort aus dem Titel, z. B. Zahnarzt oder Geburtstag Oma; leer für alle Termine (dann mit Zeitraum)."),
		"from": strParam("Erster Tag des Zeitraums als JJJJ-MM-TT; für einen einzelnen Tag nur from. Rechne heute, morgen oder einen Wochentag anhand des Datums im Prompt um."),
		"to":   strParam("Letzter Tag des Zeitraums als JJJJ-MM-TT, einschließlich; leer für nur den Tag from."),
		"direction": map[string]any{
			"type": "string", "enum": []string{"future", "past", "both"},
			"description": "Ohne Zeitraum: future für kommende Termine, past für vergangene (wann war …), both um jetzt herum (Vorgabe).",
		},
	}),
}

// calendarOn reports whether the calendar tool is offered now.
func (r *Runner) calendarOn() bool { return r.calendar != nil && r.calendar.Available() }

// offered are the tools offered to the model for a turn (live: over a Live session, without heard):
// calendar_search only while the calendar is available.
func (r *Runner) offered(live bool) []gemini.Tool { return r.toolsFor(live, r.calendarOn()) }

// toolsFor is offered with the calendar's availability read once by the caller (cal).
func (r *Runner) toolsFor(live, cal bool) []gemini.Tool {
	base := tools
	if live {
		base = liveTools
	}
	if r.notices != nil {
		base = append(slices.Clone(base), noticeTools...)
	}
	if cal {
		return base
	}
	out := make([]gemini.Tool, 0, len(base))
	for _, t := range base {
		if t.Name != calendarToolName {
			out = append(out, t)
		}
	}
	return out
}

// calendarQuery reads the tool's arguments into a search, or returns a German reason.
func calendarQuery(args map[string]any) (timetree.Query, string) {
	q := timetree.Query{Text: strings.TrimSpace(argString(args, "text"))}
	switch strings.TrimSpace(argString(args, "direction")) {
	case "", "both":
		q.Dir = timetree.Both
	case "future":
		q.Dir = timetree.Future
	case "past":
		q.Dir = timetree.Past
	default:
		return q, "direction ist future, past oder both."
	}
	day := func(key string) (time.Time, bool) {
		s := strings.TrimSpace(argString(args, key))
		if s == "" {
			return time.Time{}, true
		}
		d, err := time.ParseInLocation(dateArg, s, time.Local)
		return d, err == nil
	}
	from, ok := day("from")
	if !ok {
		return q, "from ist ein Datum als JJJJ-MM-TT, z. B. 2026-12-24."
	}
	to, ok := day("to")
	if !ok {
		return q, "to ist ein Datum als JJJJ-MM-TT, z. B. 2026-12-24."
	}
	if to.IsZero() && !from.IsZero() {
		to = from
	}
	if !from.IsZero() && to.Before(from) {
		return q, "to liegt vor from."
	}
	q.From = from
	if !to.IsZero() {
		y, m, d := to.Date()
		q.To = time.Date(y, m, d+1, 0, 0, 0, 0, time.Local) // to is inclusive, Query.To exclusive
	}
	return q, ""
}

// calendarTool answers calendar_search from the synced occurrences (P9-R9, P9-R10): per hit only
// titel, datum, uhrzeit, ende and geburtstag, at most 8, weitere for those not shown and a hinweis
// when the data is older than an hour. Before the first load it says so and carries no events.
func (r *Runner) calendarTool(args map[string]any) map[string]any {
	q, reason := calendarQuery(args)
	if reason != "" {
		return errResult("%s", reason)
	}
	now := r.now()
	res := r.calendar.Search(q, now)
	switch {
	case res.Refused != "":
		return errResult("%s", res.Refused)
	case !res.Loaded && res.Error != "":
		return errResult("Ich komme gerade nicht an euren Kalender (%s); nenne keine Termine.", strings.TrimSuffix(res.Error, "."))
	case !res.Loaded:
		return errResult("Der Kalender wird gerade zum ersten Mal geladen; nenne keine Termine.")
	}
	list := make([]map[string]any, 0, len(res.Hits))
	for _, o := range res.Hits {
		list = append(list, calendarEntry(o))
	}
	out := okResult("termine", list)
	if res.More > 0 {
		out["weitere"] = res.More
	}
	if !res.Synced.IsZero() && now.Sub(res.Synced) > calendarStale {
		s := res.Synced.In(time.Local)
		out["hinweis"] = fmt.Sprintf("Stand: %s, %s, %s Uhr; neuere Änderungen fehlen vielleicht.",
			weekdays[s.Weekday()], s.Format("02.01."), s.Format("15:04"))
	}
	return out
}

// calendarEntry is what the model learns of o: never its calendar, colour, note, place or people.
func calendarEntry(o timetree.Occurrence) map[string]any {
	start, end := o.Start.In(time.Local), o.End.In(time.Local)
	e := map[string]any{"titel": calendarTitle(o.Title), "datum": longDate(start), "geburtstag": o.Birthday}
	if o.AllDay {
		e["uhrzeit"] = "ganztägig"
		last := end.AddDate(0, 0, -1) // End is the day after the last
		if sameDay(last, start) || last.Before(start) {
			return e
		}
		e["ende"] = "bis " + longDate(last)
		return e
	}
	e["uhrzeit"] = start.Format("15:04") + " Uhr"
	switch {
	case !end.After(start):
	case sameDay(end, start):
		e["ende"] = end.Format("15:04") + " Uhr"
	default:
		e["ende"] = longDate(end) + ", " + end.Format("15:04") + " Uhr"
	}
	return e
}

// longDate is "Montag, 21.12.2026".
func longDate(t time.Time) string {
	return fmt.Sprintf("%s, %s", weekdays[t.Weekday()], t.Format("02.01.2006"))
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// calendarTitle is a title as valid UTF-8 on one line, without control characters.
func calendarTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.Join(strings.Fields(s), " ")
}
