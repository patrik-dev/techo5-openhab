package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const tok = "0123456789abcdef0123456789abcdef"

type fakeA struct {
	got []announce.Request
	err error
}

func (f *fakeA) Enqueue(r announce.Request) error { f.got = append(f.got, r); return f.err }

type fakeV struct {
	name   string
	d      time.Duration
	opens  int
	closed int
	err    error
}

func (f *fakeV) Open(n string, d time.Duration) error { f.name, f.d = n, d; f.opens++; return f.err }
func (f *fakeV) Close()                               { f.closed++ }

type env struct {
	h http.Handler
	a *fakeA
	v *fakeV
}

func setup() env {
	a, v := &fakeA{}, &fakeV{}
	h := New(config.API{Token: tok}, a, v, func() Status {
		return Status{Version: "t", UptimeS: 5, Speaking: true, CameraOpen: true,
			Music: Music{Playing: true, Source: "radio", Station: "SWR3", Title: "Song", Artist: "Band", Volume: 4}}
	})
	return env{h, a, v}
}

func do(h http.Handler, m, p, body string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(m, p, strings.NewReader(body))
	if len(hdr) == 0 {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAnnounceOK(t *testing.T) {
	e := setup()
	w := do(e.h, "POST", "/api/announce", `{"text":"  Hallo  ","volume":3,"banner":true,"doorbell":true}`)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	want := announce.Request{Text: "Hallo", Volume: 3, Banner: true, Doorbell: true}
	if len(e.a.got) != 1 || !reflect.DeepEqual(e.a.got[0], want) {
		t.Fatalf("%+v", e.a.got)
	}
}

func TestAnnounceErrors(t *testing.T) {
	long := strings.Repeat("ä", 501)
	cases := []struct {
		name, body string
		err        error
		code       int
	}{
		{"broken", `{`, nil, 400},
		{"unknown field", `{"text":"a","x":1}`, nil, 400},
		{"trailing", `{"text":"a"} {}`, nil, 400},
		{"empty", `{"text":"   "}`, nil, 400},
		{"long", `{"text":"` + long + `"}`, nil, 400},
		{"vol high", `{"text":"a","volume":11}`, nil, 400},
		{"vol neg", `{"text":"a","volume":-1}`, nil, 400},
		{"busy", `{"text":"a"}`, announce.ErrBusy, 503},
		{"empty sentinel", `{"text":"a"}`, announce.ErrEmpty, 400},
		{"other", `{"text":"a"}`, errors.New("secret user:pw"), 500},
		{"too big", `{"text":"` + strings.Repeat("a", 9000) + `"}`, nil, 413},
	}
	for _, c := range cases {
		e := setup()
		e.a.err = c.err
		w := do(e.h, "POST", "/api/announce", c.body)
		if w.Code != c.code {
			t.Errorf("%s: %d want %d", c.name, w.Code, c.code)
		}
		if strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: leaked error text", c.name)
		}
	}
}

func TestAnnounce500RunesOK(t *testing.T) {
	e := setup()
	w := do(e.h, "POST", "/api/announce", `{"text":"`+strings.Repeat("ä", 500)+`"}`)
	if w.Code != 202 {
		t.Fatal(w.Code)
	}
}

func TestCamera(t *testing.T) {
	e := setup()
	if w := do(e.h, "POST", "/api/camera", `{"name":"haustuer","seconds":60}`); w.Code != 202 || e.v.name != "haustuer" || e.v.d != 60*time.Second {
		t.Fatal(w.Code, e.v)
	}
	do(e.h, "POST", "/api/camera", `{"name":"haustuer"}`)
	if e.v.d != 0 {
		t.Fatal("0 must pass through", e.v.d)
	}
	do(e.h, "POST", "/api/camera", `{"name":"haustuer","seconds":99999}`)
	if e.v.d != 600*time.Second {
		t.Fatal(e.v.d)
	}
	if w := do(e.h, "POST", "/api/camera", `{"name":"","seconds":1}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := do(e.h, "POST", "/api/camera", `{"name":"a","seconds":-1}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := do(e.h, "POST", "/api/camera", `nope`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	e.v.err = camera.ErrUnknownCamera
	if w := do(e.h, "POST", "/api/camera", `{"name":"x"}`); w.Code != 404 {
		t.Fatal(w.Code)
	}
	e.v.err = camera.ErrNoScreen
	if w := do(e.h, "POST", "/api/camera", `{"name":"x"}`); w.Code != 503 {
		t.Fatal(w.Code)
	}
	e.v.err = errors.New("boom")
	if w := do(e.h, "POST", "/api/camera", `{"name":"x"}`); w.Code != 500 {
		t.Fatal(w.Code)
	}
}

func TestCameraClose(t *testing.T) {
	e := setup()
	if w := do(e.h, "POST", "/api/camera/close", ""); w.Code != 204 || e.v.closed != 1 {
		t.Fatal(w.Code, e.v.closed)
	}
}

func TestStatus(t *testing.T) {
	e := setup()
	w := do(e.h, "GET", "/api/status", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"version":"t","uptime_s":5,"speaking":true,"camera_open":true,`+
		`"music":{"playing":true,"source":"radio","station":"SWR3","title":"Song","artist":"Band","volume":4,"error":""}}` {
		t.Fatal(w.Code, w.Body)
	}
}

// The status with AirPlay: its state, and a sender playing (source airplay, the sender, from_ma).
func TestStatusAirPlay(t *testing.T) {
	h := New(config.API{Token: tok}, &fakeA{}, &fakeV{}, func() Status {
		return Status{Version: "t", Music: Music{Playing: true, Source: "airplay", Title: "Lied", Artist: "Band",
			Sender: "Mein iPhone", FromMA: true, Volume: 4},
			AirPlay: &AirPlay{Enabled: true, Running: true, Mode: "airplay2", ClassicAvailable: false}}
	})
	w := do(h, "GET", "/api/status", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"version":"t","uptime_s":0,"speaking":false,"camera_open":false,`+
		`"music":{"playing":true,"source":"airplay","title":"Lied","artist":"Band","sender":"Mein iPhone","from_ma":true,"volume":4,"error":""},`+
		`"airplay":{"enabled":true,"running":true,"mode":"airplay2","classic_available":false,"error":""}}` {
		t.Fatal(w.Code, w.Body)
	}
}

func TestStatusMusicAssistant(t *testing.T) {
	h := New(config.API{Token: tok}, &fakeA{}, &fakeV{}, func() Status {
		return Status{Version: "t", MusicAssistant: &MusicAssistant{Configured: true, Reachable: true, PlayerFound: false,
			Error: "Music Assistant findet den Show nicht als Lautsprecher."}}
	})
	w := do(h, "GET", "/api/status", "")
	if w.Code != 200 || !strings.HasSuffix(strings.TrimSpace(w.Body.String()), `"error":""},`+
		`"music_assistant":{"configured":true,"reachable":true,"player_found":false,"error":"Music Assistant findet den Show nicht als Lautsprecher."}}`) {
		t.Fatal(w.Code, w.Body)
	}
	h = New(config.API{Token: tok}, &fakeA{}, &fakeV{}, func() Status { return Status{Version: "t"} })
	if w := do(h, "GET", "/api/status", ""); strings.Contains(w.Body.String(), "music_assistant") {
		t.Fatal(w.Body)
	}
}

func TestMethodAndPath(t *testing.T) {
	e := setup()
	for _, c := range [][2]string{{"GET", "/api/announce"}, {"POST", "/api/status"}, {"GET", "/api/camera"}, {"DELETE", "/api/camera/close"}} {
		if w := do(e.h, c[0], c[1], ""); w.Code != 405 {
			t.Errorf("%v: %d", c, w.Code)
		}
	}
	if w := do(e.h, "GET", "/nope", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestAuth(t *testing.T) {
	e := setup()
	for _, hdr := range [][]string{
		{"X-Other", "1"},
		{"Authorization", ""},
		{"Authorization", "Bearer "},
		{"Authorization", "Bearer wrong"},
		{"Authorization", "Bearer " + tok + "x"},
		{"Authorization", "Basic " + tok},
		{"Authorization", tok},
	} {
		w := do(e.h, "GET", "/api/status", "", hdr...)
		if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%v: %d %v", hdr, w.Code, w.Header())
		}
	}
	if len(e.a.got)+e.v.opens != 0 {
		t.Fatal("side effects without auth")
	}
}

// Without a token /api/* is off: 404, also for an empty bearer token.
func TestEmptyTokenNeverAuthorizes(t *testing.T) {
	h := New(config.API{}, &fakeA{}, &fakeV{}, func() Status { return Status{} })
	for _, hdr := range [][]string{{"Authorization", "Bearer "}, {"X-Other", "1"}} {
		if w := do(h, "GET", "/api/status", "", hdr...); w.Code != 404 {
			t.Fatal(hdr, w.Code)
		}
	}
}

func TestRateLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	h := newHandler(config.API{Token: tok}, &fakeA{}, &fakeV{}, func() Status { return Status{} }, clock)
	for i := 0; i < 10; i++ {
		if w := do(h, "GET", "/api/status", ""); w.Code != 200 {
			t.Fatal(i, w.Code)
		}
	}
	if w := do(h, "GET", "/api/status", ""); w.Code != 429 {
		t.Fatal(w.Code)
	}
	mu.Lock()
	now = now.Add(150 * time.Millisecond)
	mu.Unlock()
	if w := do(h, "GET", "/api/status", ""); w.Code != 200 {
		t.Fatal("refill", w.Code)
	}
}

// A flood without the token is limited on its own: it cannot make openHAB's calls fail with 429.
func TestFailedAuthHasItsOwnLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	h := newHandler(config.API{Token: tok}, &fakeA{}, &fakeV{}, func() Status { return Status{} },
		func() time.Time { return now })
	codes := map[int]int{}
	for i := 0; i < 50; i++ {
		codes[do(h, "GET", "/api/status", "", "Authorization", "Bearer wrong").Code]++
	}
	if codes[401] != 10 || codes[429] != 40 {
		t.Fatalf("unauthenticated flood: %v, want 10x401 then 429", codes)
	}
	for i := 0; i < 10; i++ {
		if w := do(h, "GET", "/api/status", ""); w.Code != 200 {
			t.Fatalf("authenticated call %d after the flood: %d", i, w.Code)
		}
	}
}

// Without an API token Serve listens all the same (the configuration page needs it).
func TestServeListensWithoutToken(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	addrs := make(chan net.Addr, 1)
	go func() {
		done <- serve(ctx, config.API{Listen: "127.0.0.1:0"}, http.NotFoundHandler(), func(a net.Addr) { addrs <- a })
	}()
	select {
	case <-addrs:
	case err := <-done:
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestServeListens(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	addrs := make(chan net.Addr, 1)
	cfg := config.API{Listen: "127.0.0.1:0", Token: tok}
	go func() { done <- serve(ctx, cfg, setup().h, func(a net.Addr) { addrs <- a }) }()
	var addr net.Addr
	select {
	case addr = <-addrs:
	case err := <-done:
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "http://"+addr.String()+"/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(err, resp)
	}
	resp.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A port already taken is an error at once, so the daemon can log it.
func TestServePortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	errc := make(chan error, 1)
	go func() {
		errc <- Serve(context.Background(), config.API{Listen: ln.Addr().String(), Token: tok}, setup().h)
	}()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("no error for a port in use")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not fail")
	}
}

func TestServerTimeouts(t *testing.T) {
	srv := newServer(":8181", http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 10*time.Second || srv.WriteTimeout != 10*time.Second {
		t.Fatalf("timeouts %v %v %v", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout)
	}
}

func TestStatusWithoutFuncIs500(t *testing.T) {
	h := New(config.API{Token: tok}, &fakeA{}, &fakeV{}, nil)
	if w := do(h, "GET", "/api/status", ""); w.Code != 500 {
		t.Fatal(w.Code)
	}
}

// The limit counts the text after trimming: 500 runes padded with spaces are accepted.
func TestAnnounceTrimmedBeforeCount(t *testing.T) {
	e := setup()
	body := `{"text":"   ` + strings.Repeat("ä", 500) + `   "}`
	if w := do(e.h, "POST", "/api/announce", body); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	if n := len([]rune(e.a.got[0].Text)); n != 500 {
		t.Fatalf("text has %d runes", n)
	}
}

// 401 and 429 are logged at Debug only, so a flood does not fill the log.
func TestRefusalsLoggedAtDebug(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)
	e := setup()
	do(e.h, "GET", "/api/status", "", "Authorization", "Bearer wrong")
	if buf.Len() != 0 {
		t.Fatalf("401 logged at Info: %s", buf.String())
	}
	do(e.h, "GET", "/api/status", "")
	if !strings.Contains(buf.String(), "status=200") {
		t.Fatalf("200 not logged: %s", buf.String())
	}
}

// A panicking request handler answers 500 and is logged by the panic's type only: its value (which
// could hold a secret) reaches neither the log nor the answer. net/http's own abort panic is passed on.
func TestHandlerPanicLoggedByTypeOnly(t *testing.T) {
	var logBuf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(old)
	srv := newServer(":0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("PANIC-SECRET-VALUE")
	}))
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/x", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "PANIC-SECRET") {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	if !strings.Contains(logBuf.String(), "panic_type=string") || strings.Contains(logBuf.String(), "PANIC-SECRET") {
		t.Fatalf("log: %s", logBuf.String())
	}

	abort := newServer(":0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	func() {
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Errorf("abort panic: recovered %v, want http.ErrAbortHandler passed on", v)
			}
		}()
		abort.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/x", nil))
	}()
}
