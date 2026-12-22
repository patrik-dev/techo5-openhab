package device

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

// maClient is the part of *mass.Client the music control and the watch use. One client is made per
// run of the daemon (a change of address or token restarts it).
type maClient interface {
	FindPlayer(ctx context.Context, name, id string) (mass.Player, error)
	Search(ctx context.Context, track, artist string) (mass.Results, error)
	PlayMedia(ctx context.Context, queueID, uri string) error
	Pause(ctx context.Context, queueID string) error
	Resume(ctx context.Context, queueID string) error
	Next(ctx context.Context, queueID string) error
	Stop(ctx context.Context, queueID string) error
	ActiveQueue(ctx context.Context, playerID string) (mass.Queue, error)
	Players(ctx context.Context) ([]mass.Player, error)
}

const (
	// maActiveFor is how long MAActive's answer is kept (P6-R5).
	maActiveFor = 2 * time.Second
	// maAskWithin bounds a question to MA made on the way to acting here (who sends, has it stopped):
	// an MA that does not answer must not hold up a command for its 10 s.
	maAskWithin = 2 * time.Second
	// maIdleEvery is how often MAIdle asks MA again while a stop's silence waits for it.
	maIdleEvery = 500 * time.Millisecond
	// The watch: at start and every maStatusEvery; while AirPlay plays every maPlayingEvery; and once
	// maFallbackAfter into a session that brought no title or artist of its own (P6-R9).
	maStatusEvery   = 5 * time.Minute
	maPlayingEvery  = 10 * time.Second
	maFallbackAfter = 3 * time.Second
	maWatchTick     = time.Second
)

// While MA is set up but the Show's player is not found (the AirPlay receiver is not advertised yet right
// after the start) or MA does not answer, the watch asks again every maRetryEvery for the first
// maRetryWindow after it was made; then, and once found, it is maStatusEvery again.
const (
	maRetryEvery  = 30 * time.Second
	maRetryWindow = 10 * time.Minute
)

// maNewSessionAfter is when a session that just began is asked about, once: started from the MA app it
// is known as MA within about a second (by the watch's next tick after it), not only at the next 10 s
// (final review I-2).
const maNewSessionAfter = time.Second

// maMarkGrace is how long into a session the watch only sets the MA mark, never clears it: MA's queue may
// not say "playing" yet while its session starts, and SongPlay's mark must stand (re-review of I-2).
const maMarkGrace = 5 * time.Second

// maPlays says whether a queue state is MA sending to the Show (playing or paused).
func maPlays(state string) bool { return state == "playing" || state == "paused" }

// maWatch keeps what the device knows of Music Assistant: the Show's player (found once, found again
// when MA no longer knows it), whether MA sends to it (asked when a command needs it, kept 2 s), and
// the status. Its Run tells the receiver whether the AirPlay sender is MA, and MA's title and artist
// where AirPlay gives none (P6-R5, P6-R9).
type maWatch struct {
	c        maClient
	rcv      airplayRecv
	name, id string
	now      func() time.Time
	tick     time.Duration

	mu         sync.Mutex
	player     *mass.Player
	active     bool
	activeQ    string // the queue MA plays from while active: the player's or its group's
	activeAt   time.Time
	activeSeen bool
	idle       bool      // MA last said it does not send (MAIdle)
	idleAt     time.Time // when MAIdle last asked
	idleAsking bool
	idleGen    uint64 // a stop since a question was sent makes its answer stale
	lastCheck  time.Time
	startedAt  time.Time // when the watch was made: the quick asking counts from it
	fbSince    time.Time // the session the fallback title was fetched for at its start
	sessSince  time.Time // the last session MA was asked about while it played
	configured bool
	reachable  bool
	found      bool
	lastErr    error
}

// newMAWatch watches c for the Show: the player with id (any provider) if id is set, else the AirPlay
// player called name.
func newMAWatch(c maClient, rcv airplayRecv, name, id string, now func() time.Time) *maWatch {
	if now == nil {
		now = time.Now
	}
	if strings.TrimSpace(name) == "" {
		name = board.PlayerName // the receiver's own name for an empty one
	}
	return &maWatch{c: c, rcv: rcv, name: name, id: strings.TrimSpace(id), now: now, tick: maWatchTick, configured: true, startedAt: now()}
}

// note keeps what a call to MA tells of the link. A call cut off by the caller's context says nothing.
func (w *maWatch) note(ctx context.Context, err error) {
	if err != nil && ctx.Err() != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastErr = err
	switch {
	case err == nil:
		w.reachable = true
	case errors.Is(err, mass.ErrNotConfigured):
		w.configured, w.reachable = false, false
	case errors.Is(err, mass.ErrNetwork):
		w.reachable = false
	case errors.Is(err, mass.ErrPlayerMissing), errors.Is(err, mass.ErrPlayerAmbiguous):
		w.reachable, w.found = true, false
	default:
		w.reachable = true // it answered, with a refusal or an error
	}
}

// Player is the Show's player in MA, found once and kept.
func (w *maWatch) Player(ctx context.Context) (mass.Player, error) {
	w.mu.Lock()
	if w.player != nil {
		p := *w.player
		w.mu.Unlock()
		return p, nil
	}
	w.mu.Unlock()
	p, err := w.find(ctx)
	w.note(ctx, err)
	if err != nil {
		return mass.Player{}, err
	}
	w.mu.Lock()
	w.player, w.found = &p, true
	w.mu.Unlock()
	return p, nil
}

// find looks the player up: by the set id, which may also be a name; else by the AirPlay name.
func (w *maWatch) find(ctx context.Context) (mass.Player, error) {
	if w.id != "" {
		p, err := w.c.FindPlayer(ctx, "", w.id)
		if !errors.Is(err, mass.ErrPlayerMissing) {
			return p, err
		}
		return w.c.FindPlayer(ctx, w.id, "")
	}
	return w.c.FindPlayer(ctx, w.name, "")
}

// forgetPlayer makes the next Player look the player up again.
func (w *maWatch) forgetPlayer() {
	w.mu.Lock()
	w.player, w.activeQ = nil, ""
	w.mu.Unlock()
}

// do runs f on the player's queue; when MA no longer knows the player, it is looked up once more and f
// tried again.
func (w *maWatch) do(ctx context.Context, f func(queueID string) error) error {
	p, err := w.Player(ctx)
	if err != nil {
		return err
	}
	err = f(p.QueueID)
	if errors.Is(err, mass.ErrPlayerMissing) {
		w.forgetPlayer()
		if p, err = w.Player(ctx); err != nil {
			return err
		}
		err = f(p.QueueID)
	}
	w.note(ctx, err)
	return err
}

// doActive is do on the queue MA plays from here: that of the group while the device plays in one, so
// "Stopp" ends the group's music and not only this device's part of it.
func (w *maWatch) doActive(ctx context.Context, f func(queueID string) error) error {
	return w.do(ctx, func(id string) error {
		w.mu.Lock()
		if w.activeQ != "" {
			id = w.activeQ
		}
		w.mu.Unlock()
		return f(id)
	})
}

// playsFrom is the queue MA plays from here now; "" for none. grouped: it is a group's.
func (w *maWatch) playsFrom(ctx context.Context) (queueID string, grouped bool) {
	if !w.MAActive(ctx) {
		return "", false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.activeQ, w.activeQ != "" && w.player != nil && w.activeQ != w.player.QueueID
}

// queue reads the queue the player plays from.
func (w *maWatch) queue(ctx context.Context) (mass.Queue, error) {
	var q mass.Queue
	err := w.do(ctx, func(id string) (err error) {
		q, err = w.c.ActiveQueue(ctx, id)
		return err
	})
	return q, err
}

// MAActive says whether MA reports its Show player playing or paused; the answer is kept 2 s. An MA
// that cannot say counts as not sending: the command then acts here.
func (w *maWatch) MAActive(ctx context.Context) bool {
	w.mu.Lock()
	if w.activeSeen && w.now().Sub(w.activeAt) < maActiveFor {
		a := w.active
		w.mu.Unlock()
		return a
	}
	w.mu.Unlock()
	qctx, cancel := context.WithTimeout(ctx, maAskWithin)
	q, err := w.queue(qctx)
	cancel()
	a := err == nil && maPlays(q.State)
	w.setActive(a, q.ID)
	return a
}

func (w *maWatch) setActive(a bool, queueID string) {
	if !a {
		queueID = ""
	}
	w.mu.Lock()
	w.activeQ = queueID
	w.active, w.activeAt, w.activeSeen = a, w.now(), true
	w.mu.Unlock()
}

// forgetActive makes the next MAActive ask MA (after a command that changes its state).
func (w *maWatch) forgetActive() {
	w.mu.Lock()
	w.activeSeen = false
	w.mu.Unlock()
}

// expectStop is a stop sent to MA (or about to be): MAIdle says false until MA answers after it.
func (w *maWatch) expectStop() {
	w.mu.Lock()
	w.idle, w.idleAt = false, time.Time{}
	w.idleGen++
	w.activeSeen = false
	w.mu.Unlock()
}

// MAIdle says whether MA last said it no longer sends to the Show. It never waits: polled (by the
// receiver's SilenceFor), it asks MA in the background at most every maIdleEvery.
func (w *maWatch) MAIdle() bool {
	w.mu.Lock()
	idle := w.idle
	ask := !w.idleAsking && w.now().Sub(w.idleAt) >= maIdleEvery
	gen := w.idleGen
	if ask {
		w.idleAsking = true
	}
	w.mu.Unlock()
	if ask {
		safego.Go("music assistant idle", func() {
			ctx, cancel := context.WithTimeout(context.Background(), maAskWithin)
			q, err := w.queue(ctx)
			cancel()
			w.mu.Lock()
			w.idleAsking, w.idleAt = false, w.now()
			if err == nil && gen == w.idleGen {
				w.idle = !maPlays(q.State)
			}
			w.mu.Unlock()
		})
	}
	return idle
}

// Run watches MA until ctx ends: at once, every 5 minutes (every 30 s at first while the player is not found), while AirPlay plays every 10 s, and once
// about a second into each new session.
func (w *maWatch) Run(ctx context.Context) error {
	w.step(ctx, true)
	t := time.NewTicker(w.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			w.step(ctx, false)
		}
	}
}

// step asks MA if it is time to (or force).
func (w *maWatch) step(ctx context.Context, force bool) {
	var s sessionInfo
	if w.rcv != nil {
		ss := w.rcv.Session()
		s = sessionInfo{active: ss.Active, hasMeta: ss.HasMeta, since: ss.Since}
	}
	now := w.now()
	w.mu.Lock()
	since, fbSince, sessSince := now.Sub(w.lastCheck), w.fbSince, w.sessSince
	soon := w.configured && (!w.reachable || !w.found) && now.Sub(w.startedAt) < maRetryWindow
	w.mu.Unlock()
	due := force || since >= maStatusEvery || (soon && since >= maRetryEvery)
	if s.active {
		due = due || since >= maPlayingEvery ||
			(!sessSince.Equal(s.since) && now.Sub(s.since) >= maNewSessionAfter) ||
			(!s.hasMeta && now.Sub(s.since) >= maFallbackAfter && !fbSince.Equal(s.since))
	}
	if due {
		w.check(ctx, s)
	}
}

// sessionInfo is the part of the receiver's session the watch looks at.
type sessionInfo struct {
	active, hasMeta bool
	since           time.Time
}

// check asks MA about its Show player. While AirPlay plays it tells the receiver whether MA is the
// sender and, where AirPlay brought no title and artist, MA's (P6-R9).
func (w *maWatch) check(ctx context.Context, s sessionInfo) {
	now := w.now()
	w.mu.Lock()
	w.lastCheck = now
	if s.active {
		w.sessSince = s.since
	}
	w.mu.Unlock()
	q, err := w.queue(ctx)
	if err != nil {
		return
	}
	plays := maPlays(q.State)
	w.setActive(plays, q.ID)
	if !s.active || w.rcv == nil {
		return // no session to label: SongPlay's mark for the next one stays
	}
	if plays || now.Sub(s.since) > maMarkGrace {
		w.rcv.SetFromMA(plays)
	}
	if plays && !s.hasMeta && now.Sub(s.since) >= maFallbackAfter && q.Current != nil {
		w.rcv.SetFallbackTrack(q.Current.Name, strings.Join(q.Current.Artists, ", "))
		w.mu.Lock()
		w.fbSince = s.since
		w.mu.Unlock()
	}
}

// Status is the status's music_assistant part; a nil watch is MA not set up.
func (w *maWatch) Status() api.MusicAssistant {
	if w == nil {
		return api.MusicAssistant{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	st := api.MusicAssistant{Configured: w.configured, Reachable: w.reachable, PlayerFound: w.found}
	if w.lastErr != nil {
		st.Error = turn.MusicSentence(w.lastErr) // a fixed German sentence
	}
	return st
}
