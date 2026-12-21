package timetree

import (
	"image/color"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Europe/Berlin and Asia/Tokyo on a host without a zone database
	"unicode/utf8"
)

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// testWindow is the search window on 21.12.2026 (P9-R6).
func testWindow(t *testing.T) (from, to time.Time, loc *time.Location) {
	t.Helper()
	loc = berlin(t)
	from, to = searchWindow(time.Date(2026, 12, 21, 12, 0, 0, 0, loc), loc)
	return from, to, loc
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func at(loc *time.Location, y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, loc)
}

func starts(occ []Occurrence) []time.Time {
	var out []time.Time
	for _, o := range occ {
		out = append(out, o.Start)
	}
	return out
}

func wantStarts(t *testing.T, occ []Occurrence, want ...time.Time) {
	t.Helper()
	got := starts(occ)
	if len(got) != len(want) {
		t.Fatalf("starts = %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("starts = %v, want %v", got, want)
		}
	}
}

func TestSearchWindow(t *testing.T) {
	from, to, loc := testWindow(t)
	if !from.Equal(at(loc, 2025, 12, 21, 0, 0)) || !to.Equal(at(loc, 2027, 12, 22, 0, 0)) {
		t.Fatalf("window = %v – %v", from, to)
	}
}

func TestExpandSingleTimed(t *testing.T) {
	from, to, loc := testWindow(t)
	start := time.Date(2026, 12, 21, 16, 30, 0, 0, time.UTC) // 17:30 in Berlin
	end := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	occ := expand([]RawEvent{{UUID: "a", Title: "Chor", StartTZ: "Europe/Berlin", EndTZ: "Europe/Berlin",
		StartAt: ms(start), EndAt: ms(end)}}, nil, from, to, loc)
	if len(occ) != 1 {
		t.Fatalf("occurrences = %v", occ)
	}
	o := occ[0]
	if o.Title != "Chor" || o.AllDay || o.Birthday || o.Color != (color.NRGBA{}) {
		t.Fatalf("occurrence = %+v", o)
	}
	if !o.Start.Equal(at(loc, 2026, 12, 21, 17, 30)) || !o.End.Equal(at(loc, 2026, 12, 21, 19, 0)) {
		t.Fatalf("occurrence = %v – %v", o.Start, o.End)
	}
	if o.Start.Location() != loc || o.Start.Hour() != 17 || o.End.Hour() != 19 {
		t.Fatalf("not in local time: %v – %v", o.Start, o.End)
	}

	// An end at or before the start lasts a minute.
	occ = expand([]RawEvent{{Title: "x", StartTZ: "Europe/Berlin", StartAt: ms(start), EndAt: ms(start.Add(-time.Hour))}},
		nil, from, to, loc)
	if len(occ) != 1 || occ[0].End.Sub(occ[0].Start) != time.Minute {
		t.Fatalf("end before start: %v", occ)
	}
}

func TestExpandAllDayInclusiveEnd(t *testing.T) {
	from, to, loc := testWindow(t)
	day := at(loc, 2026, 12, 23, 0, 0)
	cases := []struct {
		name       string
		ev         RawEvent
		start, end time.Time
	}{
		{"one day", RawEvent{AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(day)},
			day, at(loc, 2026, 12, 24, 0, 0)},
		{"holidays", RawEvent{AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(at(loc, 2026, 12, 30, 0, 0))},
			day, at(loc, 2026, 12, 31, 0, 0)},
		{"utc zone", RawEvent{AllDay: true, StartTZ: "UTC",
			StartAt: ms(time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)), EndAt: ms(time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC))},
			day, at(loc, 2026, 12, 24, 0, 0)},
		{"end before start", RawEvent{AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(day.AddDate(0, 0, -3))},
			day, at(loc, 2026, 12, 24, 0, 0)},
	}
	for _, c := range cases {
		c.ev.Title = c.name
		occ := expand([]RawEvent{c.ev}, nil, from, to, loc)
		if len(occ) != 1 || !occ[0].AllDay || !occ[0].Start.Equal(c.start) || !occ[0].End.Equal(c.end) {
			t.Fatalf("%s: %v", c.name, occ)
		}
		if occ[0].Start.Location() != loc {
			t.Fatalf("%s: start not in local time: %v", c.name, occ[0].Start)
		}
	}
}

func TestExpandAcrossDST(t *testing.T) {
	from, to, loc := testWindow(t)
	start := at(loc, 2026, 3, 22, 10, 0) // a Sunday, a week before summer time
	occ := expand([]RawEvent{{Title: "Gottesdienst", StartTZ: "Europe/Berlin", StartAt: ms(start), EndAt: ms(start.Add(time.Hour)),
		Recurrences: []string{"RRULE:FREQ=WEEKLY;BYDAY=SU;COUNT=3"}}}, nil, from, to, loc)
	wantStarts(t, occ, start, at(loc, 2026, 3, 29, 10, 0), at(loc, 2026, 4, 5, 10, 0))
	for _, o := range occ {
		if o.Start.Hour() != 10 || o.End.Sub(o.Start) != time.Hour {
			t.Fatalf("occurrence %v – %v", o.Start, o.End)
		}
	}

	// 02:30 the second time, in the hour repeated when the clocks go back, stays that instant.
	second := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)
	occ = expand([]RawEvent{{Title: "Nacht", StartTZ: "Europe/Berlin", StartAt: ms(second), EndAt: ms(second.Add(time.Hour))}},
		nil, from, to, loc)
	if len(occ) != 1 || !occ[0].Start.Equal(second) || occ[0].End.Sub(occ[0].Start) != time.Hour {
		t.Fatalf("repeated hour: %v", occ)
	}

	day := at(loc, 2026, 10, 25, 0, 0) // winter time starts: the day has 25 hours
	occ = expand([]RawEvent{{Title: "Umstellung", AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(day)}},
		nil, from, to, loc)
	if len(occ) != 1 || !occ[0].Start.Equal(day) || !occ[0].End.Equal(at(loc, 2026, 10, 26, 0, 0)) {
		t.Fatalf("all-day across the change: %v", occ)
	}
}

func TestExpandOtherZone(t *testing.T) {
	from, to, loc := testWindow(t)
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 22, 10, 0, 0, 0, tokyo)
	occ := expand([]RawEvent{{Title: "Tokio", StartTZ: "Asia/Tokyo", StartAt: ms(start), EndAt: ms(start.Add(time.Hour))}},
		nil, from, to, loc)
	wantStarts(t, occ, at(loc, 2026, 12, 22, 2, 0))

	// Empty or unknown zone: read as UTC. A weekly 10:00 in winter and summer stays 10:00 UTC.
	for _, tz := range []string{"", "Mars/Olympus", "Local", "Europe/../Berlin", "Europe/Berlin\r\nX-FOO:1"} {
		utcStart := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
		occ = expand([]RawEvent{{Title: "u", StartTZ: tz, StartAt: ms(utcStart), EndAt: ms(utcStart.Add(time.Hour)),
			Recurrences: []string{"RRULE:FREQ=MONTHLY;BYMONTHDAY=5;COUNT=7"}}}, nil, from, to, loc)
		if len(occ) != 7 || !occ[0].Start.Equal(utcStart) || !occ[6].Start.Equal(time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("zone %q: %v", tz, starts(occ))
		}
		// An all-day event's date is read in UTC too: 23.12. 00:00 Berlin is 22.12. in UTC.
		day := at(loc, 2026, 12, 23, 0, 0)
		occ = expand([]RawEvent{{Title: "d", AllDay: true, StartTZ: tz, StartAt: ms(day), EndAt: ms(day)}}, nil, from, to, loc)
		if len(occ) != 1 || !occ[0].Start.Equal(at(loc, 2026, 12, 22, 0, 0)) {
			t.Fatalf("zone %q all-day: %v", tz, occ)
		}
	}
}

func TestExpandRecurrence(t *testing.T) {
	from, to, loc := testWindow(t)
	utc := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }

	monthly := at(loc, 2026, 1, 15, 9, 0)
	occ := expand([]RawEvent{{Title: "m", StartTZ: "Europe/Berlin", StartAt: ms(monthly), EndAt: ms(monthly.Add(time.Hour)),
		Recurrences: []string{"RRULE:FREQ=MONTHLY;BYMONTHDAY=15;COUNT=3"}}}, nil, from, to, loc)
	wantStarts(t, occ, monthly, at(loc, 2026, 2, 15, 9, 0), at(loc, 2026, 3, 15, 9, 0))

	daily := RawEvent{Title: "d", StartTZ: "UTC", StartAt: ms(utc(20, 9)), EndAt: ms(utc(20, 10)),
		Recurrences: []string{"RRULE:FREQ=DAILY;UNTIL=20261224T000000Z", "EXDATE:20261222T090000Z"}}
	wantStarts(t, expand([]RawEvent{daily}, nil, from, to, loc), utc(20, 9), utc(21, 9), utc(23, 9))

	// RDATE and unknown lines are ignored.
	daily.Recurrences = append(daily.Recurrences, "RDATE:20261230T090000Z", "X-FOO:bar", "rdate:20261231T090000Z")
	wantStarts(t, expand([]RawEvent{daily}, nil, from, to, loc), utc(20, 9), utc(21, 9), utc(23, 9))

	// EXDATE without Z is the start zone's wall clock; several values in one line.
	local := at(loc, 2026, 12, 20, 9, 0)
	occ = expand([]RawEvent{{Title: "l", StartTZ: "Europe/Berlin", StartAt: ms(local), EndAt: ms(local.Add(time.Hour)),
		Recurrences: []string{"RRULE:FREQ=DAILY;COUNT=6", "EXDATE:20261222T090000,20261224T090000"}}}, nil, from, to, loc)
	wantStarts(t, occ, local, at(loc, 2026, 12, 21, 9, 0), at(loc, 2026, 12, 23, 9, 0), at(loc, 2026, 12, 25, 9, 0))

	// EXDATE with its own TZID.
	occ = expand([]RawEvent{{Title: "z", StartTZ: "Europe/Berlin", StartAt: ms(local), EndAt: ms(local.Add(time.Hour)),
		Recurrences: []string{"RRULE:FREQ=DAILY;COUNT=3", "EXDATE;TZID=UTC:20261221T080000"}}}, nil, from, to, loc)
	wantStarts(t, occ, local, at(loc, 2026, 12, 22, 9, 0))

	// All-day: EXDATE as a date.
	day := at(loc, 2026, 12, 20, 0, 0)
	occ = expand([]RawEvent{{Title: "a", AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(day),
		Recurrences: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE;VALUE=DATE:20261221"}}}, nil, from, to, loc)
	wantStarts(t, occ, day, at(loc, 2026, 12, 22, 0, 0), at(loc, 2026, 12, 23, 0, 0))
	occ = expand([]RawEvent{{Title: "a", AllDay: true, StartTZ: "Europe/Berlin", StartAt: ms(day), EndAt: ms(day),
		Recurrences: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE:20261221"}}}, nil, from, to, loc)
	wantStarts(t, occ, day, at(loc, 2026, 12, 22, 0, 0), at(loc, 2026, 12, 23, 0, 0))
	for _, o := range occ {
		if !o.AllDay || !o.End.Equal(o.Start.AddDate(0, 0, 1)) {
			t.Fatalf("all-day occurrence %+v", o)
		}
	}
}

func TestExpandEditedOccurrence(t *testing.T) {
	from, to, loc := testWindow(t)
	parent := at(loc, 2026, 12, 17, 10, 0) // Thursday
	edited := at(loc, 2026, 12, 24, 11, 0)
	occ := expand([]RawEvent{
		{UUID: "parent", Title: "Treffen", StartTZ: "Europe/Berlin", StartAt: ms(parent), EndAt: ms(parent.Add(time.Hour)),
			Recurrences: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE:20261224T100000"}},
		{UUID: "child", Title: "Treffen", StartTZ: "Europe/Berlin", StartAt: ms(edited), EndAt: ms(edited.Add(time.Hour))},
	}, nil, from, to, loc)
	wantStarts(t, occ, parent, edited, at(loc, 2026, 12, 31, 10, 0))
}

func TestExpandWindowAndBound(t *testing.T) {
	from, to, loc := testWindow(t)
	start := at(loc, 2010, 1, 1, 10, 0)
	begin := time.Now()
	occ := expand([]RawEvent{{Title: "täglich", StartTZ: "Europe/Berlin", StartAt: ms(start), EndAt: ms(start.Add(time.Hour)),
		Recurrences: []string{"RRULE:FREQ=DAILY"}}}, nil, from, to, loc)
	if d := time.Since(begin); d > time.Second {
		t.Fatalf("took %v", d)
	}
	if len(occ) != 731 || !occ[0].Start.Equal(at(loc, 2025, 12, 21, 10, 0)) || !occ[730].Start.Equal(at(loc, 2027, 12, 21, 10, 0)) {
		t.Fatalf("%d occurrences, %v … %v", len(occ), occ[0].Start, occ[len(occ)-1].Start)
	}

	// 25 000 single events across the window: the 20 000 nearest to its middle stay, in start order.
	const n = 25000
	step := (to.Sub(from) / n).Truncate(time.Minute)
	evs := make([]RawEvent, n)
	for i := range evs {
		s := from.Add(time.Duration(i) * step)
		evs[i] = RawEvent{Title: "e", StartTZ: "Europe/Berlin", StartAt: ms(s), EndAt: ms(s.Add(time.Minute))}
	}
	occ = expand(evs, nil, from, to, loc)
	if len(occ) != maxOccurrences {
		t.Fatalf("%d occurrences", len(occ))
	}
	mid := from.Add(to.Sub(from) / 2)
	dist := func(s time.Time) time.Duration {
		if d := s.Sub(mid); d >= 0 {
			return d
		}
		return mid.Sub(s.Add(time.Minute))
	}
	kept := map[int64]bool{}
	var worstKept time.Duration
	for i, o := range occ {
		if i > 0 && o.Start.Before(occ[i-1].Start) {
			t.Fatal("not in start order")
		}
		kept[o.Start.UnixMilli()] = true
		worstKept = max(worstKept, dist(o.Start))
	}
	for _, e := range evs {
		if s := time.UnixMilli(e.StartAt); !kept[e.StartAt] && dist(s) < worstKept {
			t.Fatalf("dropped %v (%v from the middle) but kept one %v away", s, dist(s), worstKept)
		}
	}
}

func TestBirthdays(t *testing.T) {
	from, to, loc := testWindow(t)
	yearly := []string{"RRULE:FREQ=YEARLY"}
	born := at(loc, 1950, 3, 5, 0, 0)
	cases := []struct {
		name     string
		ev       RawEvent
		birthday bool
		count    int // occurrences in the window; -1: not checked
	}{
		{"type 1", RawEvent{Title: "Opa", Type: 1, StartTZ: "Europe/Berlin", StartAt: ms(born), EndAt: ms(born)}, true, 2},
		{"type 1 timed", RawEvent{Title: "Oma", Type: 1, StartTZ: "Europe/Berlin", StartAt: ms(born.Add(9 * time.Hour)),
			EndAt: ms(born.Add(10 * time.Hour))}, true, 2},
		{"Geburtstag", RawEvent{Title: "Geburtstag Anna", Recurrences: yearly, AllDay: true, StartTZ: "Europe/Berlin",
			StartAt: ms(born), EndAt: ms(born)}, true, 2},
		{"Geb.", RawEvent{Title: "Anna Geb.", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"Geb,", RawEvent{Title: "Anna Geb, 75", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"Geb)", RawEvent{Title: "Anna (Geb)", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"Geb end", RawEvent{Title: "Anna Geb", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"Gebiet", RawEvent{Title: "Gebiet mähen", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, false, -1},
		{"geb word", RawEvent{Title: "geb Anna", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"cake", RawEvent{Title: "🎂 Anna", Recurrences: []string{"RRULE:FREQ=YEARLY;BYMONTH=3"}, AllDay: true,
			StartAt: ms(born), EndAt: ms(born)}, true, -1},
		{"Hochzeitstag", RawEvent{Title: "Hochzeitstag", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, false, -1},
		{"Gebühren", RawEvent{Title: "Gebühren zahlen", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, false, -1},
		{"Abgeben", RawEvent{Title: "Steuer abgeb. ", Recurrences: yearly, AllDay: true, StartAt: ms(born), EndAt: ms(born)}, false, -1},
		{"monthly", RawEvent{Title: "Geburtstag", Recurrences: []string{"RRULE:FREQ=MONTHLY"}, AllDay: true,
			StartAt: ms(born), EndAt: ms(born)}, false, -1},
		{"once", RawEvent{Title: "Geburtstag Anna (Feier)", StartTZ: "Europe/Berlin", StartAt: ms(at(loc, 2026, 12, 27, 15, 0)),
			EndAt: ms(at(loc, 2026, 12, 27, 18, 0))}, false, 1},
		{"memo", RawEvent{Title: "Geburtstag", Type: 1, Category: 2, StartAt: ms(born), EndAt: ms(born)}, true, 0},
		{"deleted", RawEvent{Title: "Geburtstag", Type: 1, Deleted: true, StartAt: ms(born), EndAt: ms(born)}, true, 0},
	}
	for _, c := range cases {
		if got := isBirthday(c.ev); got != c.birthday {
			t.Errorf("%s: isBirthday = %v", c.name, got)
		}
		occ := expand([]RawEvent{c.ev}, nil, from, to, loc)
		if c.count >= 0 && len(occ) != c.count {
			t.Errorf("%s: %d occurrences: %v", c.name, len(occ), occ)
		}
		for _, o := range occ {
			if o.Birthday != c.birthday {
				t.Errorf("%s: Birthday = %v", c.name, o.Birthday)
			}
		}
		if c.ev.Type == 1 && c.count > 0 {
			want := []time.Time{at(loc, 2026, 3, 5, 0, 0), at(loc, 2027, 3, 5, 0, 0)}
			wantStarts(t, occ, want...)
			for _, o := range occ {
				if !o.AllDay || !o.End.Equal(o.Start.AddDate(0, 0, 1)) {
					t.Errorf("%s: %+v not all-day", c.name, o)
				}
			}
		}
	}
}

func TestExpandLabelsAndHostileTitle(t *testing.T) {
	from, to, loc := testWindow(t)
	red := color.NRGBA{R: 0xe7, G: 0x3b, B: 0x3b, A: 0xff}
	labels := map[string]color.NRGBA{"1": red}
	s := at(loc, 2026, 12, 21, 10, 0)
	ev := func(title, label string, rec ...string) RawEvent {
		return RawEvent{Title: title, LabelID: label, StartTZ: "Europe/Berlin", StartAt: ms(s), EndAt: ms(s.Add(time.Hour)), Recurrences: rec}
	}
	occ := expand([]RawEvent{ev("a", "1"), ev("b", "9")}, labels, from, to, loc)
	if len(occ) != 2 || occ[0].Color != red || occ[1].Color != (color.NRGBA{}) {
		t.Fatalf("colors: %+v", occ)
	}

	hostile := strings.Repeat("a\x00\u202e\xff", 1250) + "\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nDTSTART:20261222T100000Z\r\nEND:VEVENT"
	occ = expand([]RawEvent{ev(hostile, "")}, labels, from, to, loc)
	if len(occ) != 1 || !utf8.ValidString(occ[0].Title) || utf8.RuneCountInString(occ[0].Title) > maxTitleRunes {
		t.Fatalf("hostile title: %d occurrences, %+v", len(occ), occ)
	}
	if !strings.HasPrefix(occ[0].Title, "a\x00\u202e") {
		t.Fatalf("title %q", occ[0].Title)
	}

	// A line break inside one recurrence line: only its first line counts.
	for _, rec := range []string{
		"RRULE:FREQ=DAILY;COUNT=2\nBEGIN:VEVENT\nDTSTART:20261225T100000Z\nEND:VEVENT",
		"RRULE:FREQ=DAILY;COUNT=2\r\nBEGIN:VEVENT",
		"RRULE:FREQ=DAILY;COUNT=2\rRRULE:FREQ=DAILY",
	} {
		occ = expand([]RawEvent{ev("r", "", rec, "EXDATE:20261230T100000Z\nBEGIN:VEVENT\nDTSTART:20261226T100000Z")}, nil, from, to, loc)
		wantStarts(t, occ, s, at(loc, 2026, 12, 22, 10, 0))
	}
	occ = expand([]RawEvent{ev("r", "", "RRULE:FREQ=DAILY\nBEGIN:VEVENT")}, nil, from, to, loc)
	if len(occ) != 366 || !occ[365].Start.Equal(at(loc, 2027, 12, 21, 10, 0)) {
		t.Fatalf("%d occurrences", len(occ))
	}

	// Times far outside what a calendar holds do not panic.
	expand([]RawEvent{{Title: "x", StartAt: 1 << 62, EndAt: -1 << 62}, {Title: "y", AllDay: true, StartAt: -1 << 62, EndAt: 1 << 62,
		Recurrences: []string{"RRULE:FREQ=YEARLY", "EXDATE:", "EXDATE;TZID=:", "EXDATE:1,,Z,20261221T100000ZZ"}}}, nil, from, to, loc)
}
