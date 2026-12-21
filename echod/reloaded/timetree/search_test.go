package timetree

import (
	"math/rand"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// searchNow is Monday 21 December 2026, 14:30.
var searchNow = bt(2026, 12, 21, 14, 30)

// searchSvc is a service holding exactly occ and status st.
func searchSvc(occ []Occurrence, st Status) *Service {
	s := newService(Options{
		Config: func() config.TimeTree {
			return config.TimeTree{Enabled: true, Email: "a@example.invalid", Password: "x"}
		},
		Now: func() time.Time { return searchNow },
		Loc: svcLoc,
	}, nil)
	// The service keeps its occurrences in start order; so does this one.
	s.occ = slices.Clone(occ)
	slices.SortStableFunc(s.occ, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	s.status = st
	return s
}

func okStatus() Status { return Status{Connected: true, Calendars: 1, Synced: searchNow, Loaded: true} }

func timed(title string, start time.Time, d time.Duration) Occurrence {
	return Occurrence{Title: title, Start: start, End: start.Add(d)}
}

func allDay(title string, y int, m time.Month, d, days int) Occurrence {
	return Occurrence{Title: title, AllDay: true, Start: bt(y, m, d, 0, 0), End: bt(y, m, d+days, 0, 0)}
}

func titleList(o []Occurrence) []string {
	out := []string{}
	for _, x := range o {
		out = append(out, x.Title)
	}
	return out
}

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"Zahnärztin":   "zahnaerztin",
		"Straße":       "strasse",
		"Café-Besuch!": "cafe besuch",
		"ZAHNAERZT":    "zahnaerzt",
		"ÖL Über":      "oel ueber",
	} {
		if got := fold(in); got != want {
			t.Errorf("fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQueryWords(t *testing.T) {
	for in, want := range map[string][]string{
		"der Zahnarzttermin":   {"zahnarzttermin"},
		"Termin beim Zahnarzt": {"zahnarzt"},
		"am die das":           {},
		"x":                    {},
		"Oma Inges Geburtstag": {"oma", "inges", "geburtstag"},
	} {
		if got := queryWords(in); !reflect.DeepEqual(got, want) {
			t.Errorf("queryWords(%q) = %#v, want %#v", in, got, want)
		}
	}
}

func zahn() []Occurrence {
	return []Occurrence{
		timed("Zahnarzt", bt(2027, 1, 15, 10, 0), time.Hour),
		timed("Zahnarzt", bt(2026, 11, 10, 10, 0), time.Hour),
		timed("Elternabend", bt(2026, 12, 22, 19, 0), time.Hour),
	}
}

func TestSearchPastFutureBoth(t *testing.T) {
	s := searchSvc(zahn(), okStatus())
	day := func(o Occurrence) string { return o.Start.Format("02.01.") }
	for dir, want := range map[Direction][]string{Past: {"10.11."}, Future: {"15.01."}, Both: {"15.01.", "10.11."}} {
		r := s.Search(Query{Text: "Zahnarzt", Dir: dir}, searchNow)
		var got []string
		for _, h := range r.Hits {
			got = append(got, day(h))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("dir %d: %v, want %v", dir, got, want)
		}
	}
}

func TestSearchFutureAndPastOrder(t *testing.T) {
	occ := []Occurrence{
		timed("Sport", bt(2026, 12, 30, 10, 0), time.Hour),
		timed("Sport", bt(2026, 12, 24, 10, 0), time.Hour),
		timed("Sport", bt(2026, 12, 1, 10, 0), time.Hour),
		timed("Sport", bt(2026, 12, 10, 10, 0), time.Hour),
		timed("Sport", bt(2026, 12, 21, 14, 0), time.Hour), // running
	}
	s := searchSvc(occ, okStatus())
	f := s.Search(Query{Text: "Sport", Dir: Future}, searchNow).Hits
	if len(f) != 3 || !f[0].Start.Equal(bt(2026, 12, 21, 14, 0)) || !f[2].Start.Equal(bt(2026, 12, 30, 10, 0)) {
		t.Errorf("future: %v", f)
	}
	p := s.Search(Query{Text: "Sport", Dir: Past}, searchNow).Hits
	if len(p) != 3 || !p[0].Start.Equal(bt(2026, 12, 21, 14, 0)) || !p[2].Start.Equal(bt(2026, 12, 1, 10, 0)) {
		t.Errorf("past: %v", p)
	}
}

func TestSearchUmlautAndGenitive(t *testing.T) {
	occ := []Occurrence{
		timed("Zahnärztin Dr. B.", bt(2026, 12, 23, 9, 0), time.Hour),
		timed("Geburtstag Oma Inge", bt(2026, 12, 24, 9, 0), time.Hour),
		{Title: "Inge", Birthday: true, AllDay: true, Start: bt(2026, 12, 25, 0, 0), End: bt(2026, 12, 26, 0, 0)},
		timed("Elternabend", bt(2026, 12, 22, 19, 0), time.Hour),
	}
	s := searchSvc(occ, okStatus())
	for q, want := range map[string][]string{
		"zahnaerzt":            {"Zahnärztin Dr. B."},
		"Zahnärztin":           {"Zahnärztin Dr. B."},
		"Oma Inges Geburtstag": {"Geburtstag Oma Inge"},
		"Inges Geburtstag":     {"Geburtstag Oma Inge", "Inge"},
		"Geburtstag":           {"Geburtstag Oma Inge", "Inge"},
		"geb":                  {"Geburtstag Oma Inge", "Inge"},
	} {
		got := titleList(s.Search(Query{Text: q, Dir: Future}, searchNow).Hits)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
	// a short word ending in s is not stripped
	if m := matches([]string{"abs"}, timed("Ab", searchNow, time.Hour)); m {
		t.Error(`"abs" matched "Ab"`)
	}
}

func TestSearchRange(t *testing.T) {
	occ := []Occurrence{
		{Title: "Urlaub", AllDay: true, Start: bt(2026, 12, 18, 0, 0), End: bt(2026, 12, 28, 0, 0)},
		timed("Spaet", bt(2026, 12, 26, 18, 0), time.Hour),
		timed("Frueh", bt(2026, 12, 26, 8, 0), time.Hour),
		timed("Naechster Tag", bt(2026, 12, 27, 0, 0), time.Hour),
		timed("Vortag", bt(2026, 12, 25, 22, 0), time.Hour),
		timed("Weit", bt(2027, 11, 1, 10, 0), time.Hour),
	}
	s := searchSvc(occ, okStatus())
	r := s.Search(Query{From: bt(2026, 12, 26, 0, 0), To: bt(2026, 12, 27, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Urlaub", "Frueh", "Spaet"}) || r.Error != "" || r.Refused != "" {
		t.Errorf("day: %v %q %q", got, r.Error, r.Refused)
	}
	if r = s.Search(Query{From: bt(2026, 12, 27, 0, 0), To: bt(2026, 12, 27, 0, 0)}, searchNow); r.Refused != "Der Zeitraum ist leer." || r.Error != "" || len(r.Hits) != 0 {
		t.Errorf("empty: %+v", r)
	}
	if r = s.Search(Query{From: bt(2030, 1, 1, 0, 0), To: bt(2030, 1, 2, 0, 0)}, searchNow); r.Refused != "Der Kalender reicht nur etwa ein Jahr zurück und voraus." || r.Error != "" {
		t.Errorf("outside: %+v", r)
	}
	// longer than 366 days is cut: from 21.12.2026 the cut ends 22.12.2027, so "Weit" (1.11.2027) is in
	// and a day just beyond is not.
	occ = append(occ, timed("Dahinter", bt(2027, 12, 22, 10, 0), time.Hour))
	s = searchSvc(occ, okStatus())
	r = s.Search(Query{From: bt(2026, 12, 21, 0, 0), To: bt(2029, 1, 1, 0, 0), Text: "weit dahinter"}, searchNow)
	if len(r.Hits) != 0 {
		t.Errorf("both words cannot match one title: %v", r.Hits)
	}
	r = s.Search(Query{From: bt(2026, 12, 21, 0, 0), To: bt(2029, 1, 1, 0, 0), Text: "dahinter"}, searchNow)
	if len(r.Hits) != 0 || r.Error != "" || r.Refused != "" {
		t.Errorf("cut at 366 days: %+v", r)
	}
	r = s.Search(Query{From: bt(2026, 12, 21, 0, 0), To: bt(2029, 1, 1, 0, 0), Text: "weit"}, searchNow)
	if len(r.Hits) != 1 {
		t.Errorf("inside the cut: %+v", r)
	}
}

// A range reaching beyond the search window on both sides is cut to the window first, then to the
// 366 days around now: it finds past and coming events instead of being refused as outside or
// keeping only the past year.
func TestSearchRangeClippedToWindowFirst(t *testing.T) {
	occ := []Occurrence{
		timed("Fruehjahr", bt(2026, 6, 1, 10, 0), time.Hour), // in the window, but more than half a year back
		timed("Herbst", bt(2026, 10, 1, 10, 0), time.Hour),
		timed("Ostern", bt(2027, 3, 28, 10, 0), time.Hour),
		timed("Sommer", bt(2027, 8, 1, 10, 0), time.Hour), // in the window, but more than half a year ahead
		timed("Zu alt", bt(2025, 12, 1, 10, 0), time.Hour),
	}
	s := searchSvc(occ, Status{Connected: true, Synced: searchNow, Loaded: true, Error: "Nicht erreichbar"})
	r := s.Search(Query{From: bt(2020, 1, 1, 0, 0), To: bt(2029, 1, 1, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Herbst", "Ostern"}) || r.Refused != "" {
		t.Errorf("wide range: %v %+v", got, r)
	}
	if r.Error != "Nicht erreichbar" {
		t.Errorf("the sync's status is kept apart: %+v", r)
	}
	// A refusal leaves Error to the sync.
	r = s.Search(Query{From: bt(2030, 1, 1, 0, 0), To: bt(2030, 1, 2, 0, 0)}, searchNow)
	if r.Refused == "" || r.Error != "Nicht erreichbar" || len(r.Hits) != 0 {
		t.Errorf("outside: %+v", r)
	}
}

func TestSearchLimitAndMore(t *testing.T) {
	var occ []Occurrence
	for i := 0; i < 12; i++ {
		occ = append(occ, timed("Sport", bt(2026, 12, 22, 8, 0).AddDate(0, 0, i), time.Hour))
	}
	s := searchSvc(occ, okStatus())
	r := s.Search(Query{Text: "Sport"}, searchNow)
	if len(r.Hits) != 8 || r.More != 4 {
		t.Errorf("default: %d %d", len(r.Hits), r.More)
	}
	r = s.Search(Query{Text: "Sport", Limit: 3}, searchNow)
	if len(r.Hits) != 3 || r.More != 9 {
		t.Errorf("limit 3: %d %d", len(r.Hits), r.More)
	}
}

func TestSearchStatusCarried(t *testing.T) {
	s := searchSvc(nil, Status{Error: "kaputt"})
	r := s.Search(Query{Text: "Zahnarzt"}, searchNow)
	if r.Loaded || r.Error != "kaputt" || len(r.Hits) != 0 {
		t.Errorf("no data: %+v", r)
	}
	st := okStatus()
	st.Error = "Nicht erreichbar"
	s = searchSvc(zahn(), st)
	r = s.Search(Query{Text: "Zahnarzt"}, searchNow)
	if !r.Loaded || r.Error != "Nicht erreichbar" || !r.Synced.Equal(searchNow) || len(r.Hits) != 2 {
		t.Errorf("with cache: %+v", r)
	}
	a := s.Agenda(searchNow, 5)
	if !a.Loaded || a.Error != "Nicht erreichbar" || !a.Synced.Equal(searchNow) {
		t.Errorf("agenda status: %+v", a)
	}
}

func agendaSet() []Occurrence {
	return []Occurrence{
		{Title: "Urlaub", AllDay: true, Start: bt(2026, 12, 18, 0, 0), End: bt(2026, 12, 28, 0, 0)},
		allDay("Heute", 2026, 12, 21, 1),
		timed("Geburtstagsfeier", bt(2026, 12, 21, 17, 30), 2*time.Hour),
		timed("Elternabend", bt(2026, 12, 21, 19, 0), time.Hour),
		{Title: "Torte", Birthday: true, AllDay: true, Start: bt(2026, 12, 22, 0, 0), End: bt(2026, 12, 23, 0, 0)},
	}
}

func TestAgenda(t *testing.T) {
	s := searchSvc(agendaSet(), okStatus())
	a := s.Agenda(searchNow, 10)
	if a.Next == nil || a.Next.Title != "Geburtstagsfeier" {
		t.Fatalf("next: %+v", a.Next)
	}
	if got := titleList(a.Running); !reflect.DeepEqual(got, []string{"Heute", "Urlaub"}) {
		t.Errorf("running: %v", got)
	}
	if got := titleList(a.Later); !reflect.DeepEqual(got, []string{"Elternabend", "Torte"}) {
		t.Errorf("later: %v", got)
	}
	a = s.Agenda(searchNow, 3)
	if len(a.Running)+len(a.Later) != 3 || a.Later[0].Title != "Elternabend" {
		t.Errorf("n=3: %v %v", titleList(a.Running), titleList(a.Later))
	}
	a = s.Agenda(bt(2026, 12, 30, 9, 0), 3)
	if a.Next != nil || len(a.Later) != 0 {
		t.Errorf("nothing ahead: %+v", a)
	}
}

func TestAgendaAtMidnight(t *testing.T) {
	s := searchSvc([]Occurrence{allDay("Heute", 2026, 12, 21, 1)}, okStatus())
	late := time.Date(2026, 12, 21, 23, 59, 59, 0, svcLoc)
	if a := s.Agenda(late, 5); len(a.Running) != 1 {
		t.Errorf("23:59:59: %+v", a)
	}
	if a := s.Agenda(bt(2026, 12, 22, 0, 0), 5); len(a.Running) != 0 {
		t.Errorf("00:00:00: %+v", a)
	}
}

// Only to: up to a coming day searches from today on, up to a past day the 366 days before it.
func TestSearchRangeOnlyTo(t *testing.T) {
	occ := []Occurrence{
		timed("Letztes Jahr", bt(2026, 1, 10, 10, 0), time.Hour),
		timed("Gestern", bt(2026, 12, 20, 10, 0), time.Hour),
		timed("Heute frueh", bt(2026, 12, 21, 8, 0), time.Hour),
		timed("Silvester", bt(2026, 12, 31, 20, 0), time.Hour),
		timed("Januar", bt(2027, 1, 15, 10, 0), time.Hour),
		timed("Februar", bt(2027, 2, 2, 10, 0), time.Hour),
	}
	s := searchSvc(occ, okStatus())
	// "bis Ende Januar": to is 31.1.2027 inclusive, so Query.To is 1.2.2027.
	r := s.Search(Query{To: bt(2027, 2, 1, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Heute frueh", "Silvester", "Januar"}) || r.Refused != "" {
		t.Errorf("only to, coming: %v %+v", got, r)
	}
	// Up to a past day: the 366 days before it, cut to the window.
	r = s.Search(Query{To: bt(2026, 12, 21, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Letztes Jahr", "Gestern"}) || r.Refused != "" {
		t.Errorf("only to, past: %v %+v", got, r)
	}
	r = s.Search(Query{To: bt(2026, 3, 1, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Letztes Jahr"}) || r.Refused != "" {
		t.Errorf("only to, long ago: %v %+v", got, r)
	}
	if r = s.Search(Query{To: bt(2025, 6, 1, 0, 0)}, searchNow); r.Refused != errRangeOutside {
		t.Errorf("only to, before the window: %+v", r)
	}
}

// Only from: from that day to at most 366 days later, cut to the window.
func TestSearchRangeOnlyFrom(t *testing.T) {
	occ := []Occurrence{
		timed("Gestern", bt(2026, 12, 20, 10, 0), time.Hour),
		timed("Januar", bt(2027, 1, 15, 10, 0), time.Hour),
		timed("Ende", bt(2027, 12, 21, 10, 0), time.Hour),
	}
	s := searchSvc(occ, okStatus())
	r := s.Search(Query{From: bt(2026, 12, 21, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Januar", "Ende"}) || r.Refused != "" {
		t.Errorf("only from: %v %+v", got, r)
	}
	r = s.Search(Query{From: bt(2026, 1, 1, 0, 0)}, searchNow)
	if got := titleList(r.Hits); !reflect.DeepEqual(got, []string{"Gestern"}) || r.Refused != "" {
		t.Errorf("only from, past: %v %+v", got, r)
	}
}

// agendaRef is the agenda as the plain definition has it: everything sorted by start and end, the
// running ones by end, cut to n.
func agendaRef(occ []Occurrence, now time.Time, n int) (next *Occurrence, running, later []Occurrence) {
	occ = slices.Clone(occ)
	slices.SortStableFunc(occ, func(a, b Occurrence) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return a.End.Compare(b.End)
	})
	var ahead []Occurrence
	for _, o := range occ {
		switch {
		case o.Start.After(now):
			ahead = append(ahead, o)
		case o.End.After(now):
			running = append(running, o)
		}
	}
	slices.SortStableFunc(running, func(x, y Occurrence) int { return x.End.Compare(y.End) })
	running = running[:min(len(running), n)]
	if len(ahead) > 0 {
		next = &ahead[0]
		later = ahead[1:min(len(ahead), 1+n-len(running))]
	}
	return next, running, later
}

// The walk over the start-ordered occurrences gives what the plain definition gives, ties included.
func TestAgendaMatchesDefinition(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	base := bt(2026, 12, 21, 0, 0)
	for round := 0; round < 300; round++ {
		var occ []Occurrence
		for i := rng.Intn(40); i > 0; i-- {
			start := base.Add(time.Duration(rng.Intn(12)) * 4 * time.Hour) // few distinct starts: ties
			end := start.Add(time.Duration(1+rng.Intn(6)) * 4 * time.Hour)
			occ = append(occ, Occurrence{Title: string(rune('A' + i%26)), Start: start, End: end})
		}
		s := searchSvc(occ, okStatus())
		now := base.Add(time.Duration(rng.Intn(48)) * time.Hour)
		n := rng.Intn(6)
		a := s.Agenda(now, n)
		next, running, later := agendaRef(s.occ, now, n)
		if (a.Next == nil) != (next == nil) || (next != nil && !reflect.DeepEqual(*a.Next, *next)) {
			t.Fatalf("round %d next: %+v, want %+v", round, a.Next, next)
		}
		if len(a.Running) != len(running) || (len(running) > 0 && !reflect.DeepEqual(a.Running, running)) {
			t.Fatalf("round %d running: %v, want %v", round, a.Running, running)
		}
		if len(a.Later) != len(later) || (len(later) > 0 && !reflect.DeepEqual(a.Later, later)) {
			t.Fatalf("round %d later: %v, want %v", round, a.Later, later)
		}
	}
}

func bigCalendar(count int) []Occurrence {
	occ := make([]Occurrence, 0, count)
	start := bt(2025, 12, 22, 9, 0)
	for i := 0; i < count; i++ {
		occ = append(occ, timed("Termin", start.Add(time.Duration(i)*45*time.Minute), time.Hour))
	}
	return occ
}

// A draw copies only what the page gets, not the whole calendar.
func TestAgendaDoesNotCopyEverything(t *testing.T) {
	s := searchSvc(bigCalendar(20000), okStatus())
	now := s.occ[10000].Start.Add(30 * time.Minute)
	if allocs := testing.AllocsPerRun(20, func() { s.Agenda(now, 5) }); allocs > 4 {
		t.Errorf("%v allocations per draw", allocs)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < 10; i++ {
		s.Agenda(now, 5)
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / 10; per > 16<<10 {
		t.Errorf("%d bytes per draw over 20000 occurrences", per)
	}
}

func BenchmarkAgenda(b *testing.B) {
	s := searchSvc(bigCalendar(20000), okStatus())
	now := s.occ[10000].Start.Add(30 * time.Minute)
	b.ReportAllocs()
	for b.Loop() {
		s.Agenda(now, 5)
	}
}
