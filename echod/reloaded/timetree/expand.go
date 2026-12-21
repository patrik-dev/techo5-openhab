package timetree

import (
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/ical"
)

const (
	// maxOccurrences bounds what one sync keeps of the search window (P9-R6).
	maxOccurrences = 20000
	// maxTitleRunes bounds a title as it is kept and shown.
	maxTitleRunes = 200
	// maxZoneName bounds a time zone's name: IANA's longest is about 30.
	maxZoneName = 64
	// maxDuration bounds how long a timed event lasts, so its end is still a time.
	maxDuration = 100 * 366 * 24 * time.Hour
)

// Occurrence is one time an event happens. End is exclusive; an all-day one runs from midnight to
// midnight on the device's clock. A zero Color is none.
type Occurrence struct {
	Title      string
	Start, End time.Time
	AllDay     bool
	Birthday   bool
	Color      color.NRGBA
}

// searchWindow is from today 00:00 less 365 days to today 00:00 plus 366 days on the device's clock
// (P9-R6).
func searchWindow(now time.Time, loc *time.Location) (from, to time.Time) {
	n := now.In(loc)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	return day.AddDate(0, 0, -365), day.AddDate(0, 0, 366)
}

// expand is every occurrence of the events that touches [from, to), on loc's clock, in start order:
// memos and deleted events left out, repeating ones expanded through the vendored iCalendar reader,
// at most maxOccurrences of them (those nearest the window's middle stay).
func expand(evs []RawEvent, labels map[string]color.NRGBA, from, to time.Time, loc *time.Location) []Occurrence {
	if loc == nil {
		loc = time.UTC
	}
	mid := from.Add(to.Sub(from) / 2)
	zones := map[string]*time.Location{}
	var out []Occurrence
	for i, e := range evs {
		if e.Deleted || e.Category == 2 {
			continue
		}
		allDay := e.AllDay || e.Type == 1
		// The reader compares dates on the process's own clock, which need not be loc: ask it for a
		// little more and cut on loc's clock below.
		got, err := ical.Events(strings.NewReader(vevent(i, e, allDay, zones)), from.AddDate(0, 0, -2), to.AddDate(0, 0, 2))
		if err != nil || len(got) == 0 {
			continue
		}
		title, birthday, col := cleanTitle(e.Title), isBirthday(e), labels[e.LabelID]
		for _, g := range got {
			o := Occurrence{Title: title, AllDay: allDay, Birthday: birthday, Color: col}
			if allDay {
				// A date is read on the process's clock; it stays that date on loc's.
				y, m, d := g.Start.Date()
				o.Start = time.Date(y, m, d, 0, 0, 0, 0, loc)
				y, m, d = g.End.Date()
				o.End = time.Date(y, m, d, 0, 0, 0, 0, loc)
				if !o.End.After(o.Start) {
					o.End = o.Start.AddDate(0, 0, 1)
				}
			} else {
				o.Start, o.End = g.Start.In(loc), g.End.In(loc)
			}
			if o.Start.Before(to) && o.End.After(from) {
				out = append(out, o)
			}
		}
		if len(out) > 2*maxOccurrences {
			out = nearest(out, mid, maxOccurrences)
		}
	}
	if len(out) > maxOccurrences {
		out = nearest(out, mid, maxOccurrences)
	}
	slices.SortStableFunc(out, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	return out
}

// nearest keeps the n occurrences nearest mid.
func nearest(occ []Occurrence, mid time.Time, n int) []Occurrence {
	dist := func(o Occurrence) time.Duration {
		switch {
		case o.Start.After(mid):
			return o.Start.Sub(mid)
		case !o.End.After(mid):
			return mid.Sub(o.End)
		}
		return 0
	}
	slices.SortStableFunc(occ, func(a, b Occurrence) int {
		da, db := dist(a), dist(b)
		switch {
		case da < db:
			return -1
		case da > db:
			return 1
		}
		return 0
	})
	return slices.Clip(occ[:n])
}

// vevent is the event as an iCalendar VEVENT (P9-R1): its start and end in its own zone or as dates,
// its first RRULE and its EXDATEs. No text of the event goes in but those, each rebuilt or cut at its
// first line break, so nothing in it can add a line; the title is not written at all.
func vevent(i int, e RawEvent, allDay bool, zones map[string]*time.Location) string {
	name, zl := eventZone(e.StartTZ, zones)
	var b strings.Builder
	line := func(s ...string) {
		for _, p := range s {
			b.WriteString(p)
		}
		b.WriteString("\r\n")
	}
	line("BEGIN:VCALENDAR")
	line("BEGIN:VEVENT")
	line("UID:", strconv.Itoa(i))
	rule, exdates := recurrence(e.Recurrences)
	if rule == "" && e.Type == 1 {
		rule = "FREQ=YEARLY" // a birthday TimeTree keeps as one date
	}
	start := time.UnixMilli(e.StartAt).In(zl)
	if allDay {
		// The date in the event's zone, the end inclusive: a day is at least one.
		sy, sm, sd := start.Date()
		first := time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC)
		ey, em, ed := time.UnixMilli(e.EndAt).In(zl).Date()
		end := time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
		if !end.After(first) {
			end = first.AddDate(0, 0, 1)
		}
		line("DTSTART;VALUE=DATE:", first.Format("20060102"))
		line("DTEND;VALUE=DATE:", end.Format("20060102"))
	} else {
		if rule == "" {
			// One time only: the instant itself, which a wall clock in the hour repeated when the
			// clocks go back would not say.
			line("DTSTART:", start.UTC().Format("20060102T150405"), "Z")
		} else {
			// Repeating: at its own wall clock in its own zone, across changes of clocks.
			line("DTSTART;TZID=", name, ":", start.Format("20060102T150405"))
		}
		// How long, in seconds, rather than an end on the wall clock that could fall in that hour.
		d := time.UnixMilli(e.EndAt).Sub(time.UnixMilli(e.StartAt)).Truncate(time.Second)
		d = min(max(d, time.Minute), maxDuration)
		line("DURATION:PT", strconv.FormatInt(int64(d/time.Second), 10), "S")
	}
	if rule != "" {
		line("RRULE:", rule)
	}
	var dates, utc []string
	local := map[string][]string{}
	for _, x := range exdates {
		head, value, _ := strings.Cut(x, ":")
		tz := name
		for _, p := range strings.Split(head, ";")[1:] {
			if k, v, ok := strings.Cut(p, "="); ok && strings.EqualFold(k, "TZID") {
				tz, _ = eventZone(v, zones)
			}
		}
		for _, v := range strings.Split(value, ",") {
			v = strings.TrimSpace(v)
			switch {
			case len(v) == 8 && digits(v):
				dates = append(dates, v)
			case len(v) == 16 && v[15] == 'Z' && dateTime(v[:15]):
				utc = append(utc, v)
			case len(v) == 15 && dateTime(v):
				local[tz] = append(local[tz], v)
			}
		}
	}
	if len(dates) > 0 {
		line("EXDATE;VALUE=DATE:", strings.Join(dates, ","))
	}
	if len(utc) > 0 {
		line("EXDATE:", strings.Join(utc, ","))
	}
	for _, tz := range slices.Sorted(maps.Keys(local)) {
		line("EXDATE;TZID=", tz, ":", strings.Join(local[tz], ","))
	}
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}

// recurrence is an event's first RRULE's value and its EXDATE lines, each line cut at its first line
// break; RDATE and anything else is left out.
func recurrence(lines []string) (rule string, exdates []string) {
	for _, l := range lines {
		if i := strings.IndexAny(l, "\r\n"); i >= 0 {
			l = l[:i]
		}
		switch {
		case hasPrefixFold(l, "RRULE:"):
			if rule == "" {
				rule = l[len("RRULE:"):]
			}
		case hasPrefixFold(l, "EXDATE:"), hasPrefixFold(l, "EXDATE;"):
			exdates = append(exdates, l)
		}
	}
	return rule, exdates
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// eventZone is the zone an event names, or UTC when it names none or one that does not load; the name
// comes back only as one that is safe to write into a line.
func eventZone(name string, zones map[string]*time.Location) (string, *time.Location) {
	if l, ok := zones[name]; ok {
		if l == time.UTC {
			return "UTC", l
		}
		return name, l
	}
	l := time.UTC
	if zoneName(name) {
		if z, err := time.LoadLocation(name); err == nil {
			l = z
		}
	}
	zones[name] = l
	if l == time.UTC {
		return "UTC", l
	}
	return name, l
}

// zoneName is whether s looks like an IANA zone: letters, digits, _ + - and /, no dots, not the
// process's own "Local".
func zoneName(s string) bool {
	if s == "" || len(s) > maxZoneName || s == "Local" {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '-' || c == '/') {
			return false
		}
	}
	return true
}

func digits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// dateTime is whether s is YYYYMMDDTHHMMSS.
func dateTime(s string) bool {
	return len(s) == 15 && s[8] == 'T' && digits(s[:8]) && digits(s[9:])
}

// cleanTitle is the title as valid UTF-8, at most maxTitleRunes long.
func cleanTitle(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	n := 0
	for i := range s {
		if n == maxTitleRunes {
			return s[:i]
		}
		n++
	}
	return s
}

// isBirthday is whether the event is a birthday (P9-R3): TimeTree's birthday type, or a yearly event
// whose title says so (Geburtstag, Geb. or Geb as a word, or a cake).
func isBirthday(e RawEvent) bool {
	if e.Type == 1 {
		return true
	}
	rule, _ := recurrence(e.Recurrences)
	yearly := false
	for _, p := range strings.Split(rule, ";") {
		if strings.EqualFold(strings.TrimSpace(p), "FREQ=YEARLY") {
			yearly = true
		}
	}
	if !yearly {
		return false
	}
	t := strings.ToLower(strings.ToValidUTF8(e.Title, ""))
	if strings.Contains(t, "geburtstag") || strings.Contains(t, "🎂") {
		return true
	}
	for i := 0; ; {
		j := strings.Index(t[i:], "geb")
		if j < 0 {
			return false
		}
		j += i
		before, _ := utf8.DecodeLastRuneInString(t[:j])
		wordStart := j == 0 || !(unicode.IsLetter(before) || unicode.IsDigit(before))
		after := j + len("geb")
		next, _ := utf8.DecodeRuneInString(t[after:])
		wordEnd := after == len(t) || !(unicode.IsLetter(next) || unicode.IsDigit(next))
		if wordStart && wordEnd {
			return true
		}
		i = j + 1
	}
}
