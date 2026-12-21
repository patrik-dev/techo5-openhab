package openhab

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestItemsParsesFields(t *testing.T) {
	var gotAuth, gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[
{"name":"Licht_Wohnzimmer","label":"Licht Wohnzimmer","type":"Switch","state":"OFF","groupNames":["gDemoRaum","gLicht"],"tags":["Light"]},
{"name":"Temp_Bad","label":"Temperatur Bad","type":"Number:Temperature","state":"21.5 °C","groupNames":["gBad"],"tags":[]}
]`)
	}))
	defer srv.Close()

	items, err := New(srv.URL, "t").Items(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer t" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotPath != "/rest/items" {
		t.Errorf("path = %q", gotPath)
	}
	if gotQuery != "recursive=false&fields=name,label,type,groupType,state,groupNames,tags" && gotQuery != "recursive=false&fields=name%2Clabel%2Ctype%2CgroupType%2Cstate%2CgroupNames%2Ctags" {
		t.Errorf("query = %q", gotQuery)
	}
	if len(items) != 2 {
		t.Fatalf("len = %d", len(items))
	}
	a := items[0]
	if a.Name != "Licht_Wohnzimmer" || a.Label != "Licht Wohnzimmer" || a.Type != "Switch" || a.State != "OFF" {
		t.Errorf("item 0 = %+v", a)
	}
	if len(a.Groups) != 2 || a.Groups[0] != "gDemoRaum" || a.Groups[1] != "gLicht" {
		t.Errorf("groups = %v", a.Groups)
	}
	if len(a.Tags) != 1 || a.Tags[0] != "Light" {
		t.Errorf("tags = %v", a.Tags)
	}
	if items[1].Type != "Number:Temperature" || items[1].State != "21.5 °C" {
		t.Errorf("item 1 = %+v", items[1])
	}
}

func TestItemGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/rest/items/Licht_Wohnzimmer" {
			t.Errorf("path = %q", r.URL.EscapedPath())
		}
		io.WriteString(w, `{"name":"Licht_Wohnzimmer","label":"L","type":"Switch","state":"ON","groupNames":["g"],"tags":[]}`)
	}))
	defer srv.Close()
	it, err := New(srv.URL, "t").Item(context.Background(), "Licht_Wohnzimmer")
	if err != nil || it.State != "ON" || it.Groups[0] != "g" {
		t.Fatalf("it=%+v err=%v", it, err)
	}
}

func TestSendPostsPlainText(t *testing.T) {
	var method, path, body, ct, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, body, ct, auth = r.Method, r.URL.Path, string(b), r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if err := New(srv.URL, "t").Send(context.Background(), "Licht_Wohnzimmer", "ON"); err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/rest/items/Licht_Wohnzimmer" || body != "ON" || ct != "text/plain" || auth != "Bearer t" {
		t.Errorf("got %s %s %q %q %q", method, path, body, ct, auth)
	}
}

func TestSendEscapesName(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.EscapedPath()
	}))
	defer srv.Close()
	_ = New(srv.URL, "t").Send(context.Background(), "a/b c", "ON")
	if raw != "/rest/items/a%2Fb%20c" {
		t.Errorf("escaped path = %q", raw)
	}
}

func status(code int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
	}))
}

func TestUnauthorized(t *testing.T) {
	for _, code := range []int{401, 403} {
		srv := status(code)
		c := New(srv.URL, "bad")
		if _, err := c.Items(context.Background()); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%d Items: %v", code, err)
		}
		if err := c.Send(context.Background(), "x", "ON"); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%d Send: %v", code, err)
		}
		srv.Close()
	}
}

func TestNoItem(t *testing.T) {
	srv := status(404)
	defer srv.Close()
	c := New(srv.URL, "t")
	if _, err := c.Item(context.Background(), "nope"); !errors.Is(err, ErrNoItem) {
		t.Errorf("Item: %v", err)
	}
	if err := c.Send(context.Background(), "nope", "ON"); !errors.Is(err, ErrNoItem) {
		t.Errorf("Send: %v", err)
	}
}

func TestServerErrorIsUnreachable(t *testing.T) {
	srv := status(503)
	defer srv.Close()
	if _, err := New(srv.URL, "t").Items(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Errorf("err = %v", err)
	}
}

func TestConnectionRefusedIsUnreachable(t *testing.T) {
	srv := status(200)
	url := srv.URL
	srv.Close()
	if _, err := New(url, "t").Items(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Errorf("err = %v", err)
	}
}

func TestUnreachableWithinFiveSeconds(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(release)

	start := time.Now()
	_, err := New(srv.URL, "t").Items(context.Background())
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d >= 6*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestCanceledContextIsNotUnreachable(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(srv.URL, "t").Items(ctx)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreachable) {
		t.Errorf("before: %v", err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	_, err = New(srv.URL, "t").Items(ctx)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreachable) {
		t.Errorf("during: %v", err)
	}
}

func TestEmptyOrDotNameSendsNoRequest(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	c := New(srv.URL, "t")
	for _, n := range []string{"", ".", ".."} {
		if _, err := c.Item(context.Background(), n); err == nil {
			t.Errorf("Item(%q) no error", n)
		}
		if err := c.Send(context.Background(), n, "ON"); err == nil {
			t.Errorf("Send(%q) no error", n)
		}
	}
	if hits != 0 {
		t.Errorf("%d requests reached server", hits)
	}
}

func TestVoicePermissionsReadsVoiceSystemMetadata(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		io.WriteString(w, `[
{"name":"A","metadata":{"voiceSystem":{"value":" ","config":{"permission":"READ_ONLY"}}}},
{"name":"B","metadata":{"voiceSystem":{"value":"","config":{"permission":"NO_ACCESS"}}}},
{"name":"C","metadata":{"voiceSystem":{"value":"READ_ONLY","config":{}}}},
{"name":"D"},
{"name":"E","metadata":{"voiceSystem":{"value":"","config":{"permission":7}}}},
{"name":"F","metadata":{"voiceSystem":{"value":"read_write","config":{"permission":"bogus"}}}},
{"name":"G","metadata":{"voiceSystem":{"value":"","config":{}}}},
{"name":"H","metadata":{"voiceSystem":{"value":"maybe"}}}
]`)
	}))
	defer srv.Close()
	perms, err := New(srv.URL, "t").VoicePermissions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/rest/items" || gotQuery.Get("metadata") != "voiceSystem" || gotQuery.Get("recursive") != "false" ||
		gotQuery.Get("fields") != "name,metadata" {
		t.Errorf("path %q query %v", gotPath, gotQuery)
	}
	// A, B: valid parameter. C: no parameter, valid value. F: invalid
	// parameter, valid value. E, G, H: neither valid, kept as written so that
	// they fail ParsePermission (NO_ACCESS). D: no voiceSystem metadata.
	want := map[string]string{"A": "READ_ONLY", "B": "NO_ACCESS", "C": "READ_ONLY", "E": "7", "F": "READ_WRITE", "G": "", "H": "maybe"}
	if len(perms) != len(want) {
		t.Fatalf("perms %v", perms)
	}
	for k, v := range want {
		got, ok := perms[k]
		if !ok || got != v {
			t.Errorf("perms[%s] = %q (present %v), want %q", k, got, ok, v)
		}
		if _, valid := ParsePermission(got); valid != (k != "E" && k != "G" && k != "H") {
			t.Errorf("perms[%s] = %q parses %v", k, got, valid)
		}
	}
}

func TestVoicePermissionsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"not":"a list"}`)
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "t").VoicePermissions(context.Background()); err == nil {
		t.Error("bad response accepted")
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv2.Close()
	if _, err := New(srv2.URL, "t").VoicePermissions(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("err %v", err)
	}
}

func TestImplicitPermission(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"defaultHLI":"x","implicitItemPermission":"READ_ONLY"}`, "READ_ONLY"},
		{`{"defaultHLI":"x"}`, ""},
		{`{}`, ""},
	} {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			if r.Method != http.MethodGet {
				t.Errorf("method %s", r.Method)
			}
			io.WriteString(w, c.body)
		}))
		got, err := New(srv.URL, "t").ImplicitPermission(context.Background())
		srv.Close()
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.body, got, err, c.want)
		}
		if gotPath != "/rest/services/org.openhab.voice/config" {
			t.Errorf("path %q", gotPath)
		}
	}
}

func TestParsePermission(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Permission
		ok   bool
	}{
		{"NO_ACCESS", NoAccess, true},
		{"READ_ONLY", ReadOnly, true},
		{"READ_WRITE", ReadWrite, true},
		{" read_only ", ReadOnly, true},
		{"", NoAccess, false},
		{"WRITE", NoAccess, false},
	} {
		got, ok := ParsePermission(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParsePermission(%q) = %v, %v", c.in, got, ok)
		}
	}
	if !(NoAccess < ReadOnly && ReadOnly < ReadWrite) {
		t.Error("permissions not ordered by what they allow")
	}
	if ReadOnly.String() != "READ_ONLY" {
		t.Errorf("String %q", ReadOnly.String())
	}
}

// noCall is a transport that fails the test when any request is made.
type noCall struct{ t *testing.T }

func (n noCall) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("request made to %s although openHAB is not set up", r.URL.Path)
	return nil, errors.New("no request expected")
}

// Without an address the client answers ErrNotConfigured at once and tries no connection.
func TestNotConfiguredMakesNoRequest(t *testing.T) {
	c := New("", "")
	c.http = &http.Client{Transport: noCall{t}}
	c.events = &http.Client{Transport: noCall{t}}
	ctx := context.Background()
	if _, err := c.Items(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Items: %v", err)
	}
	if _, err := c.Item(ctx, "A"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Item: %v", err)
	}
	if err := c.Send(ctx, "A", "ON"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Send: %v", err)
	}
	if _, err := c.VoicePermissions(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("VoicePermissions: %v", err)
	}
	if _, err := c.ImplicitPermission(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("ImplicitPermission: %v", err)
	}
	if err := c.Events(ctx, nil, func(StateEvent) {}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Events: %v", err)
	}
	if c.Configured() {
		t.Error("Configured() with no address")
	}
	if !New("http://openhab.local:8080", "t").Configured() {
		t.Error("not Configured() with an address")
	}
}
