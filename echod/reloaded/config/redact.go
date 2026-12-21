package config

import (
	"fmt"
	"net/url"
	"strings"
)

// Names of the secrets, as Redact reports them and MergeSecrets accepts them to clear.
const (
	SecretGeminiKey        = "gemini.api_key"
	SecretOpenHABToken     = "openhab.token"
	SecretAPIToken         = "api.token"
	SecretMAToken          = "music_assistant.token"
	SecretTimeTreePassword = "timetree.password"
	cameraSecretPrefix     = "cameras."
	cameraSecretSuffix     = ".password"
	maxSecretNameLength    = 64 // what an error quotes of an unknown name
)

// CameraSecret is the name of the password of the camera called name.
func CameraSecret(name string) string { return cameraSecretPrefix + name + cameraSecretSuffix }

// Redact returns a copy of c with every secret emptied (Gemini key, openHAB token, API token,
// Music Assistant token, TimeTree password, camera passwords) and, for each, whether it is set.
func Redact(c Config) (Config, map[string]bool) {
	r := c.Clone()
	set := map[string]bool{
		SecretGeminiKey:        r.Gemini.APIKey != "",
		SecretOpenHABToken:     r.OpenHAB.Token != "",
		SecretAPIToken:         r.API.Token != "",
		SecretMAToken:          r.MusicAssistant.Token != "",
		SecretTimeTreePassword: r.TimeTree.Password != "",
	}
	r.Gemini.APIKey, r.OpenHAB.Token, r.API.Token = "", "", ""
	r.MusicAssistant.Token = ""
	r.TimeTree.Password = ""
	r.MusicAssistant.URL = stripUserinfo(r.MusicAssistant.URL)
	r.OpenHAB.URL = stripUserinfo(r.OpenHAB.URL)
	for i, st := range r.Radio.Favorites {
		r.Radio.Favorites[i].URL = stripUserinfo(st.URL)
	}
	for name, cam := range r.Cameras {
		set[CameraSecret(name)] = cam.Password != ""
		cam.Password = ""
		if i := strings.LastIndex(cam.Host, "@"); i >= 0 {
			cam.Host = cam.Host[i+1:]
		}
		r.Cameras[name] = cam
	}
	return r, set
}

// stripUserinfo drops a user name and password from an address (Validate refuses them; this keeps
// one out of every answer even so). An address that does not parse but has an "@" is emptied.
func stripUserinfo(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if u.User == nil {
		return s
	}
	u.User = nil
	return u.String()
}

// MergeSecrets takes a configuration that came back from a form (secrets write-only): an empty
// secret in in keeps old's (a camera's password only if old has a camera of the same name). clear
// names the secrets to empty instead; only the API token, the Music Assistant token, the TimeTree password and
// camera passwords may be cleared (the daemon needs the others), anything else is an error. Clearing wins
// over a value given in in. Neither old nor in is changed.
//
// A kept secret must not follow a changed address to another server: the openHAB token is kept only
// while openhab.url keeps its scheme, host and port, a camera's password only while its host stays
// the same. Otherwise the empty field is a *FieldError asking for the secret again. The Music
// Assistant token follows the same rule but without an error: a new address with an empty token
// leaves the token empty. The TimeTree password is kept only while the e-mail stays the same (ignoring case
// and blanks); a changed e-mail of an enabled section is a *FieldError asking for it again. The Gemini key
// goes to a fixed server; the API token is only received.
func MergeSecrets(old, in Config, clear []string) (Config, error) {
	c := in.Clone()
	keep := func(cur *string, prev string) {
		if *cur == "" {
			*cur = prev
		}
	}
	cleared := map[string]bool{}
	for _, k := range clear {
		cleared[k] = true
	}
	keep(&c.Gemini.APIKey, old.Gemini.APIKey)
	if c.OpenHAB.Token == "" && old.OpenHAB.Token != "" && !sameOrigin(old.OpenHAB.URL, c.OpenHAB.URL) {
		return Config{}, &FieldError{Field: SecretOpenHABToken,
			Msg:  "config: openhab.url changed its server, openhab.token must be entered again",
			Text: "Die openHAB-Adresse zeigt auf einen anderen Server – bitte den Token erneut eingeben."}
	}
	keep(&c.OpenHAB.Token, old.OpenHAB.Token)
	keep(&c.API.Token, old.API.Token)
	c.MusicAssistant.URL = strings.TrimSpace(c.MusicAssistant.URL) // stored trimmed, compared trimmed
	if c.MusicAssistant.Token == "" && sameOrigin(old.MusicAssistant.URL, c.MusicAssistant.URL) {
		c.MusicAssistant.Token = old.MusicAssistant.Token
	}
	c.TimeTree.Email = strings.TrimSpace(c.TimeTree.Email)
	if c.TimeTree.Password == "" && old.TimeTree.Password != "" {
		switch {
		case strings.EqualFold(c.TimeTree.Email, strings.TrimSpace(old.TimeTree.Email)):
			c.TimeTree.Password = old.TimeTree.Password
		case c.TimeTree.Enabled && !cleared[SecretTimeTreePassword]:
			return Config{}, &FieldError{Field: SecretTimeTreePassword,
				Msg:  "config: timetree.email changed, timetree.password must be entered again",
				Text: "Die E-Mail-Adresse wurde geändert – bitte das TimeTree-Passwort erneut eingeben."}
		}
	}
	for name, cam := range c.Cameras {
		prev, ok := old.Cameras[name]
		if !ok || cam.Password != "" || prev.Password == "" {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(cam.Host), strings.TrimSpace(prev.Host)) {
			if cleared[CameraSecret(name)] {
				continue
			}
			return Config{}, &FieldError{Field: CameraSecret(name),
				Msg:  "config: camera host changed, its password must be entered again",
				Text: "Die Adresse der Kamera wurde geändert – bitte das Passwort erneut eingeben."}
		}
		cam.Password = prev.Password
		c.Cameras[name] = cam
	}
	for _, k := range clear {
		switch {
		case k == SecretAPIToken:
			c.API.Token = ""
		case k == SecretMAToken:
			c.MusicAssistant.Token = ""
		case k == SecretTimeTreePassword:
			c.TimeTree.Password = ""
		case strings.HasPrefix(k, cameraSecretPrefix) && strings.HasSuffix(k, cameraSecretSuffix) &&
			len(k) > len(cameraSecretPrefix)+len(cameraSecretSuffix):
			name := strings.TrimSuffix(strings.TrimPrefix(k, cameraSecretPrefix), cameraSecretSuffix)
			cam, ok := c.Cameras[name]
			if !ok {
				return Config{}, &FieldError{Field: clip(k), Msg: fmt.Sprintf("config: %q: there is no camera of that name", clip(k)),
					Text: "Diese Kamera gibt es nicht."}
			}
			cam.Password = ""
			c.Cameras[name] = cam
		default:
			return Config{}, &FieldError{Field: clip(k), Msg: fmt.Sprintf("config: %q cannot be cleared", clip(k)),
				Text: "Dieses Feld kann nicht geleert werden."}
		}
	}
	return c, nil
}

// sameOrigin reports whether two addresses name the same server: scheme, host and port (the
// scheme's default port when none is written). Addresses that do not parse are not the same.
func sameOrigin(a, b string) bool {
	ua, err1 := url.Parse(strings.TrimSpace(a))
	ub, err2 := url.Parse(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		switch strings.ToLower(u.Scheme) {
		case "http":
			return "80"
		case "https":
			return "443"
		}
		return ""
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Hostname(), ub.Hostname()) && port(ua) == port(ub)
}

// clip shortens a name from outside for an error message.
func clip(s string) string {
	if len(s) > maxSecretNameLength {
		return s[:maxSecretNameLength] + "…"
	}
	return s
}

// SameServer reports whether two addresses name the same server (scheme, host and port); the saved
// token of a server goes to no other.
func SameServer(a, b string) bool { return sameOrigin(a, b) }
