package announce

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/night"
)

// events is a log shared by the fakes, so the order of chime, voice and banner can be checked.
type events struct {
	mu  sync.Mutex
	log []string
}

func (e *events) add(s string) {
	e.mu.Lock()
	e.log = append(e.log, s)
	e.mu.Unlock()
}

func (e *events) get() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.log)
}

type fakeTTS struct {
	ev    *events
	mu    sync.Mutex
	texts []string
	err   error // returned after the audio
	pcm   []int16
}

func (f *fakeTTS) SpeakStream(ctx context.Context, text string, chunk func([]int16, int) error) error {
	f.mu.Lock()
	f.texts = append(f.texts, text)
	err, pcm := f.err, f.pcm
	f.mu.Unlock()
	f.ev.add("tts:" + text)
	for _, s := range pcm {
		if cerr := chunk([]int16{s}, 24000); cerr != nil {
			return cerr
		}
	}
	return err
}

func (f *fakeTTS) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.texts)
}

type fakePlayer struct{ ev *events }

func (p *fakePlayer) PlayVoice(ctx context.Context, pcm []int16, rate, volume int) error {
	p.ev.add(fmt.Sprintf("voice:%d@%d", len(pcm), volume))
	return nil
}

func (p *fakePlayer) Chime(ctx context.Context, volume int) error {
	p.ev.add(fmt.Sprintf("chime@%d", volume))
	return nil
}

// streamPlayer also plays while the speech is still being made.
type streamPlayer struct {
	fakePlayer
}

type fakeStream struct {
	ev *events
	n  int
}

func (s *fakeStream) Write(pcm []int16, rate int) { s.n += len(pcm) }
func (s *fakeStream) Close()                      { s.ev.add(fmt.Sprintf("stream:%d", s.n)) }

func (p *streamPlayer) StreamVoice(ctx context.Context, volume int) VoiceStream {
	return &fakeStream{ev: p.ev}
}

type fakeGate struct {
	ev    *events
	block chan struct{} // nil: idle
}

func (g *fakeGate) WaitIdle(ctx context.Context) error {
	if g.block == nil {
		return nil
	}
	g.ev.add("wait")
	select {
	case <-g.block:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type rig struct {
	a      *Announcer
	ev     *events
	tts    *fakeTTS
	cache  *Cache
	gate   *fakeGate
	now    time.Time
	done   chan Request
	cancel context.CancelFunc
}

func newRig(t *testing.T, cfg config.Announce, p Player) *rig {
	t.Helper()
	ev := &events{}
	r := &rig{ev: ev, tts: &fakeTTS{ev: ev, pcm: []int16{1, 2, 3, 4}}, gate: &fakeGate{ev: ev},
		now: at(12, 0), done: make(chan Request, 16)}
	var err error
	if r.cache, err = OpenCache(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if cfg.BannerSeconds.Duration == 0 {
		cfg.BannerSeconds.Duration = 20 * time.Second
	}
	if p == nil {
		p = &fakePlayer{ev: ev}
	}
	show := func(s display.Scene) func() {
		ev.add("banner")
		return func() {}
	}
	r.a = New(cfg, r.tts, r.cache, p, r.gate, show, func() time.Time { return r.now })
	r.a.done = func(q Request) { r.done <- q }
	return r
}

func (r *rig) run(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	errc := make(chan error, 1)
	go func() { errc <- r.a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-errc:
		case <-time.After(2 * time.Second):
			t.Error("Run did not return")
		}
	})
}

func (r *rig) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("announcement not finished; events %v", r.ev.get())
	}
}

func at(h, m int) time.Time { return time.Date(2026, 12, 19, h, m, 0, 0, time.Local) }

// quietRig is newRig with the night schedule 22:00-07:00 as the quiet time.
func quietRig(t *testing.T, cfg config.Announce) *rig {
	t.Helper()
	r := newRig(t, cfg, nil)
	r.a.SetQuiet(night.New(config.Night{Enabled: true, From: "22:00", To: "07:00", Screen: config.NightClock}).Active)
	return r
}

func baseCfg() config.Announce {
	return config.Announce{Volume: 6, RingInQuiet: true}
}

func TestSpeaksWithChimeAndCaches(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.run(t)
	if err := r.a.Enqueue(Request{Text: "  Essen   ist fertig ", Banner: true}); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	want := []string{"banner", "tts:Essen ist fertig", "chime@6", "voice:4@6"}
	if got := r.ev.get(); !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	if _, _, ok := r.cache.Get("Essen ist fertig"); !ok {
		t.Fatal("speech not cached")
	}
}

func TestCacheHitSkipsTTS(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	_ = r.cache.Put("Post ist da", []int16{9, 9}, 24000)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Post ist da", Volume: 3})
	r.wait(t)
	if c := r.tts.calls(); len(c) != 0 {
		t.Fatalf("TTS called on a cache hit: %v", c)
	}
	if got, want := r.ev.get(), []string{"chime@3", "voice:2@3"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestQuotaFallsBackToChimeAndBanner(t *testing.T) {
	for _, e := range []error{gemini.ErrQuota, gemini.ErrUnavailable, fmt.Errorf("wrapped: %w", gemini.ErrQuota)} {
		t.Run(e.Error(), func(t *testing.T) {
			r := newRig(t, baseCfg(), nil)
			r.tts.pcm, r.tts.err = nil, e
			r.run(t)
			// Banner not asked for: the text is still shown, since it is not spoken.
			_ = r.a.Enqueue(Request{Text: "Unbekannter Text"})
			r.wait(t)
			if got, want := r.ev.get(), []string{"tts:Unbekannter Text", "chime@6", "banner"}; !slices.Equal(got, want) {
				t.Fatalf("events %v, want %v", got, want)
			}
			// The next announcement still runs.
			r.tts.mu.Lock()
			r.tts.pcm, r.tts.err = []int16{1}, nil
			r.tts.mu.Unlock()
			_ = r.a.Enqueue(Request{Text: "Zweite"})
			r.wait(t)
			if got := r.ev.get(); got[len(got)-1] != "voice:1@6" {
				t.Fatalf("second announcement not spoken: %v", got)
			}
		})
	}
}

func TestQuietHoursBannerOnly(t *testing.T) {
	cfg := baseCfg()
	r := quietRig(t, cfg)
	r.now = at(23, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Waschmaschine fertig", Banner: true})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner"}) {
		t.Fatalf("events %v, want banner only", got)
	}
	// Banner not asked for: shown anyway, as it is the only way the announcement gets through.
	_ = r.a.Enqueue(Request{Text: "Ohne Banner"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner", "banner"}) {
		t.Fatalf("events %v", got)
	}
}

func TestQuietHoursOverMidnightEarlyMorning(t *testing.T) {
	cfg := baseCfg()
	r := quietRig(t, cfg)
	r.now = at(6, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Frueh"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner"}) {
		t.Fatalf("06:30 events %v", got)
	}
	r.now = at(7, 0)
	_ = r.a.Enqueue(Request{Text: "Morgens"})
	r.wait(t)
	if got := r.ev.get(); got[len(got)-1] != "voice:4@6" {
		t.Fatalf("07:00 not spoken: %v", got)
	}
}

func TestDoorbellInQuietRingsWithoutSpeech(t *testing.T) {
	cfg := baseCfg()
	r := quietRig(t, cfg)
	r.now = at(23, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Es hat geklingelt", Doorbell: true, Banner: true})
	r.wait(t)
	if got, want := r.ev.get(), []string{"banner", "chime@6"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	if c := r.tts.calls(); len(c) != 0 {
		t.Fatalf("TTS called in quiet hours: %v", c)
	}
}

func TestDoorbellInQuietSilentWithoutRingInQuiet(t *testing.T) {
	cfg := baseCfg()
	cfg.RingInQuiet = false
	r := quietRig(t, cfg)
	r.now = at(23, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Es hat geklingelt", Doorbell: true})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner"}) {
		t.Fatalf("events %v, want banner only", got)
	}
}

func TestWaitsForVoiceRound(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.gate.block = make(chan struct{})
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Warte", Banner: true})
	deadline := time.Now().Add(2 * time.Second)
	for !slices.Contains(r.ev.get(), "wait") {
		if time.Now().After(deadline) {
			t.Fatal("WaitIdle not called")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner", "wait"}) {
		t.Fatalf("spoke into a voice round: %v", got)
	}
	close(r.gate.block)
	r.wait(t)
	if got, want := r.ev.get(), []string{"banner", "wait", "tts:Warte", "wait", "chime@6", "voice:4@6"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestVoiceRoundTooLongBannerOnly(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.a.idleWait = 20 * time.Millisecond
	r.gate.block = make(chan struct{})
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Zu lang"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"wait", "banner"}) {
		t.Fatalf("events %v, want wait then banner only", got)
	}
}

func TestQueueLimit(t *testing.T) {
	r := newRig(t, baseCfg(), nil) // not running: nothing is taken from the queue
	for i := range 8 {
		if err := r.a.Enqueue(Request{Text: fmt.Sprint("Ansage ", i)}); err != nil {
			t.Fatalf("announcement %d: %v", i+1, err)
		}
	}
	if err := r.a.Enqueue(Request{Text: "Neunte"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("9th announcement: %v, want ErrBusy", err)
	}
}

func TestConcurrentEnqueue(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, busy := 0, 0
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := r.a.Enqueue(Request{Text: fmt.Sprint("x", i)})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if errors.Is(err, ErrBusy) {
				busy++
			}
		}()
	}
	wg.Wait()
	if ok != 8 || busy != 24 {
		t.Fatalf("ok=%d busy=%d", ok, busy)
	}
}

func TestEnqueueValidates(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	for _, s := range []string{"", "   ", "\n\t"} {
		if err := r.a.Enqueue(Request{Text: s}); !errors.Is(err, ErrEmpty) {
			t.Errorf("Enqueue(%q) = %v, want ErrEmpty", s, err)
		}
	}
	for _, v := range []int{-1, 11} {
		if err := r.a.Enqueue(Request{Text: "x", Volume: v}); err == nil {
			t.Errorf("volume %d accepted", v)
		}
	}
}

func TestStreamingPlayerPlaysWhileSpeaking(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.a.p = &streamPlayer{fakePlayer{ev: r.ev}}
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Gestreamt"})
	r.wait(t)
	if got, want := r.ev.get(), []string{"tts:Gestreamt", "chime@6", "stream:4"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	if _, _, ok := r.cache.Get("Gestreamt"); !ok {
		t.Fatal("completed stream not cached")
	}
}

func TestBrokenStreamNotCached(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.a.p = &streamPlayer{fakePlayer{ev: r.ev}}
	r.tts.err = gemini.ErrUnavailable // after all four samples were delivered
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Abgebrochen"})
	r.wait(t)
	if _, _, ok := r.cache.Get("Abgebrochen"); ok {
		t.Fatal("broken stream cached")
	}
	if got, want := r.ev.get(), []string{"tts:Abgebrochen", "chime@6", "stream:4", "banner"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestWarmMakesMissingPhrases(t *testing.T) {
	cfg := baseCfg()
	cfg.Phrases = []string{"Essen ist fertig", " Post  ist da", "Essen ist fertig"}
	r := newRig(t, cfg, nil)
	_ = r.cache.Put("Post ist da", []int16{1}, 24000)
	r.a.warmGap = time.Millisecond
	r.a.Warm(context.Background())
	if got := r.tts.calls(); !slices.Equal(got, []string{"Essen ist fertig"}) {
		t.Fatalf("TTS calls %v", got)
	}
	if _, _, ok := r.cache.Get("Essen ist fertig"); !ok {
		t.Fatal("phrase not cached")
	}
}

func TestWarmStopsOnQuotaAndSpacesCalls(t *testing.T) {
	cfg := baseCfg()
	cfg.Phrases = []string{"eins", "zwei", "drei"}
	r := newRig(t, cfg, nil)
	r.a.warmGap = 50 * time.Millisecond
	start := time.Now()
	r.a.Warm(context.Background())
	if len(r.tts.calls()) != 3 || time.Since(start) < 100*time.Millisecond {
		t.Fatalf("calls %v after %v: want 3 spaced by warmGap", r.tts.calls(), time.Since(start))
	}

	r2 := newRig(t, cfg, nil)
	r2.tts.pcm, r2.tts.err = nil, gemini.ErrQuota
	r2.a.warmGap = time.Millisecond
	r2.a.Warm(context.Background())
	if got := r2.tts.calls(); len(got) != 1 {
		t.Fatalf("Warm went on after ErrQuota: %v", got)
	}
}

func TestWarmGapDefaultIsAMinute(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	if r.a.warmGap != time.Minute || r.a.idleWait != 30*time.Second {
		t.Fatalf("warmGap=%v idleWait=%v", r.a.warmGap, r.a.idleWait)
	}
}

// floorGate holds the floor for each announcement it lets through.
type floorGate struct {
	fakeGate
	acquireErr error
}

func (g *floorGate) Acquire(ctx context.Context) (func(), error) {
	if err := g.WaitIdle(ctx); err != nil {
		return nil, err
	}
	if g.acquireErr != nil {
		return nil, g.acquireErr
	}
	g.ev.add("acquire")
	return func() { g.ev.add("release") }, nil
}

func TestFloorHeldWhileSpeaking(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	g := &floorGate{fakeGate: fakeGate{ev: r.ev}}
	r.a.gate = g
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Halten"})
	r.wait(t)
	if got, want := r.ev.get(), []string{"tts:Halten", "acquire", "chime@6", "voice:4@6", "release"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestFloorNotHeldForBannerOnly(t *testing.T) {
	cfg := baseCfg()
	r := quietRig(t, cfg)
	g := &floorGate{fakeGate: fakeGate{ev: r.ev}}
	r.a.gate = g
	r.now = at(23, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Leise"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner"}) {
		t.Fatalf("events %v, want banner only", got)
	}
}

func TestFloorRefusedBannerOnly(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	g := &floorGate{fakeGate: fakeGate{ev: r.ev}, acquireErr: context.DeadlineExceeded}
	r.a.gate = g
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Nein"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"tts:Nein", "banner"}) {
		t.Fatalf("events %v, want synthesis, then banner only (no chime)", got)
	}
}

// Streaming: the floor is taken at the first piece of speech, not during the wait for it, and given
// back after the stream has played.
func TestFloorTakenAtFirstStreamedPiece(t *testing.T) {
	r := newRig(t, baseCfg(), &streamPlayer{fakePlayer{}})
	r.a.p.(*streamPlayer).ev = r.ev
	r.a.gate = &floorGate{fakeGate: fakeGate{ev: r.ev}}
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Strom"})
	r.wait(t)
	if got, want := r.ev.get(), []string{"tts:Strom", "acquire", "chime@6", "stream:4", "release"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

// A stream whose floor is refused (a round started meanwhile) stops, is not cached and leaves the
// banner.
func TestFloorRefusedMidStreamNotCached(t *testing.T) {
	r := newRig(t, baseCfg(), &streamPlayer{fakePlayer{}})
	r.a.p.(*streamPlayer).ev = r.ev
	r.a.gate = &floorGate{fakeGate: fakeGate{ev: r.ev}, acquireErr: context.DeadlineExceeded}
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Teil"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"tts:Teil", "banner"}) {
		t.Fatalf("events %v", got)
	}
	if _, _, ok := r.cache.Get("Teil"); ok {
		t.Fatal("partial speech cached")
	}
}

// busyGate reports a voice round from the second Busy call on.
type busyGate struct {
	fakeGate
	calls int
}

func (g *busyGate) Busy() bool { g.calls++; return g.calls > 1 }

func TestWarmStopsWhileBusy(t *testing.T) {
	cfg := baseCfg()
	cfg.Phrases = []string{"eins", "zwei", "drei"}
	r := newRig(t, cfg, nil)
	r.a.gate = &busyGate{fakeGate: fakeGate{ev: r.ev}}
	r.a.warmGap = time.Millisecond
	r.a.Warm(context.Background())
	if got := r.tts.calls(); !slices.Equal(got, []string{"eins"}) {
		t.Fatalf("TTS calls %v, want only the first before the round", got)
	}
}

type fakeQuota struct {
	off   bool
	noted []error
}

func (q *fakeQuota) TTSQuotaOff() bool      { return q.off }
func (q *fakeQuota) NoteTTSQuota(err error) { q.noted = append(q.noted, err); q.off = true }

func TestQuotaOffMissSkipsTTSButCacheHitPlays(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	q := &fakeQuota{off: true}
	r.a.SetQuota(q)
	_ = r.cache.Put("Bekannt", []int16{1, 2}, 24000)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Unbekannt"})
	r.wait(t)
	if got, want := r.ev.get(), []string{"banner", "chime@6"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	_ = r.a.Enqueue(Request{Text: "Bekannt"})
	r.wait(t)
	if got := r.ev.get(); got[len(got)-1] != "voice:2@6" {
		t.Fatalf("cache hit not played: %v", got)
	}
	if len(r.tts.calls()) != 0 {
		t.Fatalf("TTS called with quota off: %v", r.tts.calls())
	}
}

func TestWarmSkippedWithQuotaOff(t *testing.T) {
	cfg := baseCfg()
	cfg.Phrases = []string{"eins"}
	r := newRig(t, cfg, nil)
	r.a.SetQuota(&fakeQuota{off: true})
	r.a.Warm(context.Background())
	if len(r.tts.calls()) != 0 {
		t.Fatalf("Warm called TTS with quota off: %v", r.tts.calls())
	}
}

func TestQuotaErrorIsSharedAndStopsLaterSynthesis(t *testing.T) {
	cfg := baseCfg()
	cfg.Phrases = []string{"eins"}
	r := newRig(t, cfg, nil)
	q := &fakeQuota{}
	r.a.SetQuota(q)
	r.tts.pcm, r.tts.err = nil, gemini.ErrQuota
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Erste"})
	r.wait(t)
	if len(q.noted) != 1 {
		t.Fatalf("quota error not passed on: %v", q.noted)
	}
	_ = r.a.Enqueue(Request{Text: "Zweite"})
	r.wait(t)
	r.a.Warm(context.Background())
	if got := r.tts.calls(); len(got) != 1 {
		t.Fatalf("TTS called again after the quota error: %v", got)
	}
}

// failPlayer cannot play speech (the speaker is busy or gone).
type failPlayer struct{ fakePlayer }

func (p *failPlayer) PlayVoice(context.Context, []int16, int, int) error {
	p.ev.add("voice failed")
	return errors.New("speaker gone")
}

// A synthesis whose playback fails is kept: the next time it plays from the cache instead of
// spending quota again.
func TestFailedPlaybackKeepsSynthesis(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.a.p = &failPlayer{fakePlayer{ev: r.ev}}
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Paket ist da"})
	r.wait(t)
	if _, _, ok := r.cache.Get("Paket ist da"); !ok {
		t.Fatalf("synthesis discarded after a failed playback; events %v", r.ev.get())
	}
}

// Without speech (quota used up, text not cached) the banner shows at once, not only after the
// wait for a voice round to end (up to idleWait).
func TestQuotaOffBannerAtOnce(t *testing.T) {
	r := newRig(t, baseCfg(), nil)
	r.a.SetQuota(&fakeQuota{off: true})
	r.gate.block = make(chan struct{})
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Unbekannt"})
	deadline := time.Now().Add(time.Second)
	for !slices.Contains(r.ev.get(), "banner") {
		if time.Now().After(deadline) {
			t.Fatalf("banner waits for the voice round: %v", r.ev.get())
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(r.gate.block)
	r.wait(t)
	if got, want := r.ev.get(), []string{"banner", "wait", "wait", "chime@6"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

// The quiet time is the night schedule's (SetQuiet), and only that: quiet_from/quiet_to left in the
// announce section do nothing, as config.Save writes them empty.
func TestQuietFromSchedule(t *testing.T) {
	sched := night.New(config.Night{Enabled: true, From: "23:00", To: "07:00", Screen: config.NightClock})
	cfg := baseCfg()
	cfg.RingInQuiet = true
	r := newRig(t, cfg, nil)
	r.a.SetQuiet(sched.Active)
	r.now = at(23, 30)
	r.run(t)
	_ = r.a.Enqueue(Request{Text: "Waschmaschine fertig"})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner"}) {
		t.Fatalf("at night: events %v, want banner only", got)
	}
	_ = r.a.Enqueue(Request{Text: "Es hat geklingelt", Doorbell: true})
	r.wait(t)
	if got := r.ev.get(); !slices.Equal(got, []string{"banner", "chime@6", "banner"}) {
		t.Fatalf("doorbell at night with RingInQuiet: events %v, want banner and chime", got)
	}
	if c := r.tts.calls(); len(c) != 0 {
		t.Fatalf("TTS called at night: %v", c)
	}
	// A changed schedule applies to the next announcement.
	sched.Set(config.Night{Enabled: true, From: "01:00", To: "02:00", Screen: config.NightClock})
	_ = r.a.Enqueue(Request{Text: "Spaet"})
	r.wait(t)
	if got := r.ev.get(); got[len(got)-1] != "voice:4@6" {
		t.Fatalf("23:30 outside the new window not spoken: %v", got)
	}

	// Without SetQuiet there is no quiet time, whatever quiet_* says.
	old := baseCfg()
	old.QuietFrom, old.QuietTo = "22:00", "07:00"
	r2 := newRig(t, old, nil)
	r2.now = at(23, 30)
	r2.run(t)
	_ = r2.a.Enqueue(Request{Text: "Ohne Nacht"})
	r2.wait(t)
	if got := r2.ev.get(); got[len(got)-1] != "voice:4@6" {
		t.Fatalf("quiet_* still used: %v", got)
	}
}
