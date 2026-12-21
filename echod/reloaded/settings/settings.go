// Package settings holds the running configuration of techo-reloaded: it hands out copies, takes
// changes (from the configuration page and the device's settings sheet), saves them and tells the
// running parts.
package settings

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// Store is the running configuration. Safe for concurrent use; changes are applied one at a time,
// each on top of the one before, so none is lost to another saved at the same moment.
type Store struct {
	path string
	save func(string, config.Config) error

	mu      sync.Mutex
	cur     config.Config
	rev     string // changes with every saved change; random, so it differs between daemon starts
	file    string // SHA-256 of the file as loaded or last written ("" when it could not be read)
	subs    []chan config.Config
	restart chan struct{}
}

// New makes a store holding c, which was loaded from path; save writes a changed configuration
// there (config.Save). The file as it is now is remembered (its hash): a change saved later is
// refused if someone else replaced the file meanwhile (see ErrChangedOutside).
func New(path string, c config.Config, save func(string, config.Config) error) *Store {
	return &Store{path: path, save: save, cur: c.Clone(), rev: newRevision(), file: hashFile(path),
		restart: make(chan struct{}, 1)}
}

// ErrStale is UpdateIf's error when the configuration changed since the given revision was read.
var ErrStale = errors.New("settings: the configuration changed in the meantime")

// ErrChangedOutside is the error of Update and UpdateIf when the configuration file is no longer the
// one the store loaded or last wrote (a deploy put a new one there while the daemon ran): nothing is
// saved, so the new file is not overwritten, and a restart is requested so that it is loaded. It
// is also an ErrStale.
var ErrChangedOutside = fmt.Errorf("settings: the configuration file was changed from outside: %w", ErrStale)

// hashFile is the hex SHA-256 of the file at path, "" if it cannot be read.
func hashFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// newRevision is a random revision; two daemon starts never share one, so a form read before a
// restart is stale after it.
func newRevision() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read does not fail (it crashes the program instead)
	return hex.EncodeToString(b[:])
}

// Revision names the current configuration; it changes with every saved change.
func (s *Store) Revision() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// Current returns a copy of the current configuration and its revision, read together.
func (s *Store) Current() (config.Config, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.Clone(), s.rev
}

// RequestRestart asks for the daemon to start again (RestartRequested), as a saved change that needs
// it does.
func (s *Store) RequestRestart() {
	select {
	case s.restart <- struct{}{}:
	default:
	}
}

// Get returns a copy of the current configuration.
func (s *Store) Get() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.Clone()
}

// Update changes the configuration: f gets a copy of the current one, then the defaults are filled,
// it is validated and saved, and only then does it become the current one and the subscribers hear
// of it. If f, the validation or the save fails, the error is returned and nothing has changed (a
// validation error is a *config.FieldError). restart lists the changed sections that take effect
// only after a restart (config.LiveOnly); if there are any, RestartRequested is signalled.
func (s *Store) Update(f func(c *config.Config) error) (restart []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	restart, _, err = s.update(f)
	return restart, err
}

// UpdateIf is Update for a change made on top of the configuration of revision rev (a form read
// earlier): if the configuration changed since (or rev is empty), it returns ErrStale and changes
// nothing, so the other change is not overwritten. On success rev is the new revision.
func (s *Store) UpdateIf(rev string, f func(c *config.Config) error) (restart []string, newRev string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rev == "" || rev != s.rev {
		return nil, "", ErrStale
	}
	return s.update(f)
}

// update is Update under mu.
func (s *Store) update(f func(c *config.Config) error) (restart []string, rev string, err error) {
	if hashFile(s.path) != s.file {
		// Only that it changed is logged, never what is in it.
		slog.Warn("settings: the configuration file was changed from outside; not saved, restarting to load it")
		s.RequestRestart()
		return nil, "", ErrChangedOutside
	}
	c := s.cur.Clone()
	if err := f(&c); err != nil {
		return nil, "", err
	}
	c.ApplyDefaults()
	if err := c.Validate(); err != nil {
		return nil, "", err
	}
	if err := s.save(s.path, c); err != nil {
		return nil, "", err
	}
	s.file = hashFile(s.path)
	_, restart = config.LiveOnly(s.cur, c)
	s.cur = c
	s.rev = newRevision()
	for _, ch := range s.subs {
		// Newest wins: a value the subscriber has not taken yet is replaced. Only Update sends, under mu.
		select {
		case <-ch:
		default:
		}
		ch <- c.Clone()
	}
	if len(restart) > 0 {
		s.RequestRestart()
	}
	return restart, s.rev, nil
}

// Subscribe returns a channel that receives a copy of the configuration after each change. It holds
// one value: a subscriber that has not read it yet gets only the newest.
func (s *Store) Subscribe() <-chan config.Config {
	ch := make(chan config.Config, 1)
	s.mu.Lock()
	s.subs = append(s.subs, ch)
	s.mu.Unlock()
	return ch
}

// RestartRequested is signalled when a saved change needs the daemon to start again.
func (s *Store) RestartRequested() <-chan struct{} { return s.restart }
