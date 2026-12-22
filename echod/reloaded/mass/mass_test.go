package mass

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const tok = "secret-token-xyz"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type got struct {
	Command string         `json:"command"`
	Args    map[string]any `json:"args"`
}

// serve answers every call with status/body and records the last request.
func serve(t *testing.T, status int, body []byte, last *got) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if last != nil {
			if r.Method != http.MethodPost || r.URL.Path != "/api" || r.Header.Get("Authorization") != "Bearer "+tok {
				t.Errorf("bad request %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
			}
			b, _ := io.ReadAll(r.Body)
			*last = got{}
			if err := json.Unmarshal(b, last); err != nil {
				t.Errorf("body: %v", err)
			}
		}
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, tok, srv.Client())
}

func TestCallSendsEnvelopeAndBearer(t *testing.T) {
	var g got
	c := serve(t, 200, fixture(t, "info.json"), &g)
	i, err := c.Info(context.Background())
	if err != nil || i.Version != "2.11.1" {
		t.Fatalf("Info = %+v, %v", i, err)
	}
	if g.Command != "info" || g.Args == nil {
		t.Errorf("envelope = %+v", g)
	}
}

func TestCallNoRedirect(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	err := New(srv.URL, tok, nil2(srv)).Call(context.Background(), "info", nil, nil)
	if !errors.Is(err, ErrServer) || hit {
		t.Errorf("err=%v hit=%v", err, hit)
	}
}

func nil2(s *httptest.Server) *http.Client { return &http.Client{} }

func TestCallLimitsBody(t *testing.T) {
	big := []byte(`"` + strings.Repeat("a", maxBody+10) + `"`)
	c := serve(t, 200, big, nil)
	var s string
	if err := c.Call(context.Background(), "x", nil, &s); !errors.Is(err, ErrBadAnswer) {
		t.Errorf("err = %v", err)
	}
}

func TestCallTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	c := New(srv.URL, tok, &http.Client{Timeout: 50 * time.Millisecond})
	if err := c.Call(context.Background(), "info", nil, nil); !errors.Is(err, ErrNetwork) {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := New(srv.URL, tok, srv.Client()).Call(ctx, "info", nil, nil); !errors.Is(err, ErrNetwork) {
		t.Errorf("ctx err = %v", err)
	}
}

func TestNotConfigured(t *testing.T) {
	for _, c := range []*Client{New("", tok, nil), New("http://musicassistant.local:8095", "", nil), New("http://8.8.8.8:8095", tok, nil)} {
		if err := c.Call(context.Background(), "info", nil, nil); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("err = %v", err)
		}
	}
}

func TestAuthErrors(t *testing.T) {
	for _, st := range []int{401, 403} {
		if err := serve(t, st, nil, nil).Call(context.Background(), "info", nil, nil); !errors.Is(err, ErrAuth) {
			t.Errorf("status %d: %v", st, err)
		}
	}
}

func TestServerErrorKeepsNoDetails(t *testing.T) {
	c := serve(t, 500, []byte(`{"error_code":"7","details":"password hunter2 at /srv/x"}`), nil)
	err := c.Call(context.Background(), "x", nil, nil)
	if !errors.Is(err, ErrServer) || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "7") {
		t.Errorf("err = %v", err)
	}
	err = serve(t, 400, nil, nil).Call(context.Background(), "x", nil, nil)
	var se *ServerError
	if !errors.As(err, &se) || se.Status != 400 {
		t.Errorf("empty body err = %v", err)
	}
	err = serve(t, 500, []byte(`{"error_code":"has space and \u0000"}`), nil).Call(context.Background(), "x", nil, nil)
	if err == nil || strings.Contains(err.Error(), "space") {
		t.Errorf("err = %v", err)
	}
}

func TestErrorsNeverContainTokenOrURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(r.Header.Get("Authorization") + r.Host + "not json"))
	}))
	url := srv.URL
	cases := map[string]*Client{
		"500":     New(url, tok, srv.Client()),
		"badjson": nil,
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json " + tok)) }))
	defer ok.Close()
	cases["badjson"] = New(ok.URL, tok, ok.Client())
	var out int
	for name, c := range cases {
		if err := c.Call(context.Background(), "x", nil, &out); err == nil || strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%s: %v", name, err)
		}
	}
	srv.Close()
	err := New(url, tok, nil2(srv)).Call(context.Background(), "x", nil, nil)
	if !errors.Is(err, ErrNetwork) || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), tok) {
		t.Errorf("closed: %v", err)
	}
}

func TestSearchParsesFixture(t *testing.T) {
	var g got
	c := serve(t, 200, fixture(t, "search.json"), &g)
	r, err := c.Search(context.Background(), "Testlied", "Testkünstler")
	if err != nil {
		t.Fatal(err)
	}
	if g.Command != "music/search" || g.Args["search_query"] != "Testlied Testkünstler" || g.Args["limit"] != float64(10) {
		t.Errorf("args = %+v", g)
	}
	if len(r.Tracks) != 1 || r.Tracks[0].Name != "Testlied" || len(r.Tracks[0].Artists) != 1 ||
		r.Tracks[0].Artists[0] != "Testkünstler" || !strings.HasSuffix(r.Tracks[0].URI, "://track/abc123") || r.Tracks[0].Provider == "" {
		t.Errorf("tracks = %+v", r.Tracks)
	}
	if len(r.Artists) != 1 || r.Artists[0].Name != "Testkünstler" || len(r.Artists[0].Artists) != 0 {
		t.Errorf("artists = %+v", r.Artists)
	}
	empty := serve(t, 200, []byte(`{"artists":[],"tracks":[]}`), nil)
	if r, err := empty.Search(context.Background(), "x", ""); err != nil || len(r.Tracks)+len(r.Artists) != 0 {
		t.Errorf("empty = %+v %v", r, err)
	}
	if _, err := serve(t, 200, []byte(`null`), nil).Search(context.Background(), "x", ""); !errors.Is(err, ErrBadAnswer) {
		t.Errorf("null: %v", err)
	}
}

// playersBody has the fixture player (airplay "Testplayer"), a stale duplicate, a second airplay
// "Test Player" and a non-airplay player of the same name.
func playersBody(t *testing.T) []byte {
	var ps []map[string]any
	if err := json.Unmarshal(fixture(t, "players.json"), &ps); err != nil {
		t.Fatal(err)
	}
	base := ps[0]
	mk := func(id, name, prov string, avail bool) map[string]any {
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		m["player_id"], m["name"], m["provider"], m["available"] = id, name, prov, avail
		return m
	}
	b, _ := json.Marshal([]map[string]any{
		base, mk("stale1", "Testplayer", "airplay", false), mk("cast1", "Testplayer", "chromecast", true),
		mk("other1", "Anderer", "airplay", true), mk("dup1", "anderer ", "airplay", true),
	})
	return b
}

func TestFindPlayerByName(t *testing.T) {
	var g got
	c := serve(t, 200, playersBody(t), &g)
	p, err := c.FindPlayer(context.Background(), " TEST player", "")
	if err != nil || p.ID != "abc123" || p.QueueID != "abc123" || p.State != "idle" || p.Provider != "airplay" {
		t.Errorf("p = %+v err = %v", p, err)
	}
	if g.Command != "players/all" {
		t.Errorf("command = %s", g.Command)
	}
	if _, err := c.FindPlayer(context.Background(), "gibtsnicht", ""); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("err = %v", err)
	}
}

func TestFindPlayerByID(t *testing.T) {
	c := serve(t, 200, playersBody(t), nil)
	p, err := c.FindPlayer(context.Background(), "ignored name", "other1")
	if err != nil || p.ID != "other1" {
		t.Errorf("p = %+v err = %v", p, err)
	}
	if _, err := c.FindPlayer(context.Background(), "Testplayer", "nope"); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("err = %v", err)
	}
	if _, err := c.FindPlayer(context.Background(), "Testplayer", "stale1"); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("stale: %v", err)
	}
}

func TestFindPlayerAmbiguous(t *testing.T) {
	c := serve(t, 200, playersBody(t), nil)
	if _, err := c.FindPlayer(context.Background(), "Anderer", ""); !errors.Is(err, ErrPlayerAmbiguous) {
		t.Errorf("err = %v", err)
	}
}

// A player whose answer lacks "available" counts as available; only an explicit false is stale.
func TestFindPlayerMissingAvailableCounts(t *testing.T) {
	body := []byte(`[{"player_id":"p1","name":"Kueche","provider":"airplay","playback_state":"idle"},` +
		`{"player_id":"p2","name":"Kueche","provider":"airplay","playback_state":"idle","available":false}]`)
	c := serve(t, 200, body, nil)
	p, err := c.FindPlayer(context.Background(), "Kueche", "")
	if err != nil || p.ID != "p1" || !p.Available {
		t.Fatalf("p = %+v err = %v", p, err)
	}
}

func TestFindPlayerIgnoresOtherProviders(t *testing.T) {
	c := serve(t, 200, playersBody(t), nil)
	p, err := c.FindPlayer(context.Background(), "Testplayer", "")
	if err != nil || p.Provider != "airplay" {
		t.Errorf("p = %+v err = %v", p, err)
	}
}

func TestPlayMediaArgs(t *testing.T) {
	var g got
	c := serve(t, 200, []byte("null"), &g)
	if err := c.PlayMedia(context.Background(), "q1", "spotify--x://track/1"); err != nil {
		t.Fatal(err)
	}
	if g.Command != "player_queues/play_media" || g.Args["queue_id"] != "q1" || g.Args["media"] != "spotify--x://track/1" || g.Args["option"] != "replace" {
		t.Errorf("got %+v", g)
	}
	if err := c.PlayMedia(context.Background(), "", "u"); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("err = %v", err)
	}
	if err := serve(t, 404, nil, nil).PlayMedia(context.Background(), "q1", "u"); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("404: %v", err)
	}
}

func TestControlArgs(t *testing.T) {
	ctx := context.Background()
	for cmd, f := range map[string]func(*Client) error{
		"pause":  func(c *Client) error { return c.Pause(ctx, "q1") },
		"resume": func(c *Client) error { return c.Resume(ctx, "q1") },
		"next":   func(c *Client) error { return c.Next(ctx, "q1") },
		"stop":   func(c *Client) error { return c.Stop(ctx, "q1") },
	} {
		var g got
		c := serve(t, 200, []byte("null"), &g)
		if err := f(c); err != nil {
			t.Errorf("%s: %v", cmd, err)
		}
		if g.Command != "player_queues/"+cmd || g.Args["queue_id"] != "q1" {
			t.Errorf("%s: got %+v", cmd, g)
		}
		if err := f(serve(t, 404, nil, nil)); !errors.Is(err, ErrPlayerMissing) {
			t.Errorf("%s 404: %v", cmd, err)
		}
		if err := f(serve(t, 401, nil, nil)); !errors.Is(err, ErrAuth) {
			t.Errorf("%s 401: %v", cmd, err)
		}
	}
}

func TestQueueCurrentItem(t *testing.T) {
	var g got
	c := serve(t, 200, fixture(t, "queue.json"), &g)
	q, err := c.ActiveQueue(context.Background(), "abc123")
	if err != nil || q.State != "idle" || q.Current == nil || q.Current.Name != "Testplayer" || !strings.HasPrefix(q.Current.URI, "builtin://") {
		t.Errorf("q = %+v err = %v", q, err)
	}
	if g.Command != "player_queues/get_active_queue" || g.Args["player_id"] != "abc123" {
		t.Errorf("got %+v", g)
	}
	if _, err := serve(t, 200, []byte("null"), nil).ActiveQueue(context.Background(), "x"); !errors.Is(err, ErrPlayerMissing) {
		t.Errorf("null: %v", err)
	}
	q, err = serve(t, 200, []byte(`{"queue_id":"group1","state":"playing","current_item":null}`), nil).ActiveQueue(context.Background(), "x")
	if err != nil || q.ID != "group1" || q.State != "playing" || q.Current != nil {
		t.Errorf("empty = %+v %v", q, err)
	}
}

// CloseIdleConnections ends the keep-alive connections a client left open: the connection test makes a
// client per test and must not leave one behind each time (final review N-5).
func TestCloseIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"server_version":"2.5.0"}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	c := New(srv.URL, tok, &http.Client{Transport: &http.Transport{}})
	if _, err := c.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
		t.Fatal("closed before asked to")
	case <-time.After(100 * time.Millisecond):
	}
	c.CloseIdleConnections()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the idle connection stayed open")
	}
}
