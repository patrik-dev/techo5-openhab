package turn

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// calendarNow is Monday 21 December 2026, 14:20 local time.
var calendarNow = time.Date(2026, 12, 21, 14, 20, 0, 0, time.Local)

// fakeCalendar answers every search with res and records the queries.
type fakeCalendar struct {
	mu      sync.Mutex
	on      bool
	res     timetree.Result
	queries []timetree.Query
}

func (f *fakeCalendar) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on
}

func (f *fakeCalendar) Search(q timetree.Query, now time.Time) timetree.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	return f.res
}

func (f *fakeCalendar) searched() []timetree.Query {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]timetree.Query(nil), f.queries...)
}

func loadedResult(hits ...timetree.Occurrence) timetree.Result {
	return timetree.Result{Hits: hits, Loaded: true, Synced: calendarNow.Add(-5 * time.Minute)}
}

func calendarRunner(t *testing.T, c Calendar) *Runner {
	t.Helper()
	r := toolRunner(t, house(), nil)
	r.now = func() time.Time { return calendarNow }
	if c != nil {
		r.SetCalendar(c)
	}
	return r
}

func callCalendar(r *Runner, args map[string]any) map[string]any {
	return r.exec(context.Background(), fc("calendar_search", args), &turnState{})
}

func hasTool(ts []gemini.Tool, name string) bool {
	for _, t := range ts {
		if t.Name == name {
			return true
		}
	}
	return false
}

func TestCalendarToolOfferedOnlyWhenAvailable(t *testing.T) {
	off := &fakeCalendar{on: false}
	for name, r := range map[string]*Runner{"unset": calendarRunner(t, nil), "unavailable": calendarRunner(t, off)} {
		if hasTool(r.offered(false), "calendar_search") || hasTool(r.offered(true), "calendar_search") {
			t.Errorf("%s: calendar_search offered", name)
		}
		if !hasTool(r.offered(false), "weather") || !hasTool(r.offered(true), "weather") || !hasTool(r.offered(false), "heard") || hasTool(r.offered(true), "heard") {
			t.Errorf("%s: other tools wrong", name)
		}
		if s := r.system(calendarNow); strings.Contains(s, "calendar_search") {
			t.Errorf("%s: prompt names calendar_search", name)
		}
	}
	r := calendarRunner(t, off)
	before := r.liveBase(nil)
	off.mu.Lock()
	off.on = true
	off.mu.Unlock()
	if !hasTool(r.offered(false), "calendar_search") || !hasTool(r.offered(true), "calendar_search") {
		t.Error("calendar_search not offered while available")
	}
	if len(r.offered(false)) != len(tools) || len(r.offered(true)) != len(liveTools) {
		t.Errorf("offered %d/%d, want %d/%d", len(r.offered(false)), len(r.offered(true)), len(tools), len(liveTools))
	}
	if s := r.system(calendarNow); !strings.Contains(s, calendarRule) {
		t.Error("prompt lacks the calendar rule")
	}
	if !strings.Contains(r.liveBase(nil), calendarRule) || strings.Contains(r.liveBase(nil), "heard") {
		t.Error("live prompt lacks the calendar rule")
	}
	if r.liveBase(nil) == before {
		t.Error("liveBase did not change with the calendar's availability: a prepared session would be used")
	}
}

func TestCalendarToolSchema(t *testing.T) {
	var tl *gemini.Tool
	for i := range tools {
		if tools[i].Name == "calendar_search" {
			tl = &tools[i]
		}
	}
	if tl == nil {
		t.Fatal("no calendar_search tool")
	}
	if !strings.Contains(tl.Description, "Kalender") || !strings.Contains(tl.Description, "JJJJ-MM-TT") {
		t.Errorf("description %q", tl.Description)
	}
	// The example name is a neutral one, not a real person's.
	if text, _ := tl.Parameters["properties"].(map[string]any)["text"].(map[string]any)["description"].(string); !strings.Contains(text, "Geburtstag Oma") || strings.Contains(text, "Inge") {
		t.Errorf("text description %q", text)
	}
	if _, ok := tl.Parameters["required"]; ok {
		t.Errorf("nothing may be required: %v", tl.Parameters)
	}
	props, _ := tl.Parameters["properties"].(map[string]any)
	if len(props) != 4 {
		t.Errorf("properties %v", props)
	}
	for _, k := range []string{"text", "from", "to", "direction"} {
		p, _ := props[k].(map[string]any)
		if p["type"] != "string" || p["description"] == "" {
			t.Errorf("%s: %v", k, p)
		}
	}
	dir, _ := props["direction"].(map[string]any)
	enum, _ := dir["enum"].([]string)
	if strings.Join(enum, ",") != "future,past,both" {
		t.Errorf("direction enum %v", dir["enum"])
	}
	if !hasTool(liveTools, "calendar_search") {
		t.Error("live tools lack calendar_search")
	}
}

func TestCalendarArgs(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.Local) }
	cases := []struct {
		args map[string]any
		want *timetree.Query // nil: refused, nothing searched
	}{
		{map[string]any{"text": "Zahnarzt", "direction": "past"}, &timetree.Query{Text: "Zahnarzt", Dir: timetree.Past}},
		{map[string]any{"text": "Zahnarzt", "direction": "future"}, &timetree.Query{Text: "Zahnarzt", Dir: timetree.Future}},
		{map[string]any{"text": "Zahnarzt", "direction": "both"}, &timetree.Query{Text: "Zahnarzt", Dir: timetree.Both}},
		{map[string]any{}, &timetree.Query{}},
		{map[string]any{"from": "2026-12-26"}, &timetree.Query{From: day(12, 26), To: day(12, 27)}},
		{map[string]any{"from": "2026-12-24", "to": "2026-12-26"}, &timetree.Query{From: day(12, 24), To: day(12, 27)}},
		{map[string]any{"to": "2026-12-26"}, &timetree.Query{To: day(12, 27)}},
		{map[string]any{"from": "24.12."}, nil},
		{map[string]any{"to": "2026-12-32"}, nil},
		{map[string]any{"direction": "gestern"}, nil},
		{map[string]any{"from": "2026-02-30"}, nil},
		{map[string]any{"from": "2026-12-26", "to": "2026-12-24"}, nil},
	}
	for _, c := range cases {
		cal := &fakeCalendar{on: true, res: loadedResult()}
		r := calendarRunner(t, cal)
		res := callCalendar(r, c.args)
		got := cal.searched()
		if c.want == nil {
			if res["error"] == nil || len(got) != 0 {
				t.Errorf("%v: %v, searched %v", c.args, res, got)
			}
			continue
		}
		if res["error"] != nil || len(got) != 1 {
			t.Errorf("%v: %v, searched %v", c.args, res, got)
			continue
		}
		q := got[0]
		if q.Text != c.want.Text || q.Dir != c.want.Dir || !q.From.Equal(c.want.From) || !q.To.Equal(c.want.To) || q.Limit != 0 {
			t.Errorf("%v: query %+v, want %+v", c.args, q, *c.want)
		}
	}
}

func TestCalendarResultFields(t *testing.T) {
	timed := timetree.Occurrence{
		Title: "Elternabend", Start: time.Date(2026, 12, 21, 17, 30, 0, 0, time.Local),
		End: time.Date(2026, 12, 21, 19, 0, 0, 0, time.Local),
	}
	holiday := timetree.Occurrence{
		Title: "Urlaub\x07 Ostsee\xff", AllDay: true, Start: time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local),
		End: time.Date(2026, 12, 31, 0, 0, 0, 0, time.Local),
	}
	birthday := timetree.Occurrence{
		Title: "Inge", AllDay: true, Birthday: true, Start: time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local),
		End: time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local),
	}
	overnight := timetree.Occurrence{
		Title: "Nachtdienst", Start: time.Date(2026, 12, 24, 22, 0, 0, 0, time.Local),
		End: time.Date(2026, 12, 25, 6, 0, 0, 0, time.Local),
	}
	res := loadedResult(timed, holiday, birthday, overnight)
	res.More = 3
	r := calendarRunner(t, &fakeCalendar{on: true, res: res})
	out := callCalendar(r, map[string]any{"from": "2026-12-21", "to": "2026-12-31"})
	if out["ok"] != true || out["weitere"] != 3 {
		t.Fatalf("result %v", out)
	}
	if _, ok := out["hinweis"]; ok {
		t.Errorf("fresh data with hinweis: %v", out)
	}
	list, _ := out["termine"].([]map[string]any)
	want := []map[string]any{
		{"titel": "Elternabend", "datum": "Montag, 21.12.2026", "uhrzeit": "17:30 Uhr", "ende": "19:00 Uhr", "geburtstag": false},
		{"titel": "Urlaub Ostsee", "datum": "Mittwoch, 23.12.2026", "uhrzeit": "ganztägig", "ende": "bis Mittwoch, 30.12.2026", "geburtstag": false},
		{"titel": "Inge", "datum": "Dienstag, 22.12.2026", "uhrzeit": "ganztägig", "geburtstag": true},
		{"titel": "Nachtdienst", "datum": "Donnerstag, 24.12.2026", "uhrzeit": "22:00 Uhr", "ende": "Freitag, 25.12.2026, 06:00 Uhr", "geburtstag": false},
	}
	if len(list) != len(want) {
		t.Fatalf("termine %v", out["termine"])
	}
	allowed := map[string]bool{"titel": true, "datum": true, "uhrzeit": true, "ende": true, "geburtstag": true}
	for i, w := range want {
		g := list[i]
		for k := range g {
			if !allowed[k] {
				t.Errorf("termin %d carries %q", i, k)
			}
		}
		if len(g) != len(w) {
			t.Errorf("termin %d = %v, want %v", i, g, w)
		}
		for k, v := range w {
			if g[k] != v {
				t.Errorf("termin %d %s = %v, want %v", i, k, g[k], v)
			}
		}
	}
	b, _ := json.Marshal(out)
	for _, k := range []string{"farbe", "kalender", "notiz", "Color"} {
		if strings.Contains(string(b), k) {
			t.Errorf("result carries %q: %s", k, b)
		}
	}

	// No more beyond: no weitere.
	r = calendarRunner(t, &fakeCalendar{on: true, res: loadedResult(timed)})
	if out := callCalendar(r, nil); out["ok"] != true || out["weitere"] != nil {
		t.Errorf("result %v", out)
	}
}

func TestCalendarHonestErrors(t *testing.T) {
	hit := timetree.Occurrence{
		Title: "Zahnarzt", Start: time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local),
		End: time.Date(2026, 12, 22, 9, 30, 0, 0, time.Local),
	}
	cal := &fakeCalendar{on: true, res: timetree.Result{Error: timetree.ErrTextUnreachable}}
	r := calendarRunner(t, cal)
	out := callCalendar(r, map[string]any{"text": "Zahnarzt"})
	want := "Ich komme gerade nicht an euren Kalender (TimeTree ist gerade nicht erreichbar); nenne keine Termine."
	if out["error"] != want || out["termine"] != nil {
		t.Errorf("unreachable: %v", out)
	}

	cal.res = timetree.Result{}
	if out := callCalendar(r, nil); out["error"] != "Der Kalender wird gerade zum ersten Mal geladen; nenne keine Termine." {
		t.Errorf("loading: %v", out)
	}

	// Older than an hour: the hits with a note of when they were synced, even with the sync failing.
	cal.res = timetree.Result{Hits: []timetree.Occurrence{hit}, Loaded: true, Error: timetree.ErrTextUnreachable,
		Synced: time.Date(2026, 12, 21, 13, 10, 0, 0, time.Local)}
	out = callCalendar(r, map[string]any{"text": "Zahnarzt"})
	if out["ok"] != true || out["hinweis"] != "Stand: Montag, 21.12., 13:10 Uhr; neuere Änderungen fehlen vielleicht." {
		t.Errorf("stale: %v", out)
	}
	if list, _ := out["termine"].([]map[string]any); len(list) != 1 || list[0]["titel"] != "Zahnarzt" {
		t.Errorf("stale hits %v", out["termine"])
	}

	// Within the hour: no note.
	cal.res.Synced = calendarNow.Add(-59 * time.Minute)
	if out := callCalendar(r, nil); out["hinweis"] != nil {
		t.Errorf("fresh: %v", out)
	}

	cal.res = loadedResult()
	out = callCalendar(r, map[string]any{"text": "Zahnarzt"})
	if b, _ := json.Marshal(out); string(b) != `{"ok":true,"termine":[]}` {
		t.Errorf("no hits: %s", b)
	}

	// A range the search refuses (outside the year it holds): its reason, not a sync error.
	refused := "Der Kalender reicht nur etwa ein Jahr zurück und voraus."
	for _, res := range []timetree.Result{
		{Loaded: true, Synced: calendarNow, Refused: refused},
		{Loaded: true, Synced: calendarNow, Refused: refused, Error: timetree.ErrTextUnreachable},
		{Refused: refused, Error: timetree.ErrTextUnreachable},
	} {
		cal.res = res
		if out := callCalendar(r, map[string]any{"from": "2030-01-01"}); out["error"] != refused {
			t.Errorf("outside %+v: %v", res, out)
		}
	}

	// A sync error on a range question is no refusal: the hits come back.
	cal.res = timetree.Result{Hits: []timetree.Occurrence{hit}, Loaded: true, Synced: calendarNow, Error: "Ein neuer Fehlertext."}
	if out := callCalendar(r, map[string]any{"from": "2026-12-22"}); out["ok"] != true {
		t.Errorf("sync error on a range: %v", out)
	}
}

func TestCalendarToolNotOfferedIsRefused(t *testing.T) {
	cal := &fakeCalendar{on: false, res: loadedResult()}
	for _, r := range []*Runner{calendarRunner(t, nil), calendarRunner(t, cal)} {
		st := &turnState{}
		out := r.exec(context.Background(), fc("calendar_search", map[string]any{"text": "Zahnarzt"}), st)
		if e, _ := out["error"].(string); !strings.Contains(e, "Unbekanntes Werkzeug") {
			t.Errorf("result %v", out)
		}
	}
	if q := cal.searched(); len(q) != 0 {
		t.Errorf("searched %v", q)
	}
}

// The log carries the arguments and the status, never a title from the calendar.
func TestCalendarTitlesNotLogged(t *testing.T) {
	hit := timetree.Occurrence{
		Title: "Geheimtermin", Start: time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local),
		End: time.Date(2026, 12, 22, 9, 30, 0, 0, time.Local),
	}
	r := calendarRunner(t, &fakeCalendar{on: true, res: loadedResult(hit)})
	st := &turnState{}
	r.exec(context.Background(), fc("calendar_search", map[string]any{"direction": "future"}), st)
	if len(st.calls) != 1 || strings.Contains(st.calls[0], "Geheimtermin") || !strings.HasSuffix(st.calls[0], "-> ok") {
		t.Errorf("calls %v", st.calls)
	}
}

// A Live session prepared while the calendar was not available is not used once it is: the turn
// opens another with the calendar line and calendar_search.
func TestLiveReopenedWhenCalendarAvailabilityFlips(t *testing.T) {
	setups := make(chan map[string]any, 4)
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		ok := c.Ready()
		setups <- c.Setup
		if ok && c.AwaitQuestion() {
			answer(c, "Ja.")
		}
	})
	cal := &fakeCalendar{on: false, res: loadedResult()}
	e.r.SetCalendar(cal)
	setupOf := func() (string, bool) {
		t.Helper()
		select {
		case s := <-setups:
			text := s["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
			offered := false
			decls, _ := s["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)
			for _, d := range decls {
				offered = offered || d.(map[string]any)["name"] == "calendar_search"
			}
			return text, offered
		case <-time.After(5 * time.Second):
			t.Fatal("no setup")
		}
		return "", false
	}
	p := e.r.Prepare(context.Background())
	if text, offered := setupOf(); strings.Contains(text, "calendar_search") || offered {
		t.Fatalf("prepared with the calendar while unavailable (offered %v)", offered)
	}
	cal.mu.Lock()
	cal.on = true
	cal.mu.Unlock()
	e.r.HandlePrepared(context.Background(), question, Meta{}, p)
	if text, offered := setupOf(); !strings.Contains(text, calendarRule) || !offered {
		t.Errorf("reopened without the calendar (offered %v): %q", offered, text)
	}
	if srv.Sessions() != 2 {
		t.Errorf("%d sessions", srv.Sessions())
	}
}
