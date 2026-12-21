package device

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

// waitUntil polls cond for up to two seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fakeRunner is the turn runner: busy while a turn is in it.
type fakeRunner struct {
	mu   sync.Mutex
	busy bool
	idle chan struct{}
}

func (r *fakeRunner) begin() {
	r.mu.Lock()
	r.busy, r.idle = true, make(chan struct{})
	r.mu.Unlock()
}

func (r *fakeRunner) end() {
	r.mu.Lock()
	r.busy = false
	close(r.idle)
	r.mu.Unlock()
}

func (r *fakeRunner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy
}

func (r *fakeRunner) WaitIdle(ctx context.Context) error {
	r.mu.Lock()
	busy, ch := r.busy, r.idle
	r.mu.Unlock()
	if !busy {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ch:
		return nil
	}
}

// noScreen is display hardware that draws nowhere.
type noScreen struct{ cv *image.RGBA }

func (s *noScreen) Canvas() *image.RGBA                      { return s.cv }
func (*noScreen) Present() error                             { return nil }
func (*noScreen) PresentFrame([]byte, image.Rectangle) error { return nil }
func (*noScreen) Settle() error                              { return nil }
func (*noScreen) SetBacklight(int) error                     { return nil }
func (*noScreen) Gestures() <-chan display.Gesture           { return nil }

func newDisplay() *display.Display {
	return display.New(&noScreen{cv: image.NewRGBA(image.Rect(0, 0, 960, 480))}, config.Display{}, time.Now)
}

// A doorbell during a voice round: the camera goes on top at once, the round goes on (its scene
// stays below, the floor stays taken); when the camera closes, the round's scene is back.
func TestCameraOverVoiceRound(t *testing.T) {
	d := newDisplay()
	run := &fakeRunner{}
	f := newFloor(run, nil, nil)
	vv := &voiceView{show: showOn(d)}

	// The voice loop hears the wake word and listens.
	if !f.startVoice() {
		t.Fatal("wake word refused")
	}
	vv.set(display.VoiceListening)
	run.begin()
	if d.Top() != display.Voice {
		t.Fatalf("top %v during the round, want Voice", d.Top())
	}

	// Port 1 on loopback refuses at once; there is no decoder on the host. The view still opens.
	v := camera.NewViewer(map[string]config.Camera{"haustuer": {Host: "127.0.0.1:1", Stream: config.StreamMain}}, showOn(d))
	defer v.Close()
	if err := v.Open("haustuer", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if d.Top() != display.Camera {
		t.Fatalf("top %v after the doorbell, want Camera", d.Top())
	}
	if !f.Busy() || !run.Busy() || vv.state != display.VoiceListening {
		t.Fatal("the voice round did not go on under the camera")
	}
	v.Close()
	if d.Top() != display.Voice {
		t.Fatalf("top %v after the camera closed, want Voice", d.Top())
	}
	run.end()
	f.setVoice(false)
	vv.set(voiceOff)
	if d.Top() != display.Idle {
		t.Fatalf("top %v after the round, want Idle", d.Top())
	}
}

// recPlayer records what an announcement plays; PlayVoice blocks until hold is closed.
type recPlayer struct {
	mu   sync.Mutex
	log  []string
	hold chan struct{}
}

func (p *recPlayer) add(s string) {
	p.mu.Lock()
	p.log = append(p.log, s)
	p.mu.Unlock()
}

func (p *recPlayer) got() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.log, " ")
}

func (p *recPlayer) Chime(ctx context.Context, vol int) error { p.add("chime"); return nil }

func (p *recPlayer) PlayVoice(ctx context.Context, pcm []int16, rate, vol int) error {
	p.add(fmt.Sprintf("voice:%d", len(pcm)))
	<-p.hold
	p.add("voice-end")
	return nil
}

// An announcement sent during a voice round is spoken only after the round, and while it speaks a
// wake word is refused (P2-R7).
func TestAnnouncementWaitsForVoiceRound(t *testing.T) {
	run := &fakeRunner{}
	f := newFloor(run, nil, nil)
	cache, err := announce.OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Put("Testansage", []int16{1, 2, 3}, 24000); err != nil {
		t.Fatal(err)
	}
	p := &recPlayer{hold: make(chan struct{})}
	a := announce.New(config.Announce{Volume: 6}, nil, cache, p, f, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.Run(ctx)

	f.startVoice()
	run.begin()
	if err := a.Enqueue(announce.Request{Text: "Testansage"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if p.got() != "" {
		t.Fatalf("spoke into the voice round: %q", p.got())
	}
	f.setVoice(false) // the loop is done, the turn still being handled
	time.Sleep(30 * time.Millisecond)
	if p.got() != "" {
		t.Fatalf("spoke while a turn was still handled: %q", p.got())
	}
	run.end()
	waitUntil(t, "announcement", func() bool { return p.got() == "chime voice:3" })
	if f.startVoice() {
		t.Fatal("wake word accepted while the announcement speaks")
	}
	if !f.Busy() {
		t.Fatal("not busy while announcing")
	}
	close(p.hold)
	waitUntil(t, "floor free", func() bool { return !f.Busy() })
	if !f.startVoice() {
		t.Fatal("wake word refused after the announcement")
	}
}

// Display, touch, announcements and the API are not vital: when one fails, supervise keeps the
// daemon running until ctx ends.
func TestSoftPartFailureKeepsRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		done <- supervise(ctx,
			untilDone(ended, "microphone"),
			soft("display", func(context.Context) error { return errors.New("framebuffer gone") }),
			soft("api", func(context.Context) error { return errors.New("address already in use") }),
			soft("announce", func(context.Context) error { return nil }),
			soft("camera", func(context.Context) error { panic("boom") }))
	}()
	select {
	case err := <-done:
		t.Fatalf("supervise ended on a soft failure: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("err %v on shutdown", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("supervise did not stop")
	}
}

// A microphone failure still ends the daemon, soft parts or not.
func TestMicrophoneFailureStillEnds(t *testing.T) {
	ended := make(chan string, 4)
	boom := errors.New("no microphone frames")
	done := make(chan error, 1)
	go func() {
		done <- supervise(context.Background(),
			soft("display", func(ctx context.Context) error { <-ctx.Done(); ended <- "display"; return nil }),
			soft("api", func(context.Context) error { return errors.New("port in use") }),
			part{"microphone", func(context.Context) error { time.Sleep(20 * time.Millisecond); return boom }})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, boom) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("supervise did not end after the microphone failed")
	}
	if len(ended) != 1 {
		t.Fatal("display not stopped")
	}
}

// fakeClock is a settable clock for the display.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// countShow counts the scenes shown and still open.
type countShow struct {
	mu     sync.Mutex
	open   map[int]display.Scene
	n, all int
}

func (c *countShow) show(s display.Scene) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open == nil {
		c.open = map[int]display.Scene{}
	}
	c.n++
	c.all++
	id := c.n
	c.open[id] = s
	var once sync.Once
	return func() { once.Do(func() { c.mu.Lock(); delete(c.open, id); c.mu.Unlock() }) }
}

func (c *countShow) count() (open, all int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.open), c.all
}

func TestVoiceViewStates(t *testing.T) {
	d := newDisplay()
	vv := &voiceView{show: showOn(d)}
	if d.Top() != display.Idle {
		t.Fatal("voice scene before the round")
	}
	vv.set(display.VoiceListening)
	if d.Top() != display.Voice {
		t.Fatal("no voice scene while listening")
	}
	vv.set(display.VoiceThinking)
	vv.set(voiceOff)
	if d.Top() != display.Idle {
		t.Fatalf("top %v after the round", d.Top())
	}

	// One scene per state: setting the same state again shows nothing new, a new state replaces it.
	c := &countShow{}
	cv := &voiceView{show: c.show}
	cv.set(display.VoiceListening)
	cv.set(display.VoiceListening)
	if open, all := c.count(); open != 1 || all != 1 {
		t.Fatalf("open %d, shown %d", open, all)
	}
	cv.set(display.VoiceThinking)
	if open, all := c.count(); open != 1 || all != 2 {
		t.Fatalf("open %d, shown %d after thinking", open, all)
	}
	cv.set(voiceOff)
	cv.set(voiceOff)
	if open, _ := c.count(); open != 0 {
		t.Fatalf("%d scenes left after the round", open)
	}

	// Without a display nothing is shown and nothing breaks.
	none := &voiceView{show: showOn(nil)}
	none.set(display.VoiceListening)
	none.set(voiceOff)
	none.exchange(turn.Record{Heard: "a", Answer: "b"})
}

// After a turn, what was heard and the answer stay up for 8 s; a record without either shows
// nothing; a new round closes the last exchange.
func TestExchangeShownAfterTurn(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	d := display.New(&noScreen{cv: image.NewRGBA(image.Rect(0, 0, 960, 480))}, config.Display{}, clk.now)
	vv := &voiceView{show: showOn(d), now: clk.now}

	vv.set(display.VoiceThinking)
	vv.exchange(turn.Record{Heard: "Wie spät ist es?", Answer: "Es ist 14:03 Uhr.", Outcome: "ok"})
	vv.set(voiceOff)
	if d.Top() != display.Voice {
		t.Fatalf("top %v after the turn, want the exchange", d.Top())
	}
	clk.add(7900 * time.Millisecond)
	if d.Top() != display.Voice {
		t.Fatal("exchange gone before 8 s")
	}
	clk.add(100 * time.Millisecond)
	if d.Top() != display.Idle {
		t.Fatalf("top %v after 8 s", d.Top())
	}

	vv.exchange(turn.Record{Outcome: "error"})
	if d.Top() != display.Idle {
		t.Fatal("empty exchange shown")
	}

	c := &countShow{}
	cv := &voiceView{show: c.show, now: clk.now}
	cv.exchange(turn.Record{Answer: "Der Timer läuft."})
	cv.exchange(turn.Record{Heard: "Und jetzt?", Answer: "Nichts."})
	if open, all := c.count(); open != 1 || all != 2 {
		t.Fatalf("open %d, shown %d: the older exchange stays", open, all)
	}
	cv.set(display.VoiceListening)
	if open, _ := c.count(); open != 1 {
		t.Fatalf("%d open: the exchange stays under a new round", open)
	}
}

type showing bool

func (s showing) Showing() bool { return bool(s) }

func TestStatus(t *testing.T) {
	run := &fakeRunner{}
	f := newFloor(run, nil, nil)
	p := music.NewPlayer(nullOut{}, 6, -15)
	defer p.Close()
	if err := p.Play(context.Background(), &idleSource{kind: "radio", name: "SWR3"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if tr, _ := p.Now(); tr.Station != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := statusFunc("1.2.3", time.Now().Add(-90*time.Second), f, showing(true), p, nil, nil)()
	if st.Version != "1.2.3" || st.UptimeS < 90 || st.UptimeS > 92 || st.Speaking || !st.CameraOpen {
		t.Fatalf("%+v", st)
	}
	if m := st.Music; !m.Playing || m.Source != "radio" || m.Station != "SWR3" || m.Title != "SWR3" || m.Volume != 6 || m.Error != "" {
		t.Fatalf("music %+v", m)
	}
	f.startVoice()
	if !statusFunc("x", time.Now(), f, showing(false), p, nil, nil)().Speaking {
		t.Fatal("not speaking during a voice round")
	}
}

// fakeSpeaker is still sounding (a reply's tail) until quiet is called.
type fakeSpeaker struct {
	mu    sync.Mutex
	sound bool
}

func (s *fakeSpeaker) Sounding() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.sound }
func (s *fakeSpeaker) quiet()         { s.mu.Lock(); s.sound = false; s.mu.Unlock() }

// acquireAsync starts Acquire and reports its result on the channel.
func acquireAsync(f *floor, ctx context.Context) <-chan func() {
	got := make(chan func(), 1)
	go func() {
		rel, err := f.Acquire(ctx)
		if err != nil {
			rel = nil
		}
		got <- rel
	}()
	return got
}

// The turn has ended but its reply is still playing: the announcement waits until the speaker is
// quiet before it takes the floor (and sets its volume); bounded by ctx.
func TestAcquireWaitsForReplyTail(t *testing.T) {
	sp := &fakeSpeaker{sound: true}
	f := newFloor(&fakeRunner{}, sp.Sounding, nil)
	got := acquireAsync(f, context.Background())
	select {
	case <-got:
		t.Fatal("floor taken while the reply still sounds")
	case <-time.After(150 * time.Millisecond):
	}
	if f.isAnnouncing() {
		t.Fatal("floor held while waiting for quiet")
	}
	if !f.startVoice() {
		t.Fatal("wake word refused while the announcement only waits")
	}
	sp.quiet()
	select {
	case <-got:
		t.Fatal("floor taken during a new voice round")
	case <-time.After(100 * time.Millisecond):
	}
	f.setVoice(false)
	select {
	case rel := <-got:
		if rel == nil {
			t.Fatal("Acquire failed")
		}
		rel()
	case <-time.After(2 * time.Second):
		t.Fatal("floor not taken once quiet")
	}

	// Bounded: a speaker that never goes quiet ends with ctx's error.
	loud := newFloor(nil, func() bool { return true }, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := loud.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire on a loud speaker = %v", err)
	}
	if loud.isAnnouncing() {
		t.Fatal("floor held after a failed Acquire")
	}
}

// An announcement waits while a timer rings; a wake word during an announcement stops a ring
// without draining the speaker (the announcement's audio is queued there), and starts no round.
func TestRingAndWakeDuringAnnouncement(t *testing.T) {
	f := newFloor(nil, nil, nil)
	f.setRing(true)
	got := acquireAsync(f, context.Background())
	select {
	case <-got:
		t.Fatal("floor taken while a timer rings")
	case <-time.After(100 * time.Millisecond):
	}
	if do := f.decideWake(true); !do.stopRing || !do.drain || do.listen {
		t.Fatalf("wake during a ring without announcement: %+v", do)
	}
	f.setRing(false)
	var rel func()
	select {
	case rel = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("floor not taken after the ring")
	}
	// A timer rings while the announcement speaks; the wake word stops it but must not drain.
	f.setRing(true)
	if do := f.decideWake(true); !do.stopRing || do.drain || do.listen {
		t.Fatalf("wake during ring and announcement: %+v", do)
	}
	f.setRing(false)
	if do := f.decideWake(false); do.drain || do.listen {
		t.Fatalf("wake during an announcement: %+v", do)
	}
	rel()
	if do := f.decideWake(false); !do.drain || !do.listen {
		t.Fatalf("wake after the announcement: %+v", do)
	}
}

// duckLog records the floor's ducking calls, in order.
type duckLog struct {
	mu  sync.Mutex
	log []string
}

func (d *duckLog) duck(why string, on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := why + " off"
	if on {
		s = why + " on"
	}
	d.log = append(d.log, s)
}

func (d *duckLog) note(s string) { d.mu.Lock(); d.log = append(d.log, s); d.mu.Unlock() }

func (d *duckLog) got() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.log, ", ")
}

// The wake word ducks the music before the chime; it stays down through the turn and the follow-up
// window and while the reply still plays, and comes back once the round is over and the voice lane
// is empty.
func TestDuckDuringVoiceRound(t *testing.T) {
	d := &duckLog{}
	sp := &fakeSpeaker{}
	f := newFloor(&fakeRunner{}, sp.Sounding, d.duck)
	if do := f.decideWake(false); !do.listen {
		t.Fatal("wake refused")
	}
	d.note("chime")
	if d.got() != "voice on, chime" {
		t.Fatalf("got %q, want the duck before the chime", d.got())
	}
	// listening, the turn, the follow-up window: the loop reports the round every frame
	for range 3 {
		f.setVoice(true)
	}
	sp.mu.Lock()
	sp.sound = true // the reply's tail is still queued
	sp.mu.Unlock()
	f.setVoice(false) // the follow-up window ended
	if d.got() != "voice on, chime" {
		t.Fatalf("music back up under the reply: %q", d.got())
	}
	sp.quiet()
	f.setVoice(false) // next frame
	if d.got() != "voice on, chime, voice off" {
		t.Fatalf("got %q", d.got())
	}
	f.setVoice(false)
	if d.got() != "voice on, chime, voice off" {
		t.Fatalf("repeated: %q", d.got())
	}
}

// An announcement ducks the music for as long as it holds the floor.
func TestDuckDuringAnnouncement(t *testing.T) {
	d := &duckLog{}
	f := newFloor(nil, nil, d.duck)
	rel, err := f.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d.got() != "announce on" {
		t.Fatalf("got %q while the floor is held", d.got())
	}
	if do := f.decideWake(false); do.listen {
		t.Fatal("wake word started a round during the announcement")
	}
	rel()
	rel()
	if d.got() != "announce on, announce off" {
		t.Fatalf("got %q after release", d.got())
	}
}

// A ringing timer ducks the music until the ring ends and its last phrase has played.
func TestDuckDuringRing(t *testing.T) {
	d := &duckLog{}
	sp := &fakeSpeaker{}
	f := newFloor(nil, sp.Sounding, d.duck)
	f.setRing(true)
	f.setRing(true)
	if d.got() != "ring on" {
		t.Fatalf("got %q", d.got())
	}
	if do := f.decideWake(true); !do.stopRing || do.listen {
		t.Fatalf("wake during the ring: %+v", do)
	}
	sp.mu.Lock()
	sp.sound = true // the last "Dein Timer ist abgelaufen" still plays
	sp.mu.Unlock()
	f.setRing(false)
	if d.got() != "ring on" {
		t.Fatalf("music back up under the phrase: %q", d.got())
	}
	sp.quiet()
	f.setRing(false)
	if d.got() != "ring on, ring off" {
		t.Fatalf("got %q", d.got())
	}
}

// The status tells why the music ended (German, no address), and has no Spotify part any more.
func TestStatusNoSpotify(t *testing.T) {
	f := newFloor(&fakeRunner{}, nil, nil)
	p := music.NewPlayer(nullOut{}, 4, -15)
	defer p.Close()
	failing := &idleSource{kind: "radio", name: "SWR3", err: fmt.Errorf("%w: stream.example.invalid:8000 gone", radio.ErrUnreachable)}
	if err := p.Play(context.Background(), failing); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && p.LastError() == nil; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	st := statusFunc("x", time.Now(), f, showing(false), p, nil, nil)()
	if st.Music.Error != "Der Sender ist gerade nicht erreichbar." {
		t.Fatalf("music error %q", st.Music.Error)
	}
	b, err := json.Marshal(st)
	if err != nil || strings.Contains(strings.ToLower(string(b)), "spotify") || !strings.Contains(string(b), `"error":"Der Sender`) {
		t.Fatalf("json %s %v", b, err)
	}
}

// A timer that starts ringing during a busy turn takes the voice scenes down, so its "Stopp" is on
// top (P4-R14); the turn's exchange during the ring is not shown; after the ring the round's scene
// is back.
func TestRingDuringTurnKeepsStoppOnTop(t *testing.T) {
	d := newDisplay()
	vv := &voiceView{show: showOn(d)}
	g := newRingRig(d.Show, time.Minute)
	g.r.onRing = vv.setRinging
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// An earlier turn's exchange is up while the next round thinks.
	vv.set(display.VoiceListening)
	vv.set(display.VoiceThinking)
	vv.exchange(turn.Record{Heard: "Stell einen Timer", Answer: "Läuft.", Round: vv.roundNow()})
	if d.Top() != display.Voice {
		t.Fatalf("top %v during the turn, want Voice", d.Top())
	}
	if !g.r.start(ctx, "Nudeln") {
		t.Fatal("ring did not start")
	}
	if d.Top() != display.Banner {
		t.Fatalf("top %v when the ring starts during a turn, want Banner (Stopp)", d.Top())
	}
	vv.set(display.VoiceThinking) // the loop's syncRound on the next frame
	if d.Top() != display.Banner {
		t.Fatalf("top %v after syncRound during the ring, want Banner", d.Top())
	}
	vv.exchange(turn.Record{Heard: "Wie spät ist es?", Answer: "14 Uhr.", Round: vv.roundNow()})
	if d.Top() != display.Banner {
		t.Fatalf("top %v after an exchange during the ring, want Banner", d.Top())
	}
	vv.set(display.VoiceListening) // a capture opened by the wake word before the ring stays
	if d.Top() != display.Banner {
		t.Fatalf("top %v while listening during the ring, want Banner", d.Top())
	}
	g.r.stop("touch")
	if d.Top() != display.Idle {
		t.Fatalf("top %v right after the ring, want Idle", d.Top())
	}
	vv.set(display.VoiceListening)
	if d.Top() != display.Voice || vv.state != display.VoiceListening {
		t.Fatalf("top %v after the ring, want the round's Voice scene back", d.Top())
	}
	vv.exchange(turn.Record{Heard: "Und?", Answer: "Gut.", Round: vv.roundNow()})
	if d.Top() != display.Voice {
		t.Fatal("exchange after the ring")
	}
}

// A turn that ends after the next round began listening (it was interrupted by the wake word) does
// not show its exchange over "Ich höre …"; the new round's exchange is shown.
func TestStaleExchangeDropped(t *testing.T) {
	c := &countShow{}
	vv := &voiceView{show: c.show}
	vv.set(display.VoiceListening)
	vv.set(display.VoiceThinking)
	old := vv.roundNow()
	vv.set(display.VoiceListening) // the wake word interrupts: a new round listens
	vv.set(display.VoiceListening)
	if vv.roundNow() != old+1 {
		t.Fatalf("round %d, want %d", vv.roundNow(), old+1)
	}
	_, before := c.count()
	vv.exchange(turn.Record{Heard: "Alte Frage", Answer: "Alte Antwort", Round: old})
	if open, all := c.count(); all != before || open != 1 {
		t.Fatalf("stale exchange shown: open %d, shown %d (before %d)", open, all, before)
	}
	vv.set(display.VoiceThinking)
	vv.exchange(turn.Record{Heard: "Neue Frage", Answer: "Neue Antwort", Round: vv.roundNow()})
	if open, all := c.count(); all != before+2 || open != 2 {
		t.Fatalf("current exchange: open %d, shown %d (before %d)", open, all, before)
	}
}

// endRingNow stops the ring before it drains the speaker's queue, and drains only when told to (not
// while an announcement's audio is queued, decideWake).
func TestEndRingNow(t *testing.T) {
	var log []string
	stop := func(why string) { log = append(log, "stop:"+why) }
	drain := func() { log = append(log, "drain") }
	endRingNow(stop, drain, "touch", true)
	if got := strings.Join(log, " "); got != "stop:touch drain" {
		t.Fatalf("drain: %q", got)
	}
	log = nil
	f := newFloor(nil, nil, nil)
	f.announcing = true
	endRingNow(stop, drain, "wake word", f.decideWake(true).drain)
	if got := strings.Join(log, " "); got != "stop:wake word" {
		t.Fatalf("during an announcement: %q", got)
	}
	log = nil
	f.announcing = false
	endRingNow(stop, drain, "touch", f.decideWake(true).drain)
	if got := strings.Join(log, " "); got != "stop:touch drain" {
		t.Fatalf("without an announcement: %q", got)
	}
}

// fakeAirPlay is the receiver's state for the status.
type fakeAirPlay airplay.State

func (f fakeAirPlay) State() airplay.State { return airplay.State(f) }

// The status has AirPlay's state (no names, no addresses) and, while a sender plays, the source
// airplay with the sender's name cleaned and whether Music Assistant sends.
func TestStatusAirPlay(t *testing.T) {
	f := newFloor(&fakeRunner{}, nil, nil)
	p := music.NewPlayer(nullOut{}, 4, -15)
	defer p.Close()
	src := &metaSource{kind: "airplay", track: music.Track{Title: "Lied", Artist: "Band", Sender: "Mein\u202E iPhone\n", FromMA: true}}
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if tr, _ := p.Now(); tr.Title != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	ap := fakeAirPlay{Enabled: true, Running: true, Mode: "airplay2", ClassicAvailable: true, LastError: "AirPlay startet nicht."}
	st := statusFunc("x", time.Now(), f, showing(false), p, ap, nil)()
	if m := st.Music; m.Source != "airplay" || m.Sender != "Mein iPhone" || !m.FromMA || m.Title != "Lied" {
		t.Fatalf("music %+v", m)
	}
	if a := st.AirPlay; a == nil || !a.Enabled || !a.Running || a.Mode != "airplay2" || !a.ClassicAvailable || a.Error != "AirPlay startet nicht." {
		t.Fatalf("airplay %+v", a)
	}
	b, err := json.Marshal(st)
	if err != nil || !strings.Contains(string(b), `"airplay":{"enabled":true,"running":true,"mode":"airplay2","classic_available":true,"error":"AirPlay startet nicht."}`) ||
		!strings.Contains(string(b), `"sender":"Mein iPhone","from_ma":true`) {
		t.Fatalf("json %s %v", b, err)
	}
	if st := statusFunc("x", time.Now(), f, showing(false), p, nil, nil)(); st.AirPlay != nil {
		t.Fatalf("airplay without a receiver: %+v", st.AirPlay)
	}
}

// The status's music_assistant part: left out without a link, "not set up" for a nil watch, and what
// the watch knows otherwise.
func TestStatusMusicAssistant(t *testing.T) {
	f := newFloor(&fakeRunner{}, nil, nil)
	p := music.NewPlayer(nullOut{}, 4, -15)
	defer p.Close()
	if st := statusFunc("x", time.Now(), f, showing(false), p, nil, nil)(); st.MusicAssistant != nil {
		t.Fatalf("without a link: %+v", st.MusicAssistant)
	}
	var none *maWatch
	st := statusFunc("x", time.Now(), f, showing(false), p, nil, none)()
	if m := st.MusicAssistant; m == nil || m.Configured || m.Reachable || m.PlayerFound || m.Error != "" {
		t.Fatalf("not set up: %+v", m)
	}
	ma := newFakeMA(nil)
	ma.setState("playing")
	w := newMAWatch(ma, &fakeRecv{}, "Echo Show", "", nil)
	w.step(context.Background(), true)
	st = statusFunc("x", time.Now(), f, showing(false), p, nil, w)()
	if m := st.MusicAssistant; m == nil || !m.Configured || !m.Reachable || !m.PlayerFound || m.Error != "" {
		t.Fatalf("found: %+v", m)
	}
	b, _ := json.Marshal(st)
	if !strings.Contains(string(b), `"music_assistant":{"configured":true,"reachable":true,"player_found":true,"error":""}`) {
		t.Fatalf("json %s", b)
	}
}

// metaSource tells track once and plays silence until stopped.
type metaSource struct {
	kind  string
	track music.Track
}

func (s *metaSource) Kind() string { return s.kind }
func (s *metaSource) Run(ctx context.Context, out music.Sink, meta func(music.Track)) error {
	meta(s.track)
	for ctx.Err() == nil {
		if out.WritePCM(make([]int16, 96)) != nil {
			return nil
		}
	}
	return nil
}
func (s *metaSource) Pause() error  { return nil }
func (s *metaSource) Resume() error { return nil }
func (s *metaSource) Next() error   { return music.ErrUnsupported }
