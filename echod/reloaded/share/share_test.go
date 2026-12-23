package share

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

type unit struct {
	*Sync
	store *settings.Store
	path  string
	addrs []string
	now   time.Time
}

func newUnit(t *testing.T, name, conf string) *unit {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	u := &unit{store: settings.New(p, c, config.Save), path: filepath.Join(dir, "share.json"), now: time.Now()}
	u.Sync = New(u.path, u.store, func() string { return name }, func() []string { return u.addrs })
	u.Sync.now = func() time.Time { return u.now }
	return u
}

func serve(t *testing.T, u *unit) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { u.Sync.ServeHTTP(w, r) }))
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://")
}

func (u *unit) set(t *testing.T, f func(*config.Config)) {
	t.Helper()
	if _, err := u.store.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

const (
	confA = `{"gemini":{"api_key":"key-a"},"openhab":{"url":"http://oh:8080","token":"tok-a","voice_items":["L1"]},
 "panel":{"tiles":[{"item":"Licht"}],"weather":{"latitude":50,"longitude":8}},"airplay":{"name":"A"},"music":{"volume":3},
 "cameras":{"tuer":{"host":"cam","password":"pw"}},"notify":{"item":"Meldung","speak":true}}`
	confB = `{"airplay":{"name":"B"},"music":{"volume":7},"radio":{"favorites":[{"name":"X","url":"http://x/1"}]}}`
)

func pair(t *testing.T) (a, b *unit) {
	t.Helper()
	a, b = newUnit(t, "A", confA), newUnit(t, "B", confB)
	aAddr, bAddr := serve(t, a), serve(t, b)
	a.addrs, b.addrs = []string{bAddr}, []string{aAddr}
	code, _, err := a.NewCode()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Join(context.Background(), " "+strings.ToLower(code)); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestJoinTakesOverAndGives(t *testing.T) {
	a, b := pair(t)
	c := b.store.Get()
	if c.Gemini.APIKey != "key-a" || c.OpenHAB.Token != "tok-a" || len(c.OpenHAB.VoiceItems) != 1 || len(c.Panel.Tiles) != 1 ||
		c.Panel.Weather.Latitude == nil || c.Cameras["tuer"].Password != "pw" || c.Notify.Item != "Meldung" {
		t.Errorf("B did not take over: %+v", c)
	}
	if c.AirPlay.Name != "B" || c.Music.Volume != 7 || c.Notify.Speak {
		t.Errorf("B lost its own: name %q volume %d speak %t", c.AirPlay.Name, c.Music.Volume, c.Notify.Speak)
	}
	if b.round(context.Background()) != 1 {
		t.Fatal("no exchange")
	}
	if f := a.store.Get().Radio.Favorites; len(f) != 1 || f[0].Name != "X" {
		t.Errorf("A did not get B's stations: %v", f)
	}
	if st := a.State(); !st.On || len(st.Others) != 1 || st.Others[0] != "B" || st.At == "" {
		t.Errorf("%+v", st)
	}
	info, err := os.Stat(b.path)
	if err != nil || info.Size() == 0 {
		t.Error("not kept", err)
	}
	if raw, _ := os.ReadFile(b.path); strings.Contains(string(raw), "key-a") || strings.Contains(string(raw), "tok-a") {
		t.Error("the file holds settings")
	}
}

func TestChangesGoBothWays(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	b.set(t, func(c *config.Config) { c.OpenHAB.VoiceItems = nil; c.Gemini.APIKey = "key-b" })
	b.round(ctx)
	if c := a.store.Get(); c.Gemini.APIKey != "key-b" || len(c.OpenHAB.VoiceItems) != 0 {
		t.Errorf("A: %q %v", c.Gemini.APIKey, c.OpenHAB.VoiceItems)
	}
	a.set(t, func(c *config.Config) { c.Cameras = nil; c.Radio.Favorites = nil })
	b.round(ctx) // also when B asks
	if c := b.store.Get(); len(c.Cameras) != 0 || len(c.Radio.Favorites) != 0 {
		t.Errorf("B: %v %v", c.Cameras, c.Radio.Favorites)
	}
	// Nothing changes any more: no saves back and forth.
	ra, rb := a.store.Revision(), b.store.Revision()
	for range 3 {
		a.round(ctx)
		b.round(ctx)
	}
	if ra != a.store.Revision() || rb != b.store.Revision() {
		t.Error("the settings keep changing")
	}
}

func TestChangeBeforeRestart(t *testing.T) {
	a, b := pair(t)
	b.set(t, func(c *config.Config) { c.Notify.Item = "Neu" })
	// B starts again before it told anyone.
	b.Sync = New(b.path, b.store, func() string { return "B" }, func() []string { return b.addrs })
	b.round(context.Background())
	if got := a.store.Get().Notify.Item; got != "Neu" {
		t.Errorf("%q", got)
	}
}

func TestOwnPanel(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	b.set(t, func(c *config.Config) { c.Share.OwnPanel = true })
	b.set(t, func(c *config.Config) { c.Panel.Tiles = []config.PanelTile{{Item: "Nur_B"}} })
	b.round(ctx)
	if got := a.store.Get().Panel.Tiles[0].Item; got != "Licht" {
		t.Errorf("A got B's own tiles: %s", got)
	}
	a.set(t, func(c *config.Config) { c.Panel.Tiles[0].Item = "Anders" })
	a.round(ctx)
	if got := b.store.Get().Panel.Tiles[0].Item; got != "Nur_B" {
		t.Errorf("B lost its own tiles: %s", got)
	}
	b.set(t, func(c *config.Config) { c.Share.OwnPanel = false })
	b.round(ctx)
	if got := b.store.Get().Panel.Tiles[0].Item; got != "Anders" {
		t.Errorf("shared again: %s", got)
	}
}

func TestCodeOnceAndInTime(t *testing.T) {
	a, _ := pair(t)
	c := newUnit(t, "C", `{}`)
	ctx := context.Background()
	if err := c.Join(ctx, "short"); !errors.Is(err, ErrForm) {
		t.Error(err)
	}
	code, _, _ := a.NewCode()
	if err := c.Join(ctx, code); !errors.Is(err, ErrNobody) {
		t.Error(err)
	}
	c.addrs = []string{serve(t, a)}
	a.now = a.now.Add(codeLife + time.Second)
	if err := c.Join(ctx, code); !errors.Is(err, ErrCode) {
		t.Error("expired:", err)
	}
	code, _, _ = a.NewCode()
	other := "ABCDE-ABCDE-ABCDE-ABCDE"
	if err := c.Join(ctx, other); !errors.Is(err, ErrCode) || c.State().On {
		t.Error("wrong code:", err)
	}
	if err := c.Join(ctx, code); err != nil {
		t.Error(err)
	}
	d := newUnit(t, "D", `{}`)
	d.addrs = c.addrs
	if err := d.Join(ctx, code); !errors.Is(err, ErrCode) {
		t.Error("used twice:", err)
	}
}

func TestStrangersAndLeaving(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	stranger := newUnit(t, "S", confB)
	stranger.addrs = a.addrs
	_, _, _ = stranger.NewCode() // another group
	if stranger.round(ctx) != 0 {
		t.Error("another group got in")
	}
	for _, e := range []envelope{{Kind: "sync", ID: name("group", a.f.Key), Box: []byte("x")}, {Kind: "sync"}, {Kind: "join", ID: name("code", nil)}, {}} {
		if _, ok := a.answer(e); ok {
			t.Errorf("answered %+v", e)
		}
	}
	if err := b.Leave(); err != nil {
		t.Fatal(err)
	}
	if a.round(ctx) != 0 || b.State().On || b.store.Get().Gemini.APIKey != "key-a" {
		t.Error("leaving")
	}
	if _, err := os.Stat(b.path); !os.IsNotExist(err) {
		t.Error("the key is still there")
	}
}

// What travels does not show a secret, and a message changed on the way is refused.
func TestSealed(t *testing.T) {
	key := random(32)
	box, err := seal(key, "ask", content{Name: "A", Parts: map[string]part{"gemini": {Rev: 1, Data: []byte(`{"api_key":"geheim"}`)}}})
	if err != nil || strings.Contains(string(box), "geheim") {
		t.Fatal("readable", err)
	}
	var c content
	if open(key, "ask", box, &c) != nil || c.Name != "A" {
		t.Error("not opened")
	}
	if open(key, "answer", box, &c) == nil {
		t.Error("taken for another kind")
	}
	box[len(box)-1] ^= 1
	if open(key, "ask", box, &c) == nil {
		t.Error("changed and accepted")
	}
}

// A section this version does not accept is left out, the rest is taken.
func TestBadSection(t *testing.T) {
	_, b := pair(t)
	b.mu.Lock()
	err := b.merge(map[string]part{
		"openhab": {Rev: 99, By: "z", Data: []byte(`{"url":"ftp://x","token":"t"}`)},
		"notify":  {Rev: 99, By: "z", Data: []byte(`"Gut"`)},
	})
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if c := b.store.Get(); c.Notify.Item != "Gut" || c.OpenHAB.URL != "http://oh:8080" {
		t.Errorf("%q %q", c.Notify.Item, c.OpenHAB.URL)
	}
}

// Every section comes back as it was sent.
func TestSectionsRoundTrip(t *testing.T) {
	a := newUnit(t, "A", confA).store.Get()
	for _, s := range sections {
		var c config.Config
		if err := s.apply(&c, s.data(a)); err != nil {
			t.Errorf("%s: %v", s.name, err)
		}
		if string(s.data(c)) != string(s.data(a)) {
			t.Errorf("%s:\n%s\n%s", s.name, s.data(a), s.data(c))
		}
		if err := s.apply(&c, s.data(config.Config{})); err != nil || string(s.data(c)) != string(s.data(config.Config{})) {
			t.Errorf("%s is not emptied: %s %v", s.name, s.data(c), err)
		}
	}
}
