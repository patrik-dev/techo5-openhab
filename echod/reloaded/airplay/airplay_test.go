package airplay

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/recv"
)

// fakeOut is the player's output: it takes audio at once.
type fakeOut struct {
	mu     sync.Mutex
	writes int
}

func (o *fakeOut) WritePCM([]int16) error             { o.mu.Lock(); o.writes++; o.mu.Unlock(); return nil }
func (o *fakeOut) Flush()                             {}
func (o *fakeOut) SetVolume(int)                      {}
func (o *fakeOut) Duck(why string, step int, on bool) {}

// radio is a source that plays until it is told to stop.
type radio struct {
	ctxs chan context.Context
}

func (s *radio) Kind() string { return "radio" }
func (s *radio) Run(ctx context.Context, out music.Sink, meta func(music.Track)) error {
	s.ctxs <- ctx
	<-ctx.Done()
	return nil
}
func (s *radio) Pause() error  { return nil }
func (s *radio) Resume() error { return nil }
func (s *radio) Next() error   { return music.ErrUnsupported }

// fakeProc is a started program; fail makes it stop at once with an error.
type fakeProc struct {
	exited chan struct{}
	once   sync.Once
	err    error
}

func (p *fakeProc) end()                    { p.once.Do(func() { close(p.exited) }) }
func (p *fakeProc) Terminate() error        { p.end(); return nil }
func (p *fakeProc) Kill() error             { p.end(); return nil }
func (p *fakeProc) Exited() <-chan struct{} { return p.exited }
func (p *fakeProc) Err() error              { return p.err }

// world is a receiver with every program, pipe and the firewall faked, and a log of what happened.
type world struct {
	t      *testing.T
	r      *Receiver
	tables *fakeTables
	dir    string // the receiver's run folder
	paths  map[string]string
	audioW *io.PipeWriter
	metaW  *io.PipeWriter

	mu     sync.Mutex
	events []string
	specs  []recv.Spec
	fails  map[string]bool // program name or path -> stops at once
	refuse map[string]bool // program name or path -> does not start
}

func (w *world) log(e string) {
	w.mu.Lock()
	w.events = append(w.events, e)
	w.mu.Unlock()
}

func (w *world) eventsNow() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.events...)
}

// newTestReceiver is a receiver in a temporary folder with real time and fakes for the rest, for
// tests that call its parts directly.
func newTestReceiver(t *testing.T, o Options) *Receiver {
	return newWorld(t, o, true).r
}

// newWorld builds the receiver; classic says whether the classic program exists.
func newWorld(t *testing.T, o Options, classic bool) *world {
	t.Helper()
	dir := t.TempDir()
	bin := t.TempDir()
	w := &world{t: t, tables: newFakeTables(), dir: filepath.Join(dir, "run"), fails: map[string]bool{}, refuse: map[string]bool{},
		paths: map[string]string{}}
	for _, n := range []string{"classic", "airplay2", "nqptp", "clock"} {
		w.paths[n] = filepath.Join(bin, n)
	}
	for _, n := range []string{"airplay2", "nqptp", "clock"} {
		os.WriteFile(w.paths[n], nil, 0o755)
	}
	if classic {
		os.WriteFile(w.paths["classic"], nil, 0o755)
	}
	if o.Name == "" {
		o.Name = "Echo Show"
	}
	if o.Mode == "" {
		o.Mode = config.AirPlayModeAirPlay2
	}
	o.RunDir = w.dir
	o.ClassicPath, o.AirPlay2Path, o.NqptpPath = w.paths["classic"], w.paths["airplay2"], w.paths["nqptp"]
	if o.JumpFile == "" {
		o.JumpFile = writeJump(t, "INPUT 2 -i wlan0\n")
	}
	tables := w.tables
	o.Iptables = func(tool string, args ...string) error {
		w.log("iptables " + tool + " " + strings.Join(args, " "))
		return tables.run(tool, args...)
	}
	p := music.NewPlayer(&fakeOut{}, 5, 1)
	t.Cleanup(p.Close)
	r := New(o, p)
	r.clock = w.paths["clock"]
	r.sleep = func(context.Context, time.Duration) {}
	r.after = func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}
	r.prepare = func(ctx context.Context) (*plumbing, error) {
		if err := os.MkdirAll(w.dir, 0o755); err != nil {
			return nil, err
		}
		ar, aw := io.Pipe()
		mr, mw := io.Pipe()
		w.mu.Lock()
		w.audioW, w.metaW = aw, mw
		w.mu.Unlock()
		w.log("prepare")
		var once sync.Once
		return &plumbing{audioR: ar, audioW: aw, meta: mr, metaPath: filepath.Join(w.dir, "airplay-metadata"),
			avahiConf: filepath.Join(w.dir, "avahi-daemon.conf"),
			close: func() {
				once.Do(func() { ar.Close(); aw.Close(); mr.Close(); mw.Close() })
			}}, nil
	}
	r.start = func(sp recv.Spec) (recv.Process, error) {
		w.mu.Lock()
		w.specs = append(w.specs, sp)
		fail, refuse := w.fails[sp.Name] || w.fails[sp.Path], w.refuse[sp.Name] || w.refuse[sp.Path]
		w.mu.Unlock()
		w.log("start " + sp.Name)
		if refuse {
			return nil, errors.New("Start fehlgeschlagen")
		}
		p := &fakeProc{exited: make(chan struct{})}
		if fail {
			p.err = errors.New("exit status 1")
			p.end()
		}
		return p, nil
	}
	w.r = r
	return w
}

// run starts the receiver; the returned func ends it and waits for Run to return.
func (w *world) run() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := w.r.Run(ctx); err != nil {
			w.t.Errorf("Run: %v", err)
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				w.t.Fatal("Run did not return")
			}
		})
	}
	w.t.Cleanup(stop)
	return stop
}

// waitFor waits until ok, failing with what after 5 s.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}

func (w *world) specsNow() []recv.Spec {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]recv.Spec(nil), w.specs...)
}

func (w *world) started(name string) bool {
	return slices.Contains(w.eventsNow(), "start "+name)
}

func (w *world) iptablesCalls() []string {
	var out []string
	for _, e := range w.eventsNow() {
		if strings.HasPrefix(e, "iptables ") {
			out = append(out, e)
		}
	}
	return out
}

func (w *world) meta(s string) {
	w.t.Helper()
	w.mu.Lock()
	mw := w.metaW
	w.mu.Unlock()
	if _, err := mw.Write([]byte(s)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) audio(d time.Duration) {
	w.t.Helper()
	w.mu.Lock()
	aw := w.audioW
	w.mu.Unlock()
	if _, err := aw.Write(tone(d)); err != nil {
		w.t.Fatal(err)
	}
}

func playing(p *music.Player) string {
	tr, _ := p.Now()
	return tr.Source
}

func (w *world) markerThere() bool {
	_, err := os.Lstat(filepath.Join(w.dir, "door-open"))
	return err == nil
}

// The first audio of a session takes the speaker from the radio.
func TestFirstAudioReplacesRadio(t *testing.T) {
	w := newWorld(t, Options{Enabled: true, Mode: config.AirPlayModeClassic}, true)
	rd := &radio{ctxs: make(chan context.Context, 1)}
	_ = w.r.player.Play(context.Background(), rd)
	rctx := <-rd.ctxs
	started := w.r.Started()
	w.run()
	waitFor(t, "classic receiver", func() bool { return w.started("shairport-sync") })
	w.meta(item("ssnc", "snam", "Telefon") + item("ssnc", "pbeg", ""))
	waitFor(t, "session", func() bool { return w.r.Session().Active })
	w.audio(200 * time.Millisecond)
	waitFor(t, "AirPlay to play", func() bool { return playing(w.r.player) == "airplay" })
	if rctx.Err() == nil {
		t.Error("the radio plays on")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Error("Started not told")
	}
	tr, _ := w.r.player.Now()
	if tr.Sender != "Telefon" || tr.FromMA {
		t.Errorf("track %+v", tr)
	}
	if s := w.r.Session(); !s.Active || s.Sender != "Telefon" || s.Since.IsZero() || s.HasMeta {
		t.Errorf("session %+v", s)
	}
}

// Silenced, the sender's audio is drained until its session ends.
func TestSilenceUntilSessionEnd(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	ctx := context.Background()
	r.begin()
	r.Silence()
	r.deliver(ctx, tone(100*time.Millisecond))
	if playing(r.player) != "" {
		t.Fatal("silenced audio took the speaker")
	}
	r.end()
	r.deliver(ctx, tone(100*time.Millisecond))
	waitFor(t, "AirPlay to play after the session ended", func() bool { return playing(r.player) == "airplay" })
}

func TestSilenceForEndsEarlyWhenUntil(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	ctx := context.Background()
	r.begin()
	var mu sync.Mutex
	idle := false
	r.SilenceFor(time.Minute, func() bool { mu.Lock(); defer mu.Unlock(); return idle })
	r.deliver(ctx, tone(50*time.Millisecond))
	if playing(r.player) != "" {
		t.Fatal("silenced audio took the speaker")
	}
	mu.Lock()
	idle = true
	mu.Unlock()
	waitFor(t, "silence to end", func() bool { return !r.isSilenced() })
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
}

func TestSilenceForEndsAfterTimeout(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	ctx := context.Background()
	r.begin()
	begun := time.Now()
	r.SilenceFor(150*time.Millisecond, func() bool { return false })
	r.deliver(ctx, tone(50*time.Millisecond))
	if playing(r.player) != "" {
		t.Fatal("silenced audio took the speaker")
	}
	waitFor(t, "silence to end", func() bool { return !r.isSilenced() })
	if time.Since(begun) < 150*time.Millisecond {
		t.Error("silence ended early")
	}
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	// A later Silence is not ended by an earlier SilenceFor's time.
	r.SilenceFor(50*time.Millisecond, func() bool { return false })
	r.Silence()
	time.Sleep(200 * time.Millisecond)
	if !r.isSilenced() {
		t.Error("an earlier SilenceFor ended a later Silence")
	}
}

func TestNewSessionUnsilences(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	r.begin()
	r.Silence()
	r.begin()
	if r.isSilenced() {
		t.Fatal("a new session is still silenced")
	}
	r.deliver(context.Background(), tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	r.Silence()
	r.Unsilence()
	if r.isSilenced() {
		t.Error("Unsilence did not unsilence")
	}
}

// SetFromMA holds for the session playing and the next one, not after.
func TestFromMANextSession(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	ctx := context.Background()
	fromMA := func() bool { tr, _ := r.player.Now(); return tr.FromMA }
	r.SetFromMA(true)
	r.end() // a stray end, no session open: does not count
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	if !fromMA() {
		t.Error("the next session is not from MA")
	}
	r.end()
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	if fromMA() {
		t.Error("the session after the next one is from MA")
	}
	// Set while a session plays: that one shows it at once, and the next one too.
	r.SetFromMA(true)
	if !fromMA() {
		t.Error("the playing session does not show MA")
	}
	r.end()
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	if !fromMA() {
		t.Error("the session after the one it was set in is not from MA")
	}
	r.end()
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	if fromMA() {
		t.Error("still from MA two sessions on")
	}
}

func TestFallbackTrackOnlyWithoutMeta(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	r.begin()
	r.deliver(context.Background(), tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	r.SetFallbackTrack("Aus MA", "Künstler")
	waitFor(t, "fallback shown", func() bool { tr, _ := r.player.Now(); return tr.Title == "Aus MA" && tr.Artist == "Künstler" })
	if r.Session().HasMeta {
		t.Error("a fallback counts as the session's own song")
	}
	r.song("Eigen", "Band", "")
	waitFor(t, "own song shown", func() bool { tr, _ := r.player.Now(); return tr.Title == "Eigen" && tr.Artist == "Band" })
	r.SetFallbackTrack("Anders", "Wer")
	time.Sleep(20 * time.Millisecond)
	if tr, _ := r.player.Now(); tr.Title != "Eigen" {
		t.Errorf("a fallback replaced the session's own song: %+v", tr)
	}
	if !r.Session().HasMeta {
		t.Error("HasMeta false with a song")
	}
}

// Off: nothing starts, not even a look at the firewall.
func TestDisabledStartsNothingNoIptables(t *testing.T) {
	w := newWorld(t, Options{Enabled: false}, true)
	stop := w.run()
	time.Sleep(100 * time.Millisecond)
	stop()
	if ev := w.eventsNow(); len(ev) != 0 {
		t.Errorf("off, it did %q", ev)
	}
	if s := w.r.State(); s.Enabled || s.Running || s.LastError != "" {
		t.Errorf("state %+v", s)
	}
}

// Classic: no iptables call at all, start to end.
func TestClassicModeNoIptablesCall(t *testing.T) {
	w := newWorld(t, Options{Enabled: true, Mode: config.AirPlayModeClassic}, true)
	stop := w.run()
	waitFor(t, "classic receiver", func() bool { return w.started("shairport-sync") })
	waitFor(t, "running", func() bool { return w.r.State().Running })
	if s := w.r.State(); s.Mode != config.AirPlayModeClassic || !s.ClassicAvailable {
		t.Errorf("state %+v", s)
	}
	stop()
	if c := w.iptablesCalls(); len(c) != 0 {
		t.Errorf("classic ran %q", c)
	}
	for _, sp := range w.specsNow() {
		if sp.Path == w.paths["airplay2"] || sp.Path == w.paths["nqptp"] {
			t.Errorf("classic started %s", sp.Path)
		}
	}
}

// The door opens (marker first) before nqptp and the AirPlay 2 receiver start.
func TestAirPlay2OpensDoorBeforeReceiver(t *testing.T) {
	w := newWorld(t, Options{Enabled: true}, true)
	w.run()
	waitFor(t, "AirPlay 2 receiver", func() bool { return w.started("shairport-sync") })
	ev := w.eventsNow()
	ins := slices.Index(ev, "iptables iptables-legacy -w -I INPUT 2 -i wlan0 -j TECHO5-AP2")
	ins6 := slices.Index(ev, "iptables ip6tables-legacy -w -I INPUT 2 -i wlan0 -j TECHO5-AP2")
	clock, rcv := slices.Index(ev, "start nqptp"), slices.Index(ev, "start shairport-sync")
	if ins < 0 || ins6 < 0 || clock < 0 || ins > clock || ins6 > clock || clock > rcv {
		t.Errorf("order %q", ev)
	}
	if !w.markerThere() {
		t.Error("no marker while the door is open")
	}
	waitFor(t, "running", func() bool { return w.r.State().Running })
	if s := w.r.State(); s.Mode != config.AirPlayModeAirPlay2 {
		t.Errorf("state %+v", s)
	}
	var env []string
	for _, sp := range w.specsNow() {
		if sp.Path == w.paths["airplay2"] {
			env = sp.Env
		}
	}
	if !slices.Contains(env, "SPS_STDOUT_DELAY_FILE="+filepath.Join(w.dir, "airplay-pending")) {
		t.Errorf("receiver env %q", env)
	}
	conf, _ := os.ReadFile(filepath.Join(w.dir, "shairport-sync.conf"))
	if !strings.Contains(string(conf), `service_type = "airplay2";`) {
		t.Errorf("configuration\n%s", conf)
	}
}

func TestDoorClosedOnCtxEnd(t *testing.T) {
	w := newWorld(t, Options{Enabled: true}, true)
	stop := w.run()
	waitFor(t, "AirPlay 2 receiver", func() bool { return w.started("shairport-sync") })
	stop()
	for k, n := range w.tables.rules {
		if n != 0 {
			t.Errorf("%s left in after the end", k)
		}
	}
	calls := w.iptablesCalls()
	if !slices.Contains(calls, "iptables iptables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2") ||
		!slices.Contains(calls, "iptables ip6tables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2") {
		t.Errorf("calls %q", calls)
	}
	if w.markerThere() {
		t.Error("marker left after the door closed")
	}
	if s := w.r.State(); s.Running {
		t.Errorf("state %+v", s)
	}
}

// Three quick stops of the AirPlay 2 receiver: the door closes, the marker goes, then classic runs.
func TestDoorClosedOnFallback(t *testing.T) {
	w := newWorld(t, Options{Enabled: true}, true)
	w.fails[w.paths["airplay2"]] = true
	w.run()
	waitFor(t, "classic receiver", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, sp := range w.specs {
			if sp.Path == w.paths["classic"] {
				return true
			}
		}
		return false
	})
	ev := w.eventsNow()
	del := slices.Index(ev, "iptables ip6tables-legacy -w -D INPUT -i wlan0 -j TECHO5-AP2")
	last := -1
	for i, e := range ev {
		if e == "start shairport-sync" {
			last = i
		}
	}
	if del < 0 || del > last {
		t.Errorf("door not closed before the classic receiver: %q", ev)
	}
	n := 0
	w.mu.Lock()
	for _, sp := range w.specs {
		if sp.Path == w.paths["airplay2"] {
			n++
		}
	}
	w.mu.Unlock()
	if n != 3 {
		t.Errorf("AirPlay 2 receiver started %d times, want 3", n)
	}
	if w.markerThere() {
		t.Error("marker left after the fallback")
	}
	for k, c := range w.tables.rules {
		if c != 0 {
			t.Errorf("%s left in", k)
		}
	}
	waitFor(t, "classic running", func() bool { s := w.r.State(); return s.Running && s.Mode == config.AirPlayModeClassic })
	before := len(w.iptablesCalls())
	time.Sleep(50 * time.Millisecond)
	if len(w.iptablesCalls()) != before {
		t.Error("classic touched the firewall")
	}
}

// A marker left by a crash closes the door before anything else, even in classic and with AirPlay off.
func TestCrashMarkClosesDoorAtStartEvenInClassic(t *testing.T) {
	for _, o := range []Options{{Enabled: true, Mode: config.AirPlayModeClassic}, {Enabled: false}} {
		w := newWorld(t, o, true)
		os.MkdirAll(w.dir, 0o755)
		os.WriteFile(filepath.Join(w.dir, "door-open"), nil, 0o600)
		w.tables.rules["iptables-legacy INPUT -i wlan0 -j TECHO5-AP2"] = 1
		w.tables.rules["ip6tables-legacy INPUT -i wlan0 -j TECHO5-AP2"] = 1
		stop := w.run()
		waitFor(t, "marker gone", func() bool { return !w.markerThere() })
		if o.Enabled {
			waitFor(t, "classic receiver", func() bool { return w.started("shairport-sync") })
		}
		stop()
		ev := w.eventsNow()
		if len(ev) == 0 || !strings.HasPrefix(ev[0], "iptables iptables-legacy -w -D ") {
			t.Errorf("enabled %v: first did %q", o.Enabled, ev)
		}
		for _, e := range w.iptablesCalls() {
			if !strings.Contains(e, " -D ") && !strings.Contains(e, " -C ") { // close and its check only
				t.Errorf("enabled %v: ran %q", o.Enabled, e)
			}
		}
		for k, n := range w.tables.rules {
			if n != 0 {
				t.Errorf("enabled %v: %s left in", o.Enabled, k)
			}
		}
	}
}

// AirPlay 2 will not start and there is no classic program: the status says so, and it rests.
func TestNoClassicBinaryRestsWithError(t *testing.T) {
	w := newWorld(t, Options{Enabled: true}, false)
	w.refuse["shairport-sync"] = true
	stop := w.run()
	waitFor(t, "error", func() bool { return w.r.State().LastError == ErrWontStart.Error() })
	n := len(w.eventsNow())
	time.Sleep(50 * time.Millisecond)
	if len(w.eventsNow()) != n {
		t.Errorf("not resting: %q", w.eventsNow()[n:])
	}
	if s := w.r.State(); s.Running || s.ClassicAvailable {
		t.Errorf("state %+v", s)
	}
	if w.markerThere() {
		t.Error("marker left")
	}
	stop()
	for k, c := range w.tables.rules {
		if c != 0 {
			t.Errorf("%s left in", k)
		}
	}
}

func TestClassicModeWithoutBinary(t *testing.T) {
	w := newWorld(t, Options{Enabled: true, Mode: config.AirPlayModeClassic}, false)
	stop := w.run()
	waitFor(t, "error", func() bool { return w.r.State().LastError == ErrNoClassic.Error() })
	stop()
	if w.started("shairport-sync") || len(w.iptablesCalls()) != 0 {
		t.Errorf("did %q", w.eventsNow())
	}
}

// Where the kernel can, nqptp starts as the receiver user; elsewhere as root, told to become that user.
func TestNqptpRights(t *testing.T) {
	r := &Receiver{o: Options{NqptpPath: "/x"}}
	if sp := r.nqptpSpecFor(true); !sp.Receiver || !slices.Equal(sp.AmbientCaps, []uintptr{capNetBindService}) || len(sp.Args) != 0 {
		t.Errorf("with ambient capabilities: %+v", sp)
	}
	if sp := r.nqptpSpecFor(false); sp.Receiver || len(sp.AmbientCaps) != 0 || !slices.Equal(sp.Args, []string{"-u", "streaming"}) {
		t.Errorf("without: %+v", sp)
	}
}

// No program but avahi runs as root; nqptp gets exactly the right to bind low ports.
func TestReceiversNeverRoot(t *testing.T) {
	for _, classic := range []bool{false, true} {
		o := Options{Enabled: true}
		if classic {
			o.Mode = config.AirPlayModeClassic
		}
		w := newWorld(t, o, true)
		stop := w.run()
		waitFor(t, "receiver", func() bool { return w.started("shairport-sync") })
		waitFor(t, "avahi", func() bool { return w.started("avahi") })
		stop()
		w.mu.Lock()
		for _, sp := range w.specs {
			switch {
			case sp.Path == recv.AvahiPath:
				if sp.Receiver || len(sp.AmbientCaps) != 0 {
					t.Errorf("avahi spec %+v", sp)
				}
			case sp.Path == w.paths["nqptp"]:
				if want := (&Receiver{o: Options{NqptpPath: sp.Path}}).nqptpSpecFor(board.AmbientCaps); sp.Receiver != want.Receiver ||
					!slices.Equal(sp.AmbientCaps, want.AmbientCaps) || !slices.Equal(sp.Args, want.Args) {
					t.Errorf("nqptp spec %+v", sp)
				}
			default:
				if !sp.Receiver || len(sp.AmbientCaps) != 0 {
					t.Errorf("%s spec %+v", sp.Name, sp)
				}
			}
		}
		w.mu.Unlock()
	}
}

// The status error is a sentence: no sender name, no AirPlay name, no program's own words.
func TestStateErrorNoSenderName(t *testing.T) {
	w := newWorld(t, Options{Enabled: true, Name: "Geheimzimmer"}, false)
	w.fails["shairport-sync"] = true
	w.run()
	waitFor(t, "receiver", func() bool { return w.started("shairport-sync") })
	w.meta(item("ssnc", "snam", "Peters iPhone") + item("ssnc", "pbeg", ""))
	seen := map[string]bool{}
	waitFor(t, "rest", func() bool {
		e := w.r.State().LastError
		seen[e] = true
		return e == ErrWontStart.Error()
	})
	for e := range seen {
		for _, bad := range []string{"Geheimzimmer", "Peters", "exit status", "/"} {
			if strings.Contains(e, bad) {
				t.Errorf("status error %q has %q", e, bad)
			}
		}
	}
	w2 := newWorld(t, Options{Enabled: true, Name: "Geheimzimmer"}, false)
	w2.fails["nqptp"] = true
	w2.run()
	waitFor(t, "rest", func() bool {
		e := w2.r.State().LastError
		if strings.Contains(e, "Geheimzimmer") {
			t.Errorf("status error %q", e)
		}
		return e == ErrWontStart.Error()
	})
}

// Set aside after something else took the speaker, the sender stays set aside through the prsm items
// Music Assistant sends all through its play (about 15 a second, Task 11 finding C); a prsm after the
// sender paused is it playing again, and takes the speaker back (P6-R7).
func TestResumeFloodKeepsAside(t *testing.T) {
	r := newTestReceiver(t, Options{Enabled: true})
	ctx := context.Background()
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	rd := &radio{ctxs: make(chan context.Context, 1)}
	if err := r.player.Play(ctx, rd); err != nil {
		t.Fatal(err)
	}
	<-rd.ctxs
	waitFor(t, "AirPlay set aside", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.aside && r.src == nil })
	for range 15 {
		r.resume()
		r.deliver(ctx, tone(10*time.Millisecond))
	}
	if p := playing(r.player); p != "radio" {
		t.Fatalf("the sender took the speaker back on a prsm while set aside: %q plays", p)
	}
	r.caps(true)
	r.resume() // played again after the pause
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play again after a pause", func() bool { return playing(r.player) == "airplay" })
}

// audio2 writes b to the receiver's audio pipe as it is.
func (w *world) audio2(b []byte) {
	w.t.Helper()
	w.mu.Lock()
	aw := w.audioW
	w.mu.Unlock()
	if _, err := aw.Write(b); err != nil {
		w.t.Fatal(err)
	}
}
