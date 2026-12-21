package device

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

var (
	stA = config.RadioStation{Name: "Sender A", URL: "https://a.invalid/live", Logo: "https://a.invalid/l.png"}
	stB = config.RadioStation{Name: "Sender B", URL: "https://b.invalid/live"}
	stC = config.RadioStation{Name: "Sender C", URL: "https://c.invalid/live.m3u8"}
)

// fileStore is a store on a temporary configuration file saved with config.Save, holding favs.
func fileStore(t *testing.T, favs ...config.RadioStation) (*settings.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://openhab.local:8080","token":"t"},"panel":{"tiles":[{"item":"A"}]}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	st := settings.New(path, cfg, config.Save)
	if len(favs) > 0 {
		if _, err := st.Update(func(c *config.Config) error { c.Radio.Favorites = favs; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return st, path
}

func favURLs(st *settings.Store) []string {
	var out []string
	for _, f := range st.Get().Radio.Favorites {
		out = append(out, f.URL)
	}
	return out
}

// radioEnv is a radioCtl on a file store, a player that plays silence and a recent store in a temp dir.
func radioEnv(t *testing.T, favs ...config.RadioStation) (*radioCtl, *settings.Store, *musicCtl, *music.Player) {
	t.Helper()
	st, _ := fileStore(t, favs...)
	p := music.NewPlayer(nullOut{}, 4, -15)
	t.Cleanup(p.Close)
	mc := newMusicCtl(p, func() []config.RadioStation { return st.Get().Radio.Favorites },
		&fakeRecv{state: airplay.State{Enabled: true}}, nil, nil)
	mc.newRadio = func(s radio.Station) music.Source { return &idleSource{kind: "radio", name: s.Name, title: "T"} }
	recent := radio.OpenRecent(filepath.Join(t.TempDir(), "radio-recent.json"))
	rc := newRadioCtl(st, mc, recent, nil)
	return rc, st, mc, p
}

func noRestart(t *testing.T, st *settings.Store) {
	t.Helper()
	select {
	case <-st.RestartRequested():
		t.Error("a favorite change asked for a restart")
	default:
	}
}

func TestRadioSaveAppendsReplacesRemoves(t *testing.T) {
	rc, st, _, _ := radioEnv(t)
	steps := []struct {
		do   func() error
		want []string
	}{
		{func() error { return rc.save(0, "", stA) }, []string{stA.URL}},
		{func() error { return rc.save(5, "", stB) }, []string{stA.URL, stB.URL}},
		{func() error { return rc.save(0, stA.URL, stC) }, []string{stC.URL, stB.URL}},
		{func() error { return rc.remove(1, stB.URL) }, []string{stC.URL}},
	}
	for i, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := favURLs(st); !reflect.DeepEqual(got, s.want) {
			t.Fatalf("step %d: %v, want %v", i, got, s.want)
		}
	}
	// The model shows the saved list without waiting for Run.
	if f := rc.model(nil).Favorites(); len(f) != 1 || f[0].URL != stC.URL {
		t.Errorf("model favorites %v", f)
	}
	noRestart(t, st)
}

func TestRadioSaveTrimsAndCutsName(t *testing.T) {
	rc, st, _, _ := radioEnv(t)
	long := strings.Repeat("ä", 150)
	if err := rc.save(0, "", config.RadioStation{Name: "  " + long + " ", URL: " " + stA.URL + " ", Logo: " " + stA.Logo}); err != nil {
		t.Fatal(err)
	}
	f := st.Get().Radio.Favorites[0]
	if f.URL != stA.URL || f.Logo != stA.Logo || len([]rune(f.Name)) != 100 {
		t.Errorf("saved %q %q, name %d runes", f.URL, f.Logo, len([]rune(f.Name)))
	}
}

func TestRadioSaveRefusesChangedSlot(t *testing.T) {
	rc, st, _, _ := radioEnv(t, stA)
	before := st.Get().Radio.Favorites
	if err := rc.save(0, "https://alt.invalid/s", stC); !errors.Is(err, display.ErrRadioChanged) {
		t.Errorf("save: %v", err)
	}
	if err := rc.remove(0, "https://alt.invalid/s"); !errors.Is(err, display.ErrRadioChanged) {
		t.Errorf("remove: %v", err)
	}
	// A slot past the end no longer holds what it held.
	if err := rc.remove(3, stA.URL); !errors.Is(err, display.ErrRadioChanged) {
		t.Errorf("remove past the end: %v", err)
	}
	if err := rc.save(4, stB.URL, stC); !errors.Is(err, display.ErrRadioChanged) {
		t.Errorf("save past the end with was: %v", err)
	}
	// An empty button drawn at 0 is no longer empty.
	if err := rc.save(0, "", stC); !errors.Is(err, display.ErrRadioChanged) {
		t.Errorf("save on a slot filled meanwhile: %v", err)
	}
	if got := st.Get().Radio.Favorites; !reflect.DeepEqual(got, before) {
		t.Errorf("changed to %v", got)
	}
}

func TestRadioSaveRefusesDuplicate(t *testing.T) {
	rc, st, _, _ := radioEnv(t, stA)
	dup := config.RadioStation{Name: "Anders", URL: " " + stA.URL}
	if err := rc.save(1, "", dup); !errors.Is(err, display.ErrRadioDuplicate) {
		t.Fatalf("%v", err)
	}
	if got := favURLs(st); len(got) != 1 {
		t.Errorf("%v", got)
	}
	// Replacing a button by the station it holds already is a rename, not a duplicate.
	if err := rc.save(0, stA.URL, config.RadioStation{Name: "A neu", URL: stA.URL}); err != nil {
		t.Errorf("rename: %v", err)
	}
}

// A save from the Show reads the revision, then the page saves (beforeSave), then the Show's save is
// stale: it is tried again on top of the page's change, and the checks run on the new state.
func TestShowSaveRetriesOverPageChange(t *testing.T) {
	rc, st, _, _ := radioEnv(t, stA)
	calls := 0
	rc.beforeSave = func() {
		calls++
		if calls == 1 {
			rev := st.Revision()
			if _, _, err := st.UpdateIf(rev, func(c *config.Config) error { c.Music.Volume = 9; return nil }); err != nil {
				t.Error(err)
			}
		}
	}
	if err := rc.save(1, "", stB); err != nil {
		t.Fatal(err)
	}
	if cur := st.Get(); calls != 2 || cur.Music.Volume != 9 || len(cur.Radio.Favorites) != 2 {
		t.Errorf("tries %d, volume %d, favorites %v", calls, cur.Music.Volume, cur.Radio.Favorites)
	}

	// The page replaces button 1 meanwhile: the Show's replace of what it drew there is refused.
	calls = 0
	rc.beforeSave = func() {
		calls++
		if calls == 1 {
			rev := st.Revision()
			if _, _, err := st.UpdateIf(rev, func(c *config.Config) error { c.Radio.Favorites[0] = stC; return nil }); err != nil {
				t.Error(err)
			}
		}
	}
	if err := rc.save(0, stA.URL, config.RadioStation{Name: "D", URL: "https://d.invalid/x"}); !errors.Is(err, display.ErrRadioChanged) {
		t.Fatalf("%v", err)
	}
	if got := favURLs(st); !reflect.DeepEqual(got, []string{stC.URL, stB.URL}) {
		t.Errorf("the page's change was lost: %v", got)
	}
	noRestart(t, st)
}

// The page saving with the revision it read before the Show saved gets ErrStale; the favorite stays.
func TestStalePageAfterShowSave(t *testing.T) {
	rc, st, _, _ := radioEnv(t)
	rev := st.Revision()
	if err := rc.save(0, "", stA); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpdateIf(rev, func(c *config.Config) error { c.Radio.Favorites = nil; return nil }); !errors.Is(err, settings.ErrStale) {
		t.Fatalf("%v", err)
	}
	if got := favURLs(st); len(got) != 1 || got[0] != stA.URL {
		t.Errorf("%v", got)
	}
}

func TestRadioModelPlaying(t *testing.T) {
	rc, _, mc, p := radioEnv(t)
	m := rc.model(nil)
	if _, _, ok := m.Playing(); ok {
		t.Fatal("playing with nothing started")
	}
	x := radio.Station{Name: "X", URL: "https://x.invalid/live", Logo: "https://x.invalid/l.png"}
	if _, err := mc.PlayStation(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "title", func() bool { tr, _ := p.Now(); return tr.Title == "T" })
	st, title, ok := m.Playing()
	if !ok || title != "T" || st != (config.RadioStation{Name: "X", URL: x.URL, Logo: x.Logo}) {
		t.Fatalf("%+v %q %v", st, title, ok)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := m.Playing(); ok {
		t.Error("playing after stop")
	}
	if _, err := mc.PlayStation(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(context.Background(), &idleSource{kind: airplay.Kind, name: "X"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "airplay", func() bool { tr, _ := p.Now(); return tr.Source == airplay.Kind })
	if _, _, ok := m.Playing(); ok {
		t.Error("AirPlay counted as the station")
	}
}

// Play from the view: a favorite is played as one, another station not; a slow start is no error.
func TestRadioModelPlay(t *testing.T) {
	rc, _, mc, _ := radioEnv(t, stA)
	var got []radio.Station
	mc.newRadio = func(s radio.Station) music.Source {
		got = append(got, s)
		return &idleSource{kind: "radio", name: s.Name, delay: time.Hour}
	}
	mc.startWait = 20 * time.Millisecond
	m := rc.model(nil)
	if err := m.Play(context.Background(), config.RadioStation{Name: stA.Name, URL: " " + stA.URL, Logo: stA.Logo}); err != nil {
		t.Fatalf("slow start: %v", err)
	}
	if err := m.Play(context.Background(), stC); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Favorite || got[0].URL != stA.URL || got[1].Favorite || !got[1].HLS || got[1].URL != stC.URL {
		t.Errorf("%+v", got)
	}
	if v := m.Step(1); v != mc.Volume(nil, nil) {
		t.Errorf("step %d", v)
	}
}

func TestRecordMarksFavorite(t *testing.T) {
	rc, _, _, _ := radioEnv(t, stA)
	rc.record(radio.Station{Name: stB.Name, URL: stB.URL})
	rc.record(radio.Station{Name: stA.Name, URL: stA.URL, Logo: stA.Logo}) // Favorite flag not set: the list decides
	for _, s := range rc.recent.List() {
		if s.URL == stA.URL {
			t.Error("a favorite in the stations heard last")
		}
	}
	if last, ok := rc.recent.Last(); !ok || last.URL != stA.URL {
		t.Errorf("last %+v %v", last, ok)
	}
	m := rc.model(nil)
	if last, ok := m.Last(); !ok || last.URL != stA.URL || last.Logo != stA.Logo {
		t.Errorf("model last %+v %v", last, ok)
	}
	if r := m.Recent(); len(r) != 1 || r[0].URL != stB.URL {
		t.Errorf("model recent %v", r)
	}
}

// Run passes changes of favorites, stations heard last and logos on to the view.
func TestRadioRunSignals(t *testing.T) {
	rc, st, _, _ := radioEnv(t)
	m := rc.model(nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = rc.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	drain := func() {
		select {
		case <-m.Changed:
		default:
		}
	}
	drain()
	// The page saves a favorite.
	if _, err := st.Update(func(c *config.Config) error { c.Radio.Favorites = []config.RadioStation{stB}; return nil }); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "favorites from the page", func() bool { f := m.Favorites(); return len(f) == 1 && f[0].URL == stB.URL })
	select {
	case <-m.Changed:
	case <-time.After(2 * time.Second):
		t.Fatal("no change signalled")
	}
}

// The accessors the view calls while drawing never wait: not for a save of the configuration in
// progress (the store's lock is held across the disk write), nor for a logo not in memory yet.
func TestRadioAccessorsDoNotBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://openhab.local:8080","token":"t"},"panel":{"tiles":[{"item":"A"}]}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	inSave, release := make(chan struct{}), make(chan struct{})
	st := settings.New(path, cfg, func(p string, c config.Config) error {
		close(inSave)
		<-release
		return config.Save(p, c)
	})
	p := music.NewPlayer(nullOut{}, 4, -15)
	defer p.Close()
	mc := newMusicCtl(p, noFavs, nil, nil, nil)
	rc := newRadioCtl(st, mc, radio.OpenRecent(filepath.Join(t.TempDir(), "r.json")), nil)
	// A lookup in the logo cache that takes long (its file on a slow disk).
	stuck := make(chan struct{})
	defer close(stuck)
	rc.getLogo = func(string) (image.Image, bool) { <-stuck; return nil, false }
	m := rc.model(nil)
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		_, _ = st.Update(func(c *config.Config) error { c.Radio.Favorites = []config.RadioStation{stA}; return nil })
	}()
	<-inSave // the store's lock is held now
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Favorites()
		m.Recent()
		m.Last()
		m.Playing()
		if _, ok := m.Logo("https://logo.invalid/l.png"); ok {
			t.Error("a logo out of nowhere")
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("an accessor waited for the store")
	}
	close(release)
	<-saved
	<-done
}

// A logo the cache has is handed out from memory once a lookup in the background found it.
func TestRadioLogoFromCache(t *testing.T) {
	st, _ := fileStore(t)
	p := music.NewPlayer(nullOut{}, 4, -15)
	defer p.Close()
	rc := newRadioCtl(st, newMusicCtl(p, noFavs, nil, nil, nil), radio.OpenRecent(filepath.Join(t.TempDir(), "r.json")), nil)
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	asked := 0
	rc.getLogo = func(u string) (image.Image, bool) { asked++; return img, u == "https://l.invalid/a.png" }
	m := rc.model(nil)
	if _, ok := m.Logo("https://l.invalid/a.png"); ok {
		t.Fatal("answered before the lookup")
	}
	waitUntil(t, "logo", func() bool { got, ok := m.Logo("https://l.invalid/a.png"); return ok && got == img })
	// Without logos at all there are none.
	rc2 := newRadioCtl(st, newMusicCtl(p, noFavs, nil, nil, nil), radio.OpenRecent(filepath.Join(t.TempDir(), "r2.json")), nil)
	time.Sleep(20 * time.Millisecond)
	if _, ok := rc2.model(nil).Logo("https://l.invalid/a.png"); ok {
		t.Error("a logo without logos")
	}
}

// A command from the view keeps the player held down while the view is open, not after it closed.
func TestRadioCommandsRenewHold(t *testing.T) {
	rc, _, _, _ := radioEnv(t)
	var calls []bool
	m := rc.model(func(open bool) { calls = append(calls, open) })
	m.OnOpen(true)
	m.Step(1)
	m.OnOpen(false)
	m.Step(1)
	if !reflect.DeepEqual(calls, []bool{true, true, false}) {
		t.Errorf("%v", calls)
	}
}

// A station left for another one, or stopped, before it started is no error (no "Sender nicht
// gestartet" for a station the owner tapped past); a station that fails to start still is.
func TestRadioModelPlayReplacedIsNoError(t *testing.T) {
	rc, _, mc, p := radioEnv(t, stA)
	mc.startWait = 5 * time.Second
	mc.newRadio = func(s radio.Station) music.Source {
		if s.URL == stB.URL {
			return &idleSource{kind: "radio", name: s.Name, delay: time.Millisecond}
		}
		return &idleSource{kind: "radio", name: s.Name, delay: time.Hour} // A: still silent
	}
	m := rc.model(nil)
	for _, next := range []func() error{
		func() error { return m.Play(context.Background(), stB) },
		func() error { return m.Stop(context.Background()) },
	} {
		res := make(chan error, 1)
		go func() { res <- m.Play(context.Background(), stA) }()
		waitUntil(t, "A starting", func() bool { tr, _ := p.Now(); return tr.Station == stA.Name })
		if err := next(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-res:
			if err != nil {
				t.Errorf("A left before it started: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("A's start did not return")
		}
	}

	mc.newRadio = func(s radio.Station) music.Source {
		return &idleSource{kind: "radio", name: s.Name, delay: time.Millisecond, err: errors.New("stream gone")}
	}
	if err := m.Play(context.Background(), stB); !errors.Is(err, radio.ErrUnreachable) {
		t.Errorf("a failed start: %v", err)
	}
}

// Opening the view marks the logos it shows (favorites, stations heard last, the one playing) as used,
// though the view draws them from memory: page searches cannot trim their files.
func TestRadioOpenTouchesLogos(t *testing.T) {
	fav := stA
	rc, _, _, _ := radioEnv(t, fav)
	heard := radio.Station{Name: "Sender D", URL: "https://d.invalid/live", Logo: "https://d.invalid/l.png"}
	rc.record(heard)
	touched := make(chan string, 8)
	rc.touchLogo = func(u string) { touched <- u }
	m := rc.model(nil)
	m.OnOpen(true)
	got := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case u := <-touched:
			got[u] = true
		case <-deadline:
			t.Fatalf("touched %v", got)
		}
	}
	if !got[fav.Logo] || !got[heard.Logo] {
		t.Errorf("touched %v", got)
	}
	m.OnOpen(false)
	select {
	case u := <-touched:
		t.Errorf("closing touched %q", u)
	case <-time.After(50 * time.Millisecond):
	}
}
