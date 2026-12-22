package device

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

// nullOut drops audio.
type nullOut struct{}

func (nullOut) WritePCM([]int16) error { time.Sleep(time.Millisecond); return nil }
func (nullOut) Flush()                 {}
func (nullOut) SetVolume(int)          {}
func (nullOut) Duck(string, int, bool) {}

// idleSource plays silence until ctx ends; with delay it starts that late, with err it then fails.
type idleSource struct {
	kind   string
	name   string
	ctlErr error
	delay  time.Duration
	err    error
	fromMA bool
	title  string // the title reported, the name if empty
}

func (s *idleSource) Kind() string { return s.kind }
func (s *idleSource) Run(ctx context.Context, out music.Sink, meta func(music.Track)) error {
	title := s.title
	if title == "" {
		title = s.name
	}
	meta(music.Track{Station: s.name, Title: title, FromMA: s.fromMA})
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(s.delay):
	}
	if s.err != nil {
		return s.err
	}
	for ctx.Err() == nil {
		if out.WritePCM(make([]int16, 96)) != nil {
			return nil
		}
	}
	return nil
}
func (s *idleSource) Pause() error  { return s.ctlErr }
func (s *idleSource) Resume() error { return s.ctlErr }
func (s *idleSource) Next() error   { return s.ctlErr }

func ctlWith(stations []radio.Station) (*musicCtl, *music.Player) {
	p := music.NewPlayer(nullOut{}, 4, 1)
	c := newMusicCtl(p, noFavs, &fakeRecv{state: airplay.State{Enabled: true}}, nil, nil)
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) { return stations, nil }
	c.newRadio = func(st radio.Station) music.Source { return &idleSource{kind: "radio", name: st.Name} }
	return c, p
}

func waitTrack(t *testing.T, p *music.Player, want string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if tr, ok := p.Now(); ok && tr.Station == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	tr, ok := p.Now()
	t.Fatalf("now %+v %v, want %q", tr, ok, want)
}

func TestRadioExactNamePlays(t *testing.T) {
	c, p := ctlWith([]radio.Station{{Name: "SWR3 Elchradio"}, {Name: "SWR3"}, {Name: "SWR 3 Live"}})
	defer p.Close()
	played, cands, err := c.RadioPlay(context.Background(), "swr3")
	if err != nil || played != "SWR3" || cands != nil {
		t.Fatalf("%q %v %v", played, cands, err)
	}
	waitTrack(t, p, "SWR3")
}

func TestRadioVagueGivesCandidates(t *testing.T) {
	c, p := ctlWith([]radio.Station{{Name: "Radio Bob Metal"}, {Name: "Radio Bob Rock"}, {Name: "Radio Bob Rock"}, {Name: "Bob Classic"}, {Name: "Bob 80s"}})
	defer p.Close()
	played, cands, err := c.RadioPlay(context.Background(), "Bob Sender")
	if err != nil || played != "" || len(cands) != 3 || cands[0] != "Radio Bob Metal" || cands[1] != "Radio Bob Rock" {
		t.Fatalf("%q %v %v", played, cands, err)
	}
	if _, ok := p.Now(); ok {
		t.Fatal("played on a vague name")
	}
}

func TestRadioSingleNamePlays(t *testing.T) {
	c, p := ctlWith([]radio.Station{{Name: "1LIVE diggi"}, {Name: "1LIVE diggi"}})
	defer p.Close()
	if played, _, err := c.RadioPlay(context.Background(), "Einslive diggi"); err != nil || played != "1LIVE diggi" {
		t.Fatalf("%q %v", played, err)
	}
	c, p2 := ctlWith(nil)
	defer p2.Close()
	if played, cands, err := c.RadioPlay(context.Background(), "x"); played != "" || cands != nil || err != nil {
		t.Fatalf("none: %q %v %v", played, cands, err)
	}
}

// Pause, resume and next go to the player and so to the source that plays; with nothing playing
// they say so.
func TestControlGoesToPlayer(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	ctx := context.Background()
	for name, f := range map[string]func(context.Context) error{"pause": c.Pause, "resume": c.Resume, "next": c.Next} {
		if err := f(ctx); !errors.Is(err, music.ErrNothingPlaying) {
			t.Errorf("%s with nothing playing: %v", name, err)
		}
	}
	if err := p.Play(ctx, &idleSource{kind: "radio", name: "SWR3", ctlErr: music.ErrUnsupported}); err != nil {
		t.Fatal(err)
	}
	if err := c.Next(ctx); !errors.Is(err, music.ErrUnsupported) {
		t.Errorf("radio next: %v", err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if tr, _ := p.Now(); tr.Source != "" {
		t.Errorf("still %+v", tr)
	}
}

func TestVolumeLevelAndDelta(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	ten, one := 10, 1
	if v := c.Volume(&ten, nil); v != 10 {
		t.Fatal(v)
	}
	if v := c.Volume(nil, &one); v != 10 {
		t.Fatal(v)
	}
	if v := c.Volume(nil, nil); v != 10 {
		t.Fatal(v)
	}
}

func TestRadioStartIsProved(t *testing.T) {
	cases := []struct {
		name   string
		src    *idleSource
		played string
		err    error
	}{
		{"fast start", &idleSource{kind: "radio", name: "SWR3", delay: 10 * time.Millisecond}, "SWR3", nil},
		{"early failure", &idleSource{kind: "radio", name: "SWR3", delay: 10 * time.Millisecond, err: errors.New("stream gone")}, "", radio.ErrUnreachable},
		{"slow start", &idleSource{kind: "radio", name: "SWR3", delay: time.Hour}, "SWR3", music.ErrStarting},
	}
	for _, cs := range cases {
		c, p := ctlWith([]radio.Station{{Name: "SWR3"}})
		c.startWait = 200 * time.Millisecond
		c.newRadio = func(radio.Station) music.Source { return cs.src }
		played, _, err := c.RadioPlay(context.Background(), "SWR3")
		if played != cs.played || !errors.Is(err, cs.err) {
			t.Errorf("%s: %q %v", cs.name, played, err)
		}
		p.Close()
	}
}

func TestRadioSearchFailure(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return nil, errors.New("all mirrors down")
	}
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); !errors.Is(err, radio.ErrSearchUnavailable) {
		t.Fatalf("%v", err)
	}
}

// Another source taking over while a station starts is not "station unreachable" (ErrReplaced).
func TestRadioReplacedWhileStarting(t *testing.T) {
	c, p := ctlWith([]radio.Station{{Name: "SWR3"}})
	defer p.Close()
	c.startWait = time.Second
	c.newRadio = func(radio.Station) music.Source { return &idleSource{kind: "radio", name: "SWR3", delay: time.Hour} }
	time.AfterFunc(100*time.Millisecond, func() { _ = p.Play(context.Background(), &idleSource{kind: "airplay"}) })
	if played, _, err := c.RadioPlay(context.Background(), "SWR3"); played != "" || !errors.Is(err, music.ErrReplaced) {
		t.Fatalf("%q %v", played, err)
	}
}

// A search cut off by the turn's context is a time-out, not "search unavailable".
func TestRadioSearchContextEnded(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	c.find = func(ctx context.Context, _ []config.RadioStation, _ string) ([]radio.Station, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("%w: all mirrors: %v", radio.ErrSearchUnavailable, ctx.Err())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, _, err := c.RadioPlay(ctx, "SWR3")
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, radio.ErrSearchUnavailable) {
		t.Fatalf("%v", err)
	}
}

// events is an ordered record shared by the fakes.
type events struct {
	mu   sync.Mutex
	list []string
}

func (e *events) add(s string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.list = append(e.list, s)
	e.mu.Unlock()
}

func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.list...)
}

// fakeRecv is the AirPlay receiver as musicCtl uses it; it records what was asked.
type fakeRecv struct {
	ev *events

	mu         sync.Mutex
	state      airplay.State
	sess       airplay.Session
	silenced   int
	silenceFor []time.Duration
	until      func() bool
	unsilenced int
	fromMA     []bool
	fallback   []string
	started    chan struct{}
}

func (r *fakeRecv) State() airplay.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}
func (r *fakeRecv) Session() airplay.Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sess
}
func (r *fakeRecv) Silence() { r.mu.Lock(); r.silenced++; r.mu.Unlock(); r.ev.add("silence") }
func (r *fakeRecv) SilenceFor(d time.Duration, until func() bool) {
	r.mu.Lock()
	r.silenceFor = append(r.silenceFor, d)
	r.until = until
	r.mu.Unlock()
	r.ev.add("silence for")
}
func (r *fakeRecv) Unsilence() { r.mu.Lock(); r.unsilenced++; r.mu.Unlock(); r.ev.add("unsilence") }
func (r *fakeRecv) SetFromMA(v bool) {
	r.mu.Lock()
	r.fromMA = append(r.fromMA, v)
	r.mu.Unlock()
	r.ev.add(fmt.Sprintf("from ma %v", v))
}
func (r *fakeRecv) SetFallbackTrack(title, artist string) {
	r.mu.Lock()
	r.fallback = append(r.fallback, title+"/"+artist)
	r.mu.Unlock()
}
func (r *fakeRecv) Started() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started == nil {
		r.started = make(chan struct{})
	}
	r.ev.add("started")
	return r.started
}

// sound closes the channel Started handed out, as the first audio does.
func (r *fakeRecv) sound() {
	r.mu.Lock()
	if r.started != nil {
		close(r.started)
		r.started = nil
	}
	r.mu.Unlock()
}

func (r *fakeRecv) silences() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.silenced
}

// playAirPlay starts a source of kind airplay in p, as the receiver does when a sender plays.
func playAirPlay(t *testing.T, p *music.Player, src *idleSource) {
	t.Helper()
	src.kind = "airplay"
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, src.name)
}

// pauseSource records pause and resume, as the AirPlay source mutes and unmutes here.
type pauseSource struct {
	idleSource
	mu  sync.Mutex
	log []string
}

func (s *pauseSource) Pause() error {
	s.mu.Lock()
	s.log = append(s.log, "pause")
	s.mu.Unlock()
	return nil
}
func (s *pauseSource) Resume() error {
	s.mu.Lock()
	s.log = append(s.log, "resume")
	s.mu.Unlock()
	return nil
}
func (s *pauseSource) Next() error {
	s.mu.Lock()
	s.log = append(s.log, "next")
	s.mu.Unlock()
	return nil
}
func (s *pauseSource) got() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.log, ",")
}

// Pause and resume of a sender on AirPlay act here (the source mutes), and the receiver is not
// silenced for them.
func TestAirPlayLocalPauseResume(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	src := &pauseSource{idleSource: idleSource{kind: "airplay", name: "Lied"}}
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "Lied")
	ctx := context.Background()
	if err := c.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if _, playing := p.Now(); playing {
		t.Error("still playing after pause")
	}
	if err := c.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	if _, playing := p.Now(); !playing {
		t.Error("not playing after resume")
	}
	if src.got() != "pause,resume" || c.rcv.(*fakeRecv).silences() != 0 {
		t.Errorf("source got %q, silences %d", src.got(), c.rcv.(*fakeRecv).silences())
	}
}

// Next is the sender's to do: musicCtl answers ErrUnsupported and does not ask the source.
func TestAirPlayNextUnsupported(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	src := &pauseSource{idleSource: idleSource{kind: "airplay", name: "Lied"}}
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "Lied")
	if err := c.Next(context.Background()); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("next: %v", err)
	}
	if src.got() != "" {
		t.Errorf("source got %q", src.got())
	}
}

// Stop over AirPlay silences the sender (its audio is dropped until its session ends) and stops the
// player; over the radio it only stops the player.
func TestAirPlayStopSilences(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	rcv := c.rcv.(*fakeRecv)
	playAirPlay(t, p, &idleSource{name: "Lied"})
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr, _ := p.Now(); tr.Source != "" || rcv.silences() != 1 {
		t.Fatalf("now %+v, silences %d", tr, rcv.silences())
	}
	if err := p.Play(context.Background(), &idleSource{kind: "radio", name: "SWR3"}); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "SWR3")
	if err := c.Stop(context.Background()); err != nil || rcv.silences() != 1 {
		t.Fatalf("radio stop: %v, silences %d", err, rcv.silences())
	}
}

// A station asked for while a sender plays on AirPlay silences the sender, then the radio plays; a
// search that finds nothing leaves AirPlay alone.
func TestRadioOverAirPlaySilences(t *testing.T) {
	c, p := ctlWith([]radio.Station{{Name: "SWR3"}})
	defer p.Close()
	rcv := c.rcv.(*fakeRecv)
	playAirPlay(t, p, &idleSource{name: "Lied"})
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) { return nil, nil }
	if _, _, err := c.RadioPlay(context.Background(), "nix"); err != nil || rcv.silences() != 0 {
		t.Fatalf("nothing found: %v, silences %d", err, rcv.silences())
	}
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return []radio.Station{{Name: "SWR3"}}, nil
	}
	if played, _, err := c.RadioPlay(context.Background(), "SWR3"); played != "SWR3" || err != nil {
		t.Fatalf("%q %v", played, err)
	}
	if rcv.silences() != 1 {
		t.Fatalf("silences %d", rcv.silences())
	}
	if tr, _ := p.Now(); tr.Source != "radio" {
		t.Fatalf("now %+v", tr)
	}
	// Radio over radio: no silence.
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || rcv.silences() != 1 {
		t.Fatalf("radio over radio: %v, silences %d", err, rcv.silences())
	}
}

// --- Music Assistant --------------------------------------------------------------------------------

// maCtl is a musicCtl with MA set up: radio SWR3 plays, AirPlay is on, MA finds the Show.
func maCtl(t *testing.T) (*musicCtl, *music.Player, *fakeRecv, *fakeMA, *events) {
	t.Helper()
	ev := &events{}
	p := music.NewPlayer(nullOut{}, 4, 1)
	t.Cleanup(p.Close)
	rcv := &fakeRecv{ev: ev, state: airplay.State{Enabled: true, Running: true}}
	ma := newFakeMA(ev)
	w := newMAWatch(ma, rcv, "Echo Show", "", nil)
	c := newMusicCtl(p, noFavs, rcv, ma, w)
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) { return nil, nil }
	c.newRadio = func(st radio.Station) music.Source { return &idleSource{kind: "radio", name: st.Name} }
	c.songWait = 200 * time.Millisecond
	c.confirmWait = 100 * time.Millisecond
	if err := p.Play(context.Background(), &idleSource{kind: "radio", name: "SWR3"}); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "SWR3")
	return c, p, rcv, ma, ev
}

func track(name, uri, provider string, artists ...string) mass.Item {
	return mass.Item{Name: name, URI: uri, Provider: provider, Artists: artists}
}

// radioPlays checks the radio still plays and the receiver was not let back on.
func radioPlays(t *testing.T, p *music.Player, rcv *fakeRecv) {
	t.Helper()
	if tr, ok := p.Now(); tr.Source != "radio" || !ok {
		t.Errorf("radio gone: %+v %v", tr, ok)
	}
	rcv.mu.Lock()
	defer rcv.mu.Unlock()
	if rcv.unsilenced != 0 || len(rcv.fromMA) != 0 {
		t.Errorf("receiver touched: unsilenced %d from ma %v", rcv.unsilenced, rcv.fromMA)
	}
}

func TestSongPlayKeepsRadioWhenNotConfigured(t *testing.T) {
	c, p := ctlWith(nil)
	defer p.Close()
	if err := p.Play(context.Background(), &idleSource{kind: "radio", name: "SWR3"}); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "SWR3")
	if played, cands, err := c.SongPlay(context.Background(), "Hello", ""); played != "" || cands != nil || !errors.Is(err, mass.ErrNotConfigured) {
		t.Fatalf("%q %v %v", played, cands, err)
	}
	radioPlays(t, p, c.rcv.(*fakeRecv))
}

func TestSongPlayAirPlayOff(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	rcv.state.Enabled = false
	if _, _, err := c.SongPlay(context.Background(), "Hello", ""); !errors.Is(err, airplay.ErrOff) {
		t.Fatal(err)
	}
	if ma.searches != 0 {
		t.Error("searched with AirPlay off")
	}
	radioPlays(t, p, rcv)
}

func TestSongPlayKeepsRadioWhenMAUnreachable(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	ma.searchErr = mass.ErrNetwork
	if _, _, err := c.SongPlay(context.Background(), "Hello", ""); !errors.Is(err, mass.ErrNetwork) {
		t.Fatal(err)
	}
	radioPlays(t, p, rcv)
	if st := c.w.Status(); st.Reachable || st.Error != "Music Assistant ist gerade nicht erreichbar." {
		t.Errorf("status %+v", st)
	}
}

func TestSongPlayKeepsRadioWhenNothingFound(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	if played, cands, err := c.SongPlay(context.Background(), "Gibtsnicht", "Niemand"); played != "" || cands != nil || err != nil {
		t.Fatalf("%q %v %v", played, cands, err)
	}
	radioPlays(t, p, rcv)
	if len(ma.got()) != 0 {
		t.Errorf("MA got %v", ma.got())
	}
}

func TestSongPlayCandidatesWhenVague(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	ma.results = mass.Results{Tracks: []mass.Item{
		track("Hello Again", "a://1", "a", "Neil Diamond"),
		track("Hello, Goodbye", "a://2", "a", "The Beatles"),
		track("Hello Again", "a://1", "a", "Neil Diamond"),
		track("Hello There", "a://3", "a", "Cheap Trick"),
		track("Hello World", "a://4", "a", "X"),
	}}
	played, cands, err := c.SongPlay(context.Background(), "Hello", "")
	if played != "" || err != nil || len(cands) != 3 || cands[0] != "Hello Again – Neil Diamond" || cands[1] != "Hello, Goodbye – The Beatles" {
		t.Fatalf("%q %v %v", played, cands, err)
	}
	radioPlays(t, p, rcv)
	// One exact title among them plays; an artist alone plays the artist.
	ma.results.Tracks = append(ma.results.Tracks, track("Hello", "a://5", "a", "Adele"))
	ma.onPlay = rcv.sound
	if played, _, err := c.SongPlay(context.Background(), "hello", ""); played != "Hello – Adele" || err != nil {
		t.Fatalf("exact: %q %v", played, err)
	}
	ma.results = mass.Results{Artists: []mass.Item{track("Adele", "a://artist/1", "a")}}
	if played, _, err := c.SongPlay(context.Background(), "", "adele"); played != "Adele" || err != nil {
		t.Fatalf("artist: %q %v", played, err)
	}
	if got := ma.got(); len(got) != 2 || got[0] != "play show1 a://5" || got[1] != "play show1 a://artist/1" {
		t.Fatalf("MA got %v", got)
	}
}

// Title and artist: the first track by that artist; Spotify's hits come first where MA has Spotify.
func TestSongPlayTrackAndArtistPicksArtistsHit(t *testing.T) {
	c, _, rcv, ma, _ := maCtl(t)
	ma.onPlay = rcv.sound
	ma.results = mass.Results{Tracks: []mass.Item{
		track("Hello", "library://track/1", "library", "Lionel Richie"),
		track("Hello", "library://track/2", "library", "Adèle", "Someone"),
		track("Hello", "spotify://track/x", "spotify--abc", "Adele"),
	}}
	played, _, err := c.SongPlay(context.Background(), "Hello", "adele")
	if played != "Hello – Adele" || err != nil {
		t.Fatalf("%q %v", played, err)
	}
	if got := ma.got(); len(got) != 1 || got[0] != "play show1 spotify://track/x" {
		t.Fatalf("MA got %v", got)
	}
	// Without Spotify: MA's order; no track by that artist gives candidates.
	ma.results.Tracks = ma.results.Tracks[:2]
	if played, _, _ := c.SongPlay(context.Background(), "Hello", "Adele"); played != "Hello – Adèle, Someone" {
		t.Fatalf("%q", played)
	}
	if played, cands, err := c.SongPlay(context.Background(), "Hello", "Metallica"); played != "" || err != nil || len(cands) != 2 {
		t.Fatalf("%q %v %v", played, cands, err)
	}
}

func TestSongPlayPlayerMissing(t *testing.T) {
	for _, e := range []error{mass.ErrPlayerMissing, mass.ErrPlayerAmbiguous} {
		c, p, rcv, ma, _ := maCtl(t)
		ma.results = mass.Results{Tracks: []mass.Item{track("Hello", "a://1", "a", "Adele")}}
		ma.findErr = e
		if _, _, err := c.SongPlay(context.Background(), "Hello", ""); !errors.Is(err, e) {
			t.Fatal(err)
		}
		radioPlays(t, p, rcv)
		if len(ma.got()) != 0 {
			t.Errorf("MA got %v", ma.got())
		}
		if st := c.w.Status(); st.PlayerFound || st.Error != "Music Assistant findet den "+board.Short+" nicht als Lautsprecher." {
			t.Errorf("status %+v", st)
		}
	}
}

// The receiver is let back on and told MA's session is coming before MA is asked to play, and
// Started is asked for before too (P6-R5, P6-R6).
func TestSongPlaySetsFromMABeforePlayMedia(t *testing.T) {
	c, p, _, ma, ev := maCtl(t)
	ma.results = mass.Results{Tracks: []mass.Item{track("Hello", "a://1", "a", "Adele")}}
	if _, _, err := c.SongPlay(context.Background(), "Hello", ""); !errors.Is(err, music.ErrStarting) {
		t.Fatal(err)
	}
	if got := strings.Join(ev.all(), ","); got != "search,unsilence,from ma true,started,play show1 a://1" {
		t.Fatalf("order %s", got)
	}
	// The radio plays on until MA's audio arrives (the receiver takes over then).
	if tr, _ := p.Now(); tr.Source != "radio" {
		t.Fatalf("now %+v", tr)
	}
}

func TestSongPlayStartedVsStarting(t *testing.T) {
	c, _, rcv, ma, _ := maCtl(t)
	ma.results = mass.Results{Tracks: []mass.Item{track("Hello", "a://1", "a", "Adele")}}
	ma.onPlay = func() { time.AfterFunc(20*time.Millisecond, rcv.sound) }
	if played, _, err := c.SongPlay(context.Background(), "Hello", ""); played != "Hello – Adele" || err != nil {
		t.Fatalf("sound: %q %v", played, err)
	}
	ma.onPlay = nil
	start := time.Now()
	played, _, err := c.SongPlay(context.Background(), "Hello", "")
	if played != "Hello – Adele" || !errors.Is(err, music.ErrStarting) || time.Since(start) < c.songWait {
		t.Fatalf("no sound: %q %v after %v", played, err, time.Since(start))
	}
}

func TestSongPlayRespectsTurnDeadline(t *testing.T) {
	c, _, _, ma, _ := maCtl(t)
	c.songWait = 5 * time.Second
	ma.results = mass.Results{Tracks: []mass.Item{track("Hello", "a://1", "a", "Adele")}}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	played, _, err := c.SongPlay(ctx, "Hello", "")
	if played != "Hello – Adele" || !errors.Is(err, music.ErrStarting) || time.Since(start) > time.Second {
		t.Fatalf("%q %v after %v", played, err, time.Since(start))
	}
	// A search cut off by the turn's end is the turn's time, not MA's fault.
	ma.searchErr = mass.ErrNetwork
	done, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, _, err := c.SongPlay(done, "Hello", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// playMA starts an AirPlay source that MA sends (FromMA) in p.
func playMA(t *testing.T, p *music.Player, src *pauseSource) {
	t.Helper()
	src.kind, src.fromMA = "airplay", true
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, src.name)
}

func TestControlRoutesToMAWhenActive(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	src := &pauseSource{idleSource: idleSource{name: "Lied"}}
	playMA(t, p, src)
	ma.setState("playing")
	ctx := context.Background()
	for name, f := range map[string]func(context.Context) error{"pause": c.Pause, "resume": c.Resume, "next": c.Next} {
		if err := f(ctx); err != nil && !errors.Is(err, music.ErrPending) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	got := ma.got()
	want := map[string]bool{"pause show1": true, "resume show1": true, "next show1": true, "stop show1": true}
	if len(got) != 4 {
		t.Fatalf("MA got %v", got)
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("MA got %q", g)
		}
	}
	if src.got() != "" || rcv.silences() != 0 || len(rcv.silenceFor) != 1 || rcv.silenceFor[0] != 5*time.Second {
		t.Errorf("local %q silences %d silence for %v", src.got(), rcv.silences(), rcv.silenceFor)
	}
	if tr, _ := p.Now(); tr.Source != "" {
		t.Errorf("still %+v", tr)
	}
	// Seen at once: no ErrPending. A pause MA confirms (the sender paused) answers nil.
	playMA(t, p, src)
	ma.setState("playing")
	ma.mu.Lock()
	ma.cmdErr = nil
	ma.mu.Unlock()
	go func() {
		time.Sleep(20 * time.Millisecond)
		p.SourcePaused(src, true)
	}()
	if err := c.Pause(ctx); err != nil {
		t.Errorf("confirmed pause: %v", err)
	}
	ma.mu.Lock()
	ma.cmdErr = mass.ErrNetwork
	ma.mu.Unlock()
	if err := c.Resume(ctx); !errors.Is(err, mass.ErrNetwork) {
		t.Errorf("failed resume: %v", err)
	}
}

func TestControlLocalForOtherSender(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	src := &pauseSource{idleSource: idleSource{kind: "airplay", name: "Handy"}}
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "Handy")
	ma.setState("idle")
	ctx := context.Background()
	if err := c.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Next(ctx); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("next: %v", err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if src.got() != "pause,resume" || rcv.silences() != 1 || len(rcv.silenceFor) != 0 || len(ma.got()) != 0 {
		t.Fatalf("local %q silences %d for %v MA %v", src.got(), rcv.silences(), rcv.silenceFor, ma.got())
	}
	// The radio never asks MA.
	_, before := ma.counts()
	if err := p.Play(ctx, &idleSource{kind: "radio", name: "SWR3", ctlErr: music.ErrUnsupported}); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "SWR3")
	if err := c.Next(ctx); !errors.Is(err, music.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, after := ma.counts(); after != before {
		t.Fatalf("asked MA for the radio: %d -> %d", before, after)
	}
}

// A stop of MA drops its audio until MA says it stands (here after 1 s), at most 5 s (P6-R7).
func TestStopMASilencesShortly(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	playMA(t, p, &pauseSource{idleSource: idleSource{name: "Lied"}})
	var mu sync.Mutex
	var stopped time.Time
	ma.state = func() string {
		mu.Lock()
		defer mu.Unlock()
		if stopped.IsZero() || time.Since(stopped) < time.Second {
			return "playing"
		}
		return "idle"
	}
	start := time.Now()
	mu.Lock()
	stopped = start
	mu.Unlock()
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	rcv.mu.Lock()
	until, d := rcv.until, rcv.silenceFor
	rcv.mu.Unlock()
	if len(d) != 1 || d[0] != maStopSilence || until == nil {
		t.Fatalf("silence for %v", d)
	}
	if until() {
		t.Fatal("idle at once")
	}
	for !until() {
		if time.Since(start) > 4*time.Second {
			t.Fatal("MA's idle never seen")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if el := time.Since(start); el < 900*time.Millisecond {
		t.Fatalf("heard again after %v, before MA stood", el)
	}

	// MA that never says it stands: the silence ends after its 5 s (the receiver's d), not earlier.
	c2, p2, rcv2, ma2, _ := maCtl(t)
	playMA(t, p2, &pauseSource{idleSource: idleSource{name: "Lied"}})
	ma2.setState("playing")
	if err := c2.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	ma2.setState("playing")
	rcv2.mu.Lock()
	until2, d2 := rcv2.until, rcv2.silenceFor
	rcv2.mu.Unlock()
	for i := 0; i < 20; i++ {
		if until2() {
			t.Fatal("idle without MA saying so")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(d2) != 1 || d2[0] != 5*time.Second {
		t.Fatalf("silence for %v", d2)
	}
	// MA cannot be stopped: its audio stays dropped until its session ends.
	c3, p3, rcv3, ma3, _ := maCtl(t)
	playMA(t, p3, &pauseSource{idleSource: idleSource{name: "Lied"}})
	ma3.setState("playing")
	ma3.cmdErr = mass.ErrNetwork
	if err := c3.Stop(context.Background()); err != nil || rcv3.silences() != 1 {
		t.Fatalf("%v silences %d", err, rcv3.silences())
	}
}

// The radio over MA: MA's audio dropped until it stands, MA stopped in the background; a song asked
// for meanwhile cancels that stop.
func TestRadioOverMAStopsMAInBackground(t *testing.T) {
	c, p, rcv, ma, _ := maCtl(t)
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return []radio.Station{{Name: "SWR3"}}, nil
	}
	playMA(t, p, &pauseSource{idleSource: idleSource{name: "Lied"}})
	if played, _, err := c.RadioPlay(context.Background(), "SWR3"); played != "SWR3" || err != nil {
		t.Fatalf("%q %v", played, err)
	}
	for i := 0; ; i++ {
		if g := ma.got(); len(g) == 1 && g[0] == "stop show1" {
			break
		}
		if i > 200 {
			t.Fatalf("MA got %v", ma.got())
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The silence outlasts the stop: the stop's end decides, not the clock (I-1).
	if len(rcv.silenceFor) != 1 || rcv.silenceFor[0] != maStopWithin+maStopSilenceAfter || rcv.silences() != 0 {
		t.Fatalf("silence for %v silences %d", rcv.silenceFor, rcv.silences())
	}
	// A stop still waiting on MA is cancelled by a song asked for.
	ma.mu.Lock()
	ma.blockStop = true
	ma.mu.Unlock()
	playMA(t, p, &pauseSource{idleSource: idleSource{name: "Lied 2"}})
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if g := ma.got(); g[len(g)-1] == "stop waits show1" {
			break
		}
		if i > 200 {
			t.Fatalf("MA got %v", ma.got())
		}
		time.Sleep(5 * time.Millisecond)
	}
	ma.results = mass.Results{Tracks: []mass.Item{track("Hello", "a://1", "a", "Adele")}}
	if _, _, err := c.SongPlay(context.Background(), "Hello", ""); !errors.Is(err, music.ErrStarting) {
		t.Fatal(err)
	}
	ma.mu.Lock()
	stopErr := ma.stopErr
	ma.mu.Unlock()
	if !errors.Is(stopErr, context.Canceled) {
		t.Fatalf("background stop ended with %v", stopErr)
	}
	if g := ma.got(); g[len(g)-1] != "play show1 a://1" {
		t.Fatalf("MA got %v", g)
	}
	// A foreign sender: silenced until its session ends, MA not asked.
	n := len(ma.got())
	if err := p.Play(context.Background(), &idleSource{kind: "airplay", name: "Handy"}); err != nil {
		t.Fatal(err)
	}
	waitTrack(t, p, "Handy")
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || rcv.silences() != 1 {
		t.Fatalf("%v silences %d", err, rcv.silences())
	}
	time.Sleep(50 * time.Millisecond)
	if len(ma.got()) != n {
		t.Fatalf("MA got %v", ma.got()[n:])
	}
}

// MA's answer who sends is kept 2 s, then asked again.
func TestStaleMAStateRechecked(t *testing.T) {
	c, p, _, ma, _ := maCtl(t)
	clk := newClock()
	c.w.now = clk.now
	src := &pauseSource{idleSource: idleSource{name: "Lied"}}
	playMA(t, p, src)
	ma.setState("playing")
	if !c.toMA(context.Background()) {
		t.Fatal("MA not active")
	}
	ma.setState("idle")
	clk.add(time.Second)
	if !c.toMA(context.Background()) {
		t.Fatal("kept answer not used")
	}
	if _, q := ma.counts(); q != 1 {
		t.Fatalf("asked %d times", q)
	}
	clk.add(maActiveFor)
	if c.toMA(context.Background()) {
		t.Fatal("stale answer used")
	}
	if err := c.Pause(context.Background()); err != nil || src.got() != "pause" {
		t.Fatalf("%v %q", err, src.got())
	}
	if _, q := ma.counts(); q != 2 {
		t.Fatalf("asked %d times", q)
	}
}

// realMA is a musicCtl over the real AirPlay receiver, MA set up and sending to the Show: its audio is
// fed to the receiver every 10 ms until the test ends. The background stop of MA gives up after within.
func realMA(t *testing.T, within time.Duration) (*musicCtl, *music.Player, *airplay.Receiver, *fakeMA) {
	t.Helper()
	p := music.NewPlayer(nullOut{}, 4, 1)
	t.Cleanup(p.Close)
	rcv := airplay.New(airplay.Options{Enabled: true, RunDir: t.TempDir()}, p)
	ma := newFakeMA(&events{})
	ma.setState("playing")
	w := newMAWatch(ma, rcv, "Echo Show", "", nil)
	c := newMusicCtl(p, noFavs, rcv, ma, w)
	c.stopWithin = within
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return []radio.Station{{Name: "SWR3"}}, nil
	}
	c.newRadio = func(st radio.Station) music.Source { return &idleSource{kind: "radio", name: st.Name} }
	rcv.SetFromMA(true)
	rcv.FeedSession()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		chunk := make([]byte, 441*4) // 10 ms
		for ctx.Err() == nil {
			rcv.FeedAudio(ctx, chunk)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	for i := 0; ; i++ {
		if tr, ok := p.Now(); ok && tr.Source == airplay.Kind && tr.FromMA {
			break
		}
		if i > 400 {
			t.Fatal("MA's audio never played")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return c, p, rcv, ma
}

// The radio over MA, and MA cannot be stopped (an error, or no answer within the stop's time): MA's
// audio, still arriving, stays dropped for its session and the radio plays on, also after the stop gave
// up (I-1). With the real receiver: its silence and set-aside decide, not a fake's record.
func TestRadioOverMAStopFailsKeepsRadio(t *testing.T) {
	for _, how := range []string{"error", "no answer"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			c, p, rcv, ma := realMA(t, 300*time.Millisecond)
			ma.mu.Lock()
			if how == "error" {
				ma.cmdErr = mass.ErrNetwork
			} else {
				ma.blockStop = true
			}
			ma.mu.Unlock()
			if played, _, err := c.RadioPlay(context.Background(), "SWR3"); played != "SWR3" || err != nil {
				t.Fatalf("%q %v", played, err)
			}
			// Past the stop's end, the silence that covered it, and the 5 s a stop's silence lasts.
			deadline := time.Now().Add(max(c.stopWithin+maStopSilenceAfter, maStopSilence) + time.Second)
			for time.Now().Before(deadline) {
				if tr, ok := p.Now(); !ok || tr.Source != "radio" {
					t.Fatalf("radio gone with %v of the watch left: %+v %v", time.Until(deadline), tr, ok)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if g := ma.got(); len(g) == 0 || !strings.HasPrefix(g[0], "stop") {
				t.Fatalf("MA got %v", g)
			}
			// The silence is the session's: a new session is heard.
			rcv.FeedSession()
			for i := 0; ; i++ {
				if tr, _ := p.Now(); tr.Source == airplay.Kind {
					break
				}
				if i > 400 {
					t.Fatal("a new session stayed silent")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}

// noFavs is the favorites of a configuration without any.
func noFavs() []config.RadioStation { return nil }

// RadioPlay asks for the favorites at each call, so a change saved meanwhile is seen without a
// restart (P8-R1).
func TestRadioPlaySeesNewFavorites(t *testing.T) {
	p := music.NewPlayer(nullOut{}, 4, 1)
	defer p.Close()
	var favs []config.RadioStation
	c := newMusicCtl(p, func() []config.RadioStation { return favs }, &fakeRecv{state: airplay.State{Enabled: true}}, nil, nil)
	var got []config.RadioStation
	c.find = func(_ context.Context, f []config.RadioStation, _ string) ([]radio.Station, error) {
		got = f
		return nil, nil
	}
	c.newRadio = func(st radio.Station) music.Source { return &idleSource{kind: "radio", name: st.Name} }
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || len(got) != 0 {
		t.Fatalf("first: favs %+v err %v", got, err)
	}
	favs = []config.RadioStation{{Name: "SWR3", URL: "https://swr3.invalid/s"}}
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || len(got) != 1 || got[0] != favs[0] {
		t.Fatalf("second: favs %+v err %v", got, err)
	}
	// Without a favorites func there are none.
	c.favs = nil
	if _, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || got != nil {
		t.Fatalf("nil func: favs %+v err %v", got, err)
	}
}

// Every station that started (or is still starting) is handed to onStart once, with its logo; one
// that failed or was replaced before it played is not. A station played by voice is handed on too.
func TestPlayStationRecords(t *testing.T) {
	x := radio.Station{Name: "X", URL: "https://x.invalid/live", Logo: "https://x.invalid/l.png"}
	cases := []struct {
		name    string
		src     func(*music.Player) music.Source
		replace bool
		want    int
	}{
		{"started", func(*music.Player) music.Source { return &idleSource{kind: "radio", name: "X"} }, false, 1},
		{"starting", func(*music.Player) music.Source { return &idleSource{kind: "radio", name: "X", delay: time.Hour} }, false, 1},
		{"unreachable", func(*music.Player) music.Source {
			return &idleSource{kind: "radio", name: "X", delay: 10 * time.Millisecond, err: errors.New("gone")}
		}, false, 0},
		{"replaced", func(*music.Player) music.Source { return &idleSource{kind: "radio", name: "X", delay: time.Hour} }, true, 0},
	}
	for _, cs := range cases {
		c, p := ctlWith(nil)
		c.startWait = 300 * time.Millisecond
		c.newRadio = func(radio.Station) music.Source { return cs.src(p) }
		var got []radio.Station
		var mu sync.Mutex
		c.onStart = func(st radio.Station) { mu.Lock(); got = append(got, st); mu.Unlock() }
		if cs.replace {
			time.AfterFunc(50*time.Millisecond, func() { _ = p.Play(context.Background(), &idleSource{kind: "airplay"}) })
		}
		_, err := c.PlayStation(context.Background(), x)
		mu.Lock()
		if len(got) != cs.want || (cs.want == 1 && got[0] != x) {
			t.Errorf("%s: recorded %+v (err %v)", cs.name, got, err)
		}
		mu.Unlock()
		p.Close()
	}

	// By voice: the hit Radio-Browser gave, logo included.
	hit := radio.Station{Name: "SWR3", URL: "https://swr3.invalid/live", Logo: "https://swr3.invalid/l.png"}
	c, p := ctlWith([]radio.Station{hit})
	defer p.Close()
	var got []radio.Station
	c.onStart = func(st radio.Station) { got = append(got, st) }
	if played, _, err := c.RadioPlay(context.Background(), "SWR3"); err != nil || played != "SWR3" {
		t.Fatalf("%q %v", played, err)
	}
	if len(got) != 1 || got[0] != hit {
		t.Errorf("voice: %+v", got)
	}
	if st, ok := c.Station(); !ok || st != hit {
		t.Errorf("station %+v %v", st, ok)
	}
}
