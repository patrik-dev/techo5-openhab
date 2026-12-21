package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// fullCfg is a synthetic configuration with every section filled (no real data).
const fullCfg = `{"gemini":{"api_key":"GEMINI-SECRET-XYZ"},
"openhab":{"url":"http://oh:8080","token":"OH-SECRET-XYZ","voice_items":["A","B"]},
"api":{"token":"` + tok48 + `"},
"announce":{"phrases":["Hallo"]},
"cameras":{"haustuer":{"host":"cam","user":"u","password":"CAM-SECRET-XYZ"}},
"radio":{"favorites":[{"name":"Sender","url":"https://stream.example/a"}]},
"spotify":{"client_id":"cid","refresh_` + `token":"SPOTIFY-REFRESH-XYZ"},
"airplay":{"enabled":true,"name":"Wohnzimmer","mode":"classic"},
"music_assistant":{"url":"http://musicassistant.local:8095","token":"MA-SECRET-XYZ","player":"Show"},
"panel":{"tiles":[{"item":"A"},{"item":"B"}],"power":[{"item":"P"}],"weather":{"latitude":1.5,"longitude":2.5}},
"night":{"from":"22:30"}}`

func loadFull(t *testing.T) Config {
	t.Helper()
	c, err := Load(writeCfg(t, fullCfg))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// failingFile writes part of what it is given, then fails.
type failingFile struct {
	*os.File
}

func (f failingFile) Write(b []byte) (int, error) {
	n, _ := f.File.Write(b[:len(b)/2])
	return n, errors.New("disk full")
}

func TestSaveAtomic(t *testing.T) {
	c := loadFull(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	old := []byte(`{"old":true}`)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}

	defer func(f func(string, string) (tempFile, error)) { createTemp = f }(createTemp)
	createTemp = func(dir, pattern string) (tempFile, error) {
		f, err := os.CreateTemp(dir, pattern)
		if err != nil {
			return nil, err
		}
		return failingFile{f}, nil
	}
	if err := Save(path, c); err == nil {
		t.Fatal("Save with a failing write: want error")
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, old) {
		t.Errorf("target changed after a failed save: %q", b)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("temporary file left behind: %d entries", len(ents))
	}

	createTemp = defaultCreateTemp
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", st.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("after save: %d entries in the folder", len(ents))
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, c) {
		t.Errorf("Load after Save differs:\n got %+v\nwant %+v", got, c)
	}
}

func TestSaveDropsQuiet(t *testing.T) {
	c := valid()
	c.Announce.QuietFrom, c.Announce.QuietTo = "22:00", "07:00"
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if c.Announce.QuietFrom != "22:00" {
		t.Error("Save changed the caller's config")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("22:00")) {
		t.Errorf("quiet time written: %s", b)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Announce.QuietFrom != "" || got.Announce.QuietTo != "" || got.Night.From != "23:00" {
		t.Errorf("reloaded announce %+v night %+v", got.Announce, got.Night)
	}
}

func TestCloneDeep(t *testing.T) {
	c := loadFull(t)
	d := c.Clone()
	if !reflect.DeepEqual(c, d) {
		t.Fatal("clone differs")
	}
	d.OpenHAB.VoiceItems[0] = "X"
	d.Announce.Phrases[0] = "X"
	d.Radio.Favorites[0].Name = "X"
	d.Panel.Tiles[0].Item = "X"
	d.Panel.Power[0].Item = "X"
	*d.Panel.Weather.Latitude = 9
	cam := d.Cameras["haustuer"]
	cam.Password = "X"
	d.Cameras["haustuer"] = cam
	d.Cameras["neu"] = Camera{Host: "x"}
	if c.OpenHAB.VoiceItems[0] != "A" || c.Announce.Phrases[0] != "Hallo" || c.Radio.Favorites[0].Name != "Sender" ||
		c.Panel.Tiles[0].Item != "A" || c.Panel.Power[0].Item != "P" || *c.Panel.Weather.Latitude != 1.5 ||
		c.Cameras["haustuer"].Password != "CAM-SECRET-XYZ" || len(c.Cameras) != 1 {
		t.Errorf("changing the clone changed the original: %+v", c)
	}
	var zero Config
	if z := zero.Clone(); !reflect.DeepEqual(z, zero) {
		t.Errorf("clone of the zero config = %+v", z)
	}
}

func TestLiveOnly(t *testing.T) {
	c := loadFull(t)
	n := c.Clone()
	n.Display.Brightness = 200
	if live, restart := LiveOnly(c, n); !live || len(restart) != 0 {
		t.Errorf("display.brightness: live %v restart %v", live, restart)
	}
	n = c.Clone()
	n.Night.Brightness, n.Music.Volume = 3, 9
	if live, restart := LiveOnly(c, n); !live || len(restart) != 0 {
		t.Errorf("night + music.volume: live %v restart %v", live, restart)
	}
	n = c.Clone()
	n.Panel.Columns = 5
	if live, restart := LiveOnly(c, n); live || !reflect.DeepEqual(restart, []string{"panel"}) {
		t.Errorf("panel.columns: live %v restart %v", live, restart)
	}
	n = c.Clone()
	n.Music.DuckVolume, n.Web.Enabled, n.Display.Brightness = 2, false, 1
	if live, restart := LiveOnly(c, n); live || !reflect.DeepEqual(restart, []string{"music", "web"}) {
		t.Errorf("music.duck_volume + web: live %v restart %v", live, restart)
	}
	// An empty list and none are the same.
	n = c.Clone()
	n.Announce.Phrases = nil
	o := c.Clone()
	o.Announce.Phrases = []string{}
	if live, restart := LiveOnly(o, n); !live || len(restart) != 0 {
		t.Errorf("nil vs empty: live %v restart %v", live, restart)
	}
	if live, restart := LiveOnly(c, c.Clone()); !live || len(restart) != 0 {
		t.Errorf("no change: live %v restart %v", live, restart)
	}
}

func TestLiveOnlyMARestarts(t *testing.T) {
	c := loadFull(t)
	n := c.Clone()
	n.AirPlay.Name = "Küche"
	if live, restart := LiveOnly(c, n); live || !reflect.DeepEqual(restart, []string{"airplay"}) {
		t.Errorf("airplay: live %v restart %v", live, restart)
	}
	n = c.Clone()
	n.MusicAssistant.Token = "OTHER"
	if live, restart := LiveOnly(c, n); live || !reflect.DeepEqual(restart, []string{"music_assistant"}) {
		t.Errorf("music_assistant: live %v restart %v", live, restart)
	}
}

func TestSaveKeepsMASections(t *testing.T) {
	c := loadFull(t)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"airplay"`, `"music_assistant"`, `"Wohnzimmer"`, `"classic"`, `"player": "Show"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("saved file lacks %s", want)
		}
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.AirPlay != c.AirPlay || got.MusicAssistant != c.MusicAssistant {
		t.Errorf("round trip: %+v / %+v", got.AirPlay, got.MusicAssistant)
	}
}

// fullCfg still has an old spotify section, with a refresh token: Save writes none of it.
func TestSaveDropsSpotify(t *testing.T) {
	c := loadFull(t)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bytes.ToLower(b), []byte("spotify")) || bytes.Contains(b, []byte("SPOTIFY-REFRESH-XYZ")) {
		t.Errorf("the old section was written: %s", b)
	}
}

// A change of the radio favorites takes effect without a restart (P8-R1).
func TestLiveOnlyRadio(t *testing.T) {
	c := loadFull(t)
	n := c.Clone()
	n.Radio.Favorites = append(n.Radio.Favorites, RadioStation{Name: "SWR3", URL: "https://swr3.invalid/s", Logo: "https://swr3.invalid/l.png"})
	if live, restart := LiveOnly(c, n); !live || len(restart) != 0 {
		t.Errorf("radio.favorites: live %v restart %v", live, restart)
	}
}

func TestLiveOnlyTimeTree(t *testing.T) {
	c := loadFull(t)
	n := c.Clone()
	n.TimeTree = TimeTree{Enabled: true, Email: "x@example.invalid", Password: "pw"}
	if live, restart := LiveOnly(c, n); !live || len(restart) != 0 {
		t.Errorf("timetree: live %v restart %v", live, restart)
	}
}
