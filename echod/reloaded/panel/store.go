package panel

import (
	"math"
	"sync"
	"time"
)

// Store holds the latest raw openHAB state of the observed items and whether the event stream is
// up. All methods are safe for concurrent use.
type Store struct {
	mu        sync.Mutex
	state     map[string]string // observed and set
	level     map[string]int    // item → last level above 0 a state carried
	observed  map[string]struct{}
	pending   map[string]time.Time
	connected bool
	since     time.Time
	changed   chan struct{}
}

// NewStore observes the given item names; Set ignores any other.
func NewStore(names []string) *Store {
	s := &Store{
		state:    make(map[string]string, len(names)),
		level:    map[string]int{},
		observed: make(map[string]struct{}, len(names)),
		pending:  map[string]time.Time{},
		changed:  make(chan struct{}, 1),
	}
	for _, n := range names {
		s.observed[n] = struct{}{}
	}
	return s
}

func (s *Store) signal() {
	poke(s.changed)
}

// Set records raw as the state of name. Unobserved names and an unchanged value do nothing; a
// changed value ends the name's pending mark and signals Changed.
func (s *Store) Set(name, raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.observed[name]; !ok {
		return
	}
	if old, ok := s.state[name]; ok && old == raw {
		return
	}
	s.state[name] = raw
	if v, _, ok := splitNumber(raw); ok && v > 0 {
		s.level[name] = int(max(1, min(100, math.Round(v))))
	}
	delete(s.pending, name)
	s.signal()
}

// Get is the last raw state of name; ok is false until one has arrived.
func (s *Store) Get(name string) (raw string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok = s.state[name]
	return raw, ok
}

// LastLevel is the last percent above 0 a state of name carried (a number: not 0, OFF, ON or an
// unreadable state), 0 while none has. It is kept in memory only, so a dimmer can be switched
// back on to the brightness it had.
func (s *Store) LastLevel(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.level[name]
}

// MarkPending marks name as waiting for openHAB's answer to a command until the given time.
func (s *Store) MarkPending(name string, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.observed[name]; !ok {
		return
	}
	s.pending[name] = until
	s.signal()
}

// markPendingIfUnchanged is MarkPending, but only while name's state is still was (had: there was
// one): when openHAB's answer came before the mark could be set, there is nothing to wait for. It
// reports whether it marked.
func (s *Store) markPendingIfUnchanged(name, was string, had bool, until time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.observed[name]; !ok {
		return false
	}
	if cur, ok := s.state[name]; ok != had || cur != was {
		return false
	}
	s.pending[name] = until
	s.signal()
	return true
}

// Pending reports whether name is still waiting at now.
func (s *Store) Pending(name string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.pending[name]
	return ok && now.Before(until)
}

// SetConnected records that the event stream is up or down as of at. Staying in the same state
// keeps the earlier time.
func (s *Store) SetConnected(ok bool, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connected == ok && !s.since.IsZero() {
		return
	}
	s.connected, s.since = ok, at
	s.signal()
}

// Connected reports whether the event stream is up and since when it is in that state (the zero
// time before the first connection attempt ended).
func (s *Store) Connected() (ok bool, since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connected, s.since
}

// Changed signals (buffer of one, never blocking the sender) that something drawn may differ.
func (s *Store) Changed() <-chan struct{} { return s.changed }
