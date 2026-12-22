package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadFillsDefaults(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Gemini.Model != "gemini-3.5-flash-lite" {
		t.Errorf("Model = %q", c.Gemini.Model)
	}
	if c.Gemini.TTSModel != "gemini-3.8-flash-lite-tts" || c.Gemini.TTSFallback != "gemini-3.8-flash-tts" || c.Gemini.TTSVoice != "Kore" {
		t.Errorf("TTS = %q/%q/%q", c.Gemini.TTSModel, c.Gemini.TTSFallback, c.Gemini.TTSVoice)
	}
	if c.Wake.Model != "alexa" || c.Wake.Cutoff != 0 {
		t.Errorf("Wake = %+v", c.Wake)
	}
	if c.Voice.MaxListen.Duration != 6*time.Second {
		t.Errorf("MaxListen = %v", c.Voice.MaxListen)
	}
	if c.Voice.FollowUp.Duration != 6*time.Second || c.Voice.Timeout.Duration != 10*time.Second {
		t.Errorf("Voice = %+v", c.Voice)
	}
	if len(c.OpenHAB.VoiceItems) != 0 {
		t.Errorf("VoiceItems = %v", c.OpenHAB.VoiceItems)
	}
	if c.Voice.Mode != "live" || c.Gemini.LiveModel != "gemini-3.8-live" {
		t.Errorf("mode %q live_model %q", c.Voice.Mode, c.Gemini.LiveModel)
	}
}

func TestLoadKeepsExplicitValues(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k","model":"m","tts_model":"tm","tts_fallback":"tf"},"openhab":{"url":"https://oh","token":"t","voice_items":["A","B"]},"voice":{"max_listen":"5s"},"wake":{"cutoff":0.4}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Gemini.TTSModel != "tm" || c.Gemini.TTSFallback != "tf" {
		t.Errorf("TTS = %q/%q", c.Gemini.TTSModel, c.Gemini.TTSFallback)
	}
	if c.Gemini.Model != "m" || c.Voice.MaxListen.Duration != 5*time.Second || c.Wake.Cutoff != 0.4 {
		t.Errorf("got %+v", c)
	}
	if len(c.OpenHAB.VoiceItems) != 2 {
		t.Errorf("VoiceItems = %v", c.OpenHAB.VoiceItems)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Error("missing file: want error")
	}
	if _, err := Load(writeCfg(t, `{not json`)); err == nil {
		t.Error("bad json: want error")
	}
	if _, err := Load(writeCfg(t, `{"voice":{"max_listen":"abc"}}`)); err == nil {
		t.Error("bad duration: want error")
	}
}

func valid() Config {
	c := Config{}
	c.Gemini.APIKey = "k"
	c.OpenHAB.URL = "http://oh:8080"
	c.OpenHAB.Token = "t"
	c.Voice.MaxListen.Duration = 8 * time.Second
	c.Voice.Mode = "live"
	c.Gemini.LiveModel = "gemini-3.8-live"
	c.Night = defaultConfig().Night
	c.AirPlay = defaultConfig().AirPlay
	return c
}

func TestValidateOK(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsBadURL(t *testing.T) {
	for _, u := range []string{"openhab:8080", "ftp://oh", "http://"} {
		c := valid()
		c.OpenHAB.URL = u
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "openhab.url") {
			t.Errorf("url %q: err = %v", u, err)
		}
	}
}

func TestValidateRejectsMissingToken(t *testing.T) {
	c := valid()
	c.OpenHAB.Token = ""
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "openhab.token") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateMaxListenRange(t *testing.T) {
	for _, d := range []time.Duration{time.Second, 31 * time.Second} {
		c := valid()
		c.Voice.MaxListen.Duration = d
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "voice.max_listen") {
			t.Errorf("%v: err = %v", d, err)
		}
	}
	for _, d := range []time.Duration{2 * time.Second, 30 * time.Second} {
		c := valid()
		c.Voice.MaxListen.Duration = d
		if err := c.Validate(); err != nil {
			t.Errorf("%v: %v", d, err)
		}
	}
}

func TestDurationRoundTrip(t *testing.T) {
	var d Duration
	if err := json.Unmarshal([]byte(`"6s"`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Duration != 6*time.Second {
		t.Fatalf("d = %v", d.Duration)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `"6s"` {
		t.Fatalf("marshal = %s", b)
	}
}

func TestLoadKeepsModeAndLiveModel(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k","live_model":"gemini-4-live"},"openhab":{"url":"http://oh","token":"t"},"voice":{"mode":"tts"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Voice.Mode != "tts" || c.Gemini.LiveModel != "gemini-4-live" {
		t.Errorf("mode %q live_model %q", c.Voice.Mode, c.Gemini.LiveModel)
	}
}

func TestValidateMode(t *testing.T) {
	for _, m := range []string{"live", "tts"} {
		c := valid()
		c.Voice.Mode = m
		if err := c.Validate(); err != nil {
			t.Errorf("%q: %v", m, err)
		}
	}
	for _, m := range []string{"", "Live", "stream"} {
		c := valid()
		c.Voice.Mode = m
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "voice.mode") {
			t.Errorf("%q: err = %v", m, err)
		}
	}
}

func TestValidateLiveModel(t *testing.T) {
	for _, m := range []string{"", " ", "models/../x", "a b"} {
		c := valid()
		c.Gemini.LiveModel = m
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "gemini.live_model") {
			t.Errorf("%q: err = %v", m, err)
		}
	}
}

const tok48 = "0123456789abcdef0123456789abcdef0123456789abcdef"

func TestLoadFillsPlan2Defaults(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"cameras":{"haustuer":{"host":"cam"}}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.API.Listen != ":8181" || c.API.Token != "" {
		t.Errorf("API = %+v", c.API)
	}
	if c.Announce.Volume != 6 || c.Announce.BannerSeconds.Duration != 20*time.Second || !c.Announce.RingInQuiet {
		t.Errorf("Announce = %+v", c.Announce)
	}
	cam := c.Cameras["haustuer"]
	if cam.Stream != "main" || cam.ViewSeconds.Duration != 60*time.Second {
		t.Errorf("Camera = %+v", cam)
	}
	if c.Display.Brightness != 160 || c.Display.IdleBrightness != 40 {
		t.Errorf("Display = %+v", c.Display)
	}
}

func TestLoadKeepsExplicitPlan2Values(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},
"api":{"listen":"127.0.0.1:9000","token":"`+tok48+`"},
"announce":{"volume":0,"quiet_from":"22:00","quiet_to":"07:00","ring_in_quiet":false,"phrases":["Hallo"],"banner_seconds":"5s"},
"cameras":{"haustuer":{"host":"cam","stream":"sub","view_seconds":"30s"}},
"display":{"brightness":0,"idle_brightness":0}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.API.Listen != "127.0.0.1:9000" || c.Announce.QuietFrom != "22:00" || c.Announce.RingInQuiet {
		t.Errorf("got %+v %+v", c.API, c.Announce)
	}
	if c.Announce.Volume != 0 || c.Announce.BannerSeconds.Duration != 5*time.Second || len(c.Announce.Phrases) != 1 {
		t.Errorf("Announce = %+v", c.Announce)
	}
	if cam := c.Cameras["haustuer"]; cam.Stream != "sub" || cam.ViewSeconds.Duration != 30*time.Second {
		t.Errorf("Camera = %+v", cam)
	}
	if c.Display.Brightness != 0 || c.Display.IdleBrightness != 0 {
		t.Errorf("Display = %+v", c.Display)
	}
}

func TestValidateAPIToken(t *testing.T) {
	c := valid()
	if err := c.Validate(); err != nil {
		t.Fatalf("empty token must be valid (API off): %v", err)
	}
	c.API.Token = strings.Repeat("x", 31)
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "api.token") {
		t.Errorf("31 chars: err = %v", err)
	}
	c.API.Token = strings.Repeat("x", 32)
	if err := c.Validate(); err != nil {
		t.Errorf("32 chars: %v", err)
	}
}

func TestValidateQuietTimes(t *testing.T) {
	for _, v := range []string{"25:00", "7:00", "12:60", "ab:cd", "22-00", "22:00:00"} {
		c := valid()
		c.Announce.QuietFrom = v
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "announce.quiet_from") {
			t.Errorf("from %q: err = %v", v, err)
		}
		c = valid()
		c.Announce.QuietTo = v
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "announce.quiet_to") {
			t.Errorf("to %q: err = %v", v, err)
		}
	}
	c := valid()
	c.Announce.QuietFrom, c.Announce.QuietTo = "22:00", "06:30"
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

func TestValidateCameraTriggerItem(t *testing.T) {
	c := valid()
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam", TriggerItem: "Demo_Klingel"}}
	if err := c.Validate(); err != nil {
		t.Errorf("valid trigger: %v", err)
	}
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam"}}
	if err := c.Validate(); err != nil {
		t.Errorf("no trigger: %v", err)
	}
	for _, bad := range []string{"Demo Klingel", "1Demo", "Demo-Klingel", " Demo_Klingel"} {
		c.Cameras = map[string]Camera{"haustuer": {Host: "cam", TriggerItem: bad}}
		var fe *FieldError
		if err := c.Validate(); !errors.As(err, &fe) || fe.Field != "cameras.haustuer.trigger_item" || fe.Text == "" {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestCameraTriggerItemLoaded(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"cameras":{"haustuer":{"host":"cam","trigger_item":"Demo_Klingel"}}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Cameras["haustuer"].TriggerItem; got != "Demo_Klingel" {
		t.Errorf("TriggerItem = %q", got)
	}
}

func TestValidateCameras(t *testing.T) {
	c := valid()
	c.Cameras = map[string]Camera{"haustuer": {Stream: "main"}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "haustuer") {
		t.Errorf("no host: err = %v", err)
	}
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam", Stream: "other"}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "stream") {
		t.Errorf("bad stream: err = %v", err)
	}
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam", Stream: "sub"}}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}

func TestValidateRanges(t *testing.T) {
	c := valid()
	c.Announce.Volume = 11
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "announce.volume") {
		t.Errorf("volume: %v", err)
	}
	c = valid()
	c.Announce.Volume = -1
	if err := c.Validate(); err == nil {
		t.Error("negative volume")
	}
	c = valid()
	c.Display.Brightness = 256
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "display.brightness") {
		t.Errorf("brightness: %v", err)
	}
	c = valid()
	c.Display.IdleBrightness = 256
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "display.idle_brightness") {
		t.Errorf("idle: %v", err)
	}
}

func TestStringHidesSecrets(t *testing.T) {
	c := valid()
	c.Gemini.APIKey = "GEMINI-SECRET-XYZ"
	c.OpenHAB.Token = "OH-SECRET-XYZ"
	c.API.Token = tok48
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam", User: "admin", Password: "CAM-SECRET-XYZ"}}
	outs := []string{
		c.String(),
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", &c), fmt.Sprintf("%+v", c.Cameras), fmt.Sprintf("%v", c.Cameras["haustuer"]),
		fmt.Sprintf("%+v", c.API), fmt.Sprintf("%+v", c.Gemini), fmt.Sprintf("%+v", c.OpenHAB),
		fmt.Sprintf("%#v", c.API), fmt.Sprintf("%#v", c.Gemini), fmt.Sprintf("%#v", c.OpenHAB),
		fmt.Sprintf("%#v", &c.API), fmt.Sprintf("%#v", &c.Gemini), fmt.Sprintf("%#v", &c.OpenHAB),
		fmt.Sprintf("%#v", c.Cameras), fmt.Sprintf("%#v", &c.Cameras),
	}
	for i, o := range outs {
		for _, s := range []string{"GEMINI-SECRET-XYZ", "OH-SECRET-XYZ", tok48, "CAM-SECRET-XYZ"} {
			if strings.Contains(o, s) {
				t.Errorf("output %d leaks %q: %s", i, s, o)
			}
		}
	}
}

func TestValidateQuietPairAndNegativeDurations(t *testing.T) {
	c := valid()
	c.Announce.QuietFrom = "22:00"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "together") {
		t.Errorf("only from: %v", err)
	}
	c = valid()
	c.Announce.QuietTo = "07:00"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "together") {
		t.Errorf("only to: %v", err)
	}
	c = valid()
	c.Announce.BannerSeconds.Duration = -time.Second
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "banner_seconds") {
		t.Errorf("banner: %v", err)
	}
	c = valid()
	c.Cameras = map[string]Camera{"haustuer": {Host: "cam", ViewSeconds: Duration{-time.Second}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "view_seconds") {
		t.Errorf("view: %v", err)
	}
}

func TestExampleTokenPlaceholderFails(t *testing.T) {
	b, err := os.ReadFile("../../../docs/config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.API.Token) >= 32 {
		t.Errorf("example token placeholder %q passes the length check", c.API.Token)
	}
}

func TestLoadFillsMusicDefaults(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Music.Volume != 4 || c.Music.DuckVolume != 1 {
		t.Errorf("Music = %+v", c.Music)
	}
}

// A configuration written before duck_volume still has duck_db (the old lowering in dB): it loads
// without an error, the old value is ignored and the music goes to the default step while listening.
func TestLoadIgnoresOldDuckDB(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},
		"music":{"volume":3,"duck_db":-15}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Music.Volume != 3 || c.Music.DuckVolume != 1 {
		t.Errorf("Music = %+v, want volume 3 and duck_volume 1", c.Music)
	}
}

func TestLoadKeepsExplicitMusicValues(t *testing.T) {
	p := writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},
		"music":{"volume":0,"duck_volume":0}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Music.Volume != 0 || c.Music.DuckVolume != 0 {
		t.Errorf("explicit values lost: %+v", c.Music)
	}
}

func TestValidateMusicRadio(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Config)
		bad  bool
	}{
		{"duck 0 ok", func(c *Config) { c.Music.DuckVolume = 0 }, false},
		{"duck 10 ok", func(c *Config) { c.Music.DuckVolume = 10 }, false},
		{"duck -1", func(c *Config) { c.Music.DuckVolume = -1 }, true},
		{"duck 11", func(c *Config) { c.Music.DuckVolume = 11 }, true},
		{"volume 11", func(c *Config) { c.Music.Volume = 11 }, true},
		{"volume -1", func(c *Config) { c.Music.Volume = -1 }, true},
		{"fav https", func(c *Config) { c.Radio.Favorites = []RadioStation{{Name: "A", URL: "https://x.example/s"}} }, false},
		{"fav ftp", func(c *Config) { c.Radio.Favorites = []RadioStation{{Name: "A", URL: "ftp://x.example/s"}} }, true},
		{"fav no host", func(c *Config) { c.Radio.Favorites = []RadioStation{{Name: "A", URL: "http://"}} }, true},
		{"fav empty name", func(c *Config) { c.Radio.Favorites = []RadioStation{{Name: " ", URL: "http://x.example/s"}} }, true},
	}
	for _, tc := range cases {
		c := valid()
		tc.mod(&c)
		if err := c.Validate(); (err != nil) != tc.bad {
			t.Errorf("%s: err = %v, want bad=%v", tc.name, err, tc.bad)
		}
	}
}

// An old file's spotify section (any content, even one the old Validate refused) is ignored: Load
// takes only its device name, once, for the AirPlay name (P6-R11).
func TestOldSpotifySectionIgnored(t *testing.T) {
	c, err := Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},
		"spotify":{"enabled":false,"bitrate":200,"client_id":"cid","refresh_`+`token":"SPOTIFY-REFRESH-XYZ","device_name":"Küche"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.AirPlay.Name != "Küche" {
		t.Errorf("AirPlay.Name = %q", c.AirPlay.Name)
	}
	if o := fmt.Sprintf("%+v %#v %v", c, c, c); strings.Contains(o, "SPOTIFY-REFRESH-XYZ") || strings.Contains(strings.ToLower(o), "spotify") {
		t.Errorf("the old section lives on in the config: %s", o)
	}
}

const panelBase = `"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}`

func TestPanelDefaults(t *testing.T) {
	c, err := Load(writeCfg(t, `{`+panelBase+`,"panel":{"tiles":[{"item":"Lamp_1"}],"power":[{"item":"A"},{"item":"B"},{"item":"C","icon":"flash"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Panel.Columns != 4 || c.Panel.Rows != 2 {
		t.Errorf("columns %d rows %d", c.Panel.Columns, c.Panel.Rows)
	}
	want := []string{"solar-power-variant", "home-lightning-bolt-outline", "flash"}
	for i, w := range want {
		if c.Panel.Power[i].Icon != w {
			t.Errorf("power[%d].Icon = %q, want %q", i, c.Panel.Power[i].Icon, w)
		}
	}
}

func TestPanelWithoutSection(t *testing.T) {
	c, err := Load(writeCfg(t, `{`+panelBase+`}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Panel.Columns != 4 || c.Panel.Rows != 2 || len(c.Panel.Tiles) != 0 {
		t.Errorf("panel %+v", c.Panel)
	}
}

func TestPanelRejects(t *testing.T) {
	many := strings.Repeat(`{"item":"a"},`, 40) + `{"item":"a"}`
	for name, panel := range map[string]string{
		"columns 6":      `{"columns":6}`,
		"columns 2":      `{"columns":2}`,
		"rows 1":         `{"rows":1}`,
		"rows 4":         `{"rows":4}`,
		"41 tiles":       `{"tiles":[` + many + `]}`,
		"item a-b":       `{"tiles":[{"item":"a-b"}]}`,
		"empty item":     `{"tiles":[{"item":""}]}`,
		"kind color":     `{"tiles":[{"item":"a","kind":"color"}]}`,
		"unknown icon":   `{"tiles":[{"item":"a","icon":"gibtsnicht"}]}`,
		"four power":     `{"power":[{"item":"a"},{"item":"b"},{"item":"c"},{"item":"d"}]}`,
		"power item":     `{"power":[{"item":"a b"}]}`,
		"power icon":     `{"power":[{"item":"a","icon":"gibtsnicht"}]}`,
		"only latitude":  `{"weather":{"latitude":50.1}}`,
		"only longitude": `{"weather":{"longitude":8.6}}`,
		"latitude 91":    `{"weather":{"latitude":91,"longitude":8}}`,
		"longitude 181":  `{"weather":{"latitude":50,"longitude":181}}`,
		"weather item":   `{"weather":{"temp_item":"x-y"}}`,
	} {
		if _, err := Load(writeCfg(t, `{`+panelBase+`,"panel":`+panel+`}`)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestPanelAccepts(t *testing.T) {
	for name, panel := range map[string]string{
		"all kinds": `{"columns":5,"rows":3,"tiles":[{"item":"a","kind":"scene","icon":"mdi:palette"},{"item":"_b9","kind":"setpoint"}]}`,
		"coords":    `{"weather":{"latitude":-90,"longitude":180,"temp_item":"T"}}`,
	} {
		if _, err := Load(writeCfg(t, `{`+panelBase+`,"panel":`+panel+`}`)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPanelErrorsAndPrintsKeepHouseData(t *testing.T) {
	_, err := Load(writeCfg(t, `{`+panelBase+`,"panel":{"tiles":[{"item":"Geheim-Item","icon":"geheimicon"}]}}`))
	if err == nil || strings.Contains(err.Error(), "Geheim") || strings.Contains(err.Error(), "geheim") {
		t.Errorf("error quotes house data: %v", err)
	}
	c, err := Load(writeCfg(t, `{`+panelBase+`,"panel":{"tiles":[{"item":"Wohnzimmer_Lampe","label":"Wohnzimmer"}],"weather":{"latitude":50.123456,"longitude":8.654321}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c), fmt.Sprintf("%v", c.Panel), fmt.Sprintf("%+v", c.Panel.Weather), fmt.Sprintf("%#v", c.Panel.Weather)} {
		if strings.Contains(s, "50.12") || strings.Contains(s, "8.65") || strings.Contains(s, "Wohnzimmer") {
			t.Errorf("print leaks house data: %s", s)
		}
	}
}

func TestExamplePanelIsPlaceholders(t *testing.T) {
	b, err := os.ReadFile("../../../docs/config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Panel.Tiles) == 0 || len(c.Panel.Power) == 0 {
		t.Fatalf("example has no panel: %v", c.Panel)
	}
	if c.Panel.Weather.Latitude != nil || c.Panel.Weather.Longitude != nil {
		t.Error("example carries coordinates")
	}
	for _, tl := range c.Panel.Tiles {
		if !strings.HasPrefix(tl.Item, "<") {
			t.Errorf("example tile item %q is not a placeholder", tl.Item)
		}
	}
	c.applyDefaults()
	if err := c.Panel.validate(); err == nil {
		t.Error("placeholder items pass validation")
	}
}

func TestNightDefaults(t *testing.T) {
	c, err := Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Night{Enabled: true, From: "23:00", To: "07:00", Screen: "clock", Brightness: 8, Wake: false}
	if c.Night != want {
		t.Errorf("Night = %+v, want %+v", c.Night, want)
	}
	if !c.Web.Enabled {
		t.Error("Web.Enabled = false, want true")
	}
	// Explicit zeros win over the defaults; from == to (never) is allowed.
	c, err = Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},
		"night":{"enabled":false,"from":"07:00","to":"07:00","screen":"off","brightness":0,"wake":true},"web":{"enabled":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	want = Night{Enabled: false, From: "07:00", To: "07:00", Screen: "off", Brightness: 0, Wake: true}
	if c.Night != want || c.Web.Enabled {
		t.Errorf("Night = %+v web %v", c.Night, c.Web.Enabled)
	}
}

func TestNightValidation(t *testing.T) {
	for _, tc := range []struct {
		field string
		set   func(c *Config)
	}{
		{"night.screen", func(c *Config) { c.Night.Screen = "dark" }},
		{"night.brightness", func(c *Config) { c.Night.Brightness = 300 }},
		{"night.brightness", func(c *Config) { c.Night.Brightness = -1 }},
		{"night.from", func(c *Config) { c.Night.From = "24:00" }},
		{"night.to", func(c *Config) { c.Night.To = "7:00" }},
		{"night.from", func(c *Config) { c.Night.From = "" }},
	} {
		c := valid()
		tc.set(&c)
		err := c.Validate()
		var fe *FieldError
		if !errors.As(err, &fe) {
			t.Errorf("%s: err = %v, want *FieldError", tc.field, err)
			continue
		}
		if fe.Field != tc.field || !strings.Contains(fe.Msg, tc.field) || err.Error() != fe.Msg {
			t.Errorf("%s: got field %q msg %q", tc.field, fe.Field, fe.Msg)
		}
	}
	for _, s := range []string{"clock", "dim", "off"} {
		c := valid()
		c.Night.Screen = s
		if err := c.Validate(); err != nil {
			t.Errorf("screen %q: %v", s, err)
		}
	}
}

func TestQuietMigratesToNight(t *testing.T) {
	base := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"announce":{"quiet_from":"22:00","quiet_to":"06:30"}`
	c, err := Load(writeCfg(t, base+`}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Night.From != "22:00" || c.Night.To != "06:30" || !c.Night.Enabled || c.Night.Screen != "clock" {
		t.Errorf("migrated Night = %+v", c.Night)
	}
	// A night section in the file wins; the old quiet time is not taken over.
	c, err = Load(writeCfg(t, base+`,"night":{"from":"23:30"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Night.From != "23:30" || c.Night.To != "07:00" {
		t.Errorf("Night with section = %+v", c.Night)
	}
}

func TestValidateErrorsNameFieldNotSecret(t *testing.T) {
	c := valid()
	c.API.Token = "kurz"
	err := c.Validate()
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "api.token" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "kurz") || strings.Contains(fe.Msg, "kurz") {
		t.Errorf("error shows the token: %q", err.Error())
	}
	// Panel and camera fields are named as JSON paths.
	c = valid()
	c.Panel.Tiles = []PanelTile{{Item: "A"}, {Item: "B"}, {Item: "C"}, {Item: "bad name"}}
	if err := c.Validate(); !errors.As(err, &fe) || fe.Field != "panel.tiles[3].item" {
		t.Errorf("panel: %v (%+v)", err, fe)
	}
	c = valid()
	c.Cameras = map[string]Camera{"haustuer": {Password: "CAM-SECRET-XYZ"}}
	if err := c.Validate(); !errors.As(err, &fe) || fe.Field != "cameras.haustuer.host" || strings.Contains(fe.Msg, "CAM-SECRET-XYZ") {
		t.Errorf("camera: %v (%+v)", err, fe)
	}
}

func TestExampleHasNightAndWebNotQuiet(t *testing.T) {
	b, err := os.ReadFile("../../../docs/config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "quiet_from") || strings.Contains(string(b), "quiet_to") {
		t.Error("example still has announce.quiet_*")
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if c.Night != defaultConfig().Night || !c.Web.Enabled {
		t.Errorf("example night %+v web %+v", c.Night, c.Web)
	}
}

func TestAirPlayDefaults(t *testing.T) {
	c, err := Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := AirPlay{Enabled: true, Name: board.PlayerName, Mode: "airplay2"}
	if c.AirPlay != want {
		t.Errorf("AirPlay = %+v, want %+v", c.AirPlay, want)
	}
	if c.MusicAssistant != (MusicAssistant{}) || c.MusicAssistant.Configured() {
		t.Errorf("MusicAssistant = %+v", c.MusicAssistant)
	}
	var z Config
	z.ApplyDefaults()
	if z.AirPlay.Name != board.PlayerName || z.AirPlay.Mode != "airplay2" {
		t.Errorf("ApplyDefaults: %+v", z.AirPlay)
	}
	// An explicit "enabled": false is kept.
	c, err = Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"airplay":{"enabled":false,"mode":"classic"}}`))
	if err != nil || c.AirPlay.Enabled || c.AirPlay.Mode != "classic" || c.AirPlay.Name != board.PlayerName {
		t.Errorf("explicit airplay: %+v, %v", c.AirPlay, err)
	}
}

func TestAirPlayModeValidation(t *testing.T) {
	c := valid()
	c.AirPlay.Mode = "auto"
	err := c.Validate()
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "airplay.mode" {
		t.Fatalf("Validate = %v", err)
	}
	for _, m := range []string{"airplay2", "classic"} {
		c.AirPlay.Mode = m
		if err := c.Validate(); err != nil {
			t.Errorf("mode %q: %v", m, err)
		}
	}
}

func TestAirPlayNameLimit(t *testing.T) {
	if AirPlayNameMax != 40 {
		t.Fatalf("AirPlayNameMax = %d", AirPlayNameMax)
	}
	c := valid()
	c.AirPlay.Name = strings.Repeat("ä", 40)
	if err := c.Validate(); err != nil {
		t.Errorf("40 runes: %v", err)
	}
	for name, n := range map[string]string{"41 runes": strings.Repeat("ä", 41), "control": "Echo\x07Show", "newline": "Echo\nShow", "blank": "   "} {
		c.AirPlay.Name = n
		err := c.Validate()
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != "airplay.name" {
			t.Errorf("%s: Validate = %v", name, err)
		}
	}
}

func TestAirPlayNameFromSpotify(t *testing.T) {
	c, err := Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"spotify":{"device_name":"Küche"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.AirPlay.Name != "Küche" {
		t.Errorf("AirPlay.Name = %q", c.AirPlay.Name)
	}
	// A name that is too long or has control characters is made valid rather than refused.
	long := strings.Repeat("x", 50) + "\x01"
	c, err = Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"spotify":{"device_name":"`+long[:50]+`\u0001"}}`))
	if err != nil || len([]rune(c.AirPlay.Name)) != AirPlayNameMax {
		t.Errorf("long name: %q, %v", c.AirPlay.Name, err)
	}
}

func TestAirPlayNameNotOverwritten(t *testing.T) {
	c, err := Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"spotify":{"device_name":"Küche"},"airplay":{"name":"Wohnzimmer"}}`))
	if err != nil || c.AirPlay.Name != "Wohnzimmer" {
		t.Errorf("name = %q, %v", c.AirPlay.Name, err)
	}
	// An airplay section without a name gets the default, not the Spotify name.
	c, err = Load(writeCfg(t, `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"spotify":{"device_name":"Küche"},"airplay":{"enabled":true}}`))
	if err != nil || c.AirPlay.Name != board.PlayerName {
		t.Errorf("name = %q, %v", c.AirPlay.Name, err)
	}
}

func TestMATokenStringHidden(t *testing.T) {
	m := MusicAssistant{URL: "http://ma:8095", Token: "MA-SECRET-XYZ", Player: "p"}
	c := valid()
	c.MusicAssistant = m
	for i, o := range []string{m.String(), fmt.Sprintf("%v", m), fmt.Sprintf("%+v", m), fmt.Sprintf("%#v", m), fmt.Sprintf("%#v", &m),
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c)} {
		if strings.Contains(o, "MA-SECRET-XYZ") {
			t.Errorf("output %d leaks the token: %s", i, o)
		}
	}
	if !m.Configured() || (MusicAssistant{URL: "http://ma"}).Configured() || (MusicAssistant{Token: "t"}).Configured() {
		t.Error("Configured wrong")
	}
}

// A Show without a configuration file starts with the defaults written there (P7 Task 3).
func TestLoadOrInitCreatesDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "techo-reloaded") // the folder is missing too
	p := filepath.Join(dir, "config.json")
	c, created, err := LoadOrInit(p)
	if err != nil || !created {
		t.Fatalf("created %v err %v", created, err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(defaultConfig(), "", "  ")
	want = append(want, '\n')
	if string(b) != string(want) {
		t.Errorf("file =\n%s\nwant\n%s", b, want)
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		t.Error("file starts with a BOM")
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", st.Mode().Perm())
		}
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
			t.Errorf("folder mode %v", st.Mode().Perm())
		}
	}
	if c.OpenHAB.Configured() || c.Gemini.Configured() {
		t.Errorf("fresh configuration counts as set up: %+v %+v", c.OpenHAB.Configured(), c.Gemini.Configured())
	}
	if c.Voice.Mode != ModeLive || c.API.Listen != ":8181" || !c.Web.Enabled {
		t.Errorf("defaults not filled: mode %q listen %q web %v", c.Voice.Mode, c.API.Listen, c.Web.Enabled)
	}
	// A second start loads the written file and creates nothing.
	if _, created, err := LoadOrInit(p); err != nil || created {
		t.Fatalf("second start: created %v err %v", created, err)
	}
}

func TestLoadOrInitKeepsExisting(t *testing.T) {
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"}}`
	p := writeCfg(t, body)
	c, created, err := LoadOrInit(p)
	if err != nil || created {
		t.Fatalf("created %v err %v", created, err)
	}
	if c.Gemini.APIKey != "k" || c.OpenHAB.URL != "http://oh:8080" {
		t.Errorf("loaded %+v", c.OpenHAB)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Errorf("file changed: %s", b)
	}
}

func TestLoadOrInitBrokenFileIsAnError(t *testing.T) {
	body := `{"gemini":{"api_key":"k"`
	p := writeCfg(t, body)
	if _, created, err := LoadOrInit(p); err == nil || created {
		t.Fatalf("created %v err %v", created, err)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Errorf("broken file overwritten: %s", b)
	}
}

func TestValidateAllowsNoOpenHABAndNoKey(t *testing.T) {
	c := valid()
	c.Gemini.APIKey = ""
	c.OpenHAB.URL, c.OpenHAB.Token = "", ""
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.OpenHAB.Configured() || c.Gemini.Configured() {
		t.Error("counts as set up")
	}
	// An address without its token is still refused (as before).
	c.OpenHAB.URL = "http://oh:8080"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "openhab.token") {
		t.Fatalf("err = %v", err)
	}
}

// A favorite's logo is empty or an http or https address with a host, without a user, at most
// 2048 bytes; the error names the field and never shows what was entered.
func TestRadioLogoValidation(t *testing.T) {
	long := "https://x.invalid/" + strings.Repeat("a", 2049-len("https://x.invalid/"))
	cases := []struct {
		logo string
		bad  bool
	}{
		{"", false},
		{"https://x.invalid/l.png", false},
		{"ftp://x/l.png", true},
		{"https://", true},
		{"javascript:alert(1)", true},
		{"https://u:p@x.invalid/l.png", true},
		{long, true},
	}
	for _, tc := range cases {
		c := valid()
		c.Radio.Favorites = []RadioStation{{Name: "A", URL: "https://a.invalid/s", Logo: tc.logo}}
		err := c.Validate()
		if !tc.bad {
			if err != nil {
				t.Errorf("%.40q: err = %v", tc.logo, err)
			}
			continue
		}
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != "radio.favorites[0].logo" {
			t.Errorf("%.40q: err = %v (%+v)", tc.logo, err, fe)
			continue
		}
		if !strings.Contains(fe.Text, "Logo") {
			t.Errorf("%.40q: text %q does not name the logo", tc.logo, fe.Text)
		}
		if strings.Contains(fe.Text, tc.logo) || strings.Contains(fe.Msg, tc.logo) {
			t.Errorf("%.40q: error shows the input: %q / %q", tc.logo, fe.Text, fe.Msg)
		}
	}
}

// A favorite without a logo (an old file) loads and validates, and is written without one.
func TestOldRadioFavoritesStayValid(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"radio":{"favorites":[{"name":"A","url":"https://a.invalid/s"}]}}`), &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Radio.Favorites) != 1 || c.Radio.Favorites[0] != (RadioStation{Name: "A", URL: "https://a.invalid/s"}) {
		t.Fatalf("favorites = %+v", c.Radio.Favorites)
	}
	v := valid()
	v.Radio = c.Radio
	if err := v.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	b, err := marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"logo"`) {
		t.Errorf("an empty logo is written: %s", b)
	}
}

func TestTimeTreeDefaultsOff(t *testing.T) {
	if defaultConfig().TimeTree != (TimeTree{}) {
		t.Errorf("default timetree = %+v", defaultConfig().TimeTree)
	}
	b, err := os.ReadFile("../../../docs/config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"timetree": {"enabled": false, "email": "", "password": ""}`) {
		t.Error("docs/config.example.json lacks the timetree section")
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatalf("example does not parse: %v", err)
	}
	if c.TimeTree != (TimeTree{}) || c.TimeTree.Available() {
		t.Errorf("example timetree = %+v", c.TimeTree)
	}
}

func TestTimeTreeValidation(t *testing.T) {
	long := strings.Repeat("a", 250) + "@x.invalid" // 260 bytes
	cases := []struct {
		name  string
		tt    TimeTree
		field string
		text  string
	}{
		{"off and empty", TimeTree{}, "", ""},
		{"on and set", TimeTree{Enabled: true, Email: "x@example.invalid", Password: "pw"}, "", ""},
		{"on without email", TimeTree{Enabled: true, Password: "pw"}, "timetree.email", "Die E-Mail-Adresse für TimeTree fehlt."},
		{"email without at", TimeTree{Enabled: true, Email: "example.invalid", Password: "pw"}, "timetree.email", ""},
		{"email too long", TimeTree{Enabled: true, Email: long, Password: "pw"}, "timetree.email", ""},
		{"on without password", TimeTree{Enabled: true, Email: "x@example.invalid"}, "timetree.password", "Das TimeTree-Passwort fehlt."},
		{"password too long", TimeTree{Enabled: true, Email: "x@example.invalid", Password: strings.Repeat("p", 1025)}, "timetree.password", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := loadFull(t)
			c.TimeTree = tc.tt
			err := c.Validate()
			if tc.field == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			var fe *FieldError
			if !errors.As(err, &fe) || fe.Field != tc.field {
				t.Fatalf("err = %v, want field %q", err, tc.field)
			}
			if tc.text != "" && fe.Text != tc.text {
				t.Errorf("text = %q", fe.Text)
			}
			for _, s := range []string{tc.tt.Email, tc.tt.Password} {
				if s != "" && (strings.Contains(fe.Text, s) || strings.Contains(fe.Msg, s)) {
					t.Errorf("error leaks %q", s)
				}
			}
		})
	}
}

func TestTimeTreeAvailable(t *testing.T) {
	if (TimeTree{Enabled: true, Email: "x@example.invalid"}).Available() || (TimeTree{Email: "x@example.invalid", Password: "pw"}).Available() ||
		!(TimeTree{Enabled: true, Email: "x@example.invalid", Password: "pw"}).Available() {
		t.Error("Available is wrong")
	}
}

func TestTimeTreeEmailStoredTrimmed(t *testing.T) {
	c := defaultConfig()
	c.TimeTree.Email = "  x@example.invalid \n"
	c.ApplyDefaults()
	if c.TimeTree.Email != "x@example.invalid" {
		t.Errorf("email = %q", c.TimeTree.Email)
	}
}

func TestTimeTreeNeverPrinted(t *testing.T) {
	c := defaultConfig()
	c.TimeTree = TimeTree{Enabled: true, Email: "geheim.mail@example.invalid", Password: "GEHEIM-PW-XYZ"}
	for _, s := range []string{fmt.Sprintf("%v %+v %#v", c, c, c), fmt.Sprintf("%v %+v %#v", c.TimeTree, c.TimeTree, c.TimeTree), fmt.Sprint(&c.TimeTree)} {
		if strings.Contains(s, "geheim.mail") || strings.Contains(s, "GEHEIM-PW") {
			t.Errorf("printed: %s", s)
		}
	}
}
