package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

const (
	sessionCookie  = "reloaded_session"
	csrfHeader     = "X-CSRF-Token"
	maxConfigBody  = 64 << 10
	itemsTimeout   = 8 * time.Second
	contentPolicy  = "default-src 'self'; img-src 'self' data:; script-src 'self'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	staleMessage   = "Die Einstellungen wurden inzwischen geändert (am Gerät oder in einem anderen Fenster). Nichts wurde gespeichert – bitte die Seite neu laden."
	invalidMessage = "Ungültige Eingabe."
	outsideMessage = "Konfiguration wurde von außen geändert – Seite neu laden"
)

//go:embed web/*
var staticFiles embed.FS

// staticRoutes are the page's files: path → file and content type.
var staticRoutes = map[string][2]string{
	"/":        {"web/index.html", "text/html; charset=utf-8"},
	"/app.js":  {"web/app.js", "text/javascript; charset=utf-8"},
	"/app.css": {"web/app.css", "text/css; charset=utf-8"},
	langPath:   {"", "text/javascript; charset=utf-8"}, // made by langJS

	// The help pages, Markdown the page renders itself.
	"/help/bedienung.md":     {"web/help/bedienung.md", "text/markdown; charset=utf-8"},
	"/help/einstellungen.md": {"web/help/einstellungen.md", "text/markdown; charset=utf-8"},
	"/help/musik.md":         {"web/help/musik.md", "text/markdown; charset=utf-8"},
	"/help/betrieb.md":       {"web/help/betrieb.md", "text/markdown; charset=utf-8"},
}

// fontPath serves the Material Design icon font the panel draws its icons with.
const fontPath = "/mdi.ttf"

// webRoute is one /web/* endpoint. Every one but login needs a session.
type webRoute struct {
	method string
	h      func(s *server, w http.ResponseWriter, r *http.Request, id, csrf string)
}

var webRoutes = map[string]webRoute{
	"/web/login":          {http.MethodPost, nil}, // handled before the session check
	"/web/logout":         {http.MethodPost, (*server).logout},
	"/web/session":        {http.MethodGet, (*server).session},
	"/web/config":         {"", nil}, // GET or PUT, below
	"/web/api-token":      {http.MethodPost, (*server).newAPIToken},
	"/web/items":          {http.MethodGet, (*server).items},
	"/web/models":         {http.MethodGet, (*server).models},
	"/web/icons":          {http.MethodGet, (*server).icons},
	"/web/restart":        {http.MethodPost, (*server).restart},
	"/web/fallback/clear": {http.MethodPost, (*server).clearFallback},
	"/web/ma/test":        {http.MethodPost, (*server).maTest},
	"/web/ma/groups":      {http.MethodGet, (*server).maGroups},
	"/web/ma/group":       {http.MethodPost, (*server).maGroup},
	"/web/radio/search":   {http.MethodGet, (*server).radioSearch},
	"/web/radio/logo":     {http.MethodGet, (*server).radioLogo},
	"/web/share":          {http.MethodGet, (*server).shareState},
	"/web/share/code":     {http.MethodPost, (*server).shareCode},
	"/web/share/join":     {http.MethodPost, (*server).shareJoin},
	"/web/share/leave":    {http.MethodPost, (*server).shareLeave},
	"/web/update":         {http.MethodGet, (*server).update},
	"/web/update/look":    {http.MethodPost, (*server).updateLook},
	"/web/update/start":   {http.MethodPost, (*server).updateStart},
	"/web/update/house":   {http.MethodGet, (*server).updateHouse},
	"/web/update/all":     {http.MethodPost, (*server).updateAll},
	"/web/diagnose":       {http.MethodGet, (*server).diagnose},
	"/web/translation":    {http.MethodGet, (*server).translation},
}

// serveWeb serves the configuration page. Order: security headers; page on (else 404); Host is an IP
// address, localhost or one of the device's names (else 421, against DNS rebinding); files; for
// /web/*: method, same origin for anything but GET (403), login, session (401), CSRF header for
// anything but GET (403). Refusals count against the failed-attempt limiter (then 429).
func (s *server) serveWeb(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	isAPI := strings.HasPrefix(r.URL.Path, "/web/")
	if isAPI {
		h.Set("Cache-Control", "no-store")
	}
	if s.o.Settings == nil || !s.o.Settings.Get().Web.Enabled {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	if !s.hostAllowed(r.Host) {
		fail(w, http.StatusMisdirectedRequest, "unbekannter Hostname")
		return
	}
	if f, ok := staticRoutes[r.URL.Path]; ok {
		if !method(w, r, http.MethodGet) {
			return
		}
		b, err := page(r.URL.Path, f[0], board.Short, board.HasRing)
		if err != nil {
			fail(w, http.StatusInternalServerError, "interner Fehler")
			return
		}
		h.Set("Content-Type", f[1])
		h.Set("Cache-Control", "no-cache") // the language may change
		_, _ = w.Write(b)
		return
	}
	if r.URL.Path == fontPath { // the icon font, for the tile icons the page offers
		if !method(w, r, http.MethodGet) {
			return
		}
		h.Set("Content-Type", "font/ttf")
		h.Set("Cache-Control", "max-age=86400")
		_, _ = w.Write(mdi.Font)
		return
	}
	rt, ok := webRoutes[r.URL.Path]
	if !isAPI || !ok {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	if r.URL.Path == "/web/config" {
		switch r.Method {
		case http.MethodGet:
			rt.h = (*server).getConfig
		case http.MethodPut:
			rt.h = (*server).putConfig
		default:
			w.Header().Set("Allow", "GET, PUT")
			fail(w, http.StatusMethodNotAllowed, "Methode nicht erlaubt")
			return
		}
		rt.method = r.Method
	}
	if !method(w, r, rt.method) {
		return
	}
	if r.Method != http.MethodGet && !sameOrigin(r) {
		s.refuse(w, http.StatusForbidden, "Anfrage von einer fremden Seite")
		return
	}
	if r.URL.Path == "/web/login" {
		s.login(w, r)
		return
	}
	var id, csrf string
	if c, err := r.Cookie(sessionCookie); err == nil && s.o.Sessions != nil {
		id = c.Value
		csrf, ok = s.o.Sessions.Check(id)
	} else {
		ok = false
	}
	if !ok {
		s.refuse(w, http.StatusUnauthorized, "nicht angemeldet")
		return
	}
	if r.Method != http.MethodGet {
		got := r.Header.Get(csrfHeader)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(csrf)) != 1 {
			s.refuse(w, http.StatusForbidden, "Sicherheitsprüfung fehlgeschlagen – bitte die Seite neu laden")
			return
		}
	}
	rt.h(s, w, r, id, csrf)
}

// refuse answers a failed attempt with code, or 429 once the failed attempts exceed their limit.
func (s *server) refuse(w http.ResponseWriter, code int, msg string) {
	if !s.fails.allow() {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "zu viele Anfragen")
		return
	}
	fail(w, code, msg)
}

// hostAllowed reports whether host (the Host header, maybe with a port) is an IP address,
// localhost or one of the device's names. A name an attacker's DNS points at the device is not.
func (s *server) hostAllowed(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if h == "" {
		return false
	}
	if net.ParseIP(h) != nil || h == "localhost" {
		return true
	}
	for _, n := range s.o.Hostnames {
		if n != "" && strings.EqualFold(h, strings.TrimSuffix(n, ".")) {
			return true
		}
	}
	return false
}

// sameOrigin reports whether the request comes from a page of this server: Origin (or, without it,
// Referer) names the same host and port as Host.
func sameOrigin(r *http.Request) bool {
	src := r.Header.Get("Origin")
	if src == "" {
		src = r.Header.Get("Referer")
	}
	if src == "" || src == "null" {
		return false
	}
	u, err := url.Parse(src)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

type loginReq struct {
	Code  string `json:"code"`
	Token string `json:"token"`
}

// login takes the code shown on the device or the API token and starts a session. Every attempt
// counts against the failed-attempt limiter.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if !s.fails.allow() {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "zu viele Anfragen")
		return
	}
	var q loginReq
	if !decode(w, r, &q) {
		return
	}
	code := strings.Map(func(c rune) rune {
		if c == ' ' || c == '\u00a0' {
			return -1
		}
		return c
	}, q.Code)
	var ok bool
	switch {
	case code != "" && q.Token == "":
		ok = s.o.Codes != nil && s.o.Codes.Check(code)
	case q.Token != "" && code == "":
		ok = s.tokenOK(q.Token)
	default:
		fail(w, http.StatusBadRequest, "Code oder Token angeben")
		return
	}
	if !ok {
		fail(w, http.StatusUnauthorized, "Code oder Token falsch (ein Code gilt 5 Minuten und nur einmal)")
		return
	}
	if s.o.Sessions == nil {
		fail(w, http.StatusServiceUnavailable, "Anmeldung nicht verfügbar")
		return
	}
	id, csrf := s.o.Sessions.Create()
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: id, Path: "/", MaxAge: int(sessionLife / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]string{"csrf": csrf})
}

// tokenOK compares with the current API token by digest, so neither content nor length leaks.
func (s *server) tokenOK(tok string) bool {
	cur := s.o.Settings.Get().API.Token
	if cur == "" || tok == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(cur))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (s *server) logout(w http.ResponseWriter, _ *http.Request, id, _ string) {
	s.o.Sessions.Delete(id)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) session(w http.ResponseWriter, _ *http.Request, _, csrf string) {
	writeJSON(w, http.StatusOK, map[string]string{"csrf": csrf})
}

type configAnswer struct {
	Config   config.Config   `json:"config"`
	Secrets  map[string]bool `json:"secrets"`
	Fallback string          `json:"fallback"`
	Revision string          `json:"revision"`
	// TECHO5 is the TECHO5 version on this Show; Tested are the versions reloaded was tested on.
	TECHO5 TECHO5   `json:"techo5"`
	Tested []string `json:"techo5_tested"`
	// AirPlay is the receiver's state (left out where the daemon has none).
	AirPlay *AirPlay `json:"airplay,omitempty"`
	// WakeEngine is the state of Amazon's wake word engine (left out while it is not chosen).
	WakeEngine string `json:"wake_engine,omitempty"`
	// TimeTree is the TimeTree link's state (left out where the daemon has none).
	TimeTree *TimeTree `json:"timetree_status,omitempty"`
	// NearestFound is the other devices found in the home network.
	NearestFound []nearest.Peer `json:"nearest_found,omitempty"`
	// Languages are the ones the device can speak.
	Languages []i18n.Language `json:"languages"`
}

// getConfig answers the configuration without its secrets (which are only reported as set or not)
// and the revision a later PUT must name.
func (s *server) getConfig(w http.ResponseWriter, _ *http.Request, _, _ string) {
	c, rev := s.o.Settings.Current()
	red, set := config.Redact(c)
	a := configAnswer{Config: red, Secrets: set, Revision: rev, TECHO5: s.o.TECHO5, Tested: s.o.TECHO5Tested, Languages: i18n.Languages}
	if a.Tested == nil {
		a.Tested = []string{}
	}
	if s.o.Fallback != nil {
		a.Fallback = s.o.Fallback()
	}
	if s.o.WakeEngine != nil {
		a.WakeEngine = s.o.WakeEngine()
	}
	if s.o.AirPlay != nil {
		if st := s.o.AirPlay(); st != nil {
			c := *st
			c.Error = i18n.T(c.Error)
			a.AirPlay = &c
		}
	}
	if s.o.NearestFound != nil {
		a.NearestFound = s.o.NearestFound()
	}
	if s.o.TimeTree != nil {
		if st := s.o.TimeTree(); st != nil {
			c := *st
			c.Error = i18n.T(c.Error)
			a.TimeTree = &c
		}
	}
	writeJSON(w, http.StatusOK, a)
}

type putReq struct {
	Config   config.Config `json:"config"`
	Clear    []string      `json:"clear"`
	Revision string        `json:"revision"`
}

// putConfig saves the form: empty secrets keep the stored ones, clear empties the named ones. It is
// refused (409, nothing saved) when the configuration changed since the form's revision was read.
// A changed or cleared API token ends every other session of the page, as a new one does (P5-R19).
func (s *server) putConfig(w http.ResponseWriter, r *http.Request, id, _ string) {
	var q putReq
	if !decodeMax(w, r, &q, maxConfigBody) {
		return
	}
	// openHAB is asked before the save, outside the settings lock, and only when a trigger item is
	// new or changed; unreachable: saved unchecked.
	items, checkTriggers := s.triggerItems(r.Context(), newTriggers(s.o.Settings.Get().Cameras, q.Config.Cameras))
	tokenChanged := false
	restart, rev, err := s.o.Settings.UpdateIf(q.Revision, func(c *config.Config) error {
		m, err := config.MergeSecrets(*c, q.Config, q.Clear)
		if err != nil {
			return err
		}
		if err := sharedTrigger(m.Cameras); err != nil {
			return err
		}
		if checkTriggers {
			if err := checkCameraTriggers(newTriggers(c.Cameras, m.Cameras), items); err != nil {
				return err
			}
		}
		tokenChanged = m.API.Token != c.API.Token
		*c = m
		return nil
	})
	if !s.saved(w, err) {
		return
	}
	if tokenChanged {
		s.o.Sessions.DeleteAllExcept(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restart": nonNil(restart), "revision": rev})
}

// saved answers a failed save (409 stale, 400 with the field, 500) and reports whether err is nil.
func (s *server) saved(w http.ResponseWriter, err error) bool {
	var fe *config.FieldError
	switch {
	case err == nil:
		return true
	case errors.Is(err, settings.ErrChangedOutside):
		fail(w, http.StatusConflict, outsideMessage) // the daemon restarts to load the new file
	case errors.Is(err, settings.ErrStale):
		fail(w, http.StatusConflict, staleMessage)
	case errors.As(err, &fe):
		msg := fe.Text // German, never the entered value (the English Msg is for the log)
		if msg == "" {
			msg = invalidMessage
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"field": fe.Field, "error": i18n.T(msg)})
	default:
		slog.Warn("web: configuration not saved", "err", err)
		fail(w, http.StatusInternalServerError, "Speichern fehlgeschlagen")
	}
	return false
}

// German answers for a camera's trigger item that openHAB has not or not as a Switch (W-R6), and for
// one another camera already has (%s: that camera's name).
const (
	msgTriggerMissing   = "Das Item gibt es nicht"
	msgTriggerNotSwitch = "Nur Schalter (Switch) sind erlaubt"
	msgTriggerShared    = "Dieses Item löst schon die Kamera „%s“ aus – bitte ein anderes wählen"
)

// newTriggers is the cameras of cams whose trigger item is set and new or changed against old: only
// those are checked against openHAB on save, so an item that vanished from openHAB since it was
// saved does not block an unrelated change (the daemon warns about it when it runs).
func newTriggers(old, cams map[string]config.Camera) map[string]config.Camera {
	out := map[string]config.Camera{}
	for name, c := range cams {
		if c.TriggerItem != "" && (old == nil || old[name].TriggerItem != c.TriggerItem) {
			out[name] = c
		}
	}
	return out
}

// sharedTrigger answers a *config.FieldError when two cameras have the same trigger item: the field
// is the later camera by name, the text names the earlier one.
func sharedTrigger(cams map[string]config.Camera) error {
	names := make([]string, 0, len(cams))
	for name := range cams {
		names = append(names, name)
	}
	sort.Strings(names)
	first := map[string]string{}
	for _, name := range names {
		item := cams[name].TriggerItem
		if item == "" {
			continue
		}
		if other, ok := first[item]; ok {
			field := "cameras." + name + ".trigger_item"
			return &config.FieldError{Field: field, Msg: "config: " + field + " is already camera " + other + "'s trigger", Text: i18n.F(msgTriggerShared, other)}
		}
		first[item] = name
	}
	return nil
}

// triggerItems reads openHAB's items when a camera in cams has a trigger item; check is false when
// there is none or openHAB cannot be read: then the trigger items are saved unchecked, and the
// daemon checks them again when it runs (and logs what it finds).
func (s *server) triggerItems(ctx context.Context, cams map[string]config.Camera) (items []openhab.Item, check bool) {
	has := false
	for _, c := range cams {
		has = has || c.TriggerItem != ""
	}
	if !has || s.o.Items == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, itemsTimeout)
	defer cancel()
	items, err := s.o.Items(ctx)
	if err != nil {
		slog.Warn("web: camera trigger items not checked, openHAB not reachable", "err", err)
		return nil, false
	}
	return items, true
}

// checkCameraTriggers answers a *config.FieldError for the first camera (by name) whose trigger
// item is not one of items or no Switch.
func checkCameraTriggers(cams map[string]config.Camera, items []openhab.Item) error {
	bad := camera.CheckTriggers(cams, items)
	names := make([]string, 0, len(bad))
	for name := range bad {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		field := "cameras." + name + ".trigger_item"
		switch err := bad[name]; {
		case errors.Is(err, camera.ErrTriggerMissing):
			return &config.FieldError{Field: field, Msg: "config: " + field + " is not an openHAB item", Text: msgTriggerMissing}
		case errors.Is(err, camera.ErrTriggerNotSwitch):
			return &config.FieldError{Field: field, Msg: "config: " + field + " is not a Switch item", Text: msgTriggerNotSwitch}
		}
	}
	return nil
}

type tokenReq struct {
	Revision string `json:"revision"`
}

// newAPIToken makes a new API token (32 random bytes, base64url), saves it and answers it this once.
// With the form's revision the change is made only on top of that revision and the answer has the
// new one; without, it is made on top of whatever is current and no revision is answered. Every
// other session of the page ends (one may have been opened with the old token).
func (s *server) newAPIToken(w http.ResponseWriter, r *http.Request, id, _ string) {
	var q tokenReq
	if r.ContentLength != 0 && !decode(w, r, &q) {
		return
	}
	tok := randomToken()
	set := func(c *config.Config) error { c.API.Token = tok; return nil }
	var (
		restart []string
		rev     string
		err     error
	)
	if q.Revision != "" {
		restart, rev, err = s.o.Settings.UpdateIf(q.Revision, set)
	} else {
		restart, err = s.o.Settings.Update(set)
	}
	if !s.saved(w, err) {
		return
	}
	s.o.Sessions.DeleteAllExcept(id)
	a := map[string]any{"token": tok, "restart": nonNil(restart)}
	if rev != "" {
		a["revision"] = rev
	}
	writeJSON(w, http.StatusOK, a)
}

type webItem struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Writable bool   `json:"writable"`
}

// items lists openHAB's items by name: name, label, type and whether it takes commands; no state.
// ?type=T lists only the items of type T.
func (s *server) items(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Items == nil {
		fail(w, http.StatusServiceUnavailable, "openHAB nicht verfügbar")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), itemsTimeout)
	defer cancel()
	list, err := s.o.Items(ctx)
	if errors.Is(err, openhab.ErrNotConfigured) {
		fail(w, http.StatusServiceUnavailable, "openHAB ist noch nicht eingerichtet – bitte unter „openHAB“ Adresse und Token eintragen")
		return
	}
	if err != nil {
		slog.Warn("web: openHAB items not read", "err", err)
		fail(w, http.StatusBadGateway, "openHAB nicht erreichbar")
		return
	}
	typ := r.URL.Query().Get("type") // e.g. "Switch" for the cameras' trigger chooser; exact
	out := make([]webItem, 0, len(list))
	for _, it := range list {
		if typ != "" && it.Type != typ {
			continue
		}
		out = append(out, webItem{Name: it.Name, Label: it.Label, Type: it.Type, Writable: writable(it)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, out)
}

// writable reports whether the item takes commands: a switch, dimmer, rollershutter, number, string,
// color or player, or a group of those; a contact, date or image does not.
func writable(it openhab.Item) bool {
	t := it.Type
	if t == "Group" {
		t = it.GroupType
	}
	t, _, _ = strings.Cut(t, ":") // Number:Temperature
	switch t {
	case "Switch", "Dimmer", "Rollershutter", "Number", "String", "Color", "Player":
		return true
	}
	return false
}

func (s *server) models(w http.ResponseWriter, _ *http.Request, _, _ string) {
	var m []string
	if s.o.Models != nil {
		m = s.o.Models()
	}
	writeJSON(w, http.StatusOK, nonNil(m))
}

func (s *server) restart(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.Restart == nil {
		fail(w, http.StatusServiceUnavailable, "Neustart nicht verfügbar")
		return
	}
	s.o.Restart()
	writeJSON(w, http.StatusAccepted, map[string]bool{"restart": true})
}

// clearFallback deletes the record of why TECHO5 took over last, so the page stops showing it.
func (s *server) clearFallback(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.ClearFallback == nil {
		fail(w, http.StatusServiceUnavailable, "nicht verfügbar")
		return
	}
	if err := s.o.ClearFallback(); err != nil {
		slog.Warn("web: fallback record not cleared", "err", err)
		fail(w, http.StatusInternalServerError, "Der Hinweis konnte nicht gelöscht werden.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cleared": true})
}

// nonNil makes a nil list an empty one, so it is [] in JSON.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
