package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

// The four secrets of the test configuration (tok is the API token).
const (
	secGemini  = "GEMINI-SECRET-XYZ1"
	secOpenHAB = "OPENHAB-SECRET-XYZ2"
	secCamera  = "CAMERA-SECRET-XYZ4"
)

var allSecrets = []string{secGemini, secOpenHAB, tok, secCamera}

const (
	webHost   = "192.0.2.10:8181"
	webOrigin = "http://192.0.2.10:8181"
	csp       = "default-src 'self'; img-src 'self' data:; script-src 'self'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

type webEnv struct {
	t        *testing.T
	h        http.Handler
	store    *settings.Store
	path     string
	codes    *LoginCodes
	sess     *Sessions
	clk      *fakeClock
	restarts int
	items    []openhab.Item
	// still keeps the clock; otherwise each request moves it on 100 ms, so the failed-attempt
	// limiter (10 a second) refills between a test's deliberate refusals.
	still bool
}

func webConfig(webOn bool) string {
	return `{
 "gemini": {"api_key": "` + secGemini + `"},
 "openhab": {"url": "http://oh:8080", "token": "` + secOpenHAB + `"},
 "api": {"token": "` + tok + `"},
 "cameras": {"haustuer": {"host": "cam", "user": "u", "password": "` + secCamera + `"}},
 "web": {"enabled": ` + map[bool]string{true: "true", false: "false"}[webOn] + `}
}`
}

func newWebEnv(t *testing.T) *webEnv { return newWebEnvWith(t, webConfig(true), nil) }

func newWebEnvWith(t *testing.T, body string, edit func(o *Options)) *webEnv {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e := &webEnv{t: t, path: path, clk: newClock()}
	e.store = settings.New(path, c, config.Save)
	e.codes = newCodes(t, e.clk)
	e.sess = OpenSessions(filepath.Join(dir, "web-sessions.json"), e.clk.Now)
	e.items = []openhab.Item{
		{Name: "Licht", Label: "Licht Küche", Type: "Switch", State: "SECRET-STATE-1", Groups: []string{"gDemoZone"}, Tags: []string{"Lightbulb"}},
		{Name: "Fenster", Label: "Fenster", Type: "Contact", State: "SECRET-STATE-2"},
		{Name: "Alle", Label: "Lichter Demo", Type: "Group", GroupType: "Switch", State: "SECRET-STATE-3"},
		{Name: "Temp", Label: "Temperatur", Type: "Number:Temperature", State: "SECRET-STATE-4"},
	}
	o := Options{
		API: c.API, Announcer: &fakeA{}, Viewer: &fakeV{},
		Status:   func() Status { return Status{} },
		Settings: e.store,
		Items: func(ctx context.Context) ([]openhab.Item, error) {
			return e.items, nil
		},
		Models:    func() []string { return []string{"alexa", "hey_jarvis"} },
		Codes:     e.codes,
		Sessions:  e.sess,
		Hostnames: []string{"echo-show", "echo-show.local"},
		Restart:   func() { e.restarts++ },
		Now:       e.clk.Now,
		Fallback:  func() string { return "" },
	}
	if edit != nil {
		edit(&o)
	}
	e.h = NewServer(o)
	return e
}

// req sends a request with Host webHost; hdr are header pairs ("Host" sets the request's Host).
func (e *webEnv) req(m, p, body string, hdr ...string) *httptest.ResponseRecorder {
	if !e.still {
		e.clk.Add(100 * time.Millisecond)
	}
	r := httptest.NewRequest(m, p, strings.NewReader(body))
	r.Host = webHost
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			r.Host = hdr[i+1]
			continue
		}
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

type login struct{ cookie, csrf string }

func (e *webEnv) login() login {
	e.t.Helper()
	code, _ := e.codes.Issue()
	w := e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin)
	if w.Code != 200 {
		e.t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return login{cookie: sessionCookieOf(e.t, w), csrf: csrfOf(e.t, w)}
}

func sessionCookieOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "reloaded_session" {
			return c.Value
		}
	}
	t.Fatalf("no session cookie: %v", w.Header())
	return ""
}

func csrfOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var r struct{ CSRF string }
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.CSRF == "" {
		t.Fatalf("no csrf: %v %s", err, w.Body)
	}
	return r.CSRF
}

// authed sends a request with the session cookie, a same-origin Origin and the CSRF header.
func (e *webEnv) authed(l login, m, p, body string, hdr ...string) *httptest.ResponseRecorder {
	base := []string{"Cookie", "reloaded_session=" + l.cookie, "Origin", webOrigin, "X-CSRF-Token", l.csrf}
	return e.req(m, p, body, append(base, hdr...)...)
}

func (e *webEnv) fileHash() [32]byte {
	e.t.Helper()
	b, err := os.ReadFile(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	return sha256.Sum256(b)
}

type configAns struct {
	Config   config.Config   `json:"config"`
	Secrets  map[string]bool `json:"secrets"`
	Fallback string          `json:"fallback"`
	Revision string          `json:"revision"`
	TECHO5   TECHO5          `json:"techo5"`
	Tested   []string        `json:"techo5_tested"`
}

func (e *webEnv) getConfig(l login) (configAns, string) {
	e.t.Helper()
	w := e.authed(l, "GET", "/web/config", "")
	if w.Code != 200 {
		e.t.Fatalf("GET /web/config: %d %s", w.Code, w.Body)
	}
	var a configAns
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		e.t.Fatal(err)
	}
	return a, w.Body.String()
}

func putBody(t *testing.T, c config.Config, rev string, clear ...string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"config": c, "clear": clear, "revision": rev})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoginWithCode(t *testing.T) {
	e := newWebEnv(t)
	code, _ := e.codes.Issue()
	w := e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	sc := w.Header().Values("Set-Cookie")
	if len(sc) != 1 {
		t.Fatalf("Set-Cookie: %v", sc)
	}
	id := sessionCookieOf(t, w)
	if want := "reloaded_session=" + id + "; Path=/; Max-Age=604800; HttpOnly; SameSite=Strict"; sc[0] != want {
		t.Fatalf("cookie %q\nwant   %q", sc[0], want)
	}
	if csrfOf(t, w) == "" {
		t.Fatal("no csrf")
	}
	if w := e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin); w.Code != 401 {
		t.Fatalf("second use: %d", w.Code)
	}
	// As the device shows it: "123 456".
	code, _ = e.codes.Issue()
	if w := e.req("POST", "/web/login", `{"code":"`+code[:3]+" "+code[3:]+`"}`, "Origin", webOrigin); w.Code != 200 {
		t.Fatalf("code with a space: %d", w.Code)
	}
}

func TestLoginCodeFiveWrongInvalidates(t *testing.T) {
	e := newWebEnv(t)
	code, _ := e.codes.Issue()
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	for i := 0; i < 5; i++ {
		if w := e.req("POST", "/web/login", `{"code":"`+wrong+`"}`, "Origin", webOrigin); w.Code != 401 {
			t.Fatalf("wrong %d: %d", i, w.Code)
		}
	}
	if w := e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin); w.Code != 401 {
		t.Fatalf("right code after 5 wrong: %d", w.Code)
	}
}

func TestLoginCodeExpires5Min(t *testing.T) {
	e := newWebEnv(t)
	code, _ := e.codes.Issue()
	e.clk.Add(5 * 60e9)
	if w := e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin); w.Code != 401 {
		t.Fatalf("expired code: %d", w.Code)
	}
}

func TestLoginWithAPIToken(t *testing.T) {
	e := newWebEnv(t)
	if w := e.req("POST", "/web/login", `{"token":"`+tok+`x"}`, "Origin", webOrigin); w.Code != 401 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	w := e.req("POST", "/web/login", `{"token":"`+tok+`"}`, "Origin", webOrigin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	l := login{cookie: sessionCookieOf(t, w), csrf: csrfOf(t, w)}
	if w := e.authed(l, "GET", "/web/session", ""); w.Code != 200 || csrfOf(t, w) != l.csrf {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/web/login", `{"code":"123456","token":"`+tok+`"}`, "Origin", webOrigin); w.Code != 400 {
		t.Fatalf("code and token: %d", w.Code)
	}
}

func TestLoginFloodLimited(t *testing.T) {
	e := newWebEnv(t)
	e.still = true
	e.codes.Issue()
	codes := map[int]int{}
	for i := 0; i < 11; i++ {
		codes[e.req("POST", "/web/login", `{"token":"wrong"}`, "Origin", webOrigin).Code]++
	}
	if codes[401] != 10 || codes[429] != 1 {
		t.Fatalf("11 wrong in one second: %v", codes)
	}
}

func TestConfigNeedsSession(t *testing.T) {
	e := newWebEnv(t)
	hash := e.fileHash()
	for _, hdr := range [][]string{
		nil,
		{"Cookie", "reloaded_session=bogus"},
		{"Cookie", "other=1"},
	} {
		if w := e.req("GET", "/web/config", "", hdr...); w.Code != 401 {
			t.Errorf("GET %v: %d", hdr, w.Code)
		}
		h := append([]string{"Origin", webOrigin, "X-CSRF-Token", "x"}, hdr...)
		if w := e.req("PUT", "/web/config", `{}`, h...); w.Code != 401 {
			t.Errorf("PUT %v: %d", hdr, w.Code)
		}
	}
	for _, p := range []string{"/web/session", "/web/items", "/web/models"} {
		if w := e.req("GET", p, ""); w.Code != 401 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	for _, p := range []string{"/web/logout", "/web/api-token", "/web/restart"} {
		if w := e.req("POST", p, "", "Origin", webOrigin); w.Code != 401 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if e.fileHash() != hash || e.restarts != 0 {
		t.Fatal("changed without a session")
	}
}

func TestCrossOriginRejected(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Display.Brightness = 3
	body := putBody(t, a.Config, a.Revision)
	hash := e.fileHash()
	for _, hdr := range [][]string{
		{"Origin", "http://evil.example"},
		{"Origin", "http://192.0.2.10:8182"},
		{"Origin", "null"},
		{"Origin", "http://evil.example", "Referer", webOrigin + "/"},
		{"Origin", "", "Referer", "http://evil.example/page"},
	} {
		h := append([]string{"Cookie", "reloaded_session=" + l.cookie, "X-CSRF-Token", l.csrf}, hdr...)
		if w := e.req("PUT", "/web/config", body, h...); w.Code != 403 {
			t.Errorf("%v: %d", hdr, w.Code)
		}
	}
	if w := e.req("POST", "/web/login", `{"token":"`+tok+`"}`, "Origin", "http://evil.example"); w.Code != 403 {
		t.Errorf("cross-origin login: %d", w.Code)
	}
	if w := e.req("POST", "/web/restart", "", "Cookie", "reloaded_session="+l.cookie, "X-CSRF-Token", l.csrf, "Origin", "http://evil.example"); w.Code != 403 {
		t.Errorf("cross-origin restart: %d", w.Code)
	}
	if e.fileHash() != hash || e.restarts != 0 {
		t.Fatal("a foreign page changed something")
	}
}

func TestMissingCSRFRejected(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Display.Brightness = 3
	body := putBody(t, a.Config, a.Revision)
	hash := e.fileHash()
	other := e.login()
	for _, csrf := range []string{"", "wrong", other.csrf, l.csrf + "x"} {
		h := []string{"Cookie", "reloaded_session=" + l.cookie, "Origin", webOrigin}
		if csrf != "" {
			h = append(h, "X-CSRF-Token", csrf)
		}
		if w := e.req("PUT", "/web/config", body, h...); w.Code != 403 {
			t.Errorf("csrf %q: %d", csrf, w.Code)
		}
	}
	if e.fileHash() != hash {
		t.Fatal("saved without the CSRF token")
	}
	if w := e.authed(l, "PUT", "/web/config", body); w.Code != 200 {
		t.Fatalf("with CSRF: %d %s", w.Code, w.Body)
	}
}

func TestNoOriginNoRefererRejected(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	base := []string{"Cookie", "reloaded_session=" + l.cookie, "X-CSRF-Token", l.csrf}
	if w := e.req("POST", "/web/restart", "", base...); w.Code != 403 {
		t.Fatalf("no Origin, no Referer: %d", w.Code)
	}
	if w := e.req("POST", "/web/login", `{"token":"`+tok+`"}`); w.Code != 403 {
		t.Fatalf("login without Origin: %d", w.Code)
	}
	if e.restarts != 0 {
		t.Fatal("restarted")
	}
	if w := e.req("POST", "/web/restart", "", append(base, "Referer", webOrigin+"/")...); w.Code != 202 || e.restarts != 1 {
		t.Fatalf("same-origin Referer: %d restarts %d", w.Code, e.restarts)
	}
}

func TestDNSRebindingRejected(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	for _, host := range []string{"evil.example", "evil.example:8181", "echo-show.evil.example", "", "192.0.2.10.evil.example:8181"} {
		h := []string{"Host", host, "Cookie", "reloaded_session=" + l.cookie, "X-CSRF-Token", l.csrf, "Origin", "http://" + host}
		for _, rq := range [][2]string{{"GET", "/"}, {"GET", "/web/config"}, {"GET", "/app.js"}, {"POST", "/web/login"}, {"POST", "/web/restart"}} {
			if w := e.req(rq[0], rq[1], `{"token":"`+tok+`"}`, h...); w.Code != 421 {
				t.Errorf("Host %q %v: %d", host, rq, w.Code)
			}
		}
	}
	for _, host := range []string{"192.0.2.10", "192.0.2.10:8181", "echo-show.local:8181", "ECHO-SHOW", "echo-show.local.", "localhost:8181", "[::1]:8181", "[fe80::1]"} {
		if w := e.req("GET", "/", "", "Host", host); w.Code != 200 {
			t.Errorf("Host %q: %d", host, w.Code)
		}
	}
	if e.restarts != 0 {
		t.Fatal("restarted")
	}
}

func TestGetConfigNoSecrets(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, body := e.getConfig(l)
	for _, s := range allSecrets {
		if strings.Contains(body, s) {
			t.Errorf("GET /web/config contains secret %q", s)
		}
	}
	for _, k := range []string{"gemini.api_key", "openhab.token", "api.token", "cameras.haustuer.password"} {
		if !a.Secrets[k] {
			t.Errorf("secrets[%q] not set", k)
		}
	}
	if a.Revision == "" || a.Config.OpenHAB.URL != "http://oh:8080" {
		t.Fatalf("answer: %+v", a)
	}
}

func TestPutKeepsEmptySecret(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Display.Brightness = 77
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var r struct {
		Restart  []string `json:"restart"`
		Revision string   `json:"revision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Restart == nil || len(r.Restart) != 0 || r.Revision == "" || r.Revision == a.Revision {
		t.Fatalf("answer %s (%v)", w.Body, err)
	}
	c, err := config.Load(e.path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Display.Brightness != 77 || c.Gemini.APIKey != secGemini || c.OpenHAB.Token != secOpenHAB || c.API.Token != tok ||
		c.Cameras["haustuer"].Password != secCamera {
		t.Fatal("a secret was lost or the change not saved")
	}
	if strings.Contains(w.Body.String(), secGemini) {
		t.Fatal("answer holds a secret")
	}
}

func TestPutStaleRevisionConflict(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	// Meanwhile the device's settings sheet changes the brightness.
	if _, err := e.store.Update(func(c *config.Config) error { c.Display.Brightness = 11; return nil }); err != nil {
		t.Fatal(err)
	}
	hash := e.fileHash()
	a.Config.Music.Volume = 9
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "neu laden") {
		t.Fatalf("stale form: %d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash || e.store.Get().Display.Brightness != 11 {
		t.Fatal("a stale form overwrote a change")
	}
	if w := e.authed(l, "PUT", "/web/config", strings.Replace(putBody(t, a.Config, ""), `"revision":"",`, "", 1)); w.Code != 409 {
		t.Fatalf("no revision: %d %s", w.Code, w.Body)
	}
}

// A configuration file replaced from outside (a deploy) while the page is open is not overwritten:
// 409 with "von außen geändert", the pushed file stays, and the daemon is asked to restart.
func TestPutAfterOutsideChangeConflict(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	pushed := []byte(webConfig(true) + "\n")
	if err := os.WriteFile(e.path, pushed, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Config.Music.Volume = 9
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "von außen geändert") {
		t.Fatalf("outside change: %d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(e.path); string(b) != string(pushed) {
		t.Fatal("the pushed file was overwritten")
	}
	select {
	case <-e.store.RestartRequested():
	default:
		t.Fatal("no restart requested")
	}
}

func TestPutInvalidNamesField(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Panel.Columns = 9
	hash := e.fileHash()
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Field, Error string }
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "panel.columns" || r.Error != "Möglich sind 3 bis 5 Spalten." {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash {
		t.Fatal("file changed")
	}
	// A bad token in the form: the error names the field and does not repeat the value.
	a.Config.Panel.Columns = 4
	a.Config.API.Token = "short-TOKEN-LEAK"
	w = e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"api.token"`) || strings.Contains(w.Body.String(), "TOKEN-LEAK") ||
		!strings.Contains(w.Body.String(), "mindestens 32 Zeichen") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// A session holder cannot send the stored openHAB token or a camera password to a server of its
// choosing by changing only the address (P5-R18): 400 on the secret's field, nothing saved.
func TestPutNewAddressNeedsSecretAgain(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	hash := e.fileHash()
	a, _ := e.getConfig(l)
	a.Config.OpenHAB.URL = "http://evil.example:8080"
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Field, Error string }
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "openhab.token" || !strings.Contains(r.Error, "erneut eingeben") {
		t.Fatalf("openHAB moved: %d %s", w.Code, w.Body)
	}
	a, _ = e.getConfig(l)
	cam := a.Config.Cameras["haustuer"]
	cam.Host = "evil.example"
	a.Config.Cameras["haustuer"] = cam
	w = e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "cameras.haustuer.password" {
		t.Fatalf("camera moved: %d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash {
		t.Fatal("saved")
	}
}

func TestPutUnknownFieldRejected(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	hash := e.fileHash()
	cfg, _ := json.Marshal(a.Config)
	nested := strings.Replace(string(cfg), `"display":{`, `"display":{"bogus":1,`, 1)
	for _, body := range []string{
		`{"config":` + string(cfg) + `,"revision":"` + a.Revision + `","extra":1}`,
		`{"config":` + nested + `,"revision":"` + a.Revision + `"}`,
		`{"config":` + string(cfg) + `,"revision":"` + a.Revision + `"} {}`,
		`not json`,
	} {
		if w := e.authed(l, "PUT", "/web/config", body); w.Code != 400 {
			t.Errorf("%.60s: %d", body, w.Code)
		}
	}
	big := `{"config":{"announce":{"phrases":["` + strings.Repeat("a", 65<<10) + `"]}},"revision":"` + a.Revision + `"}`
	if w := e.authed(l, "PUT", "/web/config", big); w.Code != 413 {
		t.Errorf("65 KiB: %d", w.Code)
	}
	if e.fileHash() != hash {
		t.Fatal("file changed")
	}
}

func TestPutRestartList(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.AirPlay.Name = "Küche"
	a.Config.Night.From = "22:00"
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Restart []string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || len(r.Restart) != 1 || r.Restart[0] != "airplay" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	select {
	case <-e.store.RestartRequested():
	default:
		t.Fatal("no restart requested")
	}
}

func TestPutClearSecret(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision, "api.token")); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if e.store.Get().API.Token != "" {
		t.Fatal("not cleared")
	}
	a, _ = e.getConfig(l)
	hash := e.fileHash()
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision, "gemini.api_key"))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"gemini.api_key"`) || e.fileHash() != hash {
		t.Fatalf("clearing the Gemini key: %d %s", w.Code, w.Body)
	}
}

// Changing or clearing the API token in the form ends every other session, as a new token does
// (P5-R19); a save that keeps the token does not.
func TestPutTokenChangeEndsOtherSessions(t *testing.T) {
	for _, mode := range []string{"set", "clear"} {
		e := newWebEnv(t)
		other := e.login()
		l := e.login()
		a, _ := e.getConfig(l)
		a.Config.Music.Volume = 3
		w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
		if w.Code != 200 {
			t.Fatalf("%s: keep token: %d %s", mode, w.Code, w.Body)
		}
		if w := e.authed(other, "GET", "/web/session", ""); w.Code != 200 {
			t.Fatalf("%s: other session ended by a save that kept the token: %d", mode, w.Code)
		}
		a, _ = e.getConfig(l)
		var body string
		if mode == "set" {
			a.Config.API.Token = "Neues-Token-0123456789abcdefghijklmnopqrstuv"
			body = putBody(t, a.Config, a.Revision)
		} else {
			body = putBody(t, a.Config, a.Revision, "api.token")
		}
		if w := e.authed(l, "PUT", "/web/config", body); w.Code != 200 {
			t.Fatalf("%s: %d %s", mode, w.Code, w.Body)
		}
		if w := e.authed(other, "GET", "/web/session", ""); w.Code != 401 {
			t.Fatalf("%s: other session after the token changed: %d", mode, w.Code)
		}
		if w := e.authed(l, "GET", "/web/session", ""); w.Code != 200 {
			t.Fatalf("%s: own session ended: %d", mode, w.Code)
		}
	}
}

func TestAPITokenShownOnce(t *testing.T) {
	e := newWebEnv(t)
	other := e.login() // e.g. a browser logged in with the old token
	l := e.login()
	a, _ := e.getConfig(l)
	w := e.authed(l, "POST", "/web/api-token", `{"revision":"`+a.Revision+`"}`)
	var r struct {
		Token    string   `json:"token"`
		Restart  []string `json:"restart"`
		Revision string   `json:"revision"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(r.Token); err != nil || len(raw) != 32 {
		t.Fatalf("token %q: %v", r.Token, err)
	}
	if e.store.Get().API.Token != r.Token || r.Token == tok {
		t.Fatal("token not saved")
	}
	if len(r.Restart) != 1 || r.Restart[0] != "api" || r.Revision != e.store.Revision() {
		t.Fatalf("answer: %+v", r)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("token answer may be cached")
	}
	if w := e.authed(other, "GET", "/web/session", ""); w.Code != 401 {
		t.Fatalf("other session after a new token: %d", w.Code)
	}
	a2, body := e.getConfig(l)
	if strings.Contains(body, r.Token) || !a2.Secrets["api.token"] {
		t.Fatal("token shown again or not marked set")
	}
	if w := e.req("POST", "/web/login", `{"token":"`+r.Token+`"}`, "Origin", webOrigin); w.Code != 200 {
		t.Fatalf("login with the new token: %d", w.Code)
	}
	// A stale revision: nothing changes.
	if w := e.authed(l, "POST", "/web/api-token", `{"revision":"`+a.Revision+`"}`); w.Code != 409 || e.store.Get().API.Token != r.Token {
		t.Fatalf("stale: %d", w.Code)
	}
}

func TestItemsOnlyNamesLabelsTypes(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	w := e.authed(l, "GET", "/web/items", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "SECRET-STATE") || strings.Contains(w.Body.String(), "gDemoZone") ||
		strings.Contains(w.Body.String(), "Lightbulb") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Alle": true, "Fenster": false, "Licht": true, "Temp": true}
	names := []string{}
	for _, it := range got {
		keys := []string{}
		for k := range it {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if strings.Join(keys, ",") != "label,name,type,writable" {
			t.Fatalf("keys %v", keys)
		}
		n := it["name"].(string)
		names = append(names, n)
		if it["writable"] != want[n] {
			t.Errorf("%s writable %v", n, it["writable"])
		}
	}
	if strings.Join(names, ",") != "Alle,Fenster,Licht,Temp" {
		t.Fatalf("names %v", names)
	}
	e.items = nil
	if w := e.authed(l, "GET", "/web/items", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("no items: %d %s", w.Code, w.Body)
	}
}

func TestItemsOpenHABDown(t *testing.T) {
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.Items = func(context.Context) ([]openhab.Item, error) {
			return nil, errors.New("dial http://oh:8080: refused")
		}
	})
	l := e.login()
	if w := e.authed(l, "GET", "/web/items", ""); w.Code != 502 || strings.Contains(w.Body.String(), "oh:8080") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestModelsAndFallback(t *testing.T) {
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.Fallback = func() string { return "2026-12-20 03:00 fünf Abstürze" }
	})
	l := e.login()
	w := e.authed(l, "GET", "/web/models", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `["alexa","hey_jarvis"]` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a, _ := e.getConfig(l); a.Fallback != "2026-12-20 03:00 fünf Abstürze" {
		t.Fatalf("fallback %q", a.Fallback)
	}
}

func TestConfigCarriesTECHO5(t *testing.T) {
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.TECHO5 = TECHO5{Version: "v1.6.85"}
		o.TECHO5Tested = []string{"v1.6.84"}
	})
	a, body := e.getConfig(e.login())
	if a.TECHO5 != (TECHO5{Version: "v1.6.85"}) || len(a.Tested) != 1 || a.Tested[0] != "v1.6.84" {
		t.Fatalf("techo5 %+v tested %v", a.TECHO5, a.Tested)
	}
	if !strings.Contains(body, `"techo5":{"version":"v1.6.85","supported":false}`) {
		t.Errorf("shape: %s", body)
	}
	e = newWebEnv(t)
	if a, _ := e.getConfig(e.login()); a.TECHO5 != (TECHO5{}) || a.Tested == nil {
		t.Errorf("unknown: %+v %v", a.TECHO5, a.Tested)
	}
}

func TestLogout(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	w := e.authed(l, "POST", "/web/logout", "")
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	if sc := w.Header().Get("Set-Cookie"); !strings.HasPrefix(sc, "reloaded_session=;") || !strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("cookie not cleared: %q", sc)
	}
	if w := e.authed(l, "GET", "/web/session", ""); w.Code != 401 {
		t.Fatalf("session after logout: %d", w.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	check := func(name string, w *httptest.ResponseRecorder, noStore bool) {
		t.Helper()
		h := w.Header()
		if h.Get("Content-Security-Policy") != csp || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: %v", name, h)
		}
		if noStore && h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", name, h.Get("Cache-Control"))
		}
	}
	w := e.req("GET", "/", "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("/: %d %v", w.Code, w.Header())
	}
	check("/", w, false)
	for p, ct := range map[string]string{"/app.js": "text/javascript", "/app.css": "text/css"} {
		w := e.req("GET", p, "")
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), ct) {
			t.Errorf("%s: %d %v", p, w.Code, w.Header())
		}
		check(p, w, false)
	}
	check("/web/config", e.authed(l, "GET", "/web/config", ""), true)
	check("/web/session 401", e.req("GET", "/web/session", ""), true)
	check("421", e.req("GET", "/", "", "Host", "evil.example"), false)
	if w := e.req("POST", "/", "", "Origin", webOrigin); w.Code != 405 {
		t.Errorf("POST /: %d", w.Code)
	}
	if w := e.req("GET", "/web/nope", ""); w.Code != 404 {
		t.Errorf("/web/nope: %d", w.Code)
	}
	if w := e.req("GET", "/web/config", "", "Cookie", "reloaded_session="+l.cookie); w.Code != 200 {
		t.Errorf("GET needs no Origin: %d", w.Code)
	}
	for _, s := range allSecrets {
		if strings.Contains(e.req("GET", "/", "").Body.String(), s) {
			t.Errorf("page source holds %q", s)
		}
	}
}

func TestAPIUnchanged(t *testing.T) {
	cfg := strings.Replace(webConfig(true), `"api": {"token": "`+tok+`"},`, "", 1)
	e := newWebEnvWith(t, cfg, nil)
	if w := e.req("GET", "/api/status", "", "Authorization", "Bearer "); w.Code != 404 {
		t.Fatalf("/api/status without token: %d", w.Code)
	}
	if w := e.req("GET", "/", ""); w.Code != 200 {
		t.Fatalf("/: %d", w.Code)
	}
	if w := e.req("POST", "/web/login", `{"token":""}`, "Origin", webOrigin); w.Code != 400 && w.Code != 401 {
		t.Fatalf("login with an empty token: %d", w.Code)
	}
	// With a token /api works as before, whatever the Host.
	e = newWebEnv(t)
	if w := e.req("GET", "/api/status", "", "Authorization", "Bearer "+tok, "Host", "openhab-calls.example"); w.Code != 200 {
		t.Fatalf("/api/status: %d", w.Code)
	}
}

func TestWebOff(t *testing.T) {
	e := newWebEnvWith(t, webConfig(false), nil)
	for _, p := range []string{"/", "/app.js", "/web/session"} {
		if w := e.req("GET", p, ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := e.req("POST", "/web/login", `{"token":"`+tok+`"}`, "Origin", webOrigin); w.Code != 404 {
		t.Errorf("login: %d", w.Code)
	}
	if w := e.req("GET", "/api/status", "", "Authorization", "Bearer "+tok); w.Code != 200 {
		t.Errorf("/api/status: %d", w.Code)
	}
}

// The request log holds method, path, status and time only: no body, no code, no secret.
func TestWebLogNoSecrets(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	e := newWebEnv(t)
	code, _ := e.codes.Issue()
	e.req("POST", "/web/login", `{"code":"`+code+`"}`, "Origin", webOrigin)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Gemini.APIKey = "NEW-GEMINI-SECRET-9"
	e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	a.Config.API.Token = "short-TOKEN-LEAK"
	e.authed(l, "PUT", "/web/config", putBody(t, a.Config, e.store.Revision()))
	e.req("POST", "/web/login", `{"token":"`+tok+`-LOGIN-LEAK"}`, "Origin", webOrigin)
	logs := buf.String()
	for _, s := range append(allSecrets, "NEW-GEMINI-SECRET-9", "TOKEN-LEAK", "LOGIN-LEAK", code, l.cookie, l.csrf) {
		if strings.Contains(logs, s) {
			t.Errorf("log holds %q", s)
		}
	}
	if !strings.Contains(logs, "path=/web/config") || !strings.Contains(logs, "status=200") {
		t.Fatalf("requests not logged: %s", logs)
	}
}

// A camera's trigger item must be a Switch openHAB knows (W-R6); the error names the field in German.
func TestPutCameraTriggerItemChecked(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	for _, c := range []struct{ item, msg string }{
		{"Fehlt", "Das Item gibt es nicht"},
		{"Fenster", "Nur Schalter (Switch) sind erlaubt"},
		{"Alle", "Nur Schalter (Switch) sind erlaubt"}, // a group of switches is no Switch
	} {
		a, _ := e.getConfig(l)
		hash := e.fileHash()
		cam := a.Config.Cameras["haustuer"]
		cam.TriggerItem = c.item
		a.Config.Cameras["haustuer"] = cam
		w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
		var r struct{ Field, Error string }
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "cameras.haustuer.trigger_item" || r.Error != c.msg {
			t.Fatalf("%s: %d %s", c.item, w.Code, w.Body)
		}
		if e.fileHash() != hash {
			t.Fatalf("%s: saved", c.item)
		}
	}
	a, _ := e.getConfig(l)
	cam := a.Config.Cameras["haustuer"]
	cam.TriggerItem = "Licht"
	a.Config.Cameras["haustuer"] = cam
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	if got := e.store.Get().Cameras["haustuer"].TriggerItem; got != "Licht" {
		t.Errorf("saved trigger %q", got)
	}
	// "keins": empty switches it off again.
	a, _ = e.getConfig(l)
	if a.Config.Cameras["haustuer"].TriggerItem != "Licht" {
		t.Fatalf("answered trigger %q", a.Config.Cameras["haustuer"].TriggerItem)
	}
	cam = a.Config.Cameras["haustuer"]
	cam.TriggerItem = ""
	a.Config.Cameras["haustuer"] = cam
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 || e.store.Get().Cameras["haustuer"].TriggerItem != "" {
		t.Fatalf("none: %d %s", w.Code, w.Body)
	}
}

// With openHAB unreachable the trigger item cannot be checked: it is saved (the daemon checks again
// when it runs), and a bad name is still refused by its syntax.
func TestPutCameraTriggerItemOpenHABDown(t *testing.T) {
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.Items = func(context.Context) ([]openhab.Item, error) { return nil, errors.New("dial http://oh:8080: refused") }
	})
	l := e.login()
	a, _ := e.getConfig(l)
	cam := a.Config.Cameras["haustuer"]
	cam.TriggerItem = "Demo_Klingel"
	a.Config.Cameras["haustuer"] = cam
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a, _ = e.getConfig(l)
	cam = a.Config.Cameras["haustuer"]
	cam.TriggerItem = "Demo Klingel"
	a.Config.Cameras["haustuer"] = cam
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"cameras.haustuer.trigger_item"`) {
		t.Fatalf("bad name: %d %s", w.Code, w.Body)
	}
}

// The page's trigger chooser lists the Switch items only: /web/items?type=Switch.
func TestItemsFilteredByType(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	w := e.authed(l, "GET", "/web/items?type=Switch", "")
	var got []struct{ Name, Type string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(got) != 1 || got[0].Name != "Licht" || got[0].Type != "Switch" {
		t.Errorf("got %+v, want Licht only", got)
	}
}

// Only trigger items that are new or changed are checked on save: one that vanished from openHAB
// meanwhile does not block an unrelated change (the daemon still warns about it when it runs), and
// openHAB is not asked at all then.
func TestPutCameraTriggerOnlyChangedChecked(t *testing.T) {
	asked := 0
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		inner := o.Items
		o.Items = func(ctx context.Context) ([]openhab.Item, error) { asked++; return inner(ctx) }
	})
	if _, err := e.store.Update(func(c *config.Config) error {
		cam := c.Cameras["haustuer"]
		cam.TriggerItem = "Verschwunden"
		c.Cameras["haustuer"] = cam
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.Display.Brightness = 96
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 || asked != 0 {
		t.Fatalf("unrelated save: %d %s, openHAB asked %d", w.Code, w.Body, asked)
	}
	// A new camera with a bad trigger is still checked, the old one is not.
	a, _ = e.getConfig(l)
	a.Config.Cameras["garage"] = config.Camera{Host: "cam2", TriggerItem: "Fenster"}
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"cameras.garage.trigger_item"`) {
		t.Fatalf("new camera: %d %s", w.Code, w.Body)
	}
	a, _ = e.getConfig(l)
	a.Config.Cameras["garage"] = config.Camera{Host: "cam2", TriggerItem: "Licht"}
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 {
		t.Fatalf("new camera, good trigger: %d %s", w.Code, w.Body)
	}
}

// Two cameras on one trigger item are refused with a German error at the second camera (by name).
func TestPutCameraTriggerShared(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	a, _ := e.getConfig(l)
	hash := e.fileHash()
	cam := a.Config.Cameras["haustuer"]
	cam.TriggerItem = "Licht"
	a.Config.Cameras["haustuer"] = cam
	a.Config.Cameras["garten"] = config.Camera{Host: "cam2", TriggerItem: "Licht"}
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Field, Error string }
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "cameras.haustuer.trigger_item" || !strings.Contains(r.Error, "garten") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash {
		t.Fatal("saved")
	}
}

// The Spotify login's routes are gone: with a session and the CSRF token they are as unknown as any
// other path, and the answers of the page carry no Spotify part.
func TestNoSpotifyRoutes(t *testing.T) {
	e := newWebEnv(t)
	l := e.login()
	for _, p := range []string{"/web/spotify/start", "/web/spotify/finish"} {
		if w := e.authed(l, "POST", p, `{}`); w.Code != 404 {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
	_, body := e.getConfig(l)
	if strings.Contains(strings.ToLower(body), "spotify") {
		t.Errorf("GET /web/config names Spotify: %s", body)
	}
}

// POST /web/fallback/clear asks the daemon to delete the fallback record; it is guarded like every
// other change (session, same origin, CSRF), takes POST only, and answers JSON.
func TestFallbackClear(t *testing.T) {
	cleared := 0
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.ClearFallback = func() error { cleared++; return nil }
	})
	// Without a session, from another origin, without the CSRF header, or by GET: not cleared.
	if w := e.req("POST", "/web/fallback/clear", "", "Origin", webOrigin); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
	l := e.login()
	if w := e.authed(l, "POST", "/web/fallback/clear", "", "Origin", "http://evil.example"); w.Code != 403 {
		t.Errorf("cross-origin: %d", w.Code)
	}
	if w := e.authed(l, "POST", "/web/fallback/clear", "", "X-CSRF-Token", "falsch"); w.Code != 403 {
		t.Errorf("bad CSRF: %d", w.Code)
	}
	if w := e.authed(l, "GET", "/web/fallback/clear", ""); w.Code != 405 {
		t.Errorf("GET: %d", w.Code)
	}
	if cleared != 0 {
		t.Fatalf("cleared %d times without a valid request", cleared)
	}
	w := e.authed(l, "POST", "/web/fallback/clear", "")
	if w.Code != 200 || cleared != 1 {
		t.Fatalf("%d %s cleared %d", w.Code, w.Body, cleared)
	}
	if strings.TrimSpace(w.Body.String()) != `{"cleared":true}` || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Errorf("answer %q (%s)", w.Body, w.Header().Get("Content-Type"))
	}
}

func TestFallbackClearFailures(t *testing.T) {
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.ClearFallback = func() error { return errors.New("/data/geheim: permission denied") }
	})
	l := e.login()
	w := e.authed(l, "POST", "/web/fallback/clear", "")
	if w.Code != 500 || strings.Contains(w.Body.String(), "geheim") || !strings.Contains(w.Body.String(), "error") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	e = newWebEnv(t) // no remover wired
	l = e.login()
	if w := e.authed(l, "POST", "/web/fallback/clear", ""); w.Code != 503 {
		t.Fatalf("not available: %d", w.Code)
	}
}

// freshConfig is the file a Show without configuration writes at its first start.
func freshConfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fresh", "config.json")
	if _, created, err := config.LoadOrInit(p); err != nil || !created {
		t.Fatalf("created %v err %v", created, err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A fresh Show: the login code works, the openHAB items are not set up (503, no request), and the
// openHAB and Gemini fields save from the defaults, each asking for the restart that applies them.
func TestFreshShowSetsUpOnThePage(t *testing.T) {
	asked := 0
	e := newWebEnvWith(t, freshConfig(t), func(o *Options) {
		o.Items = func(context.Context) ([]openhab.Item, error) {
			asked++
			return nil, openhab.ErrNotConfigured
		}
	})
	l := e.login()
	w := e.authed(l, "GET", "/web/items", "")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "noch nicht eingerichtet") {
		t.Errorf("items: %d %s", w.Code, w.Body)
	}
	a, _ := e.getConfig(l)
	if a.Config.OpenHAB.URL != "" || a.Secrets["gemini.api_key"] || a.Secrets["openhab.token"] {
		t.Fatalf("fresh config not empty: %+v %v", a.Config.OpenHAB, a.Secrets)
	}
	a.Config.OpenHAB.URL = "http://openhab.local:8080"
	a.Config.OpenHAB.Token = "OH-NEW-TOKEN"
	w = e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Restart []string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || strings.Join(r.Restart, ",") != "openhab" {
		t.Fatalf("openHAB: %d %s", w.Code, w.Body)
	}
	a, _ = e.getConfig(l)
	a.Config.Gemini.APIKey = "GEMINI-NEW-KEY"
	w = e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || strings.Join(r.Restart, ",") != "gemini" {
		t.Fatalf("Gemini: %d %s", w.Code, w.Body)
	}
	c := e.store.Get()
	if c.OpenHAB.Token != "OH-NEW-TOKEN" || c.Gemini.APIKey != "GEMINI-NEW-KEY" {
		t.Error("not saved")
	}
	select {
	case <-e.store.RestartRequested():
	default:
		t.Fatal("no restart requested")
	}
	if asked != 1 {
		t.Errorf("openHAB asked %d times", asked)
	}
}

// The status says openhab "not_configured" while openhab.url is empty, and nothing about openHAB
// once it is set (as before).
func TestStatusOpenHABNotConfigured(t *testing.T) {
	e := newWebEnvWith(t, `{"api":{"token":"`+tok+`"}}`, func(o *Options) {
		o.Items = func(context.Context) ([]openhab.Item, error) {
			t.Error("openHAB asked for the status")
			return nil, openhab.ErrNotConfigured
		}
	})
	w := e.req("GET", "/api/status", "", "Authorization", "Bearer "+tok)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"openhab":"not_configured"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	e = newWebEnv(t)
	w = e.req("GET", "/api/status", "", "Authorization", "Bearer "+tok)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"openhab"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

const secTimeTree = "TIMETREE-SECRET-XYZ5"

func timeTreeConfig() string {
	return strings.Replace(webConfig(true), ` "web":`, ` "timetree": {"enabled": true, "email": "kalender@example.invalid", "password": "`+secTimeTree+`"},
 "web":`, 1)
}

// The page shows the other devices found; without any, or without the part, the answer has none.
func TestConfigAnswerNearest(t *testing.T) {
	found := []nearest.Peer{{Name: "Küche", Address: "192.0.2.7"}}
	e := newWebEnvWith(t, webConfig(true), func(o *Options) { o.NearestFound = func() []nearest.Peer { return found } })
	c := e.login()
	if _, raw := e.getConfig(c); !strings.Contains(raw, `"nearest_found":[{"name":"Küche","address":"192.0.2.7"}]`) || !strings.Contains(raw, `"discover":true`) {
		t.Errorf("answer: %s", raw)
	}
	found = nil
	if _, raw := e.getConfig(c); strings.Contains(raw, "nearest_found") {
		t.Errorf("answer: %s", raw)
	}
}

func TestConfigAnswerTimeTree(t *testing.T) {
	e := newWebEnvWith(t, timeTreeConfig(), func(o *Options) {
		o.TimeTree = func() *TimeTree {
			return &TimeTree{Available: true, Connected: true, Calendars: 3, Synced: "2026-12-21T14:30:00+01:00"}
		}
	})
	l := e.login()
	_, raw := e.getConfig(l)
	want := `"timetree_status":{"available":true,"connected":true,"calendars":3,"synced":"2026-12-21T14:30:00+01:00","error":""}`
	if !strings.Contains(raw, want) {
		t.Errorf("no %s in %s", want, raw)
	}
	if strings.Contains(raw, secTimeTree) {
		t.Error("the TimeTree password is in the answer")
	}
	var a struct {
		Config  config.Config   `json:"config"`
		Secrets map[string]bool `json:"secrets"`
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	if a.Config.TimeTree.Password != "" || !a.Secrets[config.SecretTimeTreePassword] || a.Config.TimeTree.Email != "kalender@example.invalid" || !a.Config.TimeTree.Enabled {
		t.Errorf("config.timetree = %+v, secrets = %v", a.Config.TimeTree, a.Secrets)
	}

	e = newWebEnvWith(t, timeTreeConfig(), nil)
	if _, raw = e.getConfig(e.login()); strings.Contains(raw, "timetree_status") {
		t.Errorf("without Options.TimeTree: %s", raw)
	}
	e = newWebEnvWith(t, timeTreeConfig(), func(o *Options) { o.TimeTree = func() *TimeTree { return nil } })
	if _, raw = e.getConfig(e.login()); strings.Contains(raw, "timetree_status") {
		t.Errorf("with a nil answer: %s", raw)
	}
}

func TestPutTimeTreeKeepsPassword(t *testing.T) {
	e := newWebEnvWith(t, timeTreeConfig(), nil)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.TimeTree.Password = ""
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 200 || strings.Contains(w.Body.String(), secTimeTree) {
		t.Fatalf("same e-mail, empty password: %d %s", w.Code, w.Body)
	}
	if got := e.store.Get().TimeTree; got.Password != secTimeTree || got.Email != "kalender@example.invalid" {
		t.Fatalf("stored timetree changed: email %q, password kept %v", got.Email, got.Password == secTimeTree)
	}

	a, _ = e.getConfig(l)
	a.Config.TimeTree.Email = "other@example.invalid"
	a.Config.TimeTree.Password = ""
	hash := e.fileHash()
	w = e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"timetree.password"`) || strings.Contains(w.Body.String(), secTimeTree) {
		t.Fatalf("changed e-mail, empty password: %d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash {
		t.Fatal("file changed")
	}
}
