package timetree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// Texts of the status (P9-R13). They never name an address, the e-mail or anything TimeTree
// answered. ErrTextLocked carries HH:MM, which the status replaces with the time of the next try.
const (
	ErrTextCredentials = "E-Mail oder Passwort falsch – bitte in den Einstellungen prüfen."
	ErrTextLocked      = "TimeTree hat zu viele Anmeldungen gemeldet; nächster Versuch um HH:MM."
	ErrTextLogin       = "Die Anmeldung bei TimeTree ging nicht (vielleicht verlangt TimeTree eine Bestätigung); bitte in den Einstellungen neu eintragen."
	ErrTextUnreachable = "TimeTree ist gerade nicht erreichbar."
	ErrTextChanged     = "TimeTree antwortet anders als erwartet (die inoffizielle Schnittstelle hat sich vielleicht geändert)."
)

const (
	defaultInterval = 15 * time.Minute
	maxWait         = 2 * time.Hour    // longest wait after failures (P9-R7)
	lockWait        = 60 * time.Minute // no sign-in this long after -495
	cacheVersion    = 1
)

// Options configures a Service.
type Options struct {
	Config      func() config.TimeTree // the current section
	Changed     <-chan config.Config   // a value after each change of the configuration
	Client      *Client
	SessionPath string // the session, 0600 (P9-R4)
	CachePath   string // the occurrences of the search window, 0600 (P9-R5)
	Now         func() time.Time
	Loc         *time.Location
	Interval    time.Duration // 0 = 15 min
}

// Status is how the sync is going. Error is one of the ErrText texts or "".
type Status struct {
	Available, Connected bool
	Calendars            int
	Synced               time.Time
	Error                string
	Loaded               bool // data is there (from a sync or the cache)
}

// Service syncs the TimeTree account's calendars and keeps the occurrences of the search window.
type Service struct {
	o        Options
	interval time.Duration
	tick     <-chan time.Time
	changed  chan struct{}
	// processed, when not nil, gets a value after each round of Run (a seam for tests).
	processed chan struct{}

	mu     sync.Mutex
	occ    []Occurrence
	status Status // without Available, which comes from the configuration

	// Only Run's goroutine touches what follows.
	session, sessionKey string
	account             string // the e-mail (folded) the data below belongs to
	raw                 map[string]map[string]RawEvent
	cursor              map[string]int64
	labels              map[string]map[string]color.NRGBA
	cutFrom             time.Time
	next                time.Time // no sync before
	lockedUntil         time.Time // no sign-in before
	failures            int
	blockedKey          string // no sign-in while the credentials have this key
	lastKey             string
	lastAvail           bool
	logged              string // the last state logged: "ok" or an error text
	blockedText         string // the status text of the block
	cacheSum            string // cacheSum of what the cache file holds
	cacheWrites         int    // how often the cache file was written (for tests)
}

// New returns a service for o with the cache loaded (a broken or missing one is empty).
func New(o Options) *Service { return newService(o, nil) }

func newService(o Options, tick <-chan time.Time) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Loc == nil {
		o.Loc = time.Local
	}
	s := &Service{
		o: o, interval: o.Interval, tick: tick, changed: make(chan struct{}, 1),
		raw: map[string]map[string]RawEvent{}, cursor: map[string]int64{}, labels: map[string]map[string]color.NRGBA{},
	}
	if s.interval <= 0 {
		s.interval = defaultInterval
	}
	s.loadSession()
	s.loadCache()
	cfg := s.config()
	s.lastAvail = cfg.Available()
	s.lastKey = credKey(cfg)
	s.account = foldEmail(cfg.Email)
	// A block or lock from before the restart still holds and the status says so.
	switch {
	case s.blockedKey != "" && s.blockedKey == s.lastKey:
		s.status.Error = s.blockedText
	case !s.lockedUntil.IsZero():
		s.next = s.lockedUntil
		s.status.Error = lockedText(s.lockedUntil, s.o.Loc)
	}
	return s
}

func (s *Service) config() config.TimeTree {
	if s.o.Config == nil {
		return config.TimeTree{}
	}
	return s.o.Config()
}

// Available reports whether TimeTree is set up (P9-R8).
func (s *Service) Available() bool { return s.config().Available() }

// Status is the state of the sync; the zero Status while TimeTree is not set up.
func (s *Service) Status() Status {
	if !s.Available() {
		return Status{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Available = true
	return st
}

// Changed is signalled after each sync, each change of the status and of Available.
func (s *Service) Changed() <-chan struct{} { return s.changed }

func (s *Service) signal() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// occurrences is a copy of the occurrences and the status; none while not set up.
func (s *Service) occurrences() ([]Occurrence, Status) {
	if !s.Available() {
		return nil, Status{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Available = true
	return slices.Clone(s.occ), st
}

// Run syncs at once and then every interval, waits longer after failures and syncs at once when
// the credentials change. It returns nil when ctx ends.
func (s *Service) Run(ctx context.Context) error {
	tick := s.tick
	if tick == nil {
		t := time.NewTicker(min(s.interval, time.Minute))
		defer t.Stop()
		tick = t.C
	}
	changes := s.o.Changed
	s.round(ctx, true)
	for {
		if !s.done(ctx) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick:
			s.round(ctx, false)
		case _, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
			s.reconfigure()
			s.round(ctx, false)
		}
	}
}

// done tells a test that a round is over; false when ctx ended meanwhile.
func (s *Service) done(ctx context.Context) bool {
	if s.processed == nil {
		return ctx.Err() == nil
	}
	select {
	case s.processed <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// reconfigure takes a change of the configuration: switched on or off, other credentials.
func (s *Service) reconfigure() {
	cfg := s.config()
	avail := cfg.Available()
	if avail != s.lastAvail {
		s.lastAvail = avail
		s.signal()
		if avail {
			s.next = time.Time{}
		}
	}
	key := credKey(cfg)
	if !avail || key == s.lastKey {
		return
	}
	s.lastKey = key
	// New credentials end a block and the waits after failures. A lock after -495 deliberately
	// stays until its time: TimeTree counts the sign-ins on its side, not per password.
	s.failures, s.blockedKey, s.blockedText, s.next = 0, "", "", s.lockedUntil
	s.saveSession()
	if acc := foldEmail(cfg.Email); acc != s.account {
		// Another account: nothing of the old one stays.
		s.account = acc
		s.raw, s.cursor, s.labels = map[string]map[string]RawEvent{}, map[string]int64{}, map[string]map[string]color.NRGBA{}
		s.cacheSum = ""
		s.mu.Lock()
		s.occ, s.status = nil, Status{}
		s.mu.Unlock()
		if s.o.CachePath != "" {
			os.Remove(s.o.CachePath)
		}
		s.signal()
	}
}

// round syncs if TimeTree is set up and a sync is due.
func (s *Service) round(ctx context.Context, first bool) {
	now := s.o.Now()
	s.recut(now)
	cfg := s.config()
	if !cfg.Available() {
		return
	}
	key := credKey(cfg)
	if key == s.blockedKey {
		return
	}
	if !first && now.Before(s.next) && s.next.Sub(now) <= maxWait+lockWait {
		return
	}
	if now.Before(s.lockedUntil) && s.lockedUntil.Sub(now) <= lockWait {
		return
	}
	start := time.Now()
	n, events, err := s.sync(ctx, cfg, key)
	if ctx.Err() != nil {
		return
	}
	now = s.o.Now()
	if err == nil {
		s.failures = 0
		s.next = now.Add(s.interval)
		if s.logged != "ok" {
			slog.Info("timetree: synced", "calendars", n, "events", events, "ms", time.Since(start).Milliseconds())
			s.logged = "ok"
		}
		s.signal()
		return
	}
	var text string
	s.failures++
	wait := s.interval << min(s.failures-1, 8)
	wait = min(wait, maxWait)
	s.next = now.Add(wait)
	switch {
	case errors.Is(err, ErrCredentials):
		text, s.blockedKey, s.blockedText = ErrTextCredentials, key, ErrTextCredentials
		s.saveSession()
	case errors.Is(err, ErrLogin):
		text, s.blockedKey, s.blockedText = ErrTextLogin, key, ErrTextLogin
		s.saveSession()
	case errors.Is(err, ErrLocked):
		s.lockedUntil = now.Add(lockWait)
		if s.next.Before(s.lockedUntil) {
			s.next = s.lockedUntil
		}
		s.saveSession()
		text = lockedText(s.next, s.o.Loc)
	case errors.Is(err, ErrUnreachable):
		text = ErrTextUnreachable
	default:
		text = ErrTextChanged
	}
	s.mu.Lock()
	changed := s.status.Error != text || s.status.Connected
	s.status.Error, s.status.Connected = text, false
	s.mu.Unlock()
	if s.logged != text {
		slog.Warn("timetree: sync failed", "err", text)
		s.logged = text
	}
	if changed {
		s.signal()
	}
}

// lockedText is ErrTextLocked with the time of the next try on loc's clock.
func lockedText(next time.Time, loc *time.Location) string {
	return strings.Replace(i18n.T(ErrTextLocked), "HH:MM", next.In(loc).Format("15:04"), 1)
}

// recut drops the occurrences that left the search window since the last cut.
func (s *Service) recut(now time.Time) {
	from, to := searchWindow(now, s.o.Loc)
	if from.Equal(s.cutFrom) {
		return
	}
	s.cutFrom = from
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.occ) == 0 {
		return
	}
	s.occ = cut(s.occ, from, to)
}

func cut(occ []Occurrence, from, to time.Time) []Occurrence {
	out := make([]Occurrence, 0, len(occ))
	for _, o := range occ {
		if o.Start.Before(to) && o.End.After(from) {
			out = append(out, o)
		}
	}
	return out
}

// errSessionRefused is a session TimeTree refused right after signing in.
var errSessionRefused = errors.New("timetree: fresh session refused")

// syncRun is one sync: at most one sign-in in it.
type syncRun struct {
	s        *Service
	ctx      context.Context
	cfg      config.TimeTree
	key      string
	loggedIn bool
}

func (r *syncRun) login() error {
	if r.loggedIn {
		return errSessionRefused
	}
	r.loggedIn = true
	sess, err := r.s.o.Client.Login(r.ctx, r.cfg.Email, r.cfg.Password)
	if err != nil {
		return err
	}
	r.s.session, r.s.sessionKey = sess, r.key
	r.s.saveSession()
	return nil
}

// with calls f with a session, signing in first if there is none and once more if TimeTree
// refuses the session (unless this sync signed in already).
func (r *syncRun) with(f func(session string) error) error {
	if r.s.session == "" || r.s.sessionKey != r.key {
		if r.s.session != "" {
			r.s.dropSession()
		}
		if err := r.login(); err != nil {
			return err
		}
	}
	err := f(r.s.session)
	if !errors.Is(err, ErrSession) {
		return err
	}
	r.s.dropSession()
	if err := r.login(); err != nil {
		return err
	}
	if err := f(r.s.session); errors.Is(err, ErrSession) {
		r.s.dropSession()
		return errSessionRefused
	} else {
		return err
	}
}

// sync reads the calendars (in full after a start, then from the cursor), expands them into the
// search window and keeps the result. It returns the number of calendars and of raw events.
func (s *Service) sync(ctx context.Context, cfg config.TimeTree, key string) (int, int, error) {
	r := &syncRun{s: s, ctx: ctx, cfg: cfg, key: key}
	var cals []Calendar
	if err := r.with(func(sess string) (err error) {
		cals, err = s.o.Client.Calendars(ctx, sess)
		return err
	}); err != nil {
		return 0, 0, err
	}
	ids := make([]string, 0, len(cals))
	for _, c := range cals {
		ids = append(ids, c.ID)
	}
	for id := range s.raw {
		if !slices.Contains(ids, id) {
			delete(s.raw, id)
			delete(s.cursor, id)
			delete(s.labels, id)
		}
	}
	for _, id := range ids {
		var labels map[string]color.NRGBA
		err := r.with(func(sess string) (err error) {
			labels, err = s.o.Client.Labels(ctx, sess, id)
			return err
		})
		switch {
		case ctx.Err() != nil:
			return 0, 0, ctx.Err()
		case errors.Is(err, errSessionRefused), errors.Is(err, ErrCredentials), errors.Is(err, ErrLocked), errors.Is(err, ErrLogin):
			return 0, 0, err
		case err == nil:
			s.labels[id] = labels
		}

		since := s.cursor[id] // 0 (everything) for a calendar not read since the start
		var evs []RawEvent
		var next int64
		if err := r.with(func(sess string) (err error) {
			evs, next, err = s.o.Client.Events(ctx, sess, id, since)
			return err
		}); err != nil {
			return 0, 0, err
		}
		m := map[string]RawEvent{}
		if since != 0 {
			m = s.raw[id]
			if m == nil {
				m = map[string]RawEvent{}
			}
		}
		total := 0
		for other, om := range s.raw {
			if other != id {
				total += len(om)
			}
		}
		merged := make(map[string]RawEvent, len(m)+len(evs))
		for u, e := range m {
			merged[u] = e
		}
		for _, e := range evs {
			if e.Deleted {
				delete(merged, e.UUID)
			} else {
				merged[e.UUID] = e
			}
		}
		if total+len(merged) > maxEvents {
			return 0, 0, ErrAPIChanged
		}
		s.raw[id], s.cursor[id] = merged, next
	}

	now := s.o.Now()
	from, to := searchWindow(now, s.o.Loc)
	var occ []Occurrence
	events := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		evs := make([]RawEvent, 0, len(s.raw[id]))
		for _, e := range s.raw[id] {
			evs = append(evs, e)
		}
		// The same order every time, so equal starts keep their order.
		slices.SortFunc(evs, func(a, b RawEvent) int { return strings.Compare(a.UUID, b.UUID) })
		events += len(evs)
		occ = append(occ, expand(evs, s.labels[id], from, to, s.o.Loc)...)
	}
	if len(occ) > maxOccurrences {
		occ = nearest(occ, from.Add(to.Sub(from)/2), maxOccurrences)
	}
	slices.SortStableFunc(occ, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })

	st := Status{Connected: true, Calendars: len(ids), Synced: now, Loaded: true}
	s.mu.Lock()
	s.occ, s.status = occ, st
	s.mu.Unlock()
	s.cutFrom = from
	s.saveCache(occ, st)
	return len(ids), events, nil
}

// credKey is sha256-hex of e-mail NUL password (P9-R4); "" while either is missing.
func credKey(c config.TimeTree) string {
	if c.Email == "" || c.Password == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(c.Email + "\x00" + c.Password))
	return hex.EncodeToString(sum[:])
}

func foldEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// sessionFile is the session and what must outlive a restart about signing in: the key of
// credentials TimeTree refused (never the credentials) and until when it said too many sign-ins.
type sessionFile struct {
	Key           string    `json:"key,omitempty"`
	Session       string    `json:"session,omitempty"`
	Blocked       string    `json:"blocked,omitempty"`        // credKey that is not signed in with again
	BlockedReason string    `json:"blocked_reason,omitempty"` // "credentials" or "login"
	LockedUntil   time.Time `json:"locked_until,omitzero"`
}

const (
	blockedCredentials = "credentials"
	blockedLogin       = "login"
)

func (s *Service) loadSession() {
	if s.o.SessionPath == "" {
		return
	}
	b, err := os.ReadFile(s.o.SessionPath)
	if err != nil {
		return
	}
	var f sessionFile
	if json.Unmarshal(b, &f) != nil {
		return
	}
	if f.Key != "" && f.Session != "" {
		s.session, s.sessionKey = f.Session, f.Key
	}
	switch f.BlockedReason {
	case blockedCredentials:
		s.blockedKey, s.blockedText = f.Blocked, ErrTextCredentials
	case blockedLogin:
		s.blockedKey, s.blockedText = f.Blocked, ErrTextLogin
	}
	now := s.o.Now()
	// A lock further ahead than an hour is a clock that went back: it is not kept.
	if f.LockedUntil.After(now) && f.LockedUntil.Sub(now) <= lockWait {
		s.lockedUntil = f.LockedUntil
	}
}

// saveSession writes the session file, or removes it when there is nothing to keep.
func (s *Service) saveSession() {
	if s.o.SessionPath == "" {
		return
	}
	f := sessionFile{Key: s.sessionKey, Session: s.session, Blocked: s.blockedKey}
	switch s.blockedText {
	case ErrTextCredentials:
		f.BlockedReason = blockedCredentials
	case ErrTextLogin:
		f.BlockedReason = blockedLogin
	}
	if f.Blocked == "" {
		f.BlockedReason = ""
	}
	if s.lockedUntil.After(s.o.Now()) {
		f.LockedUntil = s.lockedUntil
	}
	if f.Session == "" {
		f.Key = ""
	}
	if f.Session == "" && f.Blocked == "" && f.LockedUntil.IsZero() {
		os.Remove(s.o.SessionPath)
		return
	}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	if writeAtomic(s.o.SessionPath, b) != nil {
		slog.Warn("timetree: session not saved")
	}
}

// dropSession forgets the session; the file keeps only a block or lock.
func (s *Service) dropSession() {
	s.session, s.sessionKey = "", ""
	s.saveSession()
}

type cacheFile struct {
	Version     int          `json:"version"`
	Synced      time.Time    `json:"synced"`
	Calendars   int          `json:"calendars"`
	Occurrences []cachedOccu `json:"occurrences"`
}

type cachedOccu struct {
	Title    string    `json:"title"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	AllDay   bool      `json:"all_day,omitempty"`
	Birthday bool      `json:"birthday,omitempty"`
	Color    string    `json:"color,omitempty"`
}

func (s *Service) saveCache(occ []Occurrence, st Status) {
	if s.o.CachePath == "" {
		return
	}
	f := cacheFile{Version: cacheVersion, Synced: st.Synced, Calendars: st.Calendars, Occurrences: make([]cachedOccu, 0, len(occ))}
	for _, o := range occ {
		c := cachedOccu{Title: o.Title, Start: o.Start, End: o.End, AllDay: o.AllDay, Birthday: o.Birthday}
		if o.Color.A != 0 {
			c.Color = fmt.Sprintf("#%02x%02x%02x", o.Color.R, o.Color.G, o.Color.B)
		}
		f.Occurrences = append(f.Occurrences, c)
	}
	// The file is written only when what it holds changed (not merely its time): the Show runs
	// day and night on flash.
	sum := cacheSum(f)
	if sum == s.cacheSum {
		return
	}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	if writeAtomic(s.o.CachePath, b) != nil {
		slog.Warn("timetree: cache not saved")
		return
	}
	s.cacheSum = sum
	s.cacheWrites++
}

// cacheSum is a hash of the cache's calendars and occurrences, without its time of sync.
func cacheSum(f cacheFile) string {
	b, err := json.Marshal(struct {
		Calendars   int          `json:"calendars"`
		Occurrences []cachedOccu `json:"occurrences"`
	}{f.Calendars, f.Occurrences})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// loadCache reads the cache and cuts it to today's search window; a broken one or one of another
// version is none.
func (s *Service) loadCache() {
	if s.o.CachePath == "" {
		return
	}
	b, err := os.ReadFile(s.o.CachePath)
	if err != nil {
		return
	}
	var f cacheFile
	if json.Unmarshal(b, &f) != nil || f.Version != cacheVersion || f.Synced.IsZero() {
		return
	}
	s.cacheSum = cacheSum(f)
	loc := s.o.Loc
	occ := make([]Occurrence, 0, len(f.Occurrences))
	for _, c := range f.Occurrences {
		if len(occ) == maxOccurrences {
			break
		}
		o := Occurrence{Title: cleanTitle(c.Title), AllDay: c.AllDay, Birthday: c.Birthday}
		if c.AllDay {
			y, m, d := c.Start.Date()
			o.Start = time.Date(y, m, d, 0, 0, 0, 0, loc)
			y, m, d = c.End.Date()
			o.End = time.Date(y, m, d, 0, 0, 0, 0, loc)
		} else {
			o.Start, o.End = c.Start.In(loc), c.End.In(loc)
		}
		if !o.End.After(o.Start) {
			continue
		}
		if col, ok := parseColor(json.RawMessage(`"` + c.Color + `"`)); ok && c.Color != "" {
			o.Color = col
		}
		occ = append(occ, o)
	}
	from, to := searchWindow(s.o.Now(), loc)
	occ = cut(occ, from, to)
	slices.SortStableFunc(occ, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	s.cutFrom = from
	s.occ = occ
	s.status = Status{Calendars: f.Calendars, Synced: f.Synced.In(loc), Loaded: true}
}

// writeAtomic writes b to path through a temporary file in the same folder (0600, synced, renamed).
func writeAtomic(path string, b []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err = tmp.Write(b); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
