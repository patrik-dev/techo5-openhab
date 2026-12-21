package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// radioEnv is a page server whose station search and logos are fakes.
func radioEnv(t *testing.T, search func(ctx context.Context, q string) ([]RadioHit, error), logo func(ctx context.Context, u string) ([]byte, bool)) *webEnv {
	t.Helper()
	return newWebEnvWith(t, webConfig(true), func(o *Options) {
		o.RadioSearch = search
		o.RadioLogo = logo
	})
}

func searchPath(q string) string { return "/web/radio/search?q=" + url.QueryEscape(q) }

func someHits(n int) []RadioHit {
	out := make([]RadioHit, n)
	for i := range out {
		out[i] = RadioHit{Name: fmt.Sprintf("SWR%d", i), URL: fmt.Sprintf("https://radio.invalid/%d.mp3", i),
			Logo: fmt.Sprintf("https://radio.invalid/%d.png", i), Country: "Germany", Tags: "pop, rock", Codec: "MP3", Bitrate: 128}
	}
	return out
}

func errorOf(t *testing.T, body []byte) string {
	t.Helper()
	var a struct{ Error string }
	if err := json.Unmarshal(body, &a); err != nil {
		t.Fatalf("no error answer: %v %s", err, body)
	}
	return a.Error
}

// The search needs a session, as every /web/* route does.
func TestRadioSearchNeedsSession(t *testing.T) {
	e := radioEnv(t, func(context.Context, string) ([]RadioHit, error) { return someHits(1), nil }, nil)
	if w := e.req("GET", searchPath("swr"), ""); w.Code != 401 {
		t.Fatalf("without a session: %d %s", w.Code, w.Body)
	}
	l := e.login()
	if w := e.authed(l, "GET", searchPath("swr"), ""); w.Code != 200 {
		t.Fatalf("with a session: %d %s", w.Code, w.Body)
	}
}

// A query is at least 2 and at most 60 characters after trimming; the search gets it trimmed.
func TestRadioSearchQuery(t *testing.T) {
	var got []string
	var mu sync.Mutex
	e := radioEnv(t, func(_ context.Context, q string) ([]RadioHit, error) {
		mu.Lock()
		got = append(got, q)
		mu.Unlock()
		return nil, nil
	}, nil)
	l := e.login()
	for _, c := range []struct{ q, msg string }{
		{"", "Bitte mindestens 2 Zeichen eingeben."},
		{"a", "Bitte mindestens 2 Zeichen eingeben."},
		{" ä ", "Bitte mindestens 2 Zeichen eingeben."},
		{strings.Repeat("ü", 61), "Suchbegriff zu lang."},
	} {
		w := e.authed(l, "GET", searchPath(c.q), "")
		if w.Code != 400 || errorOf(t, w.Body.Bytes()) != c.msg {
			t.Errorf("q=%q: %d %s", c.q, w.Code, w.Body)
		}
	}
	if w := e.authed(l, "GET", "/web/radio/search", ""); w.Code != 400 {
		t.Errorf("no q: %d %s", w.Code, w.Body)
	}
	if len(got) != 0 {
		t.Fatalf("searched for bad queries: %q", got)
	}
	if w := e.authed(l, "GET", searchPath(strings.Repeat("ü", 60)), ""); w.Code != 200 {
		t.Errorf("60 characters: %d %s", w.Code, w.Body)
	}
	w := e.authed(l, "GET", searchPath("  sw  "), "")
	if w.Code != 200 {
		t.Fatalf("sw: %d %s", w.Code, w.Body)
	}
	if len(got) != 2 || got[1] != "sw" {
		t.Fatalf("searched for %q, want trimmed \"sw\"", got)
	}
}

// Each hit carries all its fields; at most 8 are answered.
func TestRadioSearchAnswers(t *testing.T) {
	e := radioEnv(t, func(context.Context, string) ([]RadioHit, error) { return someHits(10), nil }, nil)
	l := e.login()
	w := e.authed(l, "GET", searchPath("swr"), "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	var a struct {
		Hits []map[string]any `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if len(a.Hits) != 8 {
		t.Fatalf("%d hits, want 8", len(a.Hits))
	}
	want := map[string]any{"name": "SWR0", "url": "https://radio.invalid/0.mp3", "logo": "https://radio.invalid/0.png",
		"country": "Germany", "tags": "pop, rock", "codec": "MP3", "bitrate": float64(128)}
	if len(a.Hits[0]) != len(want) {
		t.Errorf("fields %v, want %v", a.Hits[0], want)
	}
	for k, v := range want {
		if a.Hits[0][k] != v {
			t.Errorf("%s = %v, want %v", k, a.Hits[0][k], v)
		}
	}
	// No hits is an empty list, not null.
	e2 := radioEnv(t, func(context.Context, string) ([]RadioHit, error) { return nil, nil }, nil)
	l2 := e2.login()
	if w := e2.authed(l2, "GET", searchPath("xyz"), ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"hits":[]}` {
		t.Fatalf("no hits: %d %s", w.Code, w.Body)
	}
}

// A failed search is a fixed German sentence; nothing of the error reaches the page.
func TestRadioSearchDown(t *testing.T) {
	e := radioEnv(t, func(context.Context, string) ([]RadioHit, error) {
		return nil, errors.New("dial tcp de1.api.radio-browser.info: SECRET-DETAIL")
	}, nil)
	l := e.login()
	w := e.authed(l, "GET", searchPath("swr"), "")
	if w.Code != 503 || errorOf(t, w.Body.Bytes()) != "Radio-Browser antwortet gerade nicht – bitte später noch einmal." {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "SECRET-DETAIL") || strings.Contains(w.Body.String(), "radio-browser.info") {
		t.Fatalf("error text leaked: %s", w.Body)
	}
}

// A search that does not end is given up after radioSearchTimeout.
func TestRadioSearchSlow(t *testing.T) {
	old := radioSearchTimeout
	radioSearchTimeout = 50 * time.Millisecond
	t.Cleanup(func() { radioSearchTimeout = old })
	e := radioEnv(t, func(ctx context.Context, _ string) ([]RadioHit, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil)
	l := e.login()
	start := time.Now()
	w := e.authed(l, "GET", searchPath("swr"), "")
	if w.Code != 503 || time.Since(start) > time.Second {
		t.Fatalf("%d after %v: %s", w.Code, time.Since(start), w.Body)
	}
}

// At most two searches run at once; a third is asked to wait, and once they end searching works again.
func TestRadioSearchBusy(t *testing.T) {
	release := make(chan struct{})
	var running atomic.Int32
	e := radioEnv(t, func(_ context.Context, q string) ([]RadioHit, error) {
		if q == "hang" {
			running.Add(1)
			<-release
		}
		return someHits(1), nil
	}, nil)
	e.still = true // requests from several goroutines
	l := e.login()
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.authed(l, "GET", searchPath("hang"), "").Code
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for running.Load() < 2 {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("the two searches did not start")
		}
		time.Sleep(time.Millisecond)
	}
	w := e.authed(l, "GET", searchPath("swr"), "")
	if w.Code != 429 || errorOf(t, w.Body.Bytes()) != "Bitte kurz warten." {
		close(release)
		t.Fatalf("third search: %d %s", w.Code, w.Body)
	}
	close(release)
	wg.Wait()
	if codes[0] != 200 || codes[1] != 200 {
		t.Fatalf("hanging searches answered %v", codes)
	}
	if w := e.authed(l, "GET", searchPath("swr"), ""); w.Code != 200 {
		t.Fatalf("after: %d %s", w.Code, w.Body)
	}
}

// A logo is a PNG the browser may keep for a day, private to it.
func TestRadioLogo(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	var asked string
	e := radioEnv(t, nil, func(_ context.Context, u string) ([]byte, bool) {
		asked = u
		return png, true
	})
	l := e.login()
	if w := e.req("GET", "/web/radio/logo?u="+url.QueryEscape("https://radio.invalid/a.png"), ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	w := e.authed(l, "GET", "/web/radio/logo?u="+url.QueryEscape("https://radio.invalid/a.png"), "")
	if w.Code != 200 || w.Body.String() != string(png) {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	if asked != "https://radio.invalid/a.png" {
		t.Errorf("asked for %q", asked)
	}
	h := w.Header()
	if h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("headers %v", h)
	}
}

// No logo, or an address that is not http(s) or too long: 404, and the logos are not asked.
func TestRadioLogoMissingOrBad(t *testing.T) {
	calls := 0
	e := radioEnv(t, nil, func(context.Context, string) ([]byte, bool) {
		calls++
		return nil, false
	})
	l := e.login()
	if w := e.authed(l, "GET", "/web/radio/logo?u="+url.QueryEscape("https://radio.invalid/none.png"), ""); w.Code != 404 {
		t.Fatalf("missing: %d %s", w.Code, w.Body)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	long := "https://radio.invalid/" + strings.Repeat("a", 2049-len("https://radio.invalid/"))
	for _, u := range []string{"javascript:x", "ftp://a/b", "", long, "https:///nohost.png", "/relative.png"} {
		if w := e.authed(l, "GET", "/web/radio/logo?u="+url.QueryEscape(u), ""); w.Code != 404 {
			t.Errorf("u=%.40q: %d %s", u, w.Code, w.Body)
		}
	}
	if calls != 1 {
		t.Fatalf("logos asked for bad addresses: %d calls", calls)
	}
}

// Without a search or logos (nil options) the routes answer 404.
func TestRadioRoutesOff(t *testing.T) {
	e := radioEnv(t, nil, nil)
	l := e.login()
	for _, p := range []string{searchPath("swr"), "/web/radio/logo?u=" + url.QueryEscape("https://radio.invalid/a.png")} {
		if w := e.authed(l, "GET", p, ""); w.Code != 404 {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
}
