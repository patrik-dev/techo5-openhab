package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"
)

const (
	sessionLife = 7 * 24 * time.Hour
	maxSessions = 8
)

// Sessions are the logins of the configuration page. They are kept in a file (mode 0600) so they
// survive restarts; the file holds only the SHA-256 of each session ID, never the ID. A session
// lasts 7 days from its login (absolute); of more than 8 the oldest goes. Safe for concurrent use.
type Sessions struct {
	path string
	now  func() time.Time

	mu   sync.Mutex
	list []session // oldest first
}

type session struct {
	IDHash  string    `json:"id_sha256"`
	CSRF    string    `json:"csrf"`
	Created time.Time `json:"created"`
}

// OpenSessions reads the sessions kept at path (on the device
// /data/misc/techo-reloaded/web-sessions.json). A missing or unreadable file starts with none.
func OpenSessions(path string, now func() time.Time) *Sessions {
	s := &Sessions{path: path, now: now}
	b, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		slog.Warn("web: sessions not read, starting without", "err", err)
	default:
		if err := json.Unmarshal(b, &s.list); err != nil {
			slog.Warn("web: sessions file broken, starting without", "err", err)
			s.list = nil
		}
	}
	sort.SliceStable(s.list, func(i, j int) bool { return s.list[i].Created.Before(s.list[j].Created) })
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prune() {
		s.save()
	}
	return s
}

// Create starts a session: id goes into the cookie, csrf into the page's X-CSRF-Token header.
func (s *Sessions) Create() (id, csrf string) {
	id, csrf = randomToken(), randomToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	for len(s.list) >= maxSessions {
		s.list = s.list[1:]
	}
	s.list = append(s.list, session{IDHash: hashID(id), CSRF: csrf, Created: s.now()})
	s.save()
	return id, csrf
}

// Check reports whether id is a live session and returns its CSRF token.
func (s *Sessions) Check(id string) (csrf string, ok bool) {
	if id == "" {
		return "", false
	}
	h := hashID(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prune() {
		s.save()
	}
	for _, x := range s.list {
		if x.IDHash == h {
			return x.CSRF, true
		}
	}
	return "", false
}

// Delete ends the session id (logout).
func (s *Sessions) Delete(id string) {
	h := hashID(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.list {
		if x.IDHash == h {
			s.list = append(s.list[:i:i], s.list[i+1:]...)
			s.save()
			return
		}
	}
}

// DeleteAllExcept ends every session but id (after a new API token).
func (s *Sessions) DeleteAllExcept(id string) {
	h := hashID(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.list[:0:0]
	for _, x := range s.list {
		if x.IDHash == h {
			keep = append(keep, x)
		}
	}
	if len(keep) != len(s.list) {
		s.list = keep
		s.save()
	}
}

// prune drops the sessions older than 7 days or created in the future (a clock set back, an edited
// file), and any beyond 8; under mu. It reports whether it dropped any.
func (s *Sessions) prune() bool {
	now := s.now()
	keep := s.list[:0:0]
	for _, x := range s.list {
		if age := now.Sub(x.Created); age >= 0 && age < sessionLife {
			keep = append(keep, x)
		}
	}
	if len(keep) > maxSessions {
		keep = keep[len(keep)-maxSessions:]
	}
	changed := len(keep) != len(s.list)
	s.list = keep
	return changed
}

// save writes the sessions; a failure is logged (they then last until the next restart). Under mu.
func (s *Sessions) save() {
	list := s.list
	if list == nil {
		list = []session{}
	}
	b, err := json.Marshal(list)
	if err == nil {
		err = writePrivate(s.path, b)
	}
	if err != nil {
		slog.Warn("web: sessions not saved", "err", err)
	}
}

func hashID(id string) string {
	d := sha256.Sum256([]byte(id))
	return hex.EncodeToString(d[:])
}

// randomToken is 32 random bytes, base64url without padding.
func randomToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read does not fail (it crashes the program instead)
	return base64.RawURLEncoding.EncodeToString(b[:])
}
