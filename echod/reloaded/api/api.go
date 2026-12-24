// Package api is the local HTTP server (port 8181): the token-protected interface openHAB calls for
// announcements and the doorbell camera (/api/*), and the configuration page (everything else).
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

const (
	maxBody     = 8 << 10
	maxText     = 500
	maxSeconds  = 600
	rateBurst   = 10
	ratePerSec  = 10.0
	readHeader  = 5 * time.Second
	readTimeout = 10 * time.Second
	writeTimout = 10 * time.Second
)

// Announcer queues announcements (announce.Announcer).
type Announcer interface {
	Enqueue(announce.Request) error
}

// Viewer shows and closes the camera view (camera.Viewer). Open with a duration of 0 uses the
// camera's configured view_seconds.
type Viewer interface {
	Open(name string, d time.Duration) error
	Close()
}

// Status is the answer of GET /api/status.
type Status struct {
	Version    string `json:"version"`
	UptimeS    int64  `json:"uptime_s"`
	Speaking   bool   `json:"speaking"`
	CameraOpen bool   `json:"camera_open"`
	Music      Music  `json:"music"`
	// AirPlay is the receiver's state; nil (left out) where the daemon has none.
	AirPlay *AirPlay `json:"airplay,omitempty"`
	// MusicAssistant is the link to Music Assistant; nil (left out) where the daemon has none.
	MusicAssistant *MusicAssistant `json:"music_assistant,omitempty"`
	// TECHO5 is the TECHO5 version on this Show and whether reloaded was tested on it; nil (left out)
	// where the daemon has none.
	TECHO5 *TECHO5 `json:"techo5,omitempty"`
	// OpenHAB is OpenHABNotConfigured while openhab.url is empty; "" (left out) otherwise.
	OpenHAB string `json:"openhab,omitempty"`
}

// OpenHABNotConfigured is Status.OpenHAB of a Show without an openHAB address.
const OpenHABNotConfigured = "not_configured"

// TECHO5 is the TECHO5 version read from the Show ("" if it could not be read) and whether reloaded
// was tested on it.
type TECHO5 struct {
	Version   string `json:"version"`
	Supported bool   `json:"supported"`
}

// MusicAssistant is how the daemon gets on with Music Assistant: Configured is address and token set,
// Reachable that it answered the last question, PlayerFound that it knows the Show as a player. Error
// is a German sentence about the last failure ("" if the last question went well), never an address,
// a token or anything Music Assistant said.
type MusicAssistant struct {
	Configured  bool   `json:"configured"`
	Reachable   bool   `json:"reachable"`
	PlayerFound bool   `json:"player_found"`
	Error       string `json:"error"`
}

// TimeTree is the read-only TimeTree link for the page: Available is the link switched on with an
// account set, Connected that the last sign-in worked, Calendars how many calendars it reads, Synced
// the time of the last good sync (RFC 3339, "" if none yet). Error is a German sentence about the
// last failure ("" if it went well), never an address, a name, a password or anything TimeTree said.
type TimeTree struct {
	Available bool   `json:"available"`
	Connected bool   `json:"connected"`
	Calendars int    `json:"calendars"`
	Synced    string `json:"synced"`
	Error     string `json:"error"`
}

// AirPlay is the AirPlay receiver's state. Mode is the receiver running or last started (airplay2 or
// classic); ClassicAvailable says the classic receiver exists on this Show. Error is a German
// sentence, never a name or an address.
type AirPlay struct {
	Enabled          bool   `json:"enabled"`
	Running          bool   `json:"running"`
	Mode             string `json:"mode"`
	ClassicAvailable bool   `json:"classic_available"`
	Error            string `json:"error"`
}

// Music is what the music player does. Source is "radio", "airplay" or "" (nothing active);
// Playing is false when nothing is active or the source is paused. Volume is the device volume
// 0-10 (music and replies). Station is the radio station's name. Sender is the name an AirPlay sender
// gives itself, cleaned for showing (display.CleanText); FromMA says Music Assistant sends.
type Music struct {
	Playing bool   `json:"playing"`
	Source  string `json:"source"`
	Station string `json:"station,omitempty"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Sender  string `json:"sender,omitempty"`
	FromMA  bool   `json:"from_ma,omitempty"`
	Volume  int    `json:"volume"`
	// Error is why the last source ended on its own, as a German sentence without addresses; ""
	// after a stop, a new start or while one plays.
	Error string `json:"error"`
}

// Options is what NewServer serves.
type Options struct {
	// API holds the token of /api/*; without one /api/* answers 404.
	API       config.API
	Announcer Announcer
	Viewer    Viewer
	// Status answers GET /api/status (nil: 500).
	Status func() Status
	// Settings is the running configuration; without it (or with web.enabled false) the
	// configuration page is off and only /api/* answers.
	Settings *settings.Store
	// Items lists openHAB's items for the page (names, labels, types).
	Items func(ctx context.Context) ([]openhab.Item, error)
	// Models lists the installed wake word models.
	Models func() []string
	// WakeEngine is the state of Amazon's wake word engine for the page ("starting", "running",
	// "failed"; "" if it is not chosen); nil: none.
	WakeEngine func() string
	Codes      *LoginCodes
	Sessions   *Sessions
	// Hostnames are the names the page may be called by besides IP addresses and localhost (the
	// device's name and <name>.local); any other Host is refused (DNS rebinding).
	Hostnames []string
	// Restart asks the daemon to start again (POST /web/restart).
	Restart func()
	// Now is the clock of the rate limits; nil is time.Now.
	Now func() time.Time
	// Fallback is why TECHO5 took over last ("" if it did not); nil is "".
	Fallback func() string
	// TECHO5 is the TECHO5 version of this Show (read once at start); TECHO5Tested are the versions
	// reloaded was tested on. The page notes a known but untested version.
	TECHO5       TECHO5
	TECHO5Tested []string
	// ClearFallback deletes that record (POST /web/fallback/clear); nil: the route answers 503.
	ClearFallback func() error
	// MATest tries the connection to Music Assistant with the given address, token and player name or
	// id (POST /web/ma/test); nil: the route answers 404.
	MATest func(ctx context.Context, url, token, player string) MATestResult
	// MAGroups manages Music Assistant's groups with the saved address and token (GET /web/ma/groups,
	// POST /web/ma/group); nil: not set up, the routes answer 404.
	MAGroups MAGroups
	// AirPlay is the AirPlay receiver's state for the page; nil (or a nil answer): none shown.
	AirPlay func() *AirPlay
	// TimeTree is the TimeTree link's state for the page; nil (or a nil answer): none shown.
	TimeTree func() *TimeTree
	// RadioSearch finds stations in Radio-Browser for the settings page (GET /web/radio/search); nil:
	// the route answers 404.
	RadioSearch func(ctx context.Context, q string) ([]RadioHit, error)
	// RadioLogo is the station logo of an internet address as PNG, false if there is none (GET
	// /web/radio/logo); nil: the route answers 404.
	RadioLogo func(ctx context.Context, u string) ([]byte, bool)
	// Nearest takes the wake word claims of the other devices (POST /nearest); nil: 404.
	Nearest http.Handler
	// NearestFound is the other devices found in the home network, for the page; nil: none.
	NearestFound func() []nearest.Peer
	// Share keeps the settings the devices share the same (POST /share; the page's /web/share); nil: 404.
	Share *share.Sync
	// Translation is how far the language in use is translated; nil: nothing to translate.
	Translation func() i18n.Job
	// Update looks for a newer version (GET /web/update); nil: 404.
	Update *update.Checker
	// Updater installs one (POST /web/update); nil: the page only tells.
	Updater *update.Installer
	// Diagnose is the text for a bug report (GET /web/diagnose); nil: 404.
	Diagnose func() string
}

type server struct {
	o      Options
	digest [sha256.Size]byte
	lim    *limiter // requests with the token
	fails  *limiter // requests without (or with a wrong) token, failed logins, sessions, CSRF tokens
	// maLimit is the connection tests per session.
	maLimit maTestLimit
	// radioSlots holds a place for each station search running (at most radioSearches).
	radioSlots chan struct{}
}

// New returns the handler of /api/* alone (no configuration page). Every request is authenticated,
// then rate limited, then routed. Requests with the token and requests without it have separate
// limits, so a flood of failed attempts cannot make openHAB's calls fail. A nil status makes GET
// /api/status answer 500.
func New(cfg config.API, a Announcer, v Viewer, status func() Status) http.Handler {
	return NewServer(Options{API: cfg, Announcer: a, Viewer: v, Status: status})
}

func newHandler(cfg config.API, a Announcer, v Viewer, status func() Status, now func() time.Time) http.Handler {
	return NewServer(Options{API: cfg, Announcer: a, Viewer: v, Status: status, Now: now})
}

// NewServer returns the handler of the whole server: /api/* as New (404 without an API token) and
// the configuration page on every other path while web.enabled is on.
func NewServer(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &server{o: o, digest: sha256.Sum256([]byte(o.API.Token)), lim: newLimiter(o.Now), fails: newLimiter(o.Now),
		radioSlots: make(chan struct{}, radioSearches)}
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }

// ServeHTTP routes and logs each request: method, path, status and time, never a body.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &recorder{ResponseWriter: w, code: http.StatusOK}
	extra := -1 // text length of an announcement, for the log
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		if s.o.API.Token == "" {
			fail(rec, http.StatusNotFound, "nicht gefunden")
		} else {
			s.serve(rec, r, &extra)
		}
	} else if r.URL.Path == nearest.Path && s.o.Nearest != nil {
		s.o.Nearest.ServeHTTP(rec, r) // only from the configured devices
	} else if r.URL.Path == share.Path && s.o.Share != nil {
		s.o.Share.ServeHTTP(rec, r) // only with the code or the key
	} else {
		s.serveWeb(rec, r)
	}
	args := []any{"method", r.Method, "path", r.URL.Path, "status", rec.code, "ms", time.Since(start).Milliseconds()}
	if extra >= 0 {
		args = append(args, "text_len", extra)
	}
	level := slog.LevelInfo
	switch rec.code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusMisdirectedRequest, http.StatusTooManyRequests:
		level = slog.LevelDebug // a flood must not fill the log
	}
	slog.Log(r.Context(), level, "api: request", args...)
}

func (s *server) serve(w http.ResponseWriter, r *http.Request, textLen *int) {
	ok := s.authorized(r)
	lim := s.lim
	if !ok {
		lim = s.fails
	}
	if !lim.allow() {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "zu viele Anfragen")
		return
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		fail(w, http.StatusUnauthorized, "nicht autorisiert")
		return
	}
	switch r.URL.Path {
	case "/api/announce":
		if !method(w, r, http.MethodPost) {
			return
		}
		s.announce(w, r, textLen)
	case "/api/camera":
		if !method(w, r, http.MethodPost) {
			return
		}
		s.camera(w, r)
	case "/api/camera/close":
		if !method(w, r, http.MethodPost) {
			return
		}
		s.o.Viewer.Close()
		w.WriteHeader(http.StatusNoContent)
	case "/api/status":
		if !method(w, r, http.MethodGet) {
			return
		}
		if s.o.Status == nil {
			fail(w, http.StatusInternalServerError, "interner Fehler")
			return
		}
		st := s.o.Status()
		if s.o.Settings != nil && !s.o.Settings.Get().OpenHAB.Configured() {
			st.OpenHAB = OpenHABNotConfigured
		}
		writeJSON(w, http.StatusOK, st)
	default:
		fail(w, http.StatusNotFound, "nicht gefunden")
	}
}

// authorized compares sha256 digests so neither content nor length of the token leaks through timing.
func (s *server) authorized(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	tok := ""
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		tok = strings.TrimSpace(h[7:])
	}
	d := sha256.Sum256([]byte(tok))
	ok := subtle.ConstantTimeCompare(d[:], s.digest[:]) == 1
	return ok && tok != ""
}

func method(w http.ResponseWriter, r *http.Request, m string) bool {
	if r.Method == m {
		return true
	}
	w.Header().Set("Allow", m)
	fail(w, http.StatusMethodNotAllowed, "Methode nicht erlaubt")
	return false
}

// decode reads one JSON object (at most 8 KiB, no unknown fields) into v and answers the error itself.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeMax(w, r, v, maxBody)
}

// decodeMax is decode with a limit of max bytes.
func decodeMax(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, err2 := dec.Token(); err2 != io.EOF {
			err = errors.New("trailing data")
			if isTooLarge(err2) {
				err = err2
			}
		}
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(w, http.StatusRequestEntityTooLarge, "Anfrage zu groß")
		} else {
			fail(w, http.StatusBadRequest, "ungültiges JSON")
		}
		return false
	}
	return true
}

func isTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

type announceReq struct {
	Text     string `json:"text"`
	Volume   int    `json:"volume"`
	Banner   bool   `json:"banner"`
	Doorbell bool   `json:"doorbell"`
}

func (s *server) announce(w http.ResponseWriter, r *http.Request, textLen *int) {
	var q announceReq
	if !decode(w, r, &q) {
		return
	}
	text := strings.TrimSpace(q.Text)
	n := utf8.RuneCountInString(text)
	*textLen = n
	switch {
	case n == 0:
		fail(w, http.StatusBadRequest, "Text fehlt")
		return
	case n > maxText:
		fail(w, http.StatusBadRequest, "Text zu lang (höchstens 500 Zeichen)")
		return
	case q.Volume < 0 || q.Volume > 10:
		fail(w, http.StatusBadRequest, "volume muss 0 bis 10 sein")
		return
	}
	err := s.o.Announcer.Enqueue(announce.Request{Text: text, Volume: q.Volume, Banner: q.Banner, Doorbell: q.Doorbell})
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	case errors.Is(err, announce.ErrBusy):
		fail(w, http.StatusServiceUnavailable, "Warteschlange voll")
	case errors.Is(err, announce.ErrEmpty):
		fail(w, http.StatusBadRequest, "Text fehlt")
	default:
		slog.Warn("api: announce failed", "err", err)
		fail(w, http.StatusInternalServerError, "interner Fehler")
	}
}

type cameraReq struct {
	Name    string `json:"name"`
	Seconds int    `json:"seconds"`
}

func (s *server) camera(w http.ResponseWriter, r *http.Request) {
	var q cameraReq
	if !decode(w, r, &q) {
		return
	}
	if q.Name == "" || q.Seconds < 0 {
		fail(w, http.StatusBadRequest, "name fehlt oder seconds negativ")
		return
	}
	if q.Seconds > maxSeconds {
		q.Seconds = maxSeconds
	}
	err := s.o.Viewer.Open(q.Name, time.Duration(q.Seconds)*time.Second)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	case errors.Is(err, camera.ErrUnknownCamera):
		fail(w, http.StatusNotFound, "unbekannte Kamera")
	case errors.Is(err, camera.ErrNoScreen):
		fail(w, http.StatusServiceUnavailable, "kein Bildschirm")
	default:
		slog.Warn("api: camera open failed", "err", err)
		fail(w, http.StatusInternalServerError, "interner Fehler")
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": i18n.T(msg)})
}

// limiter is a token bucket: ratePerSec tokens per second, burst rateBurst.
type limiter struct {
	mu     sync.Mutex
	now    func() time.Time
	tokens float64
	last   time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, tokens: rateBurst, last: now()}
}

func (l *limiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	if d := t.Sub(l.last).Seconds(); d > 0 {
		l.tokens += d * ratePerSec
		if l.tokens > rateBurst {
			l.tokens = rateBurst
		}
		l.last = t
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// errServePanic is Serve's error when the HTTP server's loop panicked (logged by safego).
var errServePanic = errors.New("api: server panicked")

// Serve listens on cfg.Listen until ctx ends, also without a token (then only the configuration
// page answers). An address that cannot be listened on (port in use) is returned at once.
func Serve(ctx context.Context, cfg config.API, h http.Handler) error {
	return serve(ctx, cfg, h, nil)
}

// serve is Serve; listening, if not nil, gets the address once it is listened on.
func serve(ctx context.Context, cfg config.API, h http.Handler, listening func(net.Addr)) error {
	addr := cfg.Listen
	if addr == "" {
		addr = ":8181"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := newServer(addr, h)
	errc := make(chan error, 1)
	safego.Go("api server", func() {
		err := errServePanic // if Serve panics: Serve's caller is told, not left waiting
		defer func() { errc <- err }()
		err = srv.Serve(ln)
	})
	slog.Info("api: listening", "addr", ln.Addr().String(), "api", cfg.Token != "")
	if listening != nil {
		listening(ln.Addr())
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		return nil
	}
}

// newServer is the HTTP server with the timeouts that keep slow clients from holding it. A handler's
// panic is recovered by recoverPanics, so net/http never logs its value.
func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           recoverPanics(h),
		ReadHeaderTimeout: readHeader,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimout,
	}
}

// recoverPanics answers a request whose handler panicked with 500 and logs the panic by its type
// only (net/http itself would log the value, which could hold a secret or house data). The panic
// net/http uses to abort a response (http.ErrAbortHandler) is passed on: it logs nothing.
func recoverPanics(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.Error("api: request handler panicked", "path", r.URL.Path, "panic_type", fmt.Sprintf("%T", v),
				"stack", string(debug.Stack()))
			fail(w, http.StatusInternalServerError, "interner Fehler")
		}()
		h.ServeHTTP(w, r)
	})
}
