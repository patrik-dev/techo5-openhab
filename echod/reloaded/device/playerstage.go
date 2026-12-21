package device

import (
	"context"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

// playerStage puts the music player on the screen while a source is active (radio or AirPlay,
// playing or paused) and takes it away when none is. Laid down with its chevron, it stays away
// until the source or the station changes (a new title does not count), the music stops, or the
// panel's music pill opens it again (Open).
//
// It is the only reader of the player's change signal and hands it on to the view shown and to the
// panel (HomeChanged).
//
// While the radio view is open (Hold) the player stays away; when it closes, what plays then stays
// laid down. A swipe to the right on the player lays it down and opens the radio view (setRadio).
type playerStage struct {
	show    func(display.Scene) func()
	mc      display.MusicControl
	changed <-chan struct{}
	covers  *display.Covers
	home    chan struct{} // to the panel's music pill, buffer 1
	wake    chan struct{} // Open and a dismissal, buffer 1

	mu        sync.Mutex
	dismissed bool
	key       string // source and station the player was laid down for
	gen       uint64 // counts views, so a late dismissal of an old one is ignored
	view      *stageView
	onRadio   func() // opens the radio view (setRadio); nil: none
	held      bool   // the radio view is open (Hold)
	heldUntil time.Time
	// holdMax is the longest a hold lasts without being renewed: the view tells of its closing only
	// when it is drawn, which a banner or the night picture can put off (stageHoldMax).
	holdMax   time.Duration
	holdTimer *time.Timer
}

// stageHoldMax is the longest the radio view holds the player down without a new Hold(true): longer
// than the view stays open untouched (60 s), and every command from the view renews it (radioCtl).
const stageHoldMax = 2 * time.Minute

// stageView is the view shown now.
type stageView struct {
	gen     uint64
	key     string
	close   func()
	changed chan struct{} // the view's signal; closed with the view
}

func newPlayerStage(show func(display.Scene) func(), mc display.MusicControl, changed <-chan struct{},
	covers *display.Covers) *playerStage {
	return &playerStage{show: show, mc: mc, changed: changed, covers: covers,
		home: make(chan struct{}, 1), wake: make(chan struct{}, 1), holdMax: stageHoldMax}
}

// setRadio gives the stage what opens the radio view (Home.OpenRadio), for the player's swipe to the
// right; players shown from now on take it.
func (s *playerStage) setRadio(f func()) {
	s.mu.Lock()
	s.onRadio = f
	s.mu.Unlock()
}

// Hold keeps the player away while the radio view is open (on) and closes one shown. When the view
// closes (off), or a hold was not renewed for holdMax, what plays then stays laid down until the
// source or the station changes. From any goroutine.
func (s *playerStage) Hold(on bool) {
	t, _ := s.mc.Now()
	s.mu.Lock()
	if on {
		s.held, s.heldUntil = true, time.Now().Add(s.holdMax)
		if s.holdTimer != nil {
			s.holdTimer.Stop()
		}
		s.holdTimer = time.AfterFunc(s.holdMax, func() { signal(s.wake) })
		s.closeViewLocked()
	} else if s.held {
		s.releaseLocked(t)
	}
	s.mu.Unlock()
	signal(s.home)
	signal(s.wake)
}

// releaseLocked ends a hold: t, what plays now, stays laid down. Needs s.mu.
func (s *playerStage) releaseLocked(t music.Track) {
	s.held = false
	if s.holdTimer != nil {
		s.holdTimer.Stop()
		s.holdTimer = nil
	}
	if t.Source != "" {
		s.dismissed, s.key = true, sourceKey(t)
	}
}

// holdingLocked says whether the hold still stands, ending one that ran out (t plays now). Needs s.mu.
func (s *playerStage) holdingLocked(t music.Track) bool {
	if s.held && !time.Now().Before(s.heldUntil) {
		s.releaseLocked(t)
	}
	return s.held
}

// HomeChanged signals the panel that what Active returns changed (HomeModel.MusicChanged).
func (s *playerStage) HomeChanged() <-chan struct{} { return s.home }

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// sourceKey is what a dismissal holds for: the source and, for radio, the station.
func sourceKey(t music.Track) string { return t.Source + "\x00" + t.Station }

// Run keeps the player in step with the music until ctx ends; then the view is closed.
func (s *playerStage) Run(ctx context.Context) error {
	defer func() {
		s.mu.Lock()
		s.closeViewLocked()
		s.mu.Unlock()
	}()
	for {
		s.sync()
		select {
		case <-ctx.Done():
			return nil
		case <-s.changed:
			signal(s.home)
		case <-s.wake:
		}
	}
}

// sync shows or closes the view for what plays now and passes the change on to it.
func (s *playerStage) sync() {
	t, _ := s.mc.Now()
	key := sourceKey(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.Source == "" {
		s.dismissed = false
		s.closeViewLocked()
		return
	}
	if s.holdingLocked(t) {
		s.closeViewLocked()
		return
	}
	if s.dismissed && key != s.key {
		s.dismissed = false
	}
	switch {
	case s.dismissed:
		s.closeViewLocked()
	case s.view == nil:
		s.gen++
		v := &stageView{gen: s.gen, key: key, changed: make(chan struct{}, 1)}
		gen := v.gen
		sentence := func(err error) string {
			t, _ := s.mc.Now()
			return turn.MusicSentenceFor(err, t.Source)
		}
		var toRadio func()
		if s.onRadio != nil {
			toRadio = func() { s.toRadio(gen) }
		}
		sc := display.NewPlayerView(s.mc, v.changed, s.covers, func() { s.dismiss(gen) }, sentence, toRadio)
		v.close = s.show(sc)
		s.view = v
	default:
		s.view.key = key
		signal(s.view.changed)
	}
}

// closeViewLocked needs s.mu.
func (s *playerStage) closeViewLocked() {
	if s.view == nil {
		return
	}
	s.view.close()
	close(s.view.changed)
	s.view = nil
}

// dismiss is the chevron of view gen (called from the display, which closes the view itself).
func (s *playerStage) dismiss(gen uint64) {
	s.mu.Lock()
	if s.view != nil && s.view.gen == gen {
		s.dismissed, s.key = true, s.view.key
		s.closeViewLocked()
	}
	s.mu.Unlock()
	signal(s.home)
	signal(s.wake)
}

// toRadio is the swipe to the right on view gen: it is laid down like a dismissal and the radio view
// opens (the display closes the player itself).
func (s *playerStage) toRadio(gen uint64) {
	s.mu.Lock()
	open := s.onRadio
	if s.view != nil && s.view.gen == gen {
		s.dismissed, s.key = true, s.view.key
		s.closeViewLocked()
	}
	s.mu.Unlock()
	signal(s.home)
	signal(s.wake)
	if open != nil {
		open()
	}
}

// Open shows the player again after it was laid down (the panel's music pill); with nothing
// playing it shows nothing.
func (s *playerStage) Open() {
	s.mu.Lock()
	s.dismissed = false
	s.mu.Unlock()
	signal(s.wake)
}

// Active is what plays (as music.Player.Now) and whether the player was laid down (or is held away
// by the radio view).
func (s *playerStage) Active() (music.Track, bool, bool) {
	t, playing := s.mc.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.Source != "" && s.held && time.Now().Before(s.heldUntil) {
		return t, playing, true
	}
	return t, playing, s.dismissed && t.Source != "" && sourceKey(t) == s.key
}

// coverFeed hands the AirPlay receiver's covers to the display's store off the metadata goroutine:
// Put only notes the cover and returns, Run decodes it (display.Covers.Put). Only the latest cover
// waits: one not yet decoded when the next arrives is dropped, as the player only shows the latest
// (each cover has a key of its own, so this is also the latest per key).
type coverFeed struct {
	put  func(key string, data []byte)
	wake chan struct{} // buffer 1

	mu   sync.Mutex
	key  string
	data []byte
}

func newCoverFeed(put func(key string, data []byte)) *coverFeed {
	return &coverFeed{put: put, wake: make(chan struct{}, 1)}
}

// Put keeps the cover for Run, replacing one still waiting; it never waits itself (airplay
// Options.Covers).
func (f *coverFeed) Put(key string, data []byte) {
	f.mu.Lock()
	f.key, f.data = key, data
	f.mu.Unlock()
	signal(f.wake)
}

// Run decodes the waiting cover into the store until ctx ends.
func (f *coverFeed) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-f.wake:
		}
		f.mu.Lock()
		key, data := f.key, f.data
		f.key, f.data = "", nil
		f.mu.Unlock()
		if key != "" {
			f.put(key, data)
		}
	}
}
