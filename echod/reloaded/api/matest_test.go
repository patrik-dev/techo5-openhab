package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const secMA = "MA-SECRET-XYZ5"

// maConfig is the test configuration with Music Assistant set up.
func maConfig() string {
	return strings.Replace(webConfig(true), `"web":`,
		`"music_assistant": {"url": "http://musicassistant.local:8095", "token": "`+secMA+`", "player": ""},
 "web":`, 1)
}

// maFake records the questions MATest was asked.
type maFake struct {
	calls              int
	url, token, player string
	res                MATestResult
}

func (f *maFake) test(_ context.Context, url, token, player string) MATestResult {
	f.calls++
	f.url, f.token, f.player = url, token, player
	return f.res
}

func newMAEnv(t *testing.T, f *maFake) *webEnv {
	t.Helper()
	return newWebEnvWith(t, maConfig(), func(o *Options) {
		if f != nil {
			o.MATest = f.test
		}
	})
}

type maAnswer struct {
	OK          bool   `json:"ok"`
	Sentence    string `json:"sentence"`
	Version     string `json:"version"`
	PlayerFound bool   `json:"player_found"`
	Field       string `json:"field"`
	Error       string `json:"error"`
}

func TestMATestNeedsSessionOriginCSRF(t *testing.T) {
	f := &maFake{}
	e := newMAEnv(t, f)
	l := e.login()
	if w := e.req("POST", "/web/ma/test", `{}`, "Origin", webOrigin); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
	if w := e.authed(l, "POST", "/web/ma/test", `{}`, "Origin", "http://evil.example"); w.Code != 403 {
		t.Errorf("foreign origin: %d", w.Code)
	}
	if w := e.req("POST", "/web/ma/test", `{}`, "Cookie", "reloaded_session="+l.cookie, "Origin", webOrigin); w.Code != 403 {
		t.Errorf("no CSRF: %d", w.Code)
	}
	if w := e.authed(l, "GET", "/web/ma/test", ``); w.Code != 405 {
		t.Errorf("GET: %d", w.Code)
	}
	if f.calls != 0 {
		t.Fatalf("MATest ran %d times for refused requests", f.calls)
	}
}

func TestMATestNeverEchoesToken(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	f := &maFake{res: MATestResult{OK: true, Sentence: "Verbunden mit Music Assistant 2.5.0. Der " + board.Short + " ist dort als Lautsprecher bekannt.", Version: "2.5.0", PlayerFound: true}}
	e := newMAEnv(t, f)
	l := e.login()
	w := e.authed(l, "POST", "/web/ma/test", `{"url":"http://ma2.local:8095","token":"NEW-MA-TOKEN-777","player":"p1"}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var a maAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || !a.OK || !a.PlayerFound || a.Version != "2.5.0" || a.Sentence != f.res.Sentence {
		t.Fatalf("answer %s (%v)", w.Body, err)
	}
	if f.token != "NEW-MA-TOKEN-777" || f.url != "http://ma2.local:8095" || f.player != "p1" {
		t.Fatalf("MATest got %q %q %q", f.url, f.token, f.player)
	}
	for _, s := range []string{"NEW-MA-TOKEN-777", secMA} {
		if strings.Contains(w.Body.String(), s) || strings.Contains(buf.String(), s) {
			t.Errorf("answer or log holds the token %q", s)
		}
	}
}

func TestMATestNewURLNeedsToken(t *testing.T) {
	f := &maFake{}
	e := newMAEnv(t, f)
	l := e.login()
	w := e.authed(l, "POST", "/web/ma/test", `{"url":"http://ma2.local:8095"}`)
	var a maAnswer
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Field != "music_assistant.token" ||
		a.Error != "Bei einer neuen Adresse den Token bitte neu eingeben." {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.calls != 0 || strings.Contains(w.Body.String(), secMA) {
		t.Fatal("asked MA with the saved token on a new address, or leaked it")
	}
}

func TestMATestRejectsPublicAddress(t *testing.T) {
	f := &maFake{}
	e := newMAEnv(t, f)
	l := e.login()
	for _, u := range []string{"http://8.8.8.8:8095", "http://example.com", "ftp://ma2.local", "http://u:p@ma2.local:8095", "http://ma2.local:8095/x"} {
		w := e.authed(l, "POST", "/web/ma/test", `{"url":"`+u+`","token":"t"}`)
		var a maAnswer
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Field != "music_assistant.url" || a.Error == "" {
			t.Errorf("%s: %d %s", u, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "8.8.8.8") || strings.Contains(w.Body.String(), "u:p") {
			t.Errorf("%s: the answer repeats the address", u)
		}
	}
	if f.calls != 0 {
		t.Fatalf("MATest ran %d times", f.calls)
	}
}

func TestMATestUsesSavedValues(t *testing.T) {
	f := &maFake{res: MATestResult{Sentence: "x"}}
	e := newMAEnv(t, f)
	l := e.login()
	if w := e.authed(l, "POST", "/web/ma/test", `{}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if f.url != "http://musicassistant.local:8095" || f.token != secMA || f.player != "" {
		t.Fatalf("MATest got %q %q %q", f.url, f.token, f.player)
	}
	// The same address typed again keeps the saved token too.
	e.clk.Add(3 * time.Second)
	if w := e.authed(l, "POST", "/web/ma/test", `{"url":"http://musicassistant.local:8095/","player":"p2"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if f.token != secMA || f.player != "p2" {
		t.Fatalf("MATest got %q %q", f.token, f.player)
	}
}

func TestMATestNothingSaved(t *testing.T) {
	f := &maFake{}
	e := newWebEnvWith(t, webConfig(true), func(o *Options) { o.MATest = f.test })
	l := e.login()
	w := e.authed(l, "POST", "/web/ma/test", `{}`)
	var a maAnswer
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Field != "music_assistant.url" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = e.authed(l, "POST", "/web/ma/test", `{"url":"http://ma2.local:8095"}`)
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Field != "music_assistant.token" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.calls != 0 {
		t.Fatal("MATest ran")
	}
}

func TestMATestBodyLimit(t *testing.T) {
	f := &maFake{}
	e := newMAEnv(t, f)
	l := e.login()
	w := e.authed(l, "POST", "/web/ma/test", `{"token":"`+strings.Repeat("a", 5000)+`"}`)
	if w.Code != 413 || f.calls != 0 {
		t.Fatalf("%d, calls %d", w.Code, f.calls)
	}
}

func TestMATestRateLimited(t *testing.T) {
	f := &maFake{res: MATestResult{Sentence: "x"}}
	e := newMAEnv(t, f)
	l := e.login()
	if w := e.authed(l, "POST", "/web/ma/test", `{}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w := e.authed(l, "POST", "/web/ma/test", `{}`)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || f.calls != 1 {
		t.Fatalf("second test at once: %d, calls %d", w.Code, f.calls)
	}
	// Another session has its own allowance.
	l2 := e.login()
	if w := e.authed(l2, "POST", "/web/ma/test", `{}`); w.Code != 200 {
		t.Fatalf("other session: %d", w.Code)
	}
	e.clk.Add(2 * time.Second)
	if w := e.authed(l, "POST", "/web/ma/test", `{}`); w.Code != 200 || f.calls != 3 {
		t.Fatalf("after 2 s: %d, calls %d", w.Code, f.calls)
	}
}

func TestMATestNilIs404(t *testing.T) {
	e := newMAEnv(t, nil)
	l := e.login()
	if w := e.authed(l, "POST", "/web/ma/test", `{}`); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
}

func TestMASentences(t *testing.T) {
	if got := MAConnected("2.5.0", true).Sentence; got != "Verbunden mit Music Assistant 2.5.0. Der "+board.Short+" ist dort als Lautsprecher bekannt." {
		t.Error(got)
	}
	r := MAConnected("2.5.0", false)
	if r.OK != true || r.PlayerFound || r.Sentence != "Verbunden mit Music Assistant 2.5.0. Der "+board.Short+" ist dort noch nicht bekannt – läuft AirPlay auf dem "+board.Short+" und ist in Music Assistant der AirPlay-Anbieter an?" {
		t.Error(r)
	}
	if r := MAUnreachable(); r.OK || r.Sentence != "Music Assistant ist unter dieser Adresse nicht erreichbar." {
		t.Error(r)
	}
	if r := MARefused(); r.OK || r.Sentence != "Der Token wird abgelehnt." {
		t.Error(r)
	}
}

func TestGetConfigHidesMAToken(t *testing.T) {
	e := newWebEnvWith(t, maConfig(), func(o *Options) {
		o.AirPlay = func() *AirPlay {
			return &AirPlay{Enabled: true, Running: true, Mode: "airplay2", ClassicAvailable: true}
		}
	})
	l := e.login()
	w := e.authed(l, "GET", "/web/config", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), secMA) {
		t.Fatalf("%d, token in answer: %v", w.Code, strings.Contains(w.Body.String(), secMA))
	}
	var a struct {
		Config  config.Config   `json:"config"`
		Secrets map[string]bool `json:"secrets"`
		AirPlay *AirPlay        `json:"airplay"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Config.MusicAssistant.Token != "" || !a.Secrets["music_assistant.token"] || a.Config.MusicAssistant.URL != "http://musicassistant.local:8095" {
		t.Fatalf("answer %+v %v", a.Config.MusicAssistant, a.Secrets)
	}
	if a.AirPlay == nil || !a.AirPlay.Running || !a.AirPlay.ClassicAvailable {
		t.Fatalf("airplay %+v", a.AirPlay)
	}
	// Without a receiver the part is left out.
	e = newMAEnv(t, nil)
	l = e.login()
	if w := e.authed(l, "GET", "/web/config", ""); strings.Contains(w.Body.String(), `"airplay":{"enabled":true,"running"`) || strings.Contains(w.Body.String(), `"classic_available"`) {
		t.Errorf("state without a receiver: %s", w.Body)
	}
}

func TestPutKeepsEmptyMAToken(t *testing.T) {
	e := newMAEnv(t, nil)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.MusicAssistant.Player = "p9"
	a.Config.AirPlay.Name = "Küche"
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	c, err := config.Load(e.path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MusicAssistant.Token != secMA || c.MusicAssistant.Player != "p9" || c.AirPlay.Name != "Küche" {
		t.Fatal("token lost or change not saved")
	}
}

func TestPutURLChangeDropsToken(t *testing.T) {
	e := newMAEnv(t, nil)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.MusicAssistant.URL = "http://ma3.local:8095"
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	if w.Code != 200 || strings.Contains(w.Body.String(), secMA) {
		t.Fatal(w.Code, w.Body)
	}
	c, err := config.Load(e.path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MusicAssistant.Token != "" || c.MusicAssistant.URL != "http://ma3.local:8095" {
		t.Fatal("the saved token followed the new address")
	}
	// With the token entered again it is saved.
	a, _ = e.getConfig(l)
	a.Config.MusicAssistant.Token = "FRESH-TOKEN"
	if w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if c, _ = config.Load(e.path); c.MusicAssistant.Token != "FRESH-TOKEN" {
		t.Fatal("new token not saved")
	}
}

func TestPutMAChangeRestarts(t *testing.T) {
	e := newMAEnv(t, nil)
	l := e.login()
	a, _ := e.getConfig(l)
	a.Config.MusicAssistant.Player = "other"
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Restart []string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || len(r.Restart) == 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPutAirPlayNameTooLong(t *testing.T) {
	e := newMAEnv(t, nil)
	l := e.login()
	hash := e.fileHash()
	a, _ := e.getConfig(l)
	a.Config.AirPlay.Name = strings.Repeat("ä", config.AirPlayNameMax+1)
	w := e.authed(l, "PUT", "/web/config", putBody(t, a.Config, a.Revision))
	var r struct{ Field, Error string }
	if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Field != "airplay.name" || r.Error == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if e.fileHash() != hash {
		t.Fatal("saved")
	}
}

// A test that never answers (a blackholed address) still gets the "nicht erreichbar" sentence, and in
// time: the server's write deadline is 10 s.
func TestMATestSlowBackendAnswersUnreachable(t *testing.T) {
	old := maTestBudget
	maTestBudget = 50 * time.Millisecond
	defer func() { maTestBudget = old }()
	release := make(chan struct{})
	defer close(release)
	e := newWebEnvWith(t, maConfig(), func(o *Options) {
		o.MATest = func(context.Context, string, string, string) MATestResult { <-release; return MATestResult{} }
	})
	l := e.login()
	start := time.Now()
	w := e.authed(l, "POST", "/web/ma/test", `{}`)
	var a maAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.OK || a.Sentence != MAUnreachable().Sentence {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("answered after %v", time.Since(start))
	}
	if maTestBudget >= writeTimout || old >= writeTimout {
		t.Fatalf("the budget %v is not below the write timeout %v", old, writeTimout)
	}
}
