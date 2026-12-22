package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

type rbHit struct {
	Name  string `json:"name"`
	URL   string `json:"url_resolved"`
	Codec string `json:"codec"`
	Votes int    `json:"votes"`
	HLS   int    `json:"hls"`
}

// fakeDirectory serves hits as Radio-Browser would and records the requests it got.
type fakeDirectory struct {
	mu    sync.Mutex
	calls int
	query string
	ua    string
}

func (d *fakeDirectory) start(t *testing.T, hits any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.calls++
		d.query = r.URL.RawQuery
		d.ua = r.Header.Get("User-Agent")
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(hits)
	}))
	was := directoryServers
	directoryServers = []string{srv.URL}
	t.Cleanup(func() { directoryServers = was; srv.Close() })
}

func TestFindFavoriteWins(t *testing.T) {
	var d fakeDirectory
	d.start(t, []rbHit{
		{"SWR3", "http://a.example/1", "MP3", 9, 0}, {"SWR3 Live", "http://a.example/2", "MP3", 8, 0},
		{"SWR3 Pop", "http://a.example/3", "AAC", 7, 0}, {"SWR3 Rock", "http://a.example/4", "MP3", 6, 0},
		{"SWR3 Club", "http://a.example/5", "MP3", 5, 0},
	})
	favs := []config.RadioStation{{Name: "Bayern 3", URL: "http://b3.example/s"}, {Name: "SWR3", URL: "https://swr3.example/live.mp3"}}
	for _, ask := range []string{"SWR3", "swr 3", "Radio SWR3", "radio-swr3!"} {
		got, err := Find(context.Background(), favs, ask)
		if err != nil {
			t.Fatalf("%q: %v", ask, err)
		}
		if len(got) != 1 || got[0].Name != "SWR3" || !got[0].Favorite || got[0].URL != "https://swr3.example/live.mp3" {
			t.Fatalf("%q: got %+v, want only the favorite", ask, got)
		}
	}
	if d.calls != 0 {
		t.Fatalf("directory asked %d times, want 0 when a favorite matches", d.calls)
	}
}

func TestFindDropsOggFlacAndDupes(t *testing.T) {
	allFormats(t)
	var d fakeDirectory
	d.start(t, []rbHit{
		{"One", "http://a.example/one", "MP3", 9, 0},
		{"Two", "http://a.example/two", "OGG", 8, 0},
		{"Three", "http://a.example/three", "flac", 7, 0},
		{"One again", "http://a.example/one", "MP3", 6, 0},
		{"Four", "https://a.example/four.m3u8", "AAC", 5, 0},
		{"Home", "http://192.168.1.9/stream", "MP3", 4, 0},
		{"Five", "https://a.example/five", "AAC", 3, 1},
	})
	got, err := Find(context.Background(), nil, "Rock")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "One" || got[1].Name != "Four" || got[2].Name != "Five" {
		t.Fatalf("got %+v, want One, Four and Five", got)
	}
	if got[0].HLS || !got[1].HLS || !got[2].HLS || got[1].Codec != "AAC" || got[0].Favorite {
		t.Fatalf("flags wrong: %+v", got)
	}
	for _, want := range []string{"name=Rock", "limit=8", "order=votes", "reverse=true", "hidebroken=true"} {
		if !strings.Contains(d.query, want) {
			t.Errorf("query %q lacks %q", d.query, want)
		}
	}
	if !strings.HasPrefix(d.ua, "techo-reloaded/") {
		t.Errorf("User-Agent %q, want techo-reloaded/<version>", d.ua)
	}
}

func TestFindNoneReturnsEmpty(t *testing.T) {
	var d fakeDirectory
	d.start(t, []rbHit{})
	got, err := Find(context.Background(), []config.RadioStation{{Name: "SWR3", URL: "http://x.example/s"}}, "Antenne Bayern")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v; want none, no error", got, err)
	}
	got, err = Find(context.Background(), nil, "  !! ")
	if err != nil || len(got) != 0 {
		t.Fatalf("blank name: got %+v, %v", got, err)
	}
}

func TestFindDirectoryDownNamesNoHost(t *testing.T) {
	was := directoryServers
	directoryServers = []string{"http://no-such-host.invalid", "http://127.0.0.1:1"}
	defer func() { directoryServers = was }()
	_, err := Find(context.Background(), nil, "SWR3")
	if err == nil || strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v, want an error without host", err)
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"SWR3":            "swr3",
		"Radio SWR3":      "swr3",
		"radio-swr 3.":    "swr3",
		"Bayern 3":        "bayern3",
		"Hörfunk Süd":     "hoerfunksued",
		"HÖRFUNK SÜD":     "hoerfunksued",
		"Ho\u0308rfunk":   "hoerfunk",
		"Straße FM":       "strassefm",
		"Ärger":           "aerger",
		"Radiohead Radio": "headradio",
		"Deutschlandfunk": "deutschlandfunk",
		"Radio":           "radio",
	}
	for in, want := range cases {
		if got := normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

// rbFull is a Radio-Browser hit with the fields the settings page shows.
type rbFull struct {
	Name    string `json:"name"`
	URL     string `json:"url_resolved"`
	Codec   string `json:"codec"`
	Bitrate int    `json:"bitrate"`
	Favicon string `json:"favicon"`
	Country string `json:"country"`
	Tags    string `json:"tags"`
}

func TestSearchFields(t *testing.T) {
	var d fakeDirectory
	d.start(t, []rbFull{{Name: "SWR3", URL: "https://swr3.invalid/live.mp3", Codec: "MP3", Bitrate: 128,
		Favicon: "https://logo.invalid/swr3.png", Country: "Germany", Tags: "pop,rock,charts"}})
	got, err := Search(context.Background(), "SWR3")
	if err != nil {
		t.Fatal(err)
	}
	want := Station{Name: "SWR3", URL: "https://swr3.invalid/live.mp3", Codec: "MP3", Bitrate: 128,
		Logo: "https://logo.invalid/swr3.png", Country: "Germany", Tags: "pop, rock"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, q := range []string{"name=SWR3", "limit=16", "hidebroken=true"} {
		if !strings.Contains(d.query, q) {
			t.Errorf("query %q lacks %q", d.query, q)
		}
	}
}

// Search leaves out what Find leaves out (OGG, FLAC, repeated addresses, addresses in the LAN) and
// returns at most 8 hits.
func TestSearchFiltersLikeVoice(t *testing.T) {
	allFormats(t)
	hits := []rbFull{
		{Name: "Ogg", URL: "https://a.invalid/ogg", Codec: "OGG"},
		{Name: "Flac", URL: "https://a.invalid/flac", Codec: "flac"},
		{Name: "One", URL: "https://a.invalid/one", Codec: "MP3"},
		{Name: "One again", URL: "https://a.invalid/one", Codec: "MP3"},
		{Name: "Home", URL: "http://192.168.1.9/x", Codec: "MP3"},
	}
	for i := 0; i < 11; i++ {
		hits = append(hits, rbFull{Name: fmt.Sprintf("S%d", i), URL: fmt.Sprintf("https://a.invalid/s%d", i), Codec: "AAC"})
	}
	var d fakeDirectory
	d.start(t, hits)
	got, err := Search(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 || got[0].Name != "One" || got[1].Name != "S0" || got[7].Name != "S6" {
		t.Fatalf("got %+v", got)
	}
	seen := map[string]bool{}
	for _, s := range got {
		if seen[s.URL] || s.Codec == "OGG" || strings.EqualFold(s.Codec, "flac") || strings.Contains(s.URL, "192.168") {
			t.Errorf("should be left out: %+v", s)
		}
		seen[s.URL] = true
	}
	if got, err := Search(context.Background(), "   "); err != nil || got != nil {
		t.Errorf("blank: %+v %v", got, err)
	}
}

func TestSearchLogoOnlyPublic(t *testing.T) {
	var d fakeDirectory
	d.start(t, []rbFull{
		{Name: "A", URL: "https://a.invalid/a", Codec: "MP3", Favicon: "http://10.0.0.7/l.png"},
		{Name: "B", URL: "https://a.invalid/b", Codec: "MP3", Favicon: "data:image/png;base64,iVBORw0KGgo="},
		{Name: "C", URL: "https://a.invalid/c", Codec: "MP3", Favicon: "ftp://logo.invalid/l.png"},
	})
	got, err := Search(context.Background(), "x")
	if err != nil || len(got) != 3 {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, s := range got {
		if s.Logo != "" {
			t.Errorf("%s: logo %q, want none", s.Name, s.Logo)
		}
	}
}

func TestSearchDirectoryDownNamesNoHost(t *testing.T) {
	was := directoryServers
	directoryServers = []string{"http://no-such-host.invalid", "http://127.0.0.1:1"}
	defer func() { directoryServers = was }()
	_, err := Search(context.Background(), "SWR3")
	if !errors.Is(err, ErrSearchUnavailable) || strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v, want ErrSearchUnavailable without host", err)
	}
}

func TestFindFavoriteCarriesLogo(t *testing.T) {
	var d fakeDirectory
	d.start(t, []rbHit{})
	favs := []config.RadioStation{{Name: "SWR3", URL: "https://swr3.invalid/live.m3u8", Logo: "https://logo.invalid/swr3.png"}}
	got, err := Find(context.Background(), favs, "swr3")
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	want := Station{Name: "SWR3", URL: "https://swr3.invalid/live.m3u8", Logo: "https://logo.invalid/swr3.png", HLS: true, Favorite: true}
	if got[0] != want {
		t.Fatalf("got %+v, want %+v", got[0], want)
	}
	if FromConfig(favs[0]) != want {
		t.Fatalf("FromConfig = %+v", FromConfig(favs[0]))
	}
}

// allFormats searches as a device with ffmpeg does.
func allFormats(t *testing.T) {
	old := mp3Only
	mp3Only = false
	t.Cleanup(func() { mp3Only = old })
}
