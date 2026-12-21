package timetree

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// fakeTT is a TimeTree that counts requests by kind and answers as its fields say.
type fakeTT struct {
	mu     sync.Mutex
	logins int
	cals   int
	labels int
	// since holds the raw query of every event request per calendar ("" = full).
	since map[string][]string

	loginStatus int    // 0 = 200 with a cookie
	loginBody   string // body when loginStatus != 0 or noCookie
	noCookie    bool
	// calStatus answers the calendar list with this status calFail times (-1 = always); 0 = ok.
	calStatus int
	calFail   int
	// status answers every request but sign-in with this status when not 0.
	status  int
	hang    bool
	release chan struct{} // closed to end hanging requests
	// events per calendar: full answers for since="" and incr for any later since.
	full, incr map[string][]string
	cursor     int
}

func newFake() *fakeTT {
	return &fakeTT{
		since: map[string][]string{},
		full: map[string][]string{
			"1": {ev("a", "Zahnarzt", bt(2026, 11, 10, 10, 0), time.Hour, "")},
			"2": {ev("b", "Elternabend", bt(2026, 12, 22, 19, 0), 2*time.Hour, ""), ev("far", "Weit weg", bt(2029, 1, 1, 10, 0), time.Hour, "")},
		},
		incr:   map[string][]string{},
		cursor: 100,
	}
}

var svcLoc = func() *time.Location {
	l, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return l
}()

func bt(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, svcLoc)
}

// ev is one event as TimeTree's sync page carries it; deleted marks it deactivated.
func ev(uuid, title string, start time.Time, d time.Duration, deleted string) string {
	deact := "null"
	if deleted != "" {
		deact = "1700000000000"
	}
	return fmt.Sprintf(`{"uuid":%q,"title":%q,"all_day":false,"start_at":%d,"end_at":%d,"start_timezone":"Europe/Berlin","end_timezone":"Europe/Berlin","recurrences":[],"label_id":1,"type":0,"category":1,"deactivated_at":%s}`,
		uuid, title, start.UnixMilli(), start.Add(d).UnixMilli(), deact)
}

func (f *fakeTT) count() (logins, cals int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins, f.cals
}

func (f *fakeTT) set(fn func(f *fakeTT)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeTT) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	hang := f.hang
	f.mu.Unlock()
	if hang {
		select {
		case <-r.Context().Done():
		case <-f.release:
		}
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/auth/email/signin" {
		f.logins++
		switch {
		case f.loginStatus != 0:
			writeJSON(w, f.loginStatus, f.loginBody)
		case f.noCookie:
			writeJSON(w, 200, `{}`)
		default:
			http.SetCookie(w, &http.Cookie{Name: "_session_id", Value: fmt.Sprintf("%s-%d", testSession, f.logins)})
			writeJSON(w, 200, `{}`)
		}
		return
	}
	if r.URL.Path == "/calendars" {
		f.cals++
	}
	if !strings.HasPrefix(r.Header.Get("Cookie"), "_session_id="+testSession) {
		writeJSON(w, 401, `{}`)
		return
	}
	if f.status != 0 {
		writeJSON(w, f.status, `{}`)
		return
	}
	switch {
	case r.URL.Path == "/calendars":
		if f.calStatus != 0 && f.calFail != 0 {
			if f.calFail > 0 {
				f.calFail--
			}
			writeJSON(w, f.calStatus, `{}`)
			return
		}
		writeJSON(w, 200, `{"calendars":[{"id":1,"name":"Familie"},{"id":2,"name":"Arbeit"}]}`)
	case strings.HasSuffix(r.URL.Path, "/labels"):
		f.labels++
		writeJSON(w, 200, `{"calendar_labels":[{"id":1,"color":"#ff9f0a"}]}`)
	case strings.HasSuffix(r.URL.Path, "/events/sync"):
		id := strings.Split(r.URL.Path, "/")[2]
		q := r.URL.RawQuery
		f.since[id] = append(f.since[id], q)
		evs := f.full[id]
		if q != "" {
			evs = f.incr[id]
		}
		f.cursor++
		writeJSON(w, 200, fmt.Sprintf(`{"chunk":false,"since":%d,"events":[%s]}`, f.cursor, strings.Join(evs, ",")))
	default:
		http.NotFound(w, r)
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

type harness struct {
	t       *testing.T
	fake    *fakeTT
	srv     *httptest.Server
	clock   *fakeClock
	mu      sync.Mutex
	cfg     config.TimeTree
	changed chan config.Config
	tick    chan time.Time
	dir     string
	s       *Service
	cancel  context.CancelFunc
	done    chan error
}

var goodConfig = config.TimeTree{Enabled: true, Email: testEmail, Password: testPassword}

func newHarness(t *testing.T, fake *fakeTT) *harness {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(fake.handler))
	t.Cleanup(srv.Close)
	return &harness{t: t, fake: fake, srv: srv, clock: &fakeClock{now: bt(2026, 12, 21, 14, 0)}, cfg: goodConfig, dir: t.TempDir()}
}

// again is a new harness on the same server, clock and files (a restart).
func (h *harness) again() *harness {
	return &harness{t: h.t, fake: h.fake, srv: h.srv, clock: h.clock, cfg: h.config(), dir: h.dir}
}

func (h *harness) config() config.TimeTree {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

func (h *harness) sessionPath() string { return filepath.Join(h.dir, "timetree-session.json") }
func (h *harness) cachePath() string   { return filepath.Join(h.dir, "timetree-cache.json") }

// build makes the service without running it.
func (h *harness) build() *Service {
	h.changed = make(chan config.Config, 1)
	h.tick = make(chan time.Time)
	h.s = newService(Options{
		Config:      h.config,
		Changed:     h.changed,
		Client:      NewClient(ClientOptions{BaseV1: h.srv.URL, HTTP: h.srv.Client()}),
		SessionPath: h.sessionPath(),
		CachePath:   h.cachePath(),
		Now:         h.clock.Now,
		Loc:         svcLoc,
	}, h.tick)
	h.s.processed = make(chan struct{})
	return h.s
}

// start builds and runs the service and waits for its first round.
func (h *harness) start() *Service {
	h.t.Helper()
	s := h.build()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel, h.done = cancel, make(chan error, 1)
	go func() { h.done <- s.Run(ctx) }()
	h.wait()
	h.t.Cleanup(h.stop)
	return s
}

func (h *harness) wait() {
	h.t.Helper()
	select {
	case <-h.s.processed:
	case <-time.After(10 * time.Second):
		h.t.Fatal("service did not finish a round")
	}
}

func (h *harness) stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	h.cancel = nil
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		h.t.Error("Run did not return")
	}
}

// tickAt sets the clock to t and lets the service handle one tick.
func (h *harness) tickAt(t time.Time) {
	h.t.Helper()
	h.clock.set(t)
	select {
	case h.tick <- t:
	case <-time.After(10 * time.Second):
		h.t.Fatal("tick not taken")
	}
	h.wait()
}

// change sets the configuration and tells the service.
func (h *harness) change(c config.TimeTree) {
	h.t.Helper()
	h.mu.Lock()
	h.cfg = c
	h.mu.Unlock()
	h.changed <- config.Config{TimeTree: c}
	h.wait()
}

func titles(occ []Occurrence) string {
	var s []string
	for _, o := range occ {
		s = append(s, o.Title)
	}
	return strings.Join(s, ",")
}

func drain(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func checkPerm(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("%s mode %v, want 0600", filepath.Base(path), fi.Mode().Perm())
	}
}

func TestFirstSyncFull(t *testing.T) {
	h := newHarness(t, newFake())
	s := h.start()
	if l, _ := h.fake.count(); l != 1 {
		t.Errorf("logins %d, want 1", l)
	}
	for _, id := range []string{"1", "2"} {
		if got := h.fake.since[id]; len(got) != 1 || got[0] != "" {
			t.Errorf("calendar %s event queries %q, want one full", id, got)
		}
	}
	st := s.Status()
	want := Status{Available: true, Connected: true, Calendars: 2, Synced: h.clock.Now(), Loaded: true}
	if !st.Synced.Equal(want.Synced) || st.Available != want.Available || st.Connected != want.Connected || st.Calendars != 2 || st.Error != "" || !st.Loaded {
		t.Errorf("Status = %+v, want %+v", st, want)
	}
	if !drain(s.Changed()) {
		t.Error("Changed not signalled")
	}
	occ, _ := s.occurrences()
	if titles(occ) != "Zahnarzt,Elternabend" {
		t.Errorf("occurrences %q (the 2029 one is outside the window)", titles(occ))
	}
	if occ[0].Color.R != 0xff || occ[0].Color.G != 0x9f {
		t.Errorf("colour %v", occ[0].Color)
	}
	checkPerm(t, h.cachePath())
	checkPerm(t, h.sessionPath())
	var sf struct{ Key, Session string }
	b, _ := os.ReadFile(h.sessionPath())
	if err := json.Unmarshal(b, &sf); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(testEmail + "\x00" + testPassword))
	if sf.Key != hex.EncodeToString(sum[:]) || sf.Session != testSession+"-1" {
		t.Errorf("session file key %q session set %v", sf.Key, sf.Session != "")
	}
}

func TestIncrementalSync(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	s := h.start()
	f.set(func(f *fakeTT) {
		f.incr["1"] = []string{ev("a", "Zahnarzt (verlegt)", bt(2026, 11, 12, 10, 0), time.Hour, "")}
		f.incr["2"] = []string{ev("b", "Elternabend", bt(2026, 12, 22, 19, 0), time.Hour, "x")}
	})
	h.tickAt(h.clock.Now().Add(15 * time.Minute))
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d, want 1 (no new sign-in)", l)
	}
	for _, id := range []string{"1", "2"} {
		got := f.since[id]
		if len(got) != 2 || got[1] == "" || !strings.HasPrefix(got[1], "since=") {
			t.Errorf("calendar %s queries %q, want a cursor the second time", id, got)
		}
	}
	occ, _ := s.occurrences()
	if titles(occ) != "Zahnarzt (verlegt)" || !occ[0].Start.Equal(bt(2026, 11, 12, 10, 0)) {
		t.Errorf("occurrences %q", titles(occ))
	}
}

func TestSessionReused(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	h.start()
	h.stop()
	h2 := h.again()
	h2.start()
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d after restart with a session, want 1", l)
	}
	if got := f.since["1"]; len(got) != 2 || got[1] != "" {
		t.Errorf("queries after restart %q, want a full sync", got)
	}
	h2.stop()
	h3 := h.again()
	h3.cfg.Password = "anderes-pw"
	h3.start()
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d with another password, want 2", l)
	}
	b, _ := os.ReadFile(h.sessionPath())
	sum := sha256.Sum256([]byte(testEmail + "\x00anderes-pw"))
	if !strings.Contains(string(b), hex.EncodeToString(sum[:])) {
		t.Error("session file not rewritten for the new password")
	}
}

func TestReloginOnce(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	h.start()
	h.stop()
	f.set(func(f *fakeTT) { f.calStatus, f.calFail = 401, 1 })
	h2 := h.again()
	s := h2.start()
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d, want 2 (one re-login)", l)
	}
	if st := s.Status(); !st.Connected || st.Error != "" {
		t.Errorf("Status %+v after re-login", st)
	}
	h2.stop()

	f.set(func(f *fakeTT) { f.calStatus, f.calFail = 401, -1 })
	h3 := h.again()
	s = h3.start()
	if l, _ := f.count(); l != 3 {
		t.Errorf("logins %d, want 3 (exactly one in this sync)", l)
	}
	if st := s.Status(); st.Error != ErrTextChanged || st.Connected {
		t.Errorf("Status %+v, want ErrTextChanged", st)
	}
	_, c0 := f.count()
	h3.tickAt(h.clock.Now().Add(14 * time.Minute))
	if _, c := f.count(); c != c0 {
		t.Error("tried again before the wait")
	}
	h3.tickAt(h.clock.Now().Add(time.Minute))
	if l, c := f.count(); c == c0 || l != 4 {
		t.Errorf("after the wait: logins %d, calendar requests %d→%d", l, c0, c)
	}
}

func loginStops(t *testing.T, set func(f *fakeTT), wantText string) {
	f := newFake()
	set(f)
	h := newHarness(t, f)
	s := h.start()
	if st := s.Status(); st.Error != wantText || st.Connected {
		t.Fatalf("Status %+v, want %q", st, wantText)
	}
	for i := 1; i <= 5; i++ {
		h.tickAt(h.clock.Now().Add(3 * time.Hour))
	}
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d, want 1 (no retry until the credentials change)", l)
	}
	if st := s.Status(); st.Error != wantText {
		t.Errorf("Status later %+v", st)
	}
	// The same credentials saved again change nothing.
	h.change(goodConfig)
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d after saving the same credentials", l)
	}
	f.set(func(f *fakeTT) { f.loginStatus, f.noCookie = 0, false })
	c := goodConfig
	c.Password = "neu-456"
	h.change(c)
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d after a new password, want 2 at once", l)
	}
	if st := s.Status(); !st.Connected || st.Error != "" {
		t.Errorf("Status after new password %+v", st)
	}
}

func TestCredentialsWrongStops(t *testing.T) {
	loginStops(t, func(f *fakeTT) { f.loginStatus, f.loginBody = 401, `{"error":{"code":-702}}` }, ErrTextCredentials)
}

func TestUnknownLoginStops(t *testing.T) {
	t.Run("code -1", func(t *testing.T) {
		loginStops(t, func(f *fakeTT) { f.loginStatus, f.loginBody = 400, `{"error":{"code":-1}}` }, ErrTextLogin)
	})
	t.Run("200 without cookie", func(t *testing.T) {
		loginStops(t, func(f *fakeTT) { f.noCookie = true }, ErrTextLogin)
	})
}

func TestLockedWaitsAnHour(t *testing.T) {
	f := newFake()
	f.loginStatus, f.loginBody = 403, `{"error":{"code":-495}}`
	h := newHarness(t, f)
	s := h.start()
	st := s.Status()
	if !strings.Contains(st.Error, "15:00") || st.Error != strings.Replace(ErrTextLocked, "HH:MM", "15:00", 1) {
		t.Errorf("Status.Error %q", st.Error)
	}
	for _, m := range []int{15, 30, 45, 59} {
		h.tickAt(bt(2026, 12, 21, 14, m))
	}
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d before 15:00", l)
	}
	f.set(func(f *fakeTT) { f.loginStatus = 0 })
	h.tickAt(bt(2026, 12, 21, 15, 0))
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d at 15:00, want 2", l)
	}
	if st := s.Status(); !st.Connected {
		t.Errorf("Status %+v", st)
	}
}

func TestBackoff(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	h.start()
	f.set(func(f *fakeTT) { f.status = 500 })
	// A failure at 14:15, then the waits grow.
	t0 := bt(2026, 12, 21, 14, 15)
	h.tickAt(t0)
	_, c := f.count()
	last := t0
	for _, wait := range []time.Duration{15, 30, 60, 120, 120} {
		next := last.Add(wait * time.Minute)
		h.tickAt(next.Add(-time.Minute))
		if _, n := f.count(); n != c {
			t.Fatalf("tried %v before the wait of %d min", next.Add(-time.Minute).Sub(last), wait)
		}
		h.tickAt(next)
		_, n := f.count()
		if n != c+1 {
			t.Fatalf("no try after a wait of %d min", wait)
		}
		c, last = n, next
	}
	if st := h.s.Status(); st.Error != ErrTextUnreachable || !st.Loaded {
		t.Errorf("Status %+v", st)
	}
	f.set(func(f *fakeTT) { f.status = 0 })
	last = last.Add(120 * time.Minute)
	h.tickAt(last)
	if st := h.s.Status(); !st.Connected {
		t.Fatalf("Status %+v", st)
	}
	_, c = f.count()
	h.tickAt(last.Add(14 * time.Minute))
	if _, n := f.count(); n != c {
		t.Error("synced again before 15 min")
	}
	h.tickAt(last.Add(15 * time.Minute))
	if _, n := f.count(); n != c+1 {
		t.Error("not synced again after 15 min")
	}
}

func TestCacheSurvivesRestartAndFailures(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	h.start()
	synced := h.clock.Now()
	h.stop()

	f.set(func(f *fakeTT) { f.status = 503 })
	h.clock.set(synced.Add(time.Hour))
	h2 := h.again()
	s := h2.build()
	if st := s.Status(); !st.Loaded || !st.Synced.Equal(synced) || st.Calendars != 2 || st.Connected {
		t.Errorf("Status from the cache %+v", st)
	}
	h2 = h.again()
	s = h2.start()
	st := s.Status()
	if !st.Loaded || !st.Synced.Equal(synced) || st.Error != ErrTextUnreachable {
		t.Errorf("Status %+v", st)
	}
	occ, _ := s.occurrences()
	if titles(occ) != "Zahnarzt,Elternabend" || !occ[0].Start.Equal(bt(2026, 11, 10, 10, 0)) || occ[0].Color.R != 0xff {
		t.Errorf("occurrences from the cache %q %+v", titles(occ), occ)
	}
	h2.stop()

	// Recut: a year later the November one is outside the window.
	h.clock.set(bt(2027, 11, 20, 12, 0))
	s = h.again().build()
	if occ, _ := s.occurrences(); titles(occ) != "Elternabend" {
		t.Errorf("recut occurrences %q", titles(occ))
	}

	for name, body := range map[string]string{
		"broken":  `{"version":1,"occurrences":[`,
		"version": `{"version":99,"synced":"2026-12-21T14:00:00+01:00","calendars":2,"occurrences":[{"title":"x","start":"2026-12-21T15:00:00+01:00","end":"2026-12-21T16:00:00+01:00"}]}`,
	} {
		if err := os.WriteFile(h.cachePath(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		s := h.again().build()
		if occ, st := s.occurrences(); len(occ) != 0 || st.Loaded || st.Error != "" {
			t.Errorf("%s cache: %d occurrences, %+v", name, len(occ), st)
		}
	}
}

func TestNotAvailable(t *testing.T) {
	for name, c := range map[string]config.TimeTree{
		"off":         {Enabled: false, Email: testEmail, Password: testPassword},
		"no password": {Enabled: true, Email: testEmail},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			h := newHarness(t, f)
			h.cfg = c
			s := h.start()
			h.tickAt(h.clock.Now().Add(time.Hour))
			if l, n := f.count(); l != 0 || n != 0 {
				t.Errorf("requests %d/%d", l, n)
			}
			if s.Available() || s.Status() != (Status{}) {
				t.Errorf("Available %v Status %+v", s.Available(), s.Status())
			}
		})
	}
	f := newFake()
	h := newHarness(t, f)
	s := h.start()
	drain(s.Changed())
	h.change(config.TimeTree{Enabled: false, Email: testEmail, Password: testPassword})
	if s.Available() || s.Status() != (Status{}) {
		t.Errorf("after off: Available %v Status %+v", s.Available(), s.Status())
	}
	if occ, _ := s.occurrences(); len(occ) != 0 {
		t.Error("occurrences while off")
	}
	if !drain(s.Changed()) {
		t.Error("Changed not signalled when switched off")
	}
	if _, err := os.Stat(h.sessionPath()); err != nil {
		t.Error("session file removed when switched off")
	}
	h.change(goodConfig)
	if !s.Available() || !s.Status().Loaded {
		t.Errorf("back on: %+v", s.Status())
	}
	if !drain(s.Changed()) {
		t.Error("Changed not signalled when switched on")
	}
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d after switching back on, want 1 (session kept)", l)
	}
}

func TestCacheWrittenOnlyOnChange(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	s := h.start()
	if s.cacheWrites != 1 {
		t.Fatalf("writes after the first sync %d, want 1", s.cacheWrites)
	}
	h.tickAt(h.clock.Now().Add(15 * time.Minute))
	if s.cacheWrites != 1 {
		t.Errorf("writes after a sync with the same data %d, want 1", s.cacheWrites)
	}
	f.set(func(f *fakeTT) {
		f.incr["1"] = []string{ev("c", "Neu", bt(2026, 12, 23, 9, 0), time.Hour, "")}
	})
	h.tickAt(h.clock.Now().Add(15 * time.Minute))
	if s.cacheWrites != 2 {
		t.Errorf("writes after a change %d, want 2", s.cacheWrites)
	}
	h.stop()

	// A restart with the same data writes nothing; without the file it writes it.
	f.set(func(f *fakeTT) { f.full["1"] = append(f.full["1"], f.incr["1"]...); f.incr["1"] = nil })
	h2 := h.again()
	s = h2.start()
	if s.cacheWrites != 0 {
		t.Errorf("writes after a restart with the same data %d, want 0", s.cacheWrites)
	}
	h2.stop()
	os.Remove(h.cachePath())
	h3 := h.again()
	s = h3.start()
	if s.cacheWrites != 1 {
		t.Errorf("writes after a restart without a cache %d, want 1", s.cacheWrites)
	}
	if _, err := os.Stat(h.cachePath()); err != nil {
		t.Error("cache not written again")
	}
}

func TestBlockAndLockSurviveRestart(t *testing.T) {
	f := newFake()
	f.loginStatus, f.loginBody = 401, `{"error":{"code":-702}}`
	h := newHarness(t, f)
	h.start()
	h.stop()
	checkPerm(t, h.sessionPath())
	b, _ := os.ReadFile(h.sessionPath())
	if strings.Contains(string(b), testEmail) || strings.Contains(string(b), testPassword) {
		t.Error("session file holds the credentials")
	}
	h2 := h.again()
	s := h2.start()
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d after a restart with refused credentials, want 1", l)
	}
	if st := s.Status(); st.Error != ErrTextCredentials {
		t.Errorf("Status after restart %+v", st)
	}
	f.set(func(f *fakeTT) { f.loginStatus = 0 })
	c := goodConfig
	c.Password = "neu-456"
	h2.change(c)
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d after a new password, want 2", l)
	}
	h2.stop()

	// -495 at 14:00, restart at 14:30: no sign-in before 15:00.
	f2 := newFake()
	f2.loginStatus, f2.loginBody = 403, `{"error":{"code":-495}}`
	h = newHarness(t, f2)
	h.start()
	h.stop()
	h.clock.set(bt(2026, 12, 21, 14, 30))
	h2 = h.again()
	s = h2.start()
	if l, _ := f2.count(); l != 1 {
		t.Errorf("logins %d after a restart at 14:30, want 1", l)
	}
	if st := s.Status(); !strings.Contains(st.Error, "15:00") {
		t.Errorf("Status after restart %+v", st)
	}
	h2.tickAt(bt(2026, 12, 21, 14, 59))
	if l, _ := f2.count(); l != 1 {
		t.Errorf("logins %d at 14:59", l)
	}
	f2.set(func(f *fakeTT) { f.loginStatus = 0 })
	h2.tickAt(bt(2026, 12, 21, 15, 0))
	if l, _ := f2.count(); l != 2 {
		t.Errorf("logins %d at 15:00, want 2", l)
	}
}

func TestLockOutlivesNewCredentials(t *testing.T) {
	f := newFake()
	f.loginStatus, f.loginBody = 403, `{"error":{"code":-495}}`
	h := newHarness(t, f)
	h.start()
	f.set(func(f *fakeTT) { f.loginStatus = 0 })
	h.clock.set(bt(2026, 12, 21, 14, 10))
	c := goodConfig
	c.Password = "neu-456"
	h.change(c)
	h.tickAt(bt(2026, 12, 21, 14, 59))
	if l, _ := f.count(); l != 1 {
		t.Errorf("logins %d before 15:00 after new credentials, want 1", l)
	}
	h.tickAt(bt(2026, 12, 21, 15, 0))
	if l, _ := f.count(); l != 2 {
		t.Errorf("logins %d at 15:00, want 2", l)
	}
}

func TestEmailChangeDropsData(t *testing.T) {
	f := newFake()
	h := newHarness(t, f)
	s := h.start()
	h.tickAt(h.clock.Now().Add(15 * time.Minute)) // now with cursors
	f.set(func(f *fakeTT) {
		f.full["1"] = []string{ev("x", "Anderes Konto", bt(2026, 12, 24, 10, 0), time.Hour, "")}
		f.full["2"] = nil
	})
	h.change(config.TimeTree{Enabled: true, Email: "other@example.invalid", Password: testPassword})
	for _, id := range []string{"1", "2"} {
		got := f.since[id]
		if len(got) != 3 || got[2] != "" {
			t.Errorf("calendar %s queries %q, want a full sync after the e-mail changed", id, got)
		}
	}
	if occ, _ := s.occurrences(); titles(occ) != "Anderes Konto" {
		t.Errorf("occurrences %q, want only the new account's", titles(occ))
	}
}

func TestServiceNeverLogsSecrets(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&lockedWriter{w: &buf, mu: &mu}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	TestFirstSyncFull(t)
	TestIncrementalSync(t)
	TestSessionReused(t)
	TestReloginOnce(t)
	TestCredentialsWrongStops(t)
	TestUnknownLoginStops(t)
	TestLockedWaitsAnHour(t)
	TestBackoff(t)
	TestCacheSurvivesRestartAndFailures(t)
	TestNotAvailable(t)
	TestCacheWrittenOnlyOnChange(t)
	TestBlockAndLockSurviveRestart(t)
	TestLockOutlivesNewCredentials(t)
	TestEmailChangeDropsData(t)

	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if out == "" {
		t.Fatal("nothing logged")
	}
	for _, secret := range []string{testEmail, testPassword, "neu-456", "anderes-pw", "other@example.invalid", testSession} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains a secret")
		}
	}
	texts := map[string]bool{ErrTextCredentials: true, ErrTextLogin: true, ErrTextUnreachable: true, ErrTextChanged: true}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		for k, v := range m {
			switch k {
			case "time", "level", "msg", "calendars", "events", "ms":
			case "err":
				s, _ := v.(string)
				if !texts[s] && !strings.HasPrefix(s, "TimeTree hat zu viele Anmeldungen gemeldet; nächster Versuch um ") {
					t.Errorf("err %q is not a P9-R13 text", s)
				}
			default:
				t.Errorf("log key %q not allowed", k)
			}
		}
	}
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestRunStopsWithContext(t *testing.T) {
	f := newFake()
	f.hang, f.release = true, make(chan struct{})
	h := newHarness(t, f)
	t.Cleanup(func() { close(f.release) })
	s := h.build()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	// Wait until the sign-in hangs.
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case <-done:
		if d := time.Since(start); d > time.Second {
			t.Errorf("Run returned after %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	f.set(func(f *fakeTT) { f.hang = false })

	// Idle (nothing set up) it returns at once too.
	h2 := newHarness(t, newFake())
	h2.cfg.Enabled = false
	s = h2.build()
	s.processed = nil
	ctx, cancel = context.WithCancel(context.Background())
	go func() { done <- s.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	start = time.Now()
	cancel()
	select {
	case <-done:
		if d := time.Since(start); d > time.Second {
			t.Errorf("idle Run returned after %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("idle Run did not return")
	}
}
