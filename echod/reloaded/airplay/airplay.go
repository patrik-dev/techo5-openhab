// Package airplay is the Show as an AirPlay speaker (Plan 6): avahi announces it, nqptp keeps AirPlay
// 2's clock, shairport-sync receives, and what it sends plays as the music source "airplay". AirPlay 2
// is the default; TECHO5's firewall door is opened for it only while it runs (door.go). The classic
// receiver is optional: it takes over after three failed starts, or by setting, where its program
// exists. No program runs as root but avahi (which drops root itself) and iptables for the door,
// and on the Dot nqptp until it has its ports (nqptpSpec).
//
// Herkunft: TECHO5 internal/feature/streaming/airplay.go (runAirPlayReceiver, runAirPlay2,
// airplaySession; Stand fefb1019). Removed: Home
// Assistant, ESPHome, media, home, DACP (no control of a sender), the paused sender's 30-minute wait.
package airplay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/recv"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// ErrOff is what a request for AirPlay gets while it is turned off (its sentence is turn's, Task 8).
var ErrOff = errors.New("airplay: off")

// The status sentences when AirPlay cannot run (P6-R1).
var (
	ErrNoClassic = errors.New("Klassisches AirPlay gibt es auf diesem " + board.Short + " nicht.")
	ErrWontStart = errors.New("AirPlay startet nicht.")
)

// The other status sentences; none names the Show, a sender or an address.
const (
	msgPrepare     = "AirPlay konnte nicht vorbereitet werden."
	msgReceiver    = "Der AirPlay-Empfänger ist abgebrochen und startet neu."
	msgClock       = "Die AirPlay-2-Uhr ist abgebrochen und startet neu."
	msgAvahi       = "Die Bekanntgabe im Netz ist abgebrochen und startet neu."
	msgDoor        = "Die Firewall-Tür für AirPlay 2 ließ sich nicht öffnen."
	msgRestarted   = "AirPlay nach internem Fehler neu gestartet."
	coverKeyPrefix = "airplay-"
)

// The image's programs and where the receiver keeps its files (TECHO5 streaming.go).
const (
	DefaultRunDir       = "/run/techo-reloaded-airplay"
	DefaultClassicPath  = "/usr/bin/shairport-sync"
	DefaultAirPlay2Path = "/usr/local/bin/techo5-shairport-sync"
	DefaultNqptpPath    = "/usr/local/bin/techo5-nqptp"
)

// capNetBindService is Linux's CAP_NET_BIND_SERVICE: nqptp binds PTP's ports 319 and 320 with it,
// as the receiver user (P6-R2).
const capNetBindService = 10

// The tries before AirPlay 2 counts as not starting, and how long nqptp gets to set up its clock.
const (
	airplay2Tries = 3
	clockWait     = 3 * time.Second
	avahiHead     = time.Second
)

// Options configure the receiver. Empty paths are the defaults above.
type Options struct {
	Enabled       bool
	Name, Mode    string // config.AirPlay
	RunDir        string // DefaultRunDir: configuration, pipes, the delay file and the door's marker
	ClassicPath   string
	AirPlay2Path  string
	NqptpPath     string
	JumpFile      string                                  // DefaultJumpFile
	Interpolation string                                  // "basic" (default, P6-R12) or "soxr"
	Pending       func() time.Duration                    // how much audio is queued and not yet heard; nil: none told
	SetVolume     func(level int)                         // the sender's slider (P6-R4); nil: the player's
	Covers        func(key string, data []byte)           // a cover (JPEG/PNG ≤ 1 MiB) under key; must not block long
	Iptables      func(tool string, args ...string) error // runs iptables as root; nil: the real one
}

// State is what the status shows.
type State struct {
	Enabled, Running, ClassicAvailable bool
	Mode                               string // the receiver running or last started: airplay2 or classic
	LastError                          string // a German sentence, never a name or address
}

// Session is the sender's session as the metadata tells of it.
type Session struct {
	Active, Paused bool
	Sender         string // as the sender names itself (raw)
	Since          time.Time
	HasMeta        bool // the session gave a title or an artist of its own
}

// plumbing is what prepare sets up for a run.
type plumbing struct {
	audioR    io.Reader // shairport-sync's standard output, read side
	audioW    io.Writer // its write side, the receiver's Stdout
	meta      io.Reader // the metadata pipe, opened so it never ends
	metaPath  string
	avahiConf string
	close     func()
}

// Receiver is the AirPlay receiver.
type Receiver struct {
	o      Options
	player *music.Player

	// Platform and time, replaced in tests.
	prepare  func(ctx context.Context) (*plumbing, error)
	start    func(recv.Spec) (recv.Process, error)
	after    func(time.Duration) <-chan time.Time
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration)
	exists   func(path string) bool
	iptables func(tool string, args ...string) error
	clock    string // where nqptp keeps the clock the receiver reads

	pendingOut atomic.Pointer[os.File]
	// inFlight is the audio read from the pipe and not yet queued for the speaker, in bytes; tellMu keeps
	// what the receiver is told in order (tellPending).
	inFlight atomic.Int64
	tellMu   sync.Mutex
	fellBack atomic.Bool // AirPlay 2 would not start: classic until the receiver starts again

	mu         sync.Mutex
	state      State
	errFrom    string
	running    recv.Process // the receiver process State.Running is about
	sess       Session
	nextSender string // what the session being set up named itself
	title      string
	artist     string
	album      string
	cover      string
	coverN     int
	fbTitle    string
	fbArtist   string
	fromMA     bool
	fromMALeft int       // sessions to end before fromMA is dropped
	volFrom    time.Time // when the session's first pvol came (its opening); zero: none yet
	volBase    int       // the level the session's opening left
	volMoved   bool      // the sender sent a level other than its opening's: every pvol is taken
	silenced   bool
	silenceGen uint64
	aside      bool // something else took the speaker: drained until quiet or a new start
	lastAudio  time.Time
	src        *source
	startedCh  chan struct{}
}

// New returns the receiver; it is built whether AirPlay is on or not.
func New(o Options, p *music.Player) *Receiver {
	if o.RunDir == "" {
		o.RunDir = DefaultRunDir
	}
	if o.ClassicPath == "" {
		o.ClassicPath = DefaultClassicPath
	}
	if o.AirPlay2Path == "" {
		o.AirPlay2Path = DefaultAirPlay2Path
	}
	if o.NqptpPath == "" {
		o.NqptpPath = DefaultNqptpPath
	}
	if o.JumpFile == "" {
		o.JumpFile = DefaultJumpFile
	}
	if o.Mode == "" {
		o.Mode = config.AirPlayModeAirPlay2
	}
	r := &Receiver{
		o: o, player: p,
		start: recv.Start, after: time.After, now: time.Now, sleep: sleepCtx, exists: isFile,
		iptables: o.Iptables, clock: "/dev/shm/nqptp",
		state: State{Enabled: o.Enabled},
	}
	if r.iptables == nil {
		r.iptables = platformIptables
	}
	r.prepare = func(ctx context.Context) (*plumbing, error) { return platformPrepare(ctx, r) }
	return r
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func (r *Receiver) marker() string      { return filepath.Join(r.o.RunDir, "door-open") }
func (r *Receiver) confPath() string    { return filepath.Join(r.o.RunDir, "shairport-sync.conf") }
func (r *Receiver) pendingPath() string { return filepath.Join(r.o.RunDir, "airplay-pending") }

// State returns the receiver's state.
func (r *Receiver) State() State {
	r.mu.Lock()
	s := r.state
	r.mu.Unlock()
	s.ClassicAvailable = r.exists(r.o.ClassicPath)
	return s
}

// Session returns the sender's session.
func (r *Receiver) Session() Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sess
	s.HasMeta = r.hasMetaLocked()
	return s
}

// Run runs the receiver until ctx ends. First a door left open by a crash is closed (P6-R3); off, it
// then waits for ctx and starts nothing. A panic in a run's parts ends that run, programs and all, and
// a new one is prepared after the usual wait.
func (r *Receiver) Run(ctx context.Context) error {
	r.closeDoorAfterCrash()
	defer r.closeDoorAfterCrash() // anything a panic left open
	r.mu.Lock()
	r.state, r.errFrom, r.running = State{Enabled: r.o.Enabled}, "", nil
	r.mu.Unlock()
	if !r.o.Enabled {
		<-ctx.Done()
		return nil
	}
	r.fellBack.Store(false)
	var wait time.Duration
	for {
		begin := r.now()
		pl, err := r.prepare(ctx)
		if err != nil {
			r.setErr("prepare", msgPrepare)
			slog.Warn("airplay: preparing failed", "err", recv.Scrub(err.Error()))
		} else {
			r.clearErr("prepare")
			if !r.runSession(ctx, pl) {
				return nil
			}
			r.setErr("session", msgRestarted)
			slog.Warn("airplay: a panic ended the receiver; it starts again")
		}
		if wait == 0 || r.now().Sub(begin) > recv.RanLong {
			wait = recv.RestartFirst
		} else {
			wait = min(wait*2, recv.RestartMost)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-r.after(wait):
		}
	}
}

// runSession runs avahi, the metadata reader, the audio pump and the receiver on pl until ctx ends or
// one of them panics; it says whether one panicked while ctx went on.
func (r *Receiver) runSession(ctx context.Context, pl *plumbing) (panicked bool) {
	defer pl.close()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var crashed atomic.Bool
	guarded := func(name string, f func()) {
		if safego.Run(name, f) {
			crashed.Store(true)
			cancel()
		}
	}
	var wg sync.WaitGroup
	part := func(name string, f func()) {
		wg.Add(1)
		safego.Go(name, func() {
			defer wg.Done()
			guarded(name, f)
		})
	}
	part("airplay metadata", func() { follow(pl.meta, r) })
	part("airplay audio", func() { r.pump(sctx, pl.audioR) })
	part("airplay avahi", func() { r.supervise(sctx, recv.AvahiSpec(pl.avahiConf), "", msgAvahi) })
	select {
	case <-sctx.Done():
	case <-r.after(avahiHead):
		guarded("airplay receiver", func() { r.receive(sctx, pl) })
	}
	cancel()
	pl.close() // ends the metadata reader and the pump
	r.receiverGone()
	wg.Wait()
	return crashed.Load() && ctx.Err() == nil
}

// receive runs the receiver the mode asks for until ctx ends: AirPlay 2, falling back to classic after
// three failed starts where classic exists, resting with ErrWontStart where not; or classic.
func (r *Receiver) receive(ctx context.Context, pl *plumbing) {
	if r.o.Mode != config.AirPlayModeClassic && !r.fellBack.Load() {
		if !r.runAirPlay2(ctx, pl) || ctx.Err() != nil {
			return
		}
		if !r.exists(r.o.ClassicPath) {
			slog.Warn("airplay: AirPlay 2 would not start, and there is no classic receiver")
			r.rest(ctx, ErrWontStart.Error())
			return
		}
		slog.Warn("airplay: AirPlay 2 would not start; the classic receiver takes over until AirPlay starts again")
		r.fellBack.Store(true)
	}
	if !r.exists(r.o.ClassicPath) {
		r.rest(ctx, i18n.F("Klassisches AirPlay gibt es auf diesem %s nicht.", board.Short))
		return
	}
	if err := writeConf(r.confPath(), shairportConf(r.o.Name, pl.metaPath, false, r.o.Interpolation)); err != nil {
		r.rest(ctx, msgPrepare)
		return
	}
	r.supervise(ctx, r.receiverSpec(pl, r.o.ClassicPath, nil), config.AirPlayModeClassic, msgReceiver)
}

// rest shows msg and waits for ctx: nothing runs until the receiver starts again.
func (r *Receiver) rest(ctx context.Context, msg string) {
	r.setErr("rest", msg)
	r.mu.Lock()
	r.state.Running, r.running = false, nil
	r.mu.Unlock()
	<-ctx.Done()
}

// runAirPlay2 opens the door, runs nqptp and the AirPlay 2 receiver until ctx ends, closes the door,
// and says whether either kept stopping as it started (airplay2Tries).
func (r *Receiver) runAirPlay2(ctx context.Context, pl *plumbing) (failed bool) {
	if err := writeConf(r.confPath(), shairportConf(r.o.Name, pl.metaPath, true, r.o.Interpolation)); err != nil {
		slog.Warn("airplay: writing the AirPlay 2 configuration failed", "err", err)
		return true
	}
	r.openDoor()
	defer r.closeDoor()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var clockFailed atomic.Bool
	clockDone := make(chan struct{})
	clockTried := make(chan struct{}) // nqptp's first start was tried
	sup := r.supervisor(ctx, "", msgClock)
	startClock := sup.Start
	var tried sync.Once
	sup.Start = func(sp recv.Spec) (recv.Process, error) {
		defer tried.Do(func() { close(clockTried) })
		return startClock(sp)
	}
	safego.Go("airplay nqptp", func() {
		defer close(clockDone)
		if sup.RunTries(ctx, r.nqptpSpec(), airplay2Tries) {
			clockFailed.Store(true)
			cancel()
		}
	})
	// The receiver finds the clock as it starts: nqptp starts first and gets a moment to set it up.
	select {
	case <-clockTried:
	case <-ctx.Done():
	}
	for end := time.Now().Add(clockWait); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(r.clock); err == nil {
			break
		}
	}
	if f, err := os.OpenFile(r.pendingPath(), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644); err != nil {
		slog.Warn("airplay: the delay file failed; AirPlay 2 keeps time by its offset alone", "err", err)
	} else {
		r.pendingOut.Store(f)
		defer func() { r.pendingOut.Store(nil); f.Close() }()
	}
	env := []string{"SPS_STDOUT_DELAY_FILE=" + r.pendingPath()}
	failed = r.supervisor(ctx, config.AirPlayModeAirPlay2, msgReceiver).RunTries(ctx, r.receiverSpec(pl, r.o.AirPlay2Path, env), airplay2Tries)
	cancel()
	<-clockDone
	return failed || clockFailed.Load()
}

// nqptpSpec is nqptp as the receiver user with only the right to bind low ports (P6-R2). Where the
// kernel cannot do that (board.AmbientCaps) it starts as root and, as under TECHO5, becomes the
// receiver user itself (-u) once it has its ports, before it reads anything from the network.
func (r *Receiver) nqptpSpec() recv.Spec { return r.nqptpSpecFor(board.AmbientCaps) }

func (r *Receiver) nqptpSpecFor(ambient bool) recv.Spec {
	if !ambient {
		return recv.Spec{Name: "nqptp", Path: r.o.NqptpPath, Args: []string{"-u", recv.ReceiverUser},
			Stderr: recv.LogLines("airplay nqptp", worthLogging)}
	}
	return recv.Spec{Name: "nqptp", Path: r.o.NqptpPath, Stderr: recv.LogLines("airplay nqptp", worthLogging),
		Receiver: true, AmbientCaps: []uintptr{capNetBindService}}
}

// receiverSpec is shairport-sync at path as the receiver user, its audio into the pipe.
func (r *Receiver) receiverSpec(pl *plumbing, path string, env []string) recv.Spec {
	return recv.Spec{Name: "shairport-sync", Path: path, Args: []string{"-c", r.confPath()}, Env: env,
		Stdout: pl.audioW, Stderr: recv.LogLines("airplay shairport-sync", worthLogging), Receiver: true}
}

// worthLogging keeps what shairport-sync and nqptp say as warnings and errors (TECHO5 airplayWorthLogging).
func worthLogging(line string) bool {
	return recv.ContainsAny(line, "warning", "Warning", "WARNING", "error", "Error", "ERROR", "fatal", "Fatal", "FATAL")
}

// writeConf writes shairport-sync's configuration.
func writeConf(path, conf string) error {
	return os.WriteFile(path, []byte(conf), 0o644)
}

// supervisor is recv's supervision with the status kept: mode is set while the receiver of that mode
// runs ("" for the helpers), and msg shown when a program stops.
func (r *Receiver) supervisor(ctx context.Context, mode, msg string) recv.Supervisor {
	return recv.Supervisor{
		Start: func(sp recv.Spec) (recv.Process, error) {
			if mode != "" {
				// A new receiver has no session, whatever the last one had open.
				r.receiverGone()
			}
			p, err := r.start(sp)
			if err != nil {
				r.setErr(sp.Name, msg)
				slog.Warn("airplay: a program would not start", "program", sp.Name, "err", recv.Scrub(err.Error()))
				return nil, err
			}
			r.clearErr(sp.Name)
			if mode != "" {
				r.mu.Lock()
				r.state.Running, r.state.Mode, r.running = true, mode, p
				r.mu.Unlock()
			}
			began := r.now()
			safego.Go("airplay program watch", func() {
				<-p.Exited()
				r.mu.Lock()
				if r.running == p {
					r.state.Running, r.running = false, nil
				}
				r.mu.Unlock()
				if ctx.Err() != nil {
					return
				}
				r.setErr(sp.Name, msg)
				err := p.Err()
				if err == nil {
					err = recv.ErrExited
				}
				slog.Warn("airplay: a program stopped", "program", sp.Name, "after", r.now().Sub(began).Round(time.Second), "err", recv.Scrub(err.Error()))
			})
			return p, nil
		},
		After: r.after, Now: r.now,
	}
}

// supervise runs sp until ctx ends.
func (r *Receiver) supervise(ctx context.Context, sp recv.Spec, mode, msg string) {
	r.supervisor(ctx, mode, msg).Run(ctx, sp, nil)
}

// openDoor lets AirPlay 2's senders in: the marker first, so a crash from here on is cleaned up at the
// next start. Without a marker the door stays shut (it could not be cleaned up after a crash).
func (r *Receiver) openDoor() {
	if err := os.WriteFile(r.marker(), nil, 0o600); err != nil {
		slog.Warn("airplay: the door's marker could not be written; the door stays shut", "err", err)
		r.setErr("door", msgDoor)
		return
	}
	if err := door(true, r.iptables, r.o.JumpFile); err != nil {
		slog.Warn("airplay: opening the firewall door for AirPlay 2 failed", "err", err)
		r.setErr("door", msgDoor)
		return
	}
	r.clearErr("door")
}

// closeDoor takes the door out again and the marker with it once that worked; a jump file that is not
// there has nothing to close. Otherwise the marker stays, for the next try.
func (r *Receiver) closeDoor() {
	if err := door(false, r.iptables, r.o.JumpFile); err != nil && !errors.Is(err, errNoJump) {
		slog.Warn("airplay: closing the firewall door failed; tried again at the next start", "err", err)
		return
	}
	if err := os.Remove(r.marker()); err != nil && !os.IsNotExist(err) {
		slog.Warn("airplay: removing the door's marker failed", "err", err)
	}
}

// closeDoorAfterCrash closes a door whose marker is still there.
func (r *Receiver) closeDoorAfterCrash() {
	if _, err := os.Lstat(r.marker()); err != nil {
		return
	}
	slog.Warn("airplay: the firewall door was left open; closing it")
	r.closeDoor()
}

// setErr shows msg, set by from. Resting (rest) is the last word until the receiver starts again.
func (r *Receiver) setErr(from, msg string) {
	r.mu.Lock()
	if r.errFrom != "rest" || from == "rest" {
		r.state.LastError, r.errFrom = msg, from
	}
	r.mu.Unlock()
}

// clearErr takes the error back if from set it.
func (r *Receiver) clearErr(from string) {
	r.mu.Lock()
	if r.errFrom == from {
		r.state.LastError, r.errFrom = "", ""
	}
	r.mu.Unlock()
}

// --- the session ---------------------------------------------------------------------------------

// Started returns a channel closed when audio is next heard from a start: a new source's first audio
// in the player, or the first after a session began or was flushed. Call it before asking for the
// start.
func (r *Receiver) Started() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.startedCh == nil {
		r.startedCh = make(chan struct{})
	}
	return r.startedCh
}

func (r *Receiver) markStarted() {
	r.mu.Lock()
	if r.startedCh != nil {
		close(r.startedCh)
		r.startedCh = nil
	}
	r.mu.Unlock()
}

// Silence drops the sender's audio until its session ends or a new one begins (Stopp bei fremdem
// Absender, P6-R5); a track playing ends.
func (r *Receiver) Silence() {
	r.mu.Lock()
	r.silenced = true
	r.silenceGen++
	src := r.src
	r.mu.Unlock()
	if src != nil {
		src.finish()
	}
}

// SilenceFor drops the sender's audio until until says so (polled), d has passed, or a session begins
// or ends (P6-R7); a later Silence, SilenceFor or Unsilence replaces it.
func (r *Receiver) SilenceFor(d time.Duration, until func() bool) {
	r.Silence()
	r.mu.Lock()
	gen := r.silenceGen
	r.mu.Unlock()
	end := time.Now().Add(d)
	safego.Go("airplay silence", func() {
		t := time.NewTicker(silencePoll)
		defer t.Stop()
		for {
			r.mu.Lock()
			over := r.silenceGen != gen
			r.mu.Unlock()
			if over {
				return
			}
			if !time.Now().Before(end) || (until != nil && until()) {
				break
			}
			<-t.C
		}
		r.mu.Lock()
		if r.silenceGen == gen {
			r.silenced = false
			r.silenceGen++
		}
		r.mu.Unlock()
	})
}

// silencePoll is how often SilenceFor asks until.
const silencePoll = 50 * time.Millisecond

// Unsilence takes Silence back, and what was set aside: AirPlay was asked for again.
func (r *Receiver) Unsilence() {
	r.mu.Lock()
	r.silenced, r.aside = false, false
	r.silenceGen++
	r.mu.Unlock()
}

func (r *Receiver) isSilenced() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.silenced
}

// SetFromMA says whether the sender is Music Assistant, for the session playing and the next one.
func (r *Receiver) SetFromMA(v bool) {
	r.mu.Lock()
	r.fromMA = v
	r.fromMALeft = 1
	if r.sess.Active {
		r.fromMALeft = 2
	}
	r.mu.Unlock()
	r.pushMeta()
}

// SetFallbackTrack shows title and artist (from Music Assistant's queue, P6-R9) while the session gave
// none of its own; its own always win.
func (r *Receiver) SetFallbackTrack(title, artist string) {
	r.mu.Lock()
	if r.hasMetaLocked() {
		r.mu.Unlock()
		return
	}
	r.fbTitle, r.fbArtist = title, artist
	r.mu.Unlock()
	r.pushMeta()
}

func (r *Receiver) hasMetaLocked() bool { return r.title != "" || r.artist != "" }

// track is what plays, for the player.
func (r *Receiver) track() music.Track {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := music.Track{Source: Kind, Title: r.title, Artist: r.artist, Album: r.album, Sender: r.sess.Sender,
		FromMA: r.fromMA, Cover: r.cover}
	if !r.hasMetaLocked() {
		t.Title, t.Artist = r.fbTitle, r.fbArtist
	}
	return t
}

// pushMeta tells the player what plays now.
func (r *Receiver) pushMeta() {
	r.mu.Lock()
	src := r.src
	r.mu.Unlock()
	if src == nil {
		return
	}
	if m := src.metaFunc(); m != nil {
		m(r.track())
	}
}

// detach forgets s once its Run returned. Taken from it by the player (replaced: the radio, a stop
// here) while its session goes on, the sender's audio is set aside until it is quiet a moment or
// starts anew, rather than taking the speaker straight back.
func (r *Receiver) detach(s *source, replaced bool) {
	r.mu.Lock()
	if r.src == s {
		r.src = nil
		if replaced && r.sess.Active {
			r.aside = true
		}
	}
	r.mu.Unlock()
}

// endSourceLocked ends the source playing, if any; it returns it to be finished outside the lock.
func (r *Receiver) endSourceLocked() *source {
	s := r.src
	r.src = nil
	return s
}

// receiverGone is shairport-sync starting anew or stopping: a session it had open is over.
func (r *Receiver) receiverGone() {
	r.mu.Lock()
	active := r.sess.Active
	r.mu.Unlock()
	if active {
		r.end()
	}
}

// The handler: what the metadata says (meta.go), from its one reading goroutine.

func (r *Receiver) song(title, artist, album string) {
	r.mu.Lock()
	r.title, r.artist, r.album = title, artist, album
	if r.hasMetaLocked() {
		r.fbTitle, r.fbArtist = "", ""
	}
	r.mu.Unlock()
	r.pushMeta()
}

// picture takes a cover: JPEG or PNG, handed on under a key of its own; anything else, or none, takes
// the cover down.
func (r *Receiver) picture(b []byte) {
	key := ""
	if (isJPEG(b) || isPNG(b)) && len(b) <= largestPicture && r.o.Covers != nil {
		r.mu.Lock()
		r.coverN++
		key = coverKeyPrefix + strconv.Itoa(r.coverN)
		r.mu.Unlock()
		r.o.Covers(key, b)
	}
	r.mu.Lock()
	r.cover = key
	r.mu.Unlock()
	r.pushMeta()
}

func isJPEG(b []byte) bool { return len(b) > 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff }
func isPNG(b []byte) bool  { return len(b) > 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n" }

// begin is a session starting to play: a new session unsilences and is no longer set aside.
func (r *Receiver) begin() {
	r.mu.Lock()
	now := r.now()
	if !r.volFrom.IsZero() && now.Sub(r.volFrom) >= volumeOpening {
		// A session begun without the last one's pend: the last one's slider is not this one's.
		r.volFrom, r.volMoved = time.Time{}, false
	}
	r.sess = Session{Active: true, Since: now, Sender: r.nextSender}
	r.nextSender = ""
	r.silenced, r.aside = false, false
	r.silenceGen++
	src := r.src
	r.mu.Unlock()
	if src != nil {
		src.setSenderPaused(false)
		src.setFresh()
		r.player.SourcePaused(src, false)
	}
	r.pushMeta()
}

// end is the session over: its song, cover and fallback go, Silence ends, the track ends.
func (r *Receiver) end() {
	r.mu.Lock()
	was := r.sess.Active
	r.sess.Active, r.sess.Paused = false, false
	r.title, r.artist, r.album, r.cover, r.fbTitle, r.fbArtist = "", "", "", "", "", ""
	r.silenced, r.aside = false, false
	r.volFrom, r.volMoved = time.Time{}, false
	r.silenceGen++
	// Only a session that was open counts toward SetFromMA's two (a stray pend does not).
	if was && r.fromMALeft > 0 {
		if r.fromMALeft--; r.fromMALeft == 0 {
			r.fromMA = false
		}
	}
	src := r.endSourceLocked()
	r.mu.Unlock()
	if src != nil {
		src.finish()
	}
}

// resume is the sender playing on after a flush (prsm). Only after it said it paused is that playing
// again, which takes back what was set aside (as TECHO5 counts starts): Music Assistant sends prsm
// about 15 times a second all through its play (Task 11), and those are not a start.
func (r *Receiver) resume() {
	r.mu.Lock()
	if r.sess.Paused {
		r.aside = false
	}
	r.sess.Paused = false
	src := r.src
	r.mu.Unlock()
	if src != nil {
		src.setSenderPaused(false)
		r.player.SourcePaused(src, false)
	}
}

func (r *Receiver) flush() {
	r.mu.Lock()
	src := r.src
	r.mu.Unlock()
	if src != nil {
		src.setFresh()
	}
}

func (r *Receiver) caps(paused bool) {
	r.mu.Lock()
	if !paused && r.sess.Paused {
		r.aside = false // played again on the sender: asked for
	}
	r.sess.Paused = paused
	src := r.src
	r.mu.Unlock()
	if src != nil {
		src.setSenderPaused(paused)
		r.player.SourcePaused(src, paused)
	}
}

// volumeOpening is how long after a session's first pvol what the sender sends is still its opening.
// Music Assistant sends a stale level as the session begins and its own 20 ms later (Task 11); a move of
// the slider in the session's first second is lost.
const volumeOpening = time.Second

// volume takes a move of the sender's slider. What a session sends as it opens is the sender's old
// position, not a move (P6-R4): its first pvol and any within volumeOpening of it, and after that the
// opening's level again (Music Assistant repeats it about 2 s on), until the sender sends another
// level. From then on every pvol is taken.
func (r *Receiver) volume(data string) {
	level, ok := step(data)
	if !ok {
		return
	}
	now := r.now()
	r.mu.Lock()
	take := false
	switch {
	case r.volFrom.IsZero():
		r.volFrom, r.volBase, r.volMoved = now, level, false
	case r.volMoved:
		take = true
	case now.Sub(r.volFrom) < volumeOpening:
		r.volBase = level
	case level != r.volBase:
		r.volMoved, take = true, true
	}
	r.mu.Unlock()
	if !take {
		return
	}
	if r.o.SetVolume != nil {
		r.o.SetVolume(level)
	} else {
		r.player.SetVolume(level)
	}
}

// senderLate is how long after pbeg a sender's name is still its session's, whatever the session was
// named as it was set up.
const senderLate = time.Second

// sender takes the name a sender gives itself (snam). A phone names itself as it sets the session up,
// before pbeg: the name is the next session's. Music Assistant names itself just after pbeg (Task 11): a
// name that comes while a session plays that has none yet, or has just begun, is that session's, and
// the player is told.
func (r *Receiver) sender(name string) {
	r.mu.Lock()
	now := r.now()
	ours := r.sess.Active && (r.sess.Sender == "" || now.Sub(r.sess.Since) < senderLate)
	if ours {
		r.sess.Sender = name
	} else {
		r.nextSender = name
	}
	r.mu.Unlock()
	if ours {
		r.pushMeta()
	}
}

// agent is the sender's user agent; nothing is made of it.
func (r *Receiver) agent(string) {}
