package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var testSecrets = []string{"GEMINI-SECRET-XYZ", "OH-SECRET-XYZ", tok48, "CAM-SECRET-XYZ", "MA-SECRET-XYZ"}

func TestRedactHidesAllSecrets(t *testing.T) {
	c := loadFull(t)
	r, set := Redact(c)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range testSecrets {
		if strings.Contains(string(b), s) {
			t.Errorf("redacted JSON contains %q", s)
		}
	}
	for _, k := range []string{"gemini.api_key", "openhab.token", "api.token", "music_assistant.token", "cameras.haustuer.password"} {
		if !set[k] {
			t.Errorf("set[%q] = false", k)
		}
	}
	if len(set) != 6 {
		t.Errorf("set has %d keys: %v", len(set), set)
	}
	if c.Cameras["haustuer"].Password != "CAM-SECRET-XYZ" || c.Gemini.APIKey != "GEMINI-SECRET-XYZ" {
		t.Error("Redact changed the original")
	}
	if r.Cameras["haustuer"].Host != "cam" || r.OpenHAB.URL != "http://oh:8080" {
		t.Errorf("Redact dropped plain fields: %+v", r)
	}
	c.API.Token = ""
	if _, set := Redact(c); set["api.token"] {
		t.Error("empty api.token reported as set")
	}
}

func TestMergeKeepsEmptySecrets(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	in.Display.Brightness = 99
	got, err := MergeSecrets(old, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Gemini.APIKey != old.Gemini.APIKey || got.OpenHAB.Token != old.OpenHAB.Token || got.API.Token != old.API.Token ||
		got.MusicAssistant.Token != "MA-SECRET-XYZ" || got.Cameras["haustuer"].Password != "CAM-SECRET-XYZ" {
		t.Error("an empty field dropped a secret")
	}
	if got.Display.Brightness != 99 {
		t.Errorf("Brightness = %d", got.Display.Brightness)
	}
	// A new value replaces the old one.
	in.Gemini.APIKey = "NEW-KEY"
	got, err = MergeSecrets(old, in, nil)
	if err != nil || got.Gemini.APIKey != "NEW-KEY" {
		t.Errorf("new key: %v", err)
	}
	if old.Gemini.APIKey != "GEMINI-SECRET-XYZ" {
		t.Error("MergeSecrets changed old")
	}
}

func TestMergeClear(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	got, err := MergeSecrets(old, in, []string{"api.token", "music_assistant.token", "cameras.haustuer.password"})
	if err != nil {
		t.Fatal(err)
	}
	if got.API.Token != "" || got.Cameras["haustuer"].Password != "" {
		t.Errorf("not cleared: %+v", got)
	}
	if got.Gemini.APIKey != old.Gemini.APIKey {
		t.Error("gemini key lost")
	}
	for _, k := range []string{"gemini.api_key", "openhab.token", "cameras.nope.password", "display.brightness"} {
		if _, err := MergeSecrets(old, in, []string{k}); err == nil {
			t.Errorf("clear %q: want error", k)
		} else {
			for _, s := range testSecrets {
				if strings.Contains(err.Error(), s) {
					t.Errorf("error shows a secret: %v", err)
				}
			}
		}
	}
}

func TestMergeCameraRenamedLosesPassword(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	cam := in.Cameras["haustuer"]
	delete(in.Cameras, "haustuer")
	in.Cameras["garten"] = cam
	got, err := MergeSecrets(old, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cameras["garten"].Password != "" {
		t.Error("renamed camera kept the old camera's password")
	}
	if _, ok := got.Cameras["haustuer"]; ok {
		t.Error("removed camera came back")
	}
}

// Credentials written into an address (user:pass@host) are refused, and the error does not repeat them.
func TestValidateRejectsUserinfo(t *testing.T) {
	for _, tc := range []struct {
		field string
		set   func(c *Config)
	}{
		{"openhab.url", func(c *Config) { c.OpenHAB.URL = "http://admin:PW-LEAK-1@oh:8080" }},
		{"openhab.url", func(c *Config) { c.OpenHAB.URL = "http://PW-LEAK-1@oh:8080" }},
		{"radio.favorites[0].url", func(c *Config) {
			c.Radio.Favorites = []RadioStation{{Name: "x", URL: "https://u:PW-LEAK-1@radio.example/stream"}}
		}},
		{"cameras.haustuer.host", func(c *Config) {
			cam := c.Cameras["haustuer"]
			cam.Host = "admin:PW-LEAK-1@cam"
			c.Cameras["haustuer"] = cam
		}},
	} {
		c := loadFull(t)
		tc.set(&c)
		err := c.Validate()
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: err = %v", tc.field, err)
			continue
		}
		if strings.Contains(fe.Msg, "PW-LEAK") {
			t.Errorf("%s: error repeats the credentials: %s", tc.field, fe.Msg)
		}
	}
}

// Redact drops credentials from addresses as well (defence in depth for a file that was never validated).
func TestRedactStripsUserinfo(t *testing.T) {
	c := loadFull(t)
	c.OpenHAB.URL = "http://admin:PW-LEAK-1@oh:8080/x"
	c.Radio.Favorites = []RadioStation{{Name: "x", URL: "https://u:PW-LEAK-2@radio.example/s"}}
	cam := c.Cameras["haustuer"]
	cam.Host = "admin:PW-LEAK-3@cam:554"
	c.Cameras["haustuer"] = cam
	r, _ := Redact(c)
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "PW-LEAK") || strings.Contains(string(b), "admin") {
		t.Fatalf("redacted JSON has credentials: %s", b)
	}
	if r.OpenHAB.URL != "http://oh:8080/x" || r.Cameras["haustuer"].Host != "cam:554" || r.Radio.Favorites[0].URL != "https://radio.example/s" {
		t.Fatalf("addresses: %q %q %q", r.OpenHAB.URL, r.Cameras["haustuer"].Host, r.Radio.Favorites[0].URL)
	}
	if c.OpenHAB.URL != "http://admin:PW-LEAK-1@oh:8080/x" {
		t.Fatal("Redact changed the original")
	}
}

// A kept secret does not follow a changed address: the openHAB token stays only while scheme, host
// and port of openhab.url stay, a camera password only while the camera's host stays (P5-R18).
func TestMergeSecretNotSentToNewServer(t *testing.T) {
	old := loadFull(t) // openhab.url http://oh:8080, camera host "cam"
	for _, tc := range []struct {
		name  string
		edit  func(c *Config)
		field string // "" = accepted, secrets kept
	}{
		{"same server, other path", func(c *Config) { c.OpenHAB.URL = "http://OH:8080/rest" }, ""},
		{"other host", func(c *Config) { c.OpenHAB.URL = "http://evil.example:8080" }, "openhab.token"},
		{"other port", func(c *Config) { c.OpenHAB.URL = "http://oh:9090" }, "openhab.token"},
		{"other scheme", func(c *Config) { c.OpenHAB.URL = "https://oh:8080" }, "openhab.token"},
		{"camera host", func(c *Config) {
			cam := c.Cameras["haustuer"]
			cam.Host = "evil.example"
			c.Cameras["haustuer"] = cam
		}, "cameras.haustuer.password"},
		{"camera host same, case", func(c *Config) {
			cam := c.Cameras["haustuer"]
			cam.Host = "CAM"
			c.Cameras["haustuer"] = cam
		}, ""},
	} {
		in, _ := Redact(old)
		tc.edit(&in)
		got, err := MergeSecrets(old, in, nil)
		if tc.field == "" {
			if err != nil || got.OpenHAB.Token != old.OpenHAB.Token || got.Cameras["haustuer"].Password != "CAM-SECRET-XYZ" {
				t.Errorf("%s: err=%v, secrets kept=%v", tc.name, err, got.OpenHAB.Token == old.OpenHAB.Token)
			}
			continue
		}
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field || !strings.Contains(fe.Text, "erneut eingeben") {
			t.Errorf("%s: err = %v", tc.name, err)
			continue
		}
		for _, s := range testSecrets {
			if strings.Contains(fe.Text+fe.Msg, s) {
				t.Errorf("%s: error holds a secret", tc.name)
			}
		}
		// Entering the secret again (or clearing a camera password) is accepted.
		if strings.HasPrefix(tc.field, "openhab") {
			in.OpenHAB.Token = "NEW-OH"
		} else {
			cam := in.Cameras["haustuer"]
			cam.Password = "NEW-CAM"
			in.Cameras["haustuer"] = cam
		}
		if got, err := MergeSecrets(old, in, nil); err != nil || (got.OpenHAB.Token != "NEW-OH" && got.Cameras["haustuer"].Password != "NEW-CAM") {
			t.Errorf("%s: secret entered again: %v", tc.name, err)
		}
	}
	in, _ := Redact(old)
	cam := in.Cameras["haustuer"]
	cam.Host = "elsewhere"
	in.Cameras["haustuer"] = cam
	if got, err := MergeSecrets(old, in, []string{"cameras.haustuer.password"}); err != nil || got.Cameras["haustuer"].Password != "" {
		t.Errorf("moved camera with its password cleared: %v", err)
	}
}

// Field errors carry a German text for the page that never repeats the entered value (P5-R20).
func TestFieldErrorGermanNoEcho(t *testing.T) {
	for _, tc := range []struct {
		field, word string
		set         func(c *Config)
	}{
		{"panel.columns", "Spalten", func(c *Config) { c.Panel.Columns = 97 }},
		{"night.from", "Uhrzeit", func(c *Config) { c.Night.From = "LEAK-25:99" }},
		{"voice.mode", "wählen", func(c *Config) { c.Voice.Mode = "LEAK-mode" }},
		{"api.token", "mindestens 32 Zeichen", func(c *Config) { c.API.Token = "LEAK-short" }},
		{"cameras.haustuer.stream", "wählen", func(c *Config) {
			cam := c.Cameras["haustuer"]
			cam.Stream = "LEAK-stream"
			c.Cameras["haustuer"] = cam
		}},
		{"panel.tiles[0].kind", "Art", func(c *Config) { c.Panel.Tiles[0].Kind = "LEAK-kind" }},
		{"display.brightness", "Helligkeit", func(c *Config) { c.Display.Brightness = 977 }},
	} {
		c := loadFull(t)
		tc.set(&c)
		var fe *FieldError
		if err := c.Validate(); !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: %v", tc.field, err)
			continue
		}
		if !strings.Contains(fe.Text, tc.word) || strings.Contains(fe.Text, "LEAK") || strings.Contains(fe.Text, "97") {
			t.Errorf("%s: text %q", tc.field, fe.Text)
		}
	}
}

func TestMATokenRedacted(t *testing.T) {
	c := loadFull(t)
	r, set := Redact(c)
	if r.MusicAssistant.Token != "" || !set[SecretMAToken] || SecretMAToken != "music_assistant.token" {
		t.Errorf("token %q set %v", r.MusicAssistant.Token, set)
	}
	if r.MusicAssistant.URL != c.MusicAssistant.URL || r.MusicAssistant.Player != c.MusicAssistant.Player {
		t.Errorf("Redact changed plain fields: %+v", r.MusicAssistant)
	}
	if c.MusicAssistant.Token != "MA-SECRET-XYZ" {
		t.Error("Redact changed the original")
	}
	c.MusicAssistant.Token = ""
	if _, set := Redact(c); set[SecretMAToken] {
		t.Error("empty token reported as set")
	}
	c.MusicAssistant.URL = "http://user:pw@ma3.local:8095"
	if r, _ := Redact(c); strings.Contains(r.MusicAssistant.URL, "pw") || strings.Contains(r.MusicAssistant.URL, "user") {
		t.Errorf("URL keeps userinfo: %q", r.MusicAssistant.URL)
	}
}

func TestMergeKeepsMAToken(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	got, err := MergeSecrets(old, in, nil)
	if err != nil || got.MusicAssistant.Token != "MA-SECRET-XYZ" {
		t.Fatalf("token %q, %v", got.MusicAssistant.Token, err)
	}
	// Same server written differently (trailing slash, case) keeps it too.
	in.MusicAssistant.URL = strings.ToUpper(old.MusicAssistant.URL) + "/"
	in.MusicAssistant.URL = strings.Replace(in.MusicAssistant.URL, "HTTP://", "http://", 1)
	if got, err = MergeSecrets(old, in, nil); err != nil || got.MusicAssistant.Token != "MA-SECRET-XYZ" {
		t.Errorf("same server: token %q, %v", got.MusicAssistant.Token, err)
	}
	// clear empties it, and wins over a given value.
	in, _ = Redact(old)
	in.MusicAssistant.Token = "GIVEN"
	got, err = MergeSecrets(old, in, []string{SecretMAToken})
	if err != nil || got.MusicAssistant.Token != "" {
		t.Errorf("clear: token %q, %v", got.MusicAssistant.Token, err)
	}
	if old.MusicAssistant.Token != "MA-SECRET-XYZ" {
		t.Error("MergeSecrets changed old")
	}
}

func TestMergeURLChangeDropsToken(t *testing.T) {
	old := loadFull(t)
	for _, u := range []string{"http://ma2.local:8095", "https://musicassistant.local:8095", "http://musicassistant.local:8096", ""} {
		in, _ := Redact(old)
		in.MusicAssistant.URL = u
		got, err := MergeSecrets(old, in, nil)
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		if got.MusicAssistant.Token != "" {
			t.Errorf("url %q: token followed the new address", u)
		}
		if got.MusicAssistant.URL != u {
			t.Errorf("url %q was changed to %q", u, got.MusicAssistant.URL)
		}
	}
}

func TestMergeURLChangeWithNewToken(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	in.MusicAssistant.URL = "http://ma2.local:8095"
	in.MusicAssistant.Token = "NEW-MA-TOKEN"
	got, err := MergeSecrets(old, in, nil)
	if err != nil || got.MusicAssistant.Token != "NEW-MA-TOKEN" || got.MusicAssistant.URL != "http://ma2.local:8095" {
		t.Errorf("got %+v, %v", got.MusicAssistant, err)
	}
}

// The refresh token of the removed Spotify login is no secret any more: Redact does not list it, and
// naming it to clear is an unknown name.
func TestRedactNoSpotifyKey(t *testing.T) {
	old := loadFull(t)
	_, set := Redact(old)
	for k := range set {
		if strings.Contains(k, "spotify") {
			t.Errorf("secret %q is still reported", k)
		}
	}
	in, _ := Redact(old)
	if _, err := MergeSecrets(old, in, []string{"spotify.refresh_" + "token"}); err == nil {
		t.Error("clearing the old Spotify secret: want an error")
	}
}

// The address is stored without the blanks around it, and the token stays with the same server however
// the address is padded; a padded address of another server still drops it (final review, task-1 #2).
func TestMAURLStoredTrimmed(t *testing.T) {
	old := loadFull(t)
	in, _ := Redact(old)
	in.MusicAssistant.URL = "  " + old.MusicAssistant.URL + " \t"
	got, err := MergeSecrets(old, in, nil)
	if err != nil || got.MusicAssistant.Token != "MA-SECRET-XYZ" || got.MusicAssistant.URL != old.MusicAssistant.URL {
		t.Fatalf("same server padded: url %q token kept %v, %v", got.MusicAssistant.URL, got.MusicAssistant.Token != "", err)
	}
	in.MusicAssistant.URL = " http://ma2.local:8095 "
	if got, err = MergeSecrets(old, in, nil); err != nil || got.MusicAssistant.Token != "" || got.MusicAssistant.URL != "http://ma2.local:8095" {
		t.Fatalf("other server padded: url %q token kept %v, %v", got.MusicAssistant.URL, got.MusicAssistant.Token != "", err)
	}
	// Loaded or saved (ApplyDefaults): trimmed too; blanks alone are no address.
	c := old.Clone()
	c.MusicAssistant.URL = " http://musicassistant.local:8095 "
	c.ApplyDefaults()
	if c.MusicAssistant.URL != "http://musicassistant.local:8095" {
		t.Errorf("ApplyDefaults: %q", c.MusicAssistant.URL)
	}
	c.MusicAssistant.URL = "   "
	c.ApplyDefaults()
	if c.MusicAssistant.URL != "" || c.MusicAssistant.Configured() {
		t.Errorf("blank address: %q configured %v", c.MusicAssistant.URL, c.MusicAssistant.Configured())
	}
}

func TestRedactTimeTree(t *testing.T) {
	c := loadFull(t)
	c.TimeTree = TimeTree{Enabled: true, Email: "x@example.invalid", Password: "TT-SECRET-XYZ"}
	r, set := Redact(c)
	if r.TimeTree.Password != "" || !set[SecretTimeTreePassword] || set["timetree.password"] != true {
		t.Errorf("password %q set %v", r.TimeTree.Password, set)
	}
	if r.TimeTree.Email != "x@example.invalid" || !r.TimeTree.Enabled {
		t.Errorf("timetree = %+v", r.TimeTree)
	}
	if c.TimeTree.Password == "" {
		t.Error("Redact changed its argument")
	}
	if _, set := Redact(loadFull(t)); set[SecretTimeTreePassword] {
		t.Error("set without a password")
	}
}

func TestMergeTimeTreePassword(t *testing.T) {
	old := loadFull(t)
	old.TimeTree = TimeTree{Enabled: true, Email: "x@example.invalid", Password: "TT-OLD"}
	// Same e-mail (case and blanks do not matter): the old password stays.
	in := old.Clone()
	in.TimeTree.Password, in.TimeTree.Email = "", "  X@Example.Invalid "
	got, err := MergeSecrets(old, in, nil)
	if err != nil || got.TimeTree.Password != "TT-OLD" {
		t.Fatalf("same e-mail: %v %q", err, got.TimeTree.Password)
	}
	// A new password wins.
	in.TimeTree.Password = "TT-NEW"
	if got, err = MergeSecrets(old, in, nil); err != nil || got.TimeTree.Password != "TT-NEW" {
		t.Fatalf("new password: %v %q", err, got.TimeTree.Password)
	}
	// Changed e-mail, enabled, no password: asked for again.
	in = old.Clone()
	in.TimeTree.Password, in.TimeTree.Email = "", "y@example.invalid"
	_, err = MergeSecrets(old, in, nil)
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "timetree.password" ||
		fe.Text != "Die E-Mail-Adresse wurde geändert – bitte das TimeTree-Passwort erneut eingeben." {
		t.Fatalf("changed e-mail: %v", err)
	}
	if strings.Contains(fe.Text+fe.Msg, "example.invalid") || strings.Contains(fe.Text+fe.Msg, "TT-OLD") {
		t.Error("error leaks")
	}
	// Changed e-mail but switched off: no error, the old password is not carried over.
	in.TimeTree.Enabled = false
	got, err = MergeSecrets(old, in, nil)
	if err != nil || got.TimeTree.Password != "" {
		t.Fatalf("changed e-mail, off: %v %q", err, got.TimeTree.Password)
	}
	// Clear.
	in = old.Clone()
	in.TimeTree.Password = ""
	got, err = MergeSecrets(old, in, []string{SecretTimeTreePassword})
	if err != nil || got.TimeTree.Password != "" {
		t.Fatalf("clear: %v %q", err, got.TimeTree.Password)
	}
	if err := got.Validate(); err == nil {
		t.Error("enabled without a password validates")
	}
	// Clearing wins over a value given.
	in.TimeTree.Password = "TT-NEW"
	if got, _ = MergeSecrets(old, in, []string{"timetree.password"}); got.TimeTree.Password != "" {
		t.Error("clear lost against a given value")
	}
}
