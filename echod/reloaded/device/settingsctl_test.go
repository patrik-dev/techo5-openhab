package device

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

// savedLog records the configurations a store saved.
type savedLog struct {
	mu    sync.Mutex
	saved []config.Config
}

func (s *savedLog) save(_ string, c config.Config) error {
	s.mu.Lock()
	s.saved = append(s.saved, c)
	s.mu.Unlock()
	return nil
}

func (s *savedLog) all() []config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]config.Config(nil), s.saved...)
}

// testStore is a store on a synthetic configuration (no secrets of the house) that saves into log.
func testStore(t *testing.T) (*settings.Store, *savedLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"panel":{"tiles":[{"item":"A"}]}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	log := &savedLog{}
	return settings.New(path, c, log.save), log
}

// handTimers is an AfterFunc whose timers fire by hand.
type handTimers struct {
	mu      sync.Mutex
	pending []*handTimer
}

type handTimer struct {
	d       time.Duration
	f       func()
	stopped bool
}

func (h *handTimers) after(d time.Duration, f func()) func() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := &handTimer{d: d, f: f}
	h.pending = append(h.pending, t)
	return func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		was := !t.stopped
		t.stopped = true
		return was
	}
}

// fire runs the timers not stopped and returns their durations.
func (h *handTimers) fire() []time.Duration {
	h.mu.Lock()
	ts := h.pending
	h.pending = nil
	h.mu.Unlock()
	var ds []time.Duration
	for _, t := range ts {
		if !t.stopped {
			t.stopped = true
			ds = append(ds, t.d)
			t.f()
		}
	}
	return ds
}

// levelMC is a MusicControl that only keeps a volume.
type levelMC struct {
	mu    sync.Mutex
	level int
}

func (m *levelMC) Pause(context.Context) error  { return nil }
func (m *levelMC) Resume(context.Context) error { return nil }
func (m *levelMC) Next(context.Context) error   { return nil }
func (m *levelMC) Stop(context.Context) error   { return nil }
func (m *levelMC) Now() (music.Track, bool)     { return music.Track{}, false }
func (m *levelMC) Volume(level, delta *int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if level != nil {
		m.level = *level
	}
	return m.level
}

func TestBrightnessMapsAndDebounces(t *testing.T) {
	st, log := testStore(t)
	ht := &handTimers{}
	c := newSettingsCtl(st, &levelMC{}, api.NewLoginCodes(time.Now), func() string { return "" })
	c.after = ht.after
	var previews []config.Display
	c.preview = func(d config.Display) { previews = append(previews, d) }
	m := c.model()

	if got := m.Brightness(); got != 6 { // 160 of 255
		t.Fatalf("brightness from 160 = %d, want 6", got)
	}
	m.SetBrightness(3)
	m.SetBrightness(9)
	m.SetBrightness(7)
	if n := len(log.all()); n != 0 {
		t.Fatalf("%d saves before the 2 s", n)
	}
	if got := m.Brightness(); got != 7 {
		t.Errorf("brightness while unsaved = %d, want 7", got)
	}
	if len(previews) != 3 || previews[2] != (config.Display{Brightness: 179, IdleBrightness: 44}) {
		t.Errorf("previews %v", previews)
	}
	if ds := ht.fire(); len(ds) != 1 || ds[0] != 2*time.Second {
		t.Fatalf("timers fired %v, want one of 2 s", ds)
	}
	saved := log.all()
	if len(saved) != 1 {
		t.Fatalf("%d saves, want 1", len(saved))
	}
	if d := saved[0].Display; d.Brightness != 179 || d.IdleBrightness != 44 {
		t.Errorf("saved display %+v, want brightness 179 (round(255·7/10)), idle 44", d)
	}
	if got := m.Brightness(); got != 7 {
		t.Errorf("brightness after saving = %d", got)
	}
	// Low levels keep the idle brightness at 4 at least; 10 is full.
	for n, want := range map[int]config.Display{1: {Brightness: 26, IdleBrightness: 6}, 10: {Brightness: 255, IdleBrightness: 63}} {
		if got := displayLevels(n); got != want {
			t.Errorf("displayLevels(%d) = %+v, want %+v", n, got, want)
		}
	}
	if got := displayLevels(0); got.IdleBrightness < 4 || got.Brightness != 26 {
		t.Errorf("displayLevels(0) = %+v, want clamped to 1", got)
	}
	if got := brightnessLevel(4); got != 1 {
		t.Errorf("brightnessLevel(4) = %d, want 1", got)
	}

	// A change saved on the page meanwhile is kept: only the display levels are written.
	if _, err := st.Update(func(c *config.Config) error { c.Music.Volume = 8; c.Night.From = "22:30"; return nil }); err != nil {
		t.Fatal(err)
	}
	m.SetBrightness(2)
	ht.fire()
	cur := st.Get()
	if cur.Music.Volume != 8 || cur.Night.From != "22:30" || cur.Display.Brightness != 51 {
		t.Errorf("after the sheet's save: volume %d, night from %s, brightness %d", cur.Music.Volume, cur.Night.From, cur.Display.Brightness)
	}
	// Close writes a level not saved yet.
	m.SetBrightness(5)
	c.Close()
	if got := st.Get().Display.Brightness; got != 128 {
		t.Errorf("brightness after Close = %d, want 128", got)
	}
	if ds := ht.fire(); len(ds) != 0 {
		t.Errorf("timer still ran after Close: %v", ds)
	}
}

func TestNightToggleWritesConfig(t *testing.T) {
	st, log := testStore(t)
	c := newSettingsCtl(st, &levelMC{}, api.NewLoginCodes(time.Now), func() string { return "" })
	m := c.model()
	on, from, to := m.Night()
	if !on || from != "23:00" || to != "07:00" {
		t.Fatalf("night %v %s %s", on, from, to)
	}
	sub := st.Subscribe()
	m.SetNight(false)
	saved := log.all()
	if len(saved) != 1 || saved[0].Night.Enabled {
		t.Fatalf("saved %d, night enabled %v", len(saved), len(saved) == 1 && saved[0].Night.Enabled)
	}
	select {
	case got := <-sub:
		if got.Night.Enabled {
			t.Error("subscribers heard night on")
		}
	default:
		t.Error("subscribers not told")
	}
	if on, _, _ := m.Night(); on {
		t.Error("Night() still on")
	}
	m.SetNight(true)
	if !st.Get().Night.Enabled {
		t.Error("night not switched on again")
	}
}

// The sheet's save goes through UpdateIf: a save that finds the configuration changed since it read
// the revision reads it again and applies only its own field.
func TestSheetSaveRetriesStale(t *testing.T) {
	st, _ := testStore(t)
	c := newSettingsCtl(st, &levelMC{}, api.NewLoginCodes(time.Now), func() string { return "" })
	c.write("test", func(cfg *config.Config) { cfg.Night.Enabled = false })
	if st.Get().Night.Enabled {
		t.Fatal("not saved")
	}
	// Another writer saves between reading the revision and the save (the hook runs there).
	calls := 0
	c.beforeSave = func() {
		calls++
		if calls == 1 {
			if _, err := st.Update(func(cfg *config.Config) error { cfg.Music.Volume = 9; return nil }); err != nil {
				t.Error(err)
			}
		}
	}
	c.write("test", func(cfg *config.Config) { cfg.Night.Enabled = true })
	cur := st.Get()
	if calls != 2 || !cur.Night.Enabled || cur.Music.Volume != 9 {
		t.Errorf("tries %d, night %v, volume %d (the other change must stay)", calls, cur.Night.Enabled, cur.Music.Volume)
	}
}

// A configuration file replaced from outside is not retried over: one try, nothing saved, and the
// store asks for the restart that loads the new file.
func TestSheetSaveStopsOnOutsideChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"panel":{"tiles":[{"item":"A"}]}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	st := settings.New(path, cfg, config.Save)
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil { // the deploy's new file
		t.Fatal(err)
	}
	c := newSettingsCtl(st, &levelMC{}, api.NewLoginCodes(time.Now), func() string { return "" })
	calls := 0
	c.beforeSave = func() { calls++ }
	c.write("test", func(cfg *config.Config) { cfg.Night.Enabled = false })
	if calls != 1 {
		t.Errorf("tries %d, want 1", calls)
	}
	if b, _ := os.ReadFile(path); string(b) != body+"\n" {
		t.Error("the new file was overwritten")
	}
	select {
	case <-st.RestartRequested():
	default:
		t.Error("no restart requested")
	}
}

func TestVolumeOnlyAtRuntime(t *testing.T) {
	st, log := testStore(t)
	mc := &levelMC{level: 4}
	m := newSettingsCtl(st, mc, api.NewLoginCodes(time.Now), func() string { return "" }).model()
	m.SetVolume(7)
	if mc.level != 7 || m.Volume() != 7 {
		t.Errorf("volume %d / %d", mc.level, m.Volume())
	}
	if n := len(log.all()); n != 0 {
		t.Errorf("%d saves for a volume change", n)
	}
}

func TestLoginCodeIssuedEachCall(t *testing.T) {
	st, _ := testStore(t)
	codes := api.NewLoginCodes(time.Now)
	m := newSettingsCtl(st, &levelMC{}, codes, func() string { return "" }).model()
	a, until := m.LoginCode()
	if len(a) != 6 || time.Until(until) < 4*time.Minute {
		t.Fatalf("code %d digits, until in %v", len(a), time.Until(until))
	}
	b, _ := m.LoginCode()
	if codes.Check(a) && a != b {
		t.Error("the first code still valid after a second was issued")
	}
	if !codes.Check(b) {
		t.Error("the shown code does not log in")
	}
}

func TestWebURLPrefersWlan0(t *testing.T) {
	ip := net.ParseIP
	eth := netIface{name: "eth0", up: true, addrs: []net.IP{ip("192.0.2.3")}}
	lo := netIface{name: "lo", up: true, loopback: true, addrs: []net.IP{ip("127.0.0.1")}}
	wlan := netIface{name: "wlan0", up: true, addrs: []net.IP{ip("fe80::1"), ip("198.51.100.7"), ip("198.51.100.8")}}
	down := netIface{name: "usb0", addrs: []net.IP{ip("203.0.113.5")}}
	link := netIface{name: "p2p0", up: true, addrs: []net.IP{ip("169.254.3.4")}}
	cases := []struct {
		name   string
		ifs    []netIface
		listen string
		want   string
	}{
		{"wlan0 first", []netIface{lo, eth, wlan}, ":8181", "http://198.51.100.7:8181/"},
		{"other port", []netIface{wlan}, "0.0.0.0:9000", "http://198.51.100.7:9000/"},
		{"no wlan0", []netIface{lo, down, link, eth}, ":8181", "http://192.0.2.3:8181/"},
		{"only loopback", []netIface{lo, down, link}, ":8181", ""},
		{"none", nil, ":8181", ""},
		{"listen on one address", []netIface{eth, wlan}, "192.0.2.3:8181", "http://192.0.2.3:8181/"},
		{"wlan0 without IPv4", []netIface{{name: "wlan0", up: true, addrs: []net.IP{ip("fe80::1")}}, eth}, ":8181", "http://192.0.2.3:8181/"},
	}
	for _, c := range cases {
		if got := webURLFrom(c.ifs, c.listen); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// writeConfig hands back why it did not save: f's own error at once, a changed file after one try,
// a configuration that kept changing after the last try.
func TestWriteConfigReturnsError(t *testing.T) {
	st, _ := testStore(t)
	mine := errors.New("mine")
	tries := 0
	if err := writeConfig(st, "t", func(*config.Config) error { return mine }, func() { tries++ }); !errors.Is(err, mine) || tries != 1 {
		t.Errorf("f's error: %v after %d tries", err, tries)
	}
	tries = 0
	err := writeConfig(st, "t", func(c *config.Config) error { c.Night.Enabled = true; return nil }, func() {
		tries++
		if _, err := st.Update(func(c *config.Config) error { c.Music.Volume = 3 + tries; return nil }); err != nil {
			t.Error(err)
		}
	})
	if !errors.Is(err, settings.ErrStale) || tries != sheetSaveTries {
		t.Errorf("kept changing: %v after %d tries", err, tries)
	}
	if err := writeConfig(st, "t", func(c *config.Config) error { c.Night.Enabled = true; return nil }, nil); err != nil || !st.Get().Night.Enabled {
		t.Errorf("plain save: %v", err)
	}
}
