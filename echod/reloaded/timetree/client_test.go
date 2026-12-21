package timetree

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testEmail    = "x@example.invalid"
	testPassword = "geheim-123"
	testSession  = "sess-xyz"
)

// newTestClient starts a TLS server with h and returns a client pointed at it.
func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return NewClient(ClientOptions{BaseV1: srv.URL, HTTP: srv.Client()})
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, body)
}

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestLoginRequest(t *testing.T) {
	var mu sync.Mutex
	var uuids []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/auth/email/signin" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-Timetreea"); got != "web/2.1.0/en" {
			t.Errorf("X-Timetreea = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("body: %v", err)
		}
		if len(body) != 3 || body["uid"] != testEmail || body["password"] != testPassword {
			t.Errorf("body keys/values wrong: %d keys", len(body))
		}
		u, _ := body["uuid"].(string)
		if !hex32.MatchString(u) {
			t.Errorf("uuid not 32 hex characters: %q", u)
		}
		mu.Lock()
		uuids = append(uuids, u)
		mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "_session_id", Value: "abc", Path: "/"})
		writeJSON(w, 200, `{}`)
	})
	for i := 0; i < 2; i++ {
		s, err := c.Login(context.Background(), testEmail, testPassword)
		if err != nil || s != "abc" {
			t.Fatalf("Login = %q, %v", s, err)
		}
	}
	if len(uuids) != 2 || uuids[0] == uuids[1] {
		t.Errorf("uuids not distinct per login: %v", uuids)
	}
}

type loginCase struct {
	name   string
	status int
	body   string
	cookie bool
	want   error
}

var loginCases = []loginCase{
	{"wrong credentials", 401, `{"error":{"code":-702,"message":"x@example.invalid geheim-123"}}`, false, ErrCredentials},
	{"too many logins", 403, `{"error":{"code":-495}}`, false, ErrLocked},
	{"other code", 400, `{"error":{"code":-1}}`, false, ErrLogin},
	{"200 without cookie", 200, `{"ok":true}`, false, ErrLogin},
	{"503", 503, `{"error":{"code":-702}}`, false, ErrUnreachable},
	{"429", 429, ``, false, ErrUnreachable},
	{"html 200 without cookie", 200, `<html>x@example.invalid geheim-123</html>`, false, ErrLogin},
}

func TestLoginErrors(t *testing.T) {
	for _, tc := range loginCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})
			s, err := c.Login(context.Background(), testEmail, testPassword)
			if !errors.Is(err, tc.want) || s != "" {
				t.Errorf("Login = %q, %v; want %v", s, err, tc.want)
			}
		})
	}
}

func TestSessionHeader(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendars" || r.URL.Query().Get("since") != "0" {
			t.Errorf("request %s", r.URL)
		}
		if got := r.Header.Get("Cookie"); got != "_session_id=abc" {
			t.Errorf("Cookie = %q", got)
		}
		if got := r.Header.Get("X-Timetreea"); got != "web/2.1.0/en" {
			t.Errorf("X-Timetreea = %q", got)
		}
		writeJSON(w, 200, `{"calendars":[]}`)
	})
	if cals, err := c.Calendars(context.Background(), "abc"); err != nil || len(cals) != 0 {
		t.Fatalf("Calendars = %v, %v", cals, err)
	}
	for _, status := range []int{401, 403} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, status, `{}`) })
		if _, err := c.Calendars(context.Background(), "abc"); !errors.Is(err, ErrSession) {
			t.Errorf("status %d: %v, want ErrSession", status, err)
		}
	}
	for status, want := range map[int]error{500: ErrUnreachable, 429: ErrUnreachable, 404: ErrAPIChanged} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, status, `{}`) })
		if _, err := c.Calendars(context.Background(), "abc"); !errors.Is(err, want) {
			t.Errorf("status %d: %v, want %v", status, err, want)
		}
	}
}

func TestCalendarsAndLabels(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/calendars":
			w.Write(fixture(t, "calendars.json"))
		case "/calendar/101/labels":
			w.Write(fixture(t, "labels.json"))
		case "/calendar/cal-103/labels":
			w.Write(fixture(t, "labels_fallback.json"))
		default:
			http.NotFound(w, r)
		}
	})
	cals, err := c.Calendars(context.Background(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []Calendar{{ID: "101", Name: "Familie"}, {ID: "cal-103", Name: "Arbeit"}}
	if !reflect.DeepEqual(cals, want) {
		t.Errorf("Calendars = %+v, want %+v", cals, want)
	}
	orange := color.NRGBA{0xff, 0x9f, 0x0a, 0xff}
	labels, err := c.Labels(context.Background(), "abc", "101")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(labels, map[string]color.NRGBA{"1": orange, "2": orange}) {
		t.Errorf("Labels = %v", labels)
	}
	labels, err = c.Labels(context.Background(), "abc", "cal-103")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(labels, map[string]color.NRGBA{"1": orange, "2": orange}) {
		t.Errorf("Labels (fallback key) = %v", labels)
	}
	for _, body := range []string{`{}`, `{"calendars":{}}`, `[]`, `<html>`} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, body) })
		if _, err := c.Calendars(context.Background(), "abc"); !errors.Is(err, ErrAPIChanged) {
			t.Errorf("Calendars(%s) = %v, want ErrAPIChanged", body, err)
		}
		if _, err := c.Labels(context.Background(), "abc", "1"); !errors.Is(err, ErrAPIChanged) {
			t.Errorf("Labels(%s) = %v, want ErrAPIChanged", body, err)
		}
	}
}

func eventPage(chunk bool, since int64, uuids ...string) string {
	var evs []string
	for _, u := range uuids {
		evs = append(evs, fmt.Sprintf(`{"uuid":%q,"title":"t","start_at":1767268800000,"end_at":1767272400000}`, u))
	}
	return fmt.Sprintf(`{"chunk":%t,"since":%d,"events":[%s]}`, chunk, since, strings.Join(evs, ","))
}

func TestEventsFollowsChunks(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar/101/events/sync" {
			t.Errorf("path %s", r.URL.Path)
		}
		queries = append(queries, r.URL.RawQuery)
		switch r.URL.Query().Get("since") {
		case "":
			writeJSON(w, 200, eventPage(true, 5, "a", "b"))
		case "5":
			writeJSON(w, 200, eventPage(true, 9, "c"))
		case "9":
			writeJSON(w, 200, eventPage(false, 12, "d"))
		}
	})
	evs, next, err := c.Events(context.Background(), "abc", "101", 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range evs {
		got = append(got, e.UUID)
	}
	if strings.Join(got, ",") != "a,b,c,d" || next != 12 {
		t.Errorf("Events = %v, next %d", got, next)
	}
	if !reflect.DeepEqual(queries, []string{"", "since=5", "since=9"}) {
		t.Errorf("queries %q", queries)
	}
	// A later sync starts from the cursor; a last page without since keeps it.
	queries = nil
	c = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		writeJSON(w, 200, `{"chunk":false,"events":[]}`)
	})
	if _, next, err := c.Events(context.Background(), "abc", "101", 12); err != nil || next != 12 {
		t.Errorf("Events(since 12) next %d, %v", next, err)
	}
	if !reflect.DeepEqual(queries, []string{"since=12"}) {
		t.Errorf("queries %q", queries)
	}
}

func TestEventsLoopGuard(t *testing.T) {
	n := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		writeJSON(w, 200, eventPage(true, 7, "a"))
	})
	if _, _, err := c.Events(context.Background(), "abc", "1", 0); !errors.Is(err, ErrAPIChanged) || n > 2 {
		t.Errorf("same since: %v after %d requests", err, n)
	}
	n = 0
	c = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		writeJSON(w, 200, eventPage(true, int64(n), fmt.Sprint(n)))
	})
	if _, _, err := c.Events(context.Background(), "abc", "1", 0); !errors.Is(err, ErrAPIChanged) || n != 101 {
		t.Errorf("rising since: %v after %d requests, want 101", err, n)
	}
	n = 0
	c = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		ids := make([]string, 0, 1000)
		for i := 0; i < 1000; i++ {
			ids = append(ids, fmt.Sprintf("%d-%d", n, i))
		}
		writeJSON(w, 200, eventPage(true, int64(n), ids...))
	})
	if _, _, err := c.Events(context.Background(), "abc", "1", 0); !errors.Is(err, ErrAPIChanged) || n > 21 {
		t.Errorf("over 20000 events: %v after %d requests", err, n)
	}
}

// countingBody yields an endless JSON-ish stream and counts what was read.
type countingBody struct {
	n, size int
}

func (b *countingBody) Read(p []byte) (int, error) {
	if b.n >= b.size {
		return 0, io.EOF
	}
	k := len(p)
	if b.size-b.n < k {
		k = b.size - b.n
	}
	for i := 0; i < k; i++ {
		if b.n+i == 0 {
			p[i] = '['
		} else {
			p[i] = ' '
		}
	}
	b.n += k
	return k, nil
}
func (b *countingBody) Close() error { return nil }

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEventsBounds(t *testing.T) {
	body := &countingBody{size: 9 << 20}
	c := NewClient(ClientOptions{HTTP: &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: body, Request: r}, nil
	})}})
	if _, _, err := c.Events(context.Background(), "abc", "1", 0); !errors.Is(err, ErrAPIChanged) {
		t.Errorf("9 MB page: %v, want ErrAPIChanged", err)
	}
	if body.n > 8<<20+1 {
		t.Errorf("read %d bytes of a 9 MB page", body.n)
	}
	for _, page := range []string{`{"chunk":false,"since":1}`, `{"chunk":false,"since":1,"events":{}}`, `{"chunk":true,"events":[]}`, `null`} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, page) })
		if _, _, err := c.Events(context.Background(), "abc", "1", 0); !errors.Is(err, ErrAPIChanged) {
			t.Errorf("page %s: %v, want ErrAPIChanged", page, err)
		}
	}
}

func TestEventFields(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write(fixture(t, "event_fields.json")) })
	evs, next, err := c.Events(context.Background(), "abc", "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []RawEvent{
		{UUID: "0f1e2d3c4b5a69788796a5b4c3d2e1f0", Title: "Beispieltermin", StartTZ: "Europe/Berlin", EndTZ: "Europe/Berlin",
			LabelID: "7", StartAt: 1767268800000, EndAt: 1767272400000,
			Recurrences: []string{"RRULE:FREQ=WEEKLY;BYDAY=MO", "EXDATE:20260105T120000Z"}, Type: 0, Category: 1},
		{UUID: "a1b2c3d4e5f60718293a4b5c6d7e8f90", Title: "Geburtstag Beispiel", StartTZ: "UTC", EndTZ: "UTC",
			LabelID: "8", AllDay: true, StartAt: 1767225600000, EndAt: 1767225600000,
			Recurrences: []string{"RRULE:FREQ=YEARLY"}, Type: 1, Category: 1, Deleted: true},
		{UUID: "memo-1", StartAt: 1767268800000, Category: 2},
	}
	if !reflect.DeepEqual(evs, want) {
		t.Errorf("events\n got %+v\nwant %+v", evs, want)
	}
	if next != 1700000000123 {
		t.Errorf("next = %d", next)
	}
}

func TestOwnClient(t *testing.T) {
	c := NewClient(ClientOptions{})
	if c.base != "https://timetreeapp.com/api/v1" || c.http.Timeout != 30*time.Second || !c.onlyTimeTree {
		t.Errorf("own client: base %q timeout %v guard %v", c.base, c.http.Timeout, c.onlyTimeTree)
	}
}

func TestOnlyTimeTreeHost(t *testing.T) {
	var mu sync.Mutex
	var hosts []string
	recording := rtFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		hosts = append(hosts, r.URL.Scheme+"://"+r.URL.Host)
		mu.Unlock()
		if r.URL.Host == "timetreeapp.com" {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://192.0.2.7/x"}},
				Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"calendars":[]}`)), Request: r}, nil
	})
	c := NewClient(ClientOptions{})
	c.http.Transport = recording
	if _, err := c.Calendars(context.Background(), "abc"); err == nil {
		t.Error("redirect to another host: no error")
	}
	if _, err := c.Login(context.Background(), testEmail, testPassword); err == nil {
		t.Error("login redirect to another host: no error")
	}
	for _, base := range []string{"http://timetreeapp.com/api/v1", "https://192.0.2.7/api/v1", "https://timetreeapp.com.192.0.2.7.example.invalid/api/v1"} {
		c := NewClient(ClientOptions{BaseV1: base})
		c.http.Transport = recording
		if _, err := c.Calendars(context.Background(), "abc"); err == nil {
			t.Errorf("base %s: no error", base)
		}
	}
	for _, h := range hosts {
		if h != "https://timetreeapp.com" {
			t.Errorf("request went to %s", h)
		}
	}
}

func TestClientNeverLeaks(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	echo := testEmail + " " + testPassword + " " + testSession
	var errs []error
	for _, tc := range loginCases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, tc.status, strings.ReplaceAll(tc.body, "}}", `,"echo":"`+echo+`"}}`))
		})
		_, err := c.Login(context.Background(), testEmail, testPassword)
		errs = append(errs, err)
	}
	for _, status := range []int{401, 403, 404, 429, 500} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, status, echo) })
		_, err := c.Calendars(context.Background(), testSession)
		errs = append(errs, err)
		_, err = c.Labels(context.Background(), testSession, testEmail)
		errs = append(errs, err)
		_, _, err = c.Events(context.Background(), testSession, testEmail, 0)
		errs = append(errs, err)
	}
	for _, page := range []string{echo, `{"events":"` + echo + `"}`, `{"chunk":true,"since":1,"events":[]}`} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, page) })
		_, _, err := c.Events(context.Background(), testSession, testEmail, 0)
		errs = append(errs, err)
		_, err = c.Calendars(context.Background(), testSession)
		errs = append(errs, err)
	}
	// Unreachable: a closed server, and a redirect away from TimeTree.
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	srv.Close()
	c := NewClient(ClientOptions{BaseV1: srv.URL + "/" + testEmail, HTTP: srv.Client()})
	_, err := c.Login(context.Background(), testEmail, testPassword)
	errs = append(errs, err)
	_, err = c.Calendars(context.Background(), testSession)
	errs = append(errs, err)
	c = NewClient(ClientOptions{BaseV1: "http://" + testSession + ".example.invalid/" + testEmail})
	_, err = c.Calendars(context.Background(), testSession)
	errs = append(errs, err)

	for i, err := range errs {
		if err == nil {
			t.Errorf("case %d: no error", i)
			continue
		}
		for _, secret := range []string{testEmail, testPassword, testSession} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("case %d: error %q names a secret", i, err)
			}
		}
	}
	for _, secret := range []string{testEmail, testPassword, testSession} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("log names a secret")
		}
	}
}
