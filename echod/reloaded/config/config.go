// Package config loads and validates the device configuration of techo-reloaded.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// DefaultPath is where the daemon reads its configuration on the device.
const DefaultPath = "/data/misc/techo-reloaded/config.json"

// Config is the complete device configuration.
type Config struct {
	// Language is what the device speaks and shows, a code of i18n.Languages.
	Language string  `json:"language"`
	Gemini   Gemini  `json:"gemini"`
	OpenHAB  OpenHAB `json:"openhab"`
	Wake     Wake    `json:"wake"`
	Voice    Voice   `json:"voice"`
	// API is the local HTTP interface (announcements, camera); off without a token.
	API API `json:"api"`
	// Announce configures spoken and bannered announcements.
	Announce Announce `json:"announce"`
	// Cameras are the door stations and cameras by name, for example "haustuer".
	Cameras map[string]Camera `json:"cameras"`
	// Display holds the backlight levels.
	Display Display `json:"display"`
	// Music is the volume and ducking of the music sources.
	Music Music `json:"music"`
	// Radio holds the favorite stations.
	Radio Radio `json:"radio"`
	// AirPlay configures the AirPlay receiver (the Show as a speaker for iPhone and Music Assistant).
	AirPlay AirPlay `json:"airplay"`
	// MusicAssistant is the LAN address and token of the Music Assistant server.
	MusicAssistant MusicAssistant `json:"music_assistant"`
	// TimeTree is the read-only TimeTree calendar account (off by default).
	TimeTree TimeTree `json:"timetree"`
	// Panel is the control panel: tiles, power pills and the weather line.
	Panel Panel `json:"panel"`
	// Nearest is about the other devices that listen for the same wake word: only the best one answers.
	Nearest Nearest `json:"nearest"`
	// Night is the night mode: dark screen, wake word and announcement quiet time.
	Night Night `json:"night"`
	// Web is the configuration page on the device.
	Web Web `json:"web"`
	// Notify is the openHAB item with a message for the household.
	Notify Notify `json:"notify"`
	// Share is what this device keeps for itself of what the devices share (package share).
	Share Share `json:"share"`
}

// Notify follows a String item of openHAB: while it has a text, the device shows that there is a message
// until someone hears or dismisses it, which empties the item. With Speak it is also read out at once.
type Notify struct {
	Item  string `json:"item"`
	Speak bool   `json:"speak"`
}

// Share says what of the shared settings this device keeps for itself: with OwnPanel its tiles and power
// pills.
type Share struct {
	OwnPanel bool `json:"own_panel"`
}

// peerName is a host name or IPv4 address, maybe with a port.
var peerName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?$`)

// Nearest is about the other devices that also run reloaded. With Discover (the default) those in the home
// network find each other; Peers lists others by host name or address, maybe with a port, and each must
// list the others. Offset (dB, -20 to 20) makes this device win more or less often.
type Nearest struct {
	Discover bool     `json:"discover"`
	Peers    []string `json:"peers"`
	Offset   int      `json:"offset"`
}

// Night screens: a dark clock, the panel dimmed, or the backlight off.
const (
	NightClock = "clock"
	NightDim   = "dim"
	NightOff   = "off"
)

// Night configures the night mode. From and To are "HH:MM" in local time (over midnight when From
// is later than To; From == To means never). Screen is NightClock, NightDim or NightOff, Brightness
// the backlight level 0-255 at night; Wake lets the wake word answer at night. It takes over the
// old announce.quiet_from/quiet_to.
type Night struct {
	Enabled    bool   `json:"enabled"`
	From       string `json:"from"`
	To         string `json:"to"`
	Screen     string `json:"screen"`
	Brightness int    `json:"brightness"`
	Wake       bool   `json:"wake"`
}

// Web switches the configuration page on the device on or off.
type Web struct {
	Enabled bool `json:"enabled"`
	// UpdateCheck lets the page tell of a newer version (package update asks GitHub).
	UpdateCheck bool `json:"update_check"`
}

// FieldError is a validation error of one field. Field is its JSON path (for example
// panel.tiles[3].item); Msg says what is wrong (English, for the log) and never holds a secret;
// Text says it in German for the configuration page and never repeats an entered value.
type FieldError struct {
	Field string
	Msg   string
	Text  string
}

func (e *FieldError) Error() string { return e.Msg }

// fieldErr makes the *FieldError of field with the German text and the message format.
func fieldErr(field, text, format string, a ...any) *FieldError {
	return &FieldError{Field: field, Text: text, Msg: fmt.Sprintf(format, a...)}
}

// Music configures playback. Volume is 0-10 (device step = 3 x value); DuckVolume
// (0-10, 0 silent) is the volume the music is set to while the device listens
// and answers, an announcement speaks or a timer rings, unless it is already
// quieter. A file from before still has duck_db (a lowering in dB): it is
// ignored, and duck_volume takes its default.
type Music struct {
	Volume     int `json:"volume"`
	DuckVolume int `json:"duck_volume"`
}

// Radio holds the favorite stations that voice and the display offer first.
type Radio struct {
	Favorites []RadioStation `json:"favorites"`
}

// RadioStation is a favorite station; URL is an http or https stream address, Logo the address
// of its picture (http or https, or empty for none).
type RadioStation struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Logo string `json:"logo,omitempty"`
}

// maxLogoURL is the longest logo address a favorite may have, in bytes.
const maxLogoURL = 2048

// AirPlay modes: AirPlay 2 (needs the device's firewall door) or classic AirPlay.
const (
	AirPlayModeAirPlay2 = "airplay2"
	AirPlayModeClassic  = "classic"
)

// AirPlayNameMax is the longest AirPlay name, in runes, everywhere it is checked.
const AirPlayNameMax = 40

// AirPlay configures the AirPlay receiver. Name is how the Show appears on the iPhone and in
// Music Assistant (at most AirPlayNameMax runes, no control characters); Mode is AirPlayModeAirPlay2
// or AirPlayModeClassic.
type AirPlay struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Mode    string `json:"mode"`
}

// MusicAssistant is the Music Assistant server: URL is its LAN address (see ValidMAURL), Token its
// access token (write-only secret), Player the name or id of the Show's player in Music Assistant
// (empty: found by the AirPlay name).
type MusicAssistant struct {
	URL    string `json:"url"`
	Token  string `json:"token"`
	Player string `json:"player"`
}

// Configured reports whether address and token are both set.
func (m MusicAssistant) Configured() bool { return m.URL != "" && m.Token != "" }

// GoString implements fmt.GoStringer so %#v cannot leak.
func (m MusicAssistant) GoString() string { return m.String() }

// String implements fmt.Stringer without the token.
func (m MusicAssistant) String() string {
	m.Token = mask(m.Token)
	type plain MusicAssistant
	return fmt.Sprintf("%+v", plain(m))
}

// Limits of the TimeTree account fields, in bytes.
const (
	timeTreeEmailMax    = 254
	timeTreePasswordMax = 1024
)

// TimeTree is the TimeTree account the calendar is read from: Email and Password (a write-only
// secret) of the owner's own login. Neither may ever reach a log, an error text or an answer.
type TimeTree struct {
	Enabled  bool   `json:"enabled"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Available reports whether the integration is on and has both its e-mail and its password.
func (t TimeTree) Available() bool { return t.Enabled && t.Email != "" && t.Password != "" }

// GoString implements fmt.GoStringer so %#v cannot leak.
func (t TimeTree) GoString() string { return t.String() }

// String implements fmt.Stringer without the e-mail and the password.
func (t TimeTree) String() string {
	t.Email, t.Password = mask(t.Email), mask(t.Password)
	type plain TimeTree
	return fmt.Sprintf("%+v", plain(t))
}

// validate checks the TimeTree section: nothing while off, else e-mail and password. No message
// quotes either of them.
func (t TimeTree) validate() error {
	if !t.Enabled {
		return nil
	}
	if t.Email == "" {
		return fieldErr("timetree.email", "Die E-Mail-Adresse für TimeTree fehlt.", "config: timetree.email must not be empty while timetree is enabled")
	}
	if !strings.Contains(t.Email, "@") || len(t.Email) > timeTreeEmailMax {
		return fieldErr("timetree.email", "Bitte eine gültige E-Mail-Adresse eingeben (mit @, höchstens 254 Zeichen).", "config: timetree.email must contain @ and be at most %d bytes", timeTreeEmailMax)
	}
	if t.Password == "" {
		return fieldErr("timetree.password", "Das TimeTree-Passwort fehlt.", "config: timetree.password must not be empty while timetree is enabled")
	}
	if len(t.Password) > timeTreePasswordMax {
		return fieldErr("timetree.password", "Das TimeTree-Passwort darf höchstens 1024 Zeichen lang sein.", "config: timetree.password must be at most %d bytes", timeTreePasswordMax)
	}
	return nil
}

// validate checks the AirPlay section.
func (a AirPlay) validate() error {
	if a.Mode != AirPlayModeAirPlay2 && a.Mode != AirPlayModeClassic {
		return fieldErr("airplay.mode", "Bitte „airplay2“ oder „classic“ wählen.", "config: airplay.mode must be %q or %q, got %q", AirPlayModeAirPlay2, AirPlayModeClassic, a.Mode)
	}
	if strings.TrimSpace(a.Name) == "" {
		return fieldErr("airplay.name", "Der AirPlay-Name fehlt.", "config: airplay.name must not be empty")
	}
	if utf8.RuneCountInString(a.Name) > AirPlayNameMax {
		return fieldErr("airplay.name", i18n.F("Der AirPlay-Name darf höchstens %d Zeichen lang sein.", AirPlayNameMax), "config: airplay.name must be at most %d characters", AirPlayNameMax)
	}
	for _, r := range a.Name {
		if unicode.IsControl(r) {
			return fieldErr("airplay.name", "Der AirPlay-Name darf keine Steuerzeichen enthalten.", "config: airplay.name must not contain control characters")
		}
	}
	return nil
}

// airPlayNameFromSpotify turns an old Spotify device name into a valid AirPlay name: control
// characters dropped, cut to AirPlayNameMax runes.
func airPlayNameFromSpotify(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > AirPlayNameMax {
		s = strings.TrimSpace(string(r[:AirPlayNameMax]))
	}
	return s
}

// API configures the local HTTP interface. An empty Token switches it off.
type API struct {
	Listen string `json:"listen"`
	Token  string `json:"token"`
}

// Announce configures announcements. Volume is 0-10. During the night (Night, the
// quiet time) announcements are shown as banner only, and the doorbell rings
// unless RingInQuiet is false. QuietFrom and QuietTo ("HH:MM", both empty or both
// set) are the old quiet time: Load moves them into Night, nothing else uses them.
// Phrases are generated ahead of time so they play without a network.
type Announce struct {
	Volume        int      `json:"volume"`
	QuietFrom     string   `json:"quiet_from"`
	QuietTo       string   `json:"quiet_to"`
	RingInQuiet   bool     `json:"ring_in_quiet"`
	Phrases       []string `json:"phrases"`
	BannerSeconds Duration `json:"banner_seconds"`
}

// Camera stream kinds.
const (
	StreamMain = "main"
	StreamSub  = "sub"
)

// Camera is a door station or IP camera, read only.
type Camera struct {
	Host        string   `json:"host"`
	User        string   `json:"user"`
	Password    string   `json:"password"`
	Stream      string   `json:"stream"`
	ViewSeconds Duration `json:"view_seconds"`
	// TriggerItem, if set, is an openHAB Switch item: when it switches on, the camera is shown
	// for ViewSeconds, as POST /api/camera does. Read only: it is never sent a command.
	TriggerItem string `json:"trigger_item,omitempty"`
}

// Display holds backlight levels, 0-255.
type Display struct {
	Brightness     int `json:"brightness"`
	IdleBrightness int `json:"idle_brightness"`
}

// redacted stands in for a secret in any printed form.
const redacted = "[redacted]"

func mask(s string) string {
	if s == "" {
		return ""
	}
	return redacted
}

// GoString implements fmt.GoStringer so %#v cannot leak.
func (g Gemini) GoString() string { return g.String() }

// String implements fmt.Stringer without the key.
func (g Gemini) String() string {
	g.APIKey = mask(g.APIKey)
	type plain Gemini
	return fmt.Sprintf("%+v", plain(g))
}

// GoString implements fmt.GoStringer so %#v cannot leak.
func (o OpenHAB) GoString() string { return o.String() }

// String implements fmt.Stringer without the token.
func (o OpenHAB) String() string {
	o.Token = mask(o.Token)
	type plain OpenHAB
	return fmt.Sprintf("%+v", plain(o))
}

// GoString implements fmt.GoStringer so %#v cannot leak.
func (a API) GoString() string { return a.String() }

// String implements fmt.Stringer without the token.
func (a API) String() string {
	a.Token = mask(a.Token)
	type plain API
	return fmt.Sprintf("%+v", plain(a))
}

// String implements fmt.Stringer without the password.
func (c Camera) String() string {
	c.Password = mask(c.Password)
	type plain Camera
	return fmt.Sprintf("%+v", plain(c))
}

// GoString implements fmt.GoStringer so %#v cannot leak either.
func (c Camera) GoString() string { return c.String() }

// String implements fmt.Stringer; no secret of the configuration appears in it.
func (c Config) String() string {
	type plain Config
	return fmt.Sprintf("%+v", plain(c))
}

// GoString implements fmt.GoStringer so %#v cannot leak secrets either.
func (c Config) GoString() string { return c.String() }

// Gemini holds API access and model choices. TTSFallback is tried once when
// TTSModel is out of quota or unknown before it spoke. LiveModel answers the
// voice turns in voice mode "live".
type Gemini struct {
	APIKey      string `json:"api_key"`
	Model       string `json:"model"`
	LiveModel   string `json:"live_model"`
	TTSModel    string `json:"tts_model"`
	TTSFallback string `json:"tts_fallback"`
	TTSVoice    string `json:"tts_voice"`
}

// Configured reports whether the key is set; without it the Show answers that it is not set up.
func (g Gemini) Configured() bool { return g.APIKey != "" }

// OpenHAB holds the openHAB endpoint. What voice may read or switch is decided
// by openHAB's voiceSystem item permissions; a non-empty VoiceItems narrows
// that further, an empty one does not.
type OpenHAB struct {
	URL        string   `json:"url"`
	Token      string   `json:"token"`
	VoiceItems []string `json:"voice_items"`
}

// Configured reports whether the address is set; without it the daemon asks openHAB nothing.
func (o OpenHAB) Configured() bool { return o.URL != "" }

// Wake configures wake word detection. Cutoff 0 means the model's default.
type Wake struct {
	Model  string  `json:"model"`
	Cutoff float64 `json:"cutoff"`
}

// Voice modes: a turn over a Gemini Live session, or generateContent plus
// text to speech.
const (
	ModeLive = "live"
	ModeTTS  = "tts"
)

// Voice holds the mode and timing of a voice interaction.
type Voice struct {
	Mode      string   `json:"mode"`
	MaxListen Duration `json:"max_listen"`
	FollowUp  Duration `json:"follow_up"`
	Timeout   Duration `json:"timeout"`
}

// Duration is a time.Duration that is written in JSON as a string such as "8s".
type Duration struct{ time.Duration }

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Duration.String())
}

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string like \"8s\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// LoadOrInit is Load for the daemon's start: when there is no file at path, the defaults
// (defaultConfig) are written there first (folder created with mode 0700, file 0600, atomically as
// Save does) and created is true. Such a Show is not set up (no openHAB address, no Gemini key): it
// runs and asks for them on its page. Any other error (a file that cannot be read, broken JSON, an
// invalid value) is returned as Load returns it, and the file is left alone.
func LoadOrInit(path string) (c Config, created bool, err error) {
	if _, serr := os.Lstat(path); errors.Is(serr, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return defaultConfig(), false, fmt.Errorf("config: %w", err)
		}
		if err := Save(path, defaultConfig()); err != nil {
			return defaultConfig(), false, fmt.Errorf("config: writing the defaults: %w", err)
		}
		created = true
	}
	c, err = Load(path)
	return c, created, err
}

// Load reads the file at path, fills defaults and validates the result.
func Load(path string) (Config, error) {
	c := defaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("config: %w", err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config: %s: %w", path, err)
	}
	// The old quiet time becomes the night when the file has no night section yet.
	var probe struct {
		Night json.RawMessage `json:"night"`
	}
	_ = json.Unmarshal(b, &probe) // it parsed above
	if (len(probe.Night) == 0 || string(probe.Night) == "null") && c.Announce.QuietFrom != "" && c.Announce.QuietTo != "" {
		c.Night.From, c.Night.To = c.Announce.QuietFrom, c.Announce.QuietTo
	}
	// The old Spotify device name becomes the AirPlay name once, when the file has no airplay section
	// (P6-R11). The rest of the old spotify section is ignored; Save does not write it.
	var ap struct {
		AirPlay json.RawMessage `json:"airplay"`
		Spotify struct {
			DeviceName string `json:"device_name"`
		} `json:"spotify"`
	}
	_ = json.Unmarshal(b, &ap) // it parsed above
	if len(ap.AirPlay) == 0 || string(ap.AirPlay) == "null" {
		if n := airPlayNameFromSpotify(ap.Spotify.DeviceName); n != "" {
			c.AirPlay.Name = n
		}
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

// defaultConfig holds the defaults that an explicit zero in the file must be
// able to override (volume 0, brightness 0, no ring in quiet time).
func defaultConfig() Config {
	var c Config
	c.Announce.Volume = 6
	c.Announce.RingInQuiet = true
	c.Nearest.Discover = true
	c.Display.Brightness = 160
	c.Display.IdleBrightness = 40
	c.Music.Volume = 4
	c.Music.DuckVolume = 1
	c.AirPlay = AirPlay{Enabled: true, Name: board.PlayerName, Mode: AirPlayModeAirPlay2}
	c.Night = Night{Enabled: true, From: "23:00", To: "07:00", Screen: NightClock, Brightness: 8}
	c.Web.Enabled, c.Web.UpdateCheck = true, true
	return c
}

// ApplyDefaults fills the defaults of empty fields, as Load does after reading the file.
func (c *Config) ApplyDefaults() { c.applyDefaults() }

func (c *Config) applyDefaults() {
	if c.Language == "" {
		c.Language = i18n.German
	}
	c.Notify.Item = strings.TrimSpace(c.Notify.Item)
	if c.API.Listen == "" {
		c.API.Listen = ":8181"
	}
	if c.Announce.BannerSeconds.Duration == 0 {
		c.Announce.BannerSeconds.Duration = 20 * time.Second
	}
	for name, cam := range c.Cameras {
		if cam.Stream == "" {
			cam.Stream = StreamMain
		}
		if cam.ViewSeconds.Duration == 0 {
			cam.ViewSeconds.Duration = 60 * time.Second
		}
		c.Cameras[name] = cam
	}
	if c.AirPlay.Name == "" {
		c.AirPlay.Name = board.PlayerName
	}
	// The address is stored without the blanks around it (SameServer and the client compare it so).
	c.MusicAssistant.URL = strings.TrimSpace(c.MusicAssistant.URL)
	c.TimeTree.Email = strings.TrimSpace(c.TimeTree.Email)
	if c.AirPlay.Mode == "" {
		c.AirPlay.Mode = AirPlayModeAirPlay2
	}
	if c.Gemini.Model == "" {
		c.Gemini.Model = "gemini-3.5-flash-lite"
	}
	if c.Gemini.LiveModel == "" {
		c.Gemini.LiveModel = "gemini-3.8-live"
	}
	if c.Gemini.TTSModel == "" {
		c.Gemini.TTSModel = "gemini-3.8-flash-lite-tts"
	}
	if c.Gemini.TTSFallback == "" {
		c.Gemini.TTSFallback = "gemini-3.8-flash-tts"
	}
	if c.Gemini.TTSVoice == "" {
		c.Gemini.TTSVoice = "Kore"
	}
	if c.Voice.Mode == "" {
		c.Voice.Mode = ModeLive
	}
	if c.Wake.Model == "" {
		c.Wake.Model = "alexa"
	}
	if c.Voice.MaxListen.Duration == 0 {
		c.Voice.MaxListen.Duration = 6 * time.Second
	}
	if c.Voice.FollowUp.Duration == 0 {
		c.Voice.FollowUp.Duration = 6 * time.Second
	}
	if c.Voice.Timeout.Duration == 0 {
		c.Voice.Timeout.Duration = 10 * time.Second
	}
	c.Panel.applyDefaults()
}

// modelName is what a model name may look like.
var modelName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// Validate checks the fields that must be usable for the daemon to run.
func (c Config) Validate() error {
	if _, ok := i18n.Find(c.Language); !ok {
		return fieldErr("language", "Diese Sprache gibt es nicht.", "config: language: unknown language")
	}
	if c.Notify.Item != "" && !itemName.MatchString(c.Notify.Item) {
		return fieldErr("notify.item", "Bitte einen Item-Namen aus Buchstaben, Ziffern und _ wählen (oder keins).", "config: notify.item must be an item name")
	}
	// An empty Gemini key and an empty openHAB address are a Show not set up yet: it runs and asks
	// for them on its page. An address needs its token.
	if c.OpenHAB.URL != "" {
		u, err := url.Parse(c.OpenHAB.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fieldErr("openhab.url", "Bitte eine http- oder https-Adresse mit Rechnernamen eingeben.", "config: openhab.url must be an http or https URL with a host")
		}
		if u.User != nil {
			return fieldErr("openhab.url", "Die Adresse darf keinen Benutzernamen und kein Passwort enthalten – der Token gehört in sein eigenes Feld.", "config: openhab.url must not contain a user name or password (the token goes in openhab.token)")
		}
		if c.OpenHAB.Token == "" {
			return fieldErr("openhab.token", "Der openHAB-Token fehlt.", "config: openhab.token is required")
		}
	}
	if len(c.Nearest.Peers) > 8 {
		return fieldErr("nearest.peers", "Höchstens 8 Geräte sind möglich.", "config: nearest.peers: at most 8")
	}
	for _, p := range c.Nearest.Peers {
		if !peerName.MatchString(p) {
			return fieldErr("nearest.peers", "Bitte nur Namen oder Adressen der Geräte eingeben, durch Komma getrennt, z. B. 192.0.2.20.", "config: nearest.peers: not a host name or address")
		}
	}
	if o := c.Nearest.Offset; o < -20 || o > 20 {
		return fieldErr("nearest.offset", "Der Vorrang muss zwischen -20 und 20 liegen.", "config: nearest.offset must be between -20 and 20, got %d", o)
	}
	if c.Voice.Mode != ModeLive && c.Voice.Mode != ModeTTS {
		return fieldErr("voice.mode", "Bitte „live“ oder „tts“ wählen.", "config: voice.mode must be %q or %q, got %q", ModeLive, ModeTTS, c.Voice.Mode)
	}
	if !modelName.MatchString(c.Gemini.LiveModel) {
		return fieldErr("gemini.live_model", "Bitte einen Modellnamen wie gemini-3.8-live eingeben (Kleinbuchstaben, Ziffern, Punkt, Bindestrich).", "config: gemini.live_model must be a model name such as gemini-3.8-live, got %q", c.Gemini.LiveModel)
	}
	if d := c.Voice.MaxListen.Duration; d < 2*time.Second || d > 30*time.Second {
		return fieldErr("voice.max_listen", "Die Zuhörzeit muss zwischen 2 und 30 Sekunden liegen.", "config: voice.max_listen must be between 2s and 30s, got %s", d)
	}
	if t := c.API.Token; t != "" && len(t) < 32 {
		return fieldErr("api.token", "Der API-Token muss mindestens 32 Zeichen lang sein (oder leer – dann ist die Schnittstelle aus).", "config: api.token must be at least 32 characters (or empty to switch the API off)")
	}
	if v := c.Announce.Volume; v < 0 || v > 10 {
		return fieldErr("announce.volume", "Die Ansage-Lautstärke muss zwischen 0 und 10 liegen.", "config: announce.volume must be between 0 and 10, got %d", v)
	}
	if !clock(c.Announce.QuietFrom) {
		return fieldErr("announce.quiet_from", "Bitte eine Uhrzeit als HH:MM eingeben oder das Feld leer lassen.", "config: announce.quiet_from must be HH:MM or empty, got %q", c.Announce.QuietFrom)
	}
	if !clock(c.Announce.QuietTo) {
		return fieldErr("announce.quiet_to", "Bitte eine Uhrzeit als HH:MM eingeben oder das Feld leer lassen.", "config: announce.quiet_to must be HH:MM or empty, got %q", c.Announce.QuietTo)
	}
	if v := c.Display.Brightness; v < 0 || v > 255 {
		return fieldErr("display.brightness", "Die Helligkeit muss zwischen 0 und 255 liegen.", "config: display.brightness must be between 0 and 255, got %d", v)
	}
	if v := c.Display.IdleBrightness; v < 0 || v > 255 {
		return fieldErr("display.idle_brightness", "Die Ruhe-Helligkeit muss zwischen 0 und 255 liegen.", "config: display.idle_brightness must be between 0 and 255, got %d", v)
	}
	if (c.Announce.QuietFrom == "") != (c.Announce.QuietTo == "") {
		return fieldErr("announce.quiet_from", "Beginn und Ende der Ruhezeit nur zusammen angeben.", "config: announce.quiet_from and announce.quiet_to must be set together")
	}
	if c.Announce.BannerSeconds.Duration < 0 {
		return fieldErr("announce.banner_seconds", "Die Banner-Dauer darf nicht negativ sein.", "config: announce.banner_seconds must not be negative")
	}
	if v := c.Music.Volume; v < 0 || v > 10 {
		return fieldErr("music.volume", "Die Musik-Lautstärke muss zwischen 0 und 10 liegen.", "config: music.volume must be between 0 and 10, got %d", v)
	}
	if v := c.Music.DuckVolume; v < 0 || v > 10 {
		return fieldErr("music.duck_volume", "Die Musik beim Zuhören muss zwischen 0 und 10 liegen.", "config: music.duck_volume must be between 0 and 10, got %d", v)
	}
	for i, st := range c.Radio.Favorites {
		if strings.TrimSpace(st.Name) == "" {
			return fieldErr(fmt.Sprintf("radio.favorites[%d].name", i), "Der Name des Senders fehlt.", "config: radio.favorites[%d].name must not be empty", i)
		}
		su, err := url.Parse(st.URL)
		if err != nil || (su.Scheme != "http" && su.Scheme != "https") || su.Host == "" {
			return fieldErr(fmt.Sprintf("radio.favorites[%d].url", i), "Bitte eine http- oder https-Adresse mit Rechnernamen eingeben.", "config: radio.favorites[%d].url must be an http or https URL with a host", i)
		}
		if su.User != nil {
			return fieldErr(fmt.Sprintf("radio.favorites[%d].url", i), "Die Adresse darf keinen Benutzernamen und kein Passwort enthalten.", "config: radio.favorites[%d].url must not contain a user name or password", i)
		}
		if st.Logo != "" {
			lu, err := url.Parse(st.Logo)
			if err != nil || (lu.Scheme != "http" && lu.Scheme != "https") || lu.Host == "" || lu.User != nil || len(st.Logo) > maxLogoURL {
				return fieldErr(fmt.Sprintf("radio.favorites[%d].logo", i), "Bitte eine http- oder https-Adresse für das Logo eingeben oder das Feld leer lassen.", "config: radio.favorites[%d].logo must be empty or an http or https URL with a host, without a user, at most %d bytes", i, maxLogoURL)
			}
		}
	}
	if err := c.AirPlay.validate(); err != nil {
		return err
	}
	if c.MusicAssistant.URL != "" {
		if err := ValidMAURL(c.MusicAssistant.URL); err != nil {
			return fieldErr("music_assistant.url", "Bitte die Adresse des Music Assistant im eigenen Netz eingeben, zum Beispiel http://<adresse>:8095 (ohne Benutzer, Pfad und Anhang).", "config: music_assistant.url: %v", err)
		}
	}
	if err := c.TimeTree.validate(); err != nil {
		return err
	}
	if err := c.Panel.validate(); err != nil {
		return err
	}
	if err := c.Night.validate(); err != nil {
		return err
	}
	for name, cam := range c.Cameras {
		if cam.ViewSeconds.Duration < 0 {
			return fieldErr("cameras."+name+".view_seconds", "Die Anzeigedauer darf nicht negativ sein.", "config: cameras.%s.view_seconds must not be negative", name)
		}
		if cam.Host == "" {
			return fieldErr("cameras."+name+".host", "Die Adresse der Kamera fehlt.", "config: cameras.%s.host is required", name)
		}
		if strings.Contains(cam.Host, "@") {
			return fieldErr("cameras."+name+".host", "Nur die Adresse eingeben – Benutzer und Passwort haben eigene Felder.", "config: cameras.%s.host must be the address only; user name and password have their own fields", name)
		}
		if cam.Stream != "" && cam.Stream != StreamMain && cam.Stream != StreamSub {
			return fieldErr("cameras."+name+".stream", "Bitte „main“ oder „sub“ wählen.", "config: cameras.%s.stream must be %q or %q, got %q", name, StreamMain, StreamSub, cam.Stream)
		}
		if cam.TriggerItem != "" && !itemName.MatchString(cam.TriggerItem) {
			return fieldErr("cameras."+name+".trigger_item", "Bitte einen Item-Namen aus Buchstaben, Ziffern und _ wählen (oder keins).", "config: cameras.%s.trigger_item must be an item name", name)
		}
	}
	return nil
}

// clockTime is HH:MM, 00:00 to 23:59.
var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// clock reports whether s is empty or a valid HH:MM.
func clock(s string) bool { return s == "" || clockTime.MatchString(s) }

func (n Night) validate() error {
	if !clockTime.MatchString(n.From) {
		return fieldErr("night.from", "Bitte eine Uhrzeit von 00:00 bis 23:59 eingeben.", "config: night.from must be HH:MM (00:00 to 23:59), got %q", n.From)
	}
	if !clockTime.MatchString(n.To) {
		return fieldErr("night.to", "Bitte eine Uhrzeit von 00:00 bis 23:59 eingeben.", "config: night.to must be HH:MM (00:00 to 23:59), got %q", n.To)
	}
	if n.Screen != NightClock && n.Screen != NightDim && n.Screen != NightOff {
		return fieldErr("night.screen", "Bitte dunkle Uhr, gedimmt oder aus wählen.", "config: night.screen must be %q, %q or %q, got %q", NightClock, NightDim, NightOff, n.Screen)
	}
	if n.Brightness < 0 || n.Brightness > 255 {
		return fieldErr("night.brightness", "Die Nacht-Helligkeit muss zwischen 0 und 255 liegen.", "config: night.brightness must be between 0 and 255, got %d", n.Brightness)
	}
	return nil
}

// Clone returns a deep copy of c: its lists, the cameras and the weather coordinates are its own.
func (c Config) Clone() Config {
	c.OpenHAB.VoiceItems = cloneSlice(c.OpenHAB.VoiceItems)
	c.Nearest.Peers = cloneSlice(c.Nearest.Peers)
	c.Announce.Phrases = cloneSlice(c.Announce.Phrases)
	c.Radio.Favorites = cloneSlice(c.Radio.Favorites)
	c.Panel.Tiles = cloneSlice(c.Panel.Tiles)
	c.Panel.Power = cloneSlice(c.Panel.Power)
	c.Panel.Weather.Latitude = clonePtr(c.Panel.Weather.Latitude)
	c.Panel.Weather.Longitude = clonePtr(c.Panel.Weather.Longitude)
	if c.Cameras != nil {
		cams := make(map[string]Camera, len(c.Cameras))
		for k, v := range c.Cameras {
			cams[k] = v
		}
		c.Cameras = cams
	}
	return c
}

// cloneSlice copies s; nil stays nil.
func cloneSlice[T any](s []T) []T {
	if s == nil {
		return nil
	}
	return append(make([]T, 0, len(s)), s...)
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
