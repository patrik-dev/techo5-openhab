package device

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
)

// fakeMA is Music Assistant as maClient; it records the commands in order (and in ev).
type fakeMA struct {
	ev *events

	mu        sync.Mutex
	player    mass.Player
	others    []mass.Player // beside player, for Players
	group     string        // the group the players play in; "": none
	findErr   error
	finds     int
	results   mass.Results
	searchErr error
	searches  int
	playErr   error
	onPlay    func()
	state     func() string // the queue's state; nil: "idle"
	queueErrs []error       // popped one per Queue call
	queues    int
	current   *mass.Item
	cmdErr    error
	blockStop bool  // Stop waits for its context
	stopErr   error // what a blocked Stop's context ended with
	cmds      []string
}

func newFakeMA(ev *events) *fakeMA {
	return &fakeMA{ev: ev, player: mass.Player{ID: "show1", Name: "Echo Show", Provider: "airplay", QueueID: "show1", Available: true}}
}

func (m *fakeMA) record(s string) {
	m.mu.Lock()
	m.cmds = append(m.cmds, s)
	m.mu.Unlock()
	m.ev.add(s)
}

func (m *fakeMA) got() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.cmds...)
}

func (m *fakeMA) FindPlayer(_ context.Context, name, id string) (mass.Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finds++
	if m.findErr != nil {
		return mass.Player{}, m.findErr
	}
	return m.player, nil
}

func (m *fakeMA) Search(_ context.Context, track, artist string) (mass.Results, error) {
	m.mu.Lock()
	m.searches++
	r, err := m.results, m.searchErr
	m.mu.Unlock()
	m.ev.add("search")
	return r, err
}

func (m *fakeMA) PlayMedia(_ context.Context, queueID, uri string) error {
	m.record("play " + queueID + " " + uri)
	m.mu.Lock()
	err, f := m.playErr, m.onPlay
	m.mu.Unlock()
	if err == nil && f != nil {
		f()
	}
	return err
}

func (m *fakeMA) cmd(name, queueID string) error {
	m.record(name + " " + queueID)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cmdErr
}

func (m *fakeMA) Pause(_ context.Context, q string) error  { return m.cmd("pause", q) }
func (m *fakeMA) Resume(_ context.Context, q string) error { return m.cmd("resume", q) }
func (m *fakeMA) Next(_ context.Context, q string) error   { return m.cmd("next", q) }
func (m *fakeMA) Stop(ctx context.Context, q string) error {
	m.mu.Lock()
	block := m.blockStop
	m.mu.Unlock()
	if block {
		m.record("stop waits " + q)
		<-ctx.Done()
		m.mu.Lock()
		m.stopErr = ctx.Err()
		m.mu.Unlock()
		return mass.ErrNetwork
	}
	return m.cmd("stop", q)
}

func (m *fakeMA) Players(context.Context) ([]mass.Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mass.Player{m.player}, m.others...), m.findErr
}

func (m *fakeMA) ActiveQueue(_ context.Context, q string) (mass.Queue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queues++
	if len(m.queueErrs) > 0 {
		err := m.queueErrs[0]
		m.queueErrs = m.queueErrs[1:]
		if err != nil {
			return mass.Queue{}, err
		}
	}
	st := "idle"
	if m.state != nil {
		st = m.state()
	}
	if m.group != "" {
		q = m.group
	}
	return mass.Queue{ID: q, State: st, Current: m.current}, nil
}

func (m *fakeMA) setState(st string) {
	m.mu.Lock()
	m.state = func() string { return st }
	m.mu.Unlock()
}

func (m *fakeMA) counts() (finds, queues int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.finds, m.queues
}

// maClock is a time that moves only when told.
type maClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *maClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *maClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newClock() *maClock { return &maClock{t: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)} }

func TestWatchCachesPlayer(t *testing.T) {
	ma := newFakeMA(nil)
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", nil)
	for i := 0; i < 3; i++ {
		p, err := w.Player(context.Background())
		if err != nil || p.QueueID != "show1" {
			t.Fatalf("%+v %v", p, err)
		}
	}
	if finds, _ := ma.counts(); finds != 1 {
		t.Fatalf("found %d times", finds)
	}
	// A player not found is asked for again next time.
	ma2 := newFakeMA(nil)
	ma2.findErr = mass.ErrPlayerMissing
	w2 := newMAWatch(ma2, &fakeRecv{}, "Echo Show", "", nil)
	if _, err := w2.Player(context.Background()); !errors.Is(err, mass.ErrPlayerMissing) {
		t.Fatal(err)
	}
	ma2.mu.Lock()
	ma2.findErr = nil
	ma2.mu.Unlock()
	if _, err := w2.Player(context.Background()); err != nil {
		t.Fatal(err)
	}
	if finds, _ := ma2.counts(); finds != 2 {
		t.Fatalf("found %d times", finds)
	}
}

// MA no longer knowing the kept player: it is looked up again and the call tried once more.
func TestWatchRefindsAfterMissing(t *testing.T) {
	ma := newFakeMA(nil)
	ma.queueErrs = []error{mass.ErrPlayerMissing}
	ma.setState("playing")
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", nil)
	if _, err := w.Player(context.Background()); err != nil {
		t.Fatal(err)
	}
	q, err := w.queue(context.Background())
	if err != nil || q.State != "playing" {
		t.Fatalf("%+v %v", q, err)
	}
	if finds, queues := ma.counts(); finds != 2 || queues != 2 {
		t.Fatalf("finds %d queues %d", finds, queues)
	}
	if st := w.Status(); !st.PlayerFound || !st.Reachable || st.Error != "" {
		t.Fatalf("status %+v", st)
	}
}

// While AirPlay plays, the watch tells the receiver whether MA sends; without a session it leaves
// SongPlay's mark for the next one alone.
func TestWatchSetsFromMA(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	rcv := &fakeRecv{}
	w := newMAWatch(ma, rcv, "Echo Show", "", clk.now)
	ma.setState("playing")
	w.step(context.Background(), true) // no session
	if len(rcv.fromMA) != 0 {
		t.Fatalf("set without a session: %v", rcv.fromMA)
	}
	rcv.sess = airplay.Session{Active: true, HasMeta: true, Since: clk.now()}
	clk.add(maPlayingEvery)
	w.step(context.Background(), false)
	ma.setState("idle") // another sender took the speaker
	clk.add(maPlayingEvery / 2)
	w.step(context.Background(), false) // not due yet
	clk.add(maPlayingEvery / 2)
	w.step(context.Background(), false)
	if got := rcv.fromMA; len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("from ma %v", got)
	}
	// Not playing: every 5 minutes only.
	rcv.sess = airplay.Session{}
	clk.add(maPlayingEvery)
	w.step(context.Background(), false)
	if _, q := ma.counts(); q != 3 {
		t.Fatalf("queues %d", q)
	}
	clk.add(maStatusEvery)
	w.step(context.Background(), false)
	if _, q := ma.counts(); q != 4 || len(rcv.fromMA) != 2 {
		t.Fatalf("queues %d from ma %v", q, rcv.fromMA)
	}
}

// A new session is asked about once, about a second after it began, not at the next 10 s: started from
// the MA app (or Spotify through MA), it is known as MA at once, so "Spiel <Sender>" stops MA rather than
// muting it for its whole session (final review I-2).
func TestWatchChecksNewSessionSoon(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	ma.setState("playing")
	rcv := &fakeRecv{}
	w := newMAWatch(ma, rcv, "Echo Show", "", clk.now)
	w.step(context.Background(), true) // at start, no session
	clk.add(5 * time.Second)
	rcv.sess = airplay.Session{Active: true, HasMeta: true, Since: clk.now()}
	clk.add(maNewSessionAfter / 2)
	w.step(context.Background(), false) // too early: the session is still being set up
	if len(rcv.fromMA) != 0 {
		t.Fatalf("asked too early: %v", rcv.fromMA)
	}
	clk.add(maNewSessionAfter / 2)
	w.step(context.Background(), false)
	if got := rcv.fromMA; len(got) != 1 || !got[0] {
		t.Fatalf("from ma %v", got)
	}
	// Once per session: the next at the usual 10 s.
	for range 5 {
		clk.add(time.Second)
		w.step(context.Background(), false)
	}
	if _, q := ma.counts(); q != 2 {
		t.Fatalf("queues %d", q)
	}
	// Another session: asked about again.
	rcv.sess = airplay.Session{Active: true, HasMeta: true, Since: clk.now()}
	clk.add(maNewSessionAfter)
	w.step(context.Background(), false)
	if _, q := ma.counts(); q != 3 || len(rcv.fromMA) != 2 {
		t.Fatalf("queues %d from ma %v", q, rcv.fromMA)
	}
}

// SongPlay's mark is not taken back by a check made while MA's queue is still setting up: in a session's
// first maMarkGrace the watch only sets the mark; after it, MA's positive "not playing" clears it.
func TestWatchKeepsMAMarkEarly(t *testing.T) {
	for _, st := range []string{"idle", "buffering"} {
		clk := newClock()
		ma := newFakeMA(nil)
		rcv := &fakeRecv{}
		w := newMAWatch(ma, rcv, "Echo Show", "", clk.now)
		w.step(context.Background(), true)
		rcv.SetFromMA(true) // SongPlay's mark
		rcv.sess = airplay.Session{Active: true, HasMeta: true, Since: clk.now()}
		ma.setState(st)
		clk.add(maNewSessionAfter)
		w.step(context.Background(), false)
		if got := rcv.fromMA; len(got) != 1 || !got[0] {
			t.Fatalf("%s at 1 s: from ma %v", st, got)
		}
		ma.setState("playing")
		clk.add(maPlayingEvery)
		w.step(context.Background(), false)
		if got := rcv.fromMA; got[len(got)-1] != true {
			t.Fatalf("%s, then playing: from ma %v", st, got)
		}
		ma.setState("idle") // past the grace: MA says it does not send
		clk.add(maPlayingEvery)
		w.step(context.Background(), false)
		if got := rcv.fromMA; got[len(got)-1] != false {
			t.Fatalf("%s, idle after the grace: from ma %v", st, got)
		}
	}
}

// MA plays and AirPlay brought no title or artist 3 s into the session: MA's queue item is shown; with
// AirPlay's own titles nothing is set (P6-R9).
func TestWatchFallbackTrackFromQueue(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	ma.setState("playing")
	ma.current = &mass.Item{Name: "Hello", Artists: []string{"Adele"}}
	rcv := &fakeRecv{}
	w := newMAWatch(ma, rcv, "Echo Show", "", clk.now)
	w.step(context.Background(), true) // at start, no session
	start := clk.now()
	rcv.sess = airplay.Session{Active: true, Since: start}
	clk.add(time.Second)
	w.step(context.Background(), false) // the new session's check (I-2): no fallback yet
	if len(rcv.fallback) != 0 {
		t.Fatalf("too early: %v", rcv.fallback)
	}
	clk.add(2 * time.Second)
	w.step(context.Background(), false)
	if len(rcv.fallback) != 1 || rcv.fallback[0] != "Hello/Adele" {
		t.Fatalf("fallback %v", rcv.fallback)
	}
	clk.add(time.Second)
	w.step(context.Background(), false) // fetched for this session already; next at 10 s
	if _, q := ma.counts(); q != 3 {
		t.Fatalf("queues %d", q)
	}
	// AirPlay's own titles: no fallback.
	rcv2 := &fakeRecv{sess: airplay.Session{Active: true, HasMeta: true, Since: clk.now()}}
	w2 := newMAWatch(ma, rcv2, "Echo Show", "", clk.now)
	clk.add(5 * time.Second)
	w2.step(context.Background(), true)
	clk.add(maPlayingEvery)
	w2.step(context.Background(), false)
	if len(rcv2.fallback) != 0 || len(rcv2.fromMA) != 2 {
		t.Fatalf("fallback %v from ma %v", rcv2.fallback, rcv2.fromMA)
	}
}

// The status carries fixed sentences only: never the address, the token or what MA said.
func TestWatchStatusNoSecrets(t *testing.T) {
	const token, host = "tok-very-secret-123", "musicassistant.local"
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(`{"error":"bad ` + token + ` at ` + host + `"}`)),
			Header: http.Header{}, Request: r}, nil
	})}
	cl := mass.New("http://"+host+":8095", token, hc)
	w := newMAWatch(cl, &fakeRecv{}, "Echo Show", "", nil)
	w.step(context.Background(), true)
	st := w.Status()
	b, _ := json.Marshal(st)
	if !st.Configured || !st.Reachable || st.PlayerFound ||
		st.Error != "Music Assistant lehnt den Zugang ab – trag den Token auf der Webseite neu ein." ||
		strings.Contains(string(b), token) || strings.Contains(string(b), host) || strings.Contains(string(b), "8095") {
		t.Fatalf("status %s", b)
	}
	hc.Transport = roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("dial " + host + " refused") })
	w = newMAWatch(mass.New("http://"+host+":8095", token, hc), &fakeRecv{}, "Echo Show", "", nil)
	w.step(context.Background(), true)
	st = w.Status()
	b, _ = json.Marshal(st)
	if st.Reachable || st.Error != "Music Assistant ist gerade nicht erreichbar." || strings.Contains(string(b), host) {
		t.Fatalf("status %s", b)
	}
	var none *maWatch
	if st := none.Status(); st.Configured || st.Reachable || st.PlayerFound || st.Error != "" {
		t.Fatalf("not set up: %+v", st)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// At start the AirPlay receiver is not advertised yet, so MA may not list the Show: while the player is
// not found (or MA is unreachable) the watch asks again every maRetryEvery for maRetryWindow, then every
// 5 minutes; found, it is back to 5 minutes at once.
func TestWatchAsksSoonerUntilFound(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	ma.findErr = mass.ErrPlayerMissing
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", clk.now)
	ctx := context.Background()
	w.step(ctx, true)
	if st := w.Status(); !st.Reachable || st.PlayerFound {
		t.Fatalf("status %+v", st)
	}
	clk.add(maRetryEvery - time.Second)
	w.step(ctx, false)
	if f, _ := ma.counts(); f != 1 {
		t.Fatalf("asked before %v: %d finds", maRetryEvery, f)
	}
	clk.add(time.Second)
	w.step(ctx, false)
	if f, _ := ma.counts(); f != 2 {
		t.Fatalf("finds %d after maRetryEvery", f)
	}
	ma.mu.Lock()
	ma.findErr = nil // the Show is advertised now
	ma.mu.Unlock()
	clk.add(maRetryEvery)
	w.step(ctx, false)
	if st := w.Status(); !st.PlayerFound {
		t.Fatalf("not found: %+v", st)
	}
	_, q := ma.counts()
	clk.add(maRetryEvery)
	w.step(ctx, false)
	if _, q2 := ma.counts(); q2 != q {
		t.Fatalf("found, but asked again after %v", maRetryEvery)
	}
	clk.add(maStatusEvery)
	w.step(ctx, false)
	if _, q2 := ma.counts(); q2 != q+1 {
		t.Fatalf("no 5 minute check: %d", q2)
	}
}

func TestWatchSoonerAsksStopAfterWindow(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	ma.findErr = mass.ErrNetwork // MA unreachable
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", clk.now)
	ctx := context.Background()
	w.step(ctx, true)
	clk.add(maRetryWindow)
	w.step(ctx, false) // out of the window: only the 5 minute cadence from here
	f, _ := ma.counts()
	clk.add(maRetryEvery)
	w.step(ctx, false)
	if f2, _ := ma.counts(); f2 != f {
		t.Fatalf("asked sooner after the window: %d -> %d", f, f2)
	}
	clk.add(maStatusEvery)
	w.step(ctx, false)
	if f2, _ := ma.counts(); f2 != f+1 {
		t.Fatalf("finds %d -> %d", f, f2)
	}
}

// Not configured: no quick asking.
func TestWatchNoQuickAskingWhenNotConfigured(t *testing.T) {
	clk := newClock()
	ma := newFakeMA(nil)
	ma.findErr = mass.ErrNotConfigured
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", clk.now)
	ctx := context.Background()
	w.step(ctx, true)
	clk.add(maRetryEvery)
	w.step(ctx, false)
	if f, _ := ma.counts(); f != 1 {
		t.Fatalf("finds %d", f)
	}
}
