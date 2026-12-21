package music

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeOut records volume and ducking the way a reason-aware Out must.
type fakeOut struct {
	mu      sync.Mutex
	step    int
	reasons map[string]bool
	duck    int // the device step the last Duck asked for
	flushes int
}

func newFakeOut() *fakeOut { return &fakeOut{reasons: map[string]bool{}} }

func (o *fakeOut) WritePCM([]int16) error { return nil }
func (o *fakeOut) Flush()                 { o.mu.Lock(); o.flushes++; o.mu.Unlock() }
func (o *fakeOut) SetVolume(step int)     { o.mu.Lock(); o.step = step; o.mu.Unlock() }
func (o *fakeOut) Duck(why string, step int, on bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.duck = step
	if on {
		o.reasons[why] = true
	} else {
		delete(o.reasons, why)
	}
}
func (o *fakeOut) volume() int  { o.mu.Lock(); defer o.mu.Unlock(); return o.step }
func (o *fakeOut) ducked() bool { o.mu.Lock(); defer o.mu.Unlock(); return len(o.reasons) > 0 }

// fakeSource blocks in Run until its context ends or it is told to fail.
type fakeSource struct {
	kind     string
	started  chan struct{}
	ctxCh    chan context.Context
	metaCh   chan func(Track)
	fail     chan error
	nextErr  error
	pauseErr error
	ended    chan struct{}
}

func newFake(kind string) *fakeSource {
	return &fakeSource{
		kind:    kind,
		started: make(chan struct{}),
		ctxCh:   make(chan context.Context, 1),
		metaCh:  make(chan func(Track), 1),
		fail:    make(chan error, 1),
		ended:   make(chan struct{}),
	}
}

func (s *fakeSource) Kind() string { return s.kind }
func (s *fakeSource) Run(ctx context.Context, out Sink, meta func(Track)) error {
	s.ctxCh <- ctx
	s.metaCh <- meta
	close(s.started)
	defer close(s.ended)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-s.fail:
		return err
	}
}
func (s *fakeSource) Pause() error  { return s.pauseErr }
func (s *fakeSource) Resume() error { return nil }
func (s *fakeSource) Next() error   { return s.nextErr }

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
		panic("unreachable")
	}
}

func closed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
	}
}

func TestPlayReplacesSource(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	a, b := newFake("radio"), newFake("airplay")
	if err := p.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	actx := recv(t, a.ctxCh, "a ctx")
	if err := p.Play(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if actx.Err() == nil {
		t.Error("first source's context is not cancelled")
	}
	closed(t, a.ended, "a to end")
	recv(t, b.ctxCh, "b ctx")
	tr, playing := p.Now()
	if !playing || tr.Source != "airplay" {
		t.Errorf("Now = %+v, %v", tr, playing)
	}
}

func TestStopEndsSource(t *testing.T) {
	out := newFakeOut()
	p := NewPlayer(out, 4, 1)
	a := newFake("radio")
	_ = p.Play(context.Background(), a)
	recv(t, a.ctxCh, "ctx")
	p.Stop()
	closed(t, a.ended, "end")
	if _, playing := p.Now(); playing {
		t.Error("still playing after Stop")
	}
	if out.flushes == 0 {
		t.Error("Stop did not flush the output")
	}
	p.Stop() // no source: must not hang
}

func TestPlaybackOutlivesPlayContext(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	ctx, cancel := context.WithCancel(context.Background())
	a := newFake("radio")
	_ = p.Play(ctx, a)
	rctx := recv(t, a.ctxCh, "ctx")
	cancel() // the voice turn ended
	select {
	case <-a.ended:
		t.Fatal("source ended with the Play context")
	case <-time.After(50 * time.Millisecond):
	}
	if rctx.Err() != nil {
		t.Error("run context follows the Play context")
	}
	if _, playing := p.Now(); !playing {
		t.Error("not playing after the Play context ended")
	}
	if err := p.Play(ctx, newFake("radio")); err == nil {
		t.Error("Play with a dead context started a source")
	}
}

func TestCloseStopsPlayback(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	a := newFake("radio")
	_ = p.Play(context.Background(), a)
	recv(t, a.ctxCh, "ctx")
	p.Close()
	closed(t, a.ended, "end")
	if _, playing := p.Now(); playing {
		t.Error("playing after Close")
	}
	if err := p.Play(context.Background(), newFake("radio")); err == nil {
		t.Error("Play after Close started a source")
	}
}

func TestLastError(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	s := newFake("radio")
	_ = p.Play(context.Background(), s)
	recv(t, s.ctxCh, "ctx")
	boom := errors.New("stream broke")
	s.fail <- boom
	closed(t, s.ended, "end")
	waitNotPlaying(t, p)
	if err := p.LastError(); !errors.Is(err, boom) {
		t.Errorf("LastError = %v", err)
	}
	p.Stop()
	if err := p.LastError(); err != nil {
		t.Errorf("LastError after Stop = %v", err)
	}
	// a clean stop leaves no error
	s2 := newFake("radio")
	_ = p.Play(context.Background(), s2)
	recv(t, s2.ctxCh, "ctx")
	p.Stop()
	if err := p.LastError(); err != nil {
		t.Errorf("LastError after clean stop = %v", err)
	}
}

type panicSource struct{ fakeSource }

func (s *panicSource) Run(ctx context.Context, out Sink, meta func(Track)) error {
	defer close(s.ended)
	panic("secret-token-in-panic")
}

func TestRunPanicBecomesError(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	s := &panicSource{*newFake("radio")}
	_ = p.Play(context.Background(), s)
	closed(t, s.ended, "end")
	waitNotPlaying(t, p)
	err := p.LastError()
	if err == nil || err.Error() != "music: source panicked" {
		t.Errorf("LastError = %v", err)
	}
}

// rogue ignores its context and writes when told to.
type rogue struct {
	fakeSource
	sink    chan Sink
	write   chan struct{}
	results chan error
	release chan struct{}
}

func newRogue() *rogue {
	return &rogue{fakeSource: *newFake("radio"), sink: make(chan Sink, 1), write: make(chan struct{}),
		results: make(chan error, 8), release: make(chan struct{})}
}

func (r *rogue) Run(ctx context.Context, out Sink, meta func(Track)) error {
	r.sink <- out
	close(r.started)
	for {
		select {
		case <-r.write:
			r.results <- out.WritePCM([]int16{1, 2})
		case <-r.release:
			return nil
		}
	}
}

func TestDetachedSourceCannotTouchOutput(t *testing.T) {
	out := newCountOut()
	p := NewPlayer(out, 4, 1)
	p.stopWait = 20 * time.Millisecond
	old := newRogue()
	_ = p.Play(context.Background(), old)
	oldSink := recv(t, old.sink, "sink")
	defer close(old.release)

	fresh := newFake("airplay")
	start := time.Now()
	if err := p.Play(context.Background(), fresh); err != nil { // old never returns
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("Play waited far beyond stopWait")
	}
	recv(t, fresh.ctxCh, "fresh ctx")
	flushes := out.flushCount()
	old.write <- struct{}{}
	if err := recv(t, old.results, "stale write"); err == nil {
		t.Error("stale write succeeded")
	}
	oldSink.Flush()
	if out.flushCount() != flushes {
		t.Error("stale Flush reached the output")
	}
	if out.writeCount() != 0 {
		t.Error("stale audio reached the output")
	}
	// the new source's audio is unaffected
	if tr, playing := p.Now(); !playing || tr.Source != "airplay" {
		t.Errorf("Now = %+v %v", tr, playing)
	}
}

func TestNewSourceAudioReachesOutput(t *testing.T) {
	out := newCountOut()
	p := NewPlayer(out, 4, 1)
	p.stopWait = 20 * time.Millisecond
	old := newRogue()
	_ = p.Play(context.Background(), old)
	recv(t, old.sink, "sink")
	defer close(old.release)
	n := newRogue()
	n.kind = "airplay"
	_ = p.Play(context.Background(), n)
	recv(t, n.sink, "new sink")
	n.write <- struct{}{}
	if err := recv(t, n.results, "write"); err != nil {
		t.Errorf("new source write: %v", err)
	}
	if out.writeCount() != 1 {
		t.Errorf("writes = %d", out.writeCount())
	}
	n.release <- struct{}{}
}

// The duck level is a volume level like the music's own (0-10), handed to the Out as a device step.
func TestDuckLevelClamped(t *testing.T) {
	for _, c := range []struct{ level, step int }{{-5, 0}, {0, 0}, {1, 3}, {4, 12}, {12, 30}} {
		out := newFakeOut()
		p := NewPlayer(out, 4, c.level)
		p.Duck("voice", true)
		if out.duck != c.step {
			t.Errorf("duck level %d: Out asked for step %d, want %d", c.level, out.duck, c.step)
		}
		p.Close()
	}
}

// countOut counts writes and flushes that reach the output.
type countOut struct {
	*fakeOut
	mu     sync.Mutex
	writes int
}

func newCountOut() *countOut { return &countOut{fakeOut: newFakeOut()} }
func (o *countOut) WritePCM([]int16) error {
	o.mu.Lock()
	o.writes++
	o.mu.Unlock()
	return nil
}
func (o *countOut) writeCount() int { o.mu.Lock(); defer o.mu.Unlock(); return o.writes }
func (o *countOut) flushCount() int {
	o.fakeOut.mu.Lock()
	defer o.fakeOut.mu.Unlock()
	return o.fakeOut.flushes
}

func waitNotPlaying(t *testing.T, p *Player) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if _, playing := p.Now(); !playing {
			return
		}
		select {
		case <-p.Changed():
		case <-deadline:
			t.Fatal("still playing")
		}
	}
}

func TestVolumeClamp(t *testing.T) {
	out := newFakeOut()
	p := NewPlayer(out, 4, 1)
	if out.volume() != 12 {
		t.Errorf("initial step = %d, want 12", out.volume())
	}
	if got := p.SetVolume(15); got != 10 || p.Volume() != 10 || out.volume() != 30 {
		t.Errorf("SetVolume(15) = %d, Volume %d, step %d", got, p.Volume(), out.volume())
	}
	if got := p.SetVolume(-1); got != 0 || out.volume() != 0 {
		t.Errorf("SetVolume(-1) = %d, step %d", got, out.volume())
	}
	p.SetVolume(10)
	if got := p.Step(+1); got != 10 || out.volume() != 30 {
		t.Errorf("Step(+1) at 10 = %d, step %d", got, out.volume())
	}
	if got := p.Step(-1); got != 9 || out.volume() != 27 {
		t.Errorf("Step(-1) = %d, step %d", got, out.volume())
	}
	if got := NewPlayer(newFakeOut(), 99, 1).Volume(); got != 10 {
		t.Errorf("NewPlayer clamps: %d", got)
	}
}

func TestDuckReasonsNest(t *testing.T) {
	out := newFakeOut()
	p := NewPlayer(out, 4, 1)
	p.Duck("voice", true)
	p.Duck("announce", true)
	if !out.ducked() || out.duck != 3 {
		t.Fatalf("not ducked to step 3 (level 1): ducked=%v step=%d", out.ducked(), out.duck)
	}
	p.Duck("voice", false)
	if !out.ducked() {
		t.Error("announce still active but Out is not ducked")
	}
	p.Duck("voice", false) // repeated off is harmless
	p.Duck("announce", false)
	if out.ducked() {
		t.Error("all reasons off but Out is still ducked")
	}
}

// A source that ignores its context must not stall Duck, Volume or Now.
type stuckSource struct {
	fakeSource
	release chan struct{}
}

func (s *stuckSource) Run(ctx context.Context, out Sink, meta func(Track)) error {
	close(s.started)
	<-s.release
	return nil
}
func (s *stuckSource) Pause() error { <-s.release; return nil }

func TestDuckNeverWaitsForSource(t *testing.T) {
	out := newFakeOut()
	p := NewPlayer(out, 4, 1)
	s := &stuckSource{fakeSource: *newFake("radio"), release: make(chan struct{})}
	defer close(s.release)
	_ = p.Play(context.Background(), s)
	closed(t, s.started, "start")
	go func() { _ = p.Pause() }() // blocks inside the source
	done := make(chan struct{})
	go func() {
		p.Duck("voice", true)
		p.SetVolume(5)
		p.Now()
		close(done)
	}()
	closed(t, done, "Duck/SetVolume/Now while a source call hangs")
	if !out.ducked() {
		t.Error("not ducked")
	}
}

func TestNextUnsupportedOnRadio(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	if err := p.Next(); !errors.Is(err, ErrNothingPlaying) {
		t.Errorf("Next with nothing playing = %v", err)
	}
	r := newFake("radio")
	r.nextErr = ErrUnsupported
	_ = p.Play(context.Background(), r)
	recv(t, r.ctxCh, "ctx")
	if err := p.Next(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Next = %v, want ErrUnsupported", err)
	}
}

func TestPauseResumeKeepsTrack(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	r := newFake("radio")
	_ = p.Play(context.Background(), r)
	recv(t, r.ctxCh, "ctx")
	meta := recv(t, r.metaCh, "meta")
	meta(Track{Station: "WDR 2"})
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	tr, playing := p.Now()
	if playing || tr.Station != "WDR 2" {
		t.Errorf("paused Now = %+v, %v", tr, playing)
	}
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	if _, playing := p.Now(); !playing {
		t.Error("not playing after Resume")
	}
}

func TestNowReflectsMeta(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	s := newFake("airplay")
	_ = p.Play(context.Background(), s)
	recv(t, s.ctxCh, "ctx")
	meta := recv(t, s.metaCh, "meta")
	select { // drain the signal Play itself raised
	case <-p.Changed():
	default:
	}
	meta(Track{Title: "Song", Artist: "Band", Album: "LP", Cover: "k1"})
	recv(t, p.Changed(), "Changed")
	tr, playing := p.Now()
	if !playing || tr.Title != "Song" || tr.Artist != "Band" || tr.Album != "LP" || tr.Cover != "k1" {
		t.Errorf("Now = %+v, %v", tr, playing)
	}
	if tr.Source != "airplay" {
		t.Errorf("Source defaulted to %q, want airplay", tr.Source)
	}
}

// The AirPlay fields of a track (sender, Music Assistant, cover key) reach Now as the source gave them.
func TestNowKeepsAirPlayFields(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	s := newFake("airplay")
	_ = p.Play(context.Background(), s)
	recv(t, s.ctxCh, "ctx")
	meta := recv(t, s.metaCh, "meta")
	meta(Track{Title: "Song", Sender: "Telefon", FromMA: true, Cover: "airplay-1"})
	tr, _ := p.Now()
	want := Track{Source: "airplay", Title: "Song", Sender: "Telefon", FromMA: true, Cover: "airplay-1"}
	if tr != want {
		t.Errorf("Now = %+v, want %+v", tr, want)
	}
}

func TestSourceErrorStops(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	s := newFake("radio")
	_ = p.Play(context.Background(), s)
	recv(t, s.ctxCh, "ctx")
	select {
	case <-p.Changed():
	default:
	}
	s.fail <- errors.New("stream broke")
	recv(t, p.Changed(), "Changed after error")
	if tr, playing := p.Now(); playing || tr != (Track{}) {
		t.Errorf("Now after error = %+v, %v", tr, playing)
	}
}

func TestStaleMetaIgnoredAfterReplace(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	a, b := newFake("radio"), newFake("airplay")
	_ = p.Play(context.Background(), a)
	recv(t, a.ctxCh, "a ctx")
	metaA := recv(t, a.metaCh, "a meta")
	_ = p.Play(context.Background(), b)
	recv(t, b.ctxCh, "b ctx")
	metaA(Track{Station: "old"})
	if tr, _ := p.Now(); tr.Station == "old" {
		t.Error("meta of a replaced source leaked into Now")
	}
}

func TestConcurrentUse(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				switch (i + j) % 5 {
				case 0:
					s := newFake("radio")
					_ = p.Play(context.Background(), s)
				case 1:
					p.Step(1)
				case 2:
					p.Duck("voice", j%2 == 0)
				case 3:
					p.Now()
				case 4:
					p.Stop()
				}
			}
		}(i)
	}
	wg.Wait()
	p.Stop()
}

// lateOut is a Sink whose WritePCM waits for room and, once a Flush lets it go, still queues its
// chunk: a write already past its own check when the flush came.
type lateOut struct {
	*fakeOut
	mu      sync.Mutex
	queued  int
	waiting chan struct{} // closed when a write is waiting
	room    chan struct{} // closed by the first Flush
	once    sync.Once
}

func newLateOut() *lateOut {
	return &lateOut{fakeOut: newFakeOut(), waiting: make(chan struct{}), room: make(chan struct{})}
}

func (o *lateOut) WritePCM(pcm []int16) error {
	close(o.waiting)
	<-o.room
	o.mu.Lock()
	o.queued += len(pcm)
	o.mu.Unlock()
	return nil
}

func (o *lateOut) Flush() {
	o.fakeOut.Flush()
	o.once.Do(func() { close(o.room) })
	o.mu.Lock()
	o.queued = 0
	o.mu.Unlock()
}

func (o *lateOut) queuedNow() int { o.mu.Lock(); defer o.mu.Unlock(); return o.queued }

// A detached source's write that was in flight when the output was flushed can still queue its chunk;
// a second flush after the barrier drops it, so no stale audio plays under the new source.
func TestDetachFlushesAfterBarrier(t *testing.T) {
	out := newLateOut()
	p := NewPlayer(out, 4, 1)
	p.stopWait = 20 * time.Millisecond
	old := newRogue()
	_ = p.Play(context.Background(), old)
	recv(t, old.sink, "sink")
	defer close(old.release)
	go func() { old.write <- struct{}{} }()
	closed(t, out.waiting, "write waiting")

	fresh := newFake("airplay")
	if err := p.Play(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	recv(t, old.results, "stale write")
	if n := out.queuedNow(); n != 0 {
		t.Errorf("%d stale samples queued under the new source", n)
	}
}

func TestSourcePaused(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	defer p.Close()
	a, b := newFake("airplay"), newFake("radio")
	if err := p.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	recv(t, a.started, "a started")
	p.SourcePaused(a, true)
	if tr, playing := p.Now(); playing || tr.Source != "airplay" {
		t.Fatalf("after pause: %+v playing=%v", tr, playing)
	}
	p.SourcePaused(a, false)
	if _, playing := p.Now(); !playing {
		t.Fatal("resume not shown")
	}
	// A source that is not current changes nothing.
	p.SourcePaused(b, true)
	if _, playing := p.Now(); !playing {
		t.Fatal("other source paused the current one")
	}
	if err := p.Play(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	recv(t, b.started, "b started")
	p.SourcePaused(a, true)
	if tr, playing := p.Now(); !playing || tr.Source != "radio" {
		t.Fatalf("ended source paused the new one: %+v %v", tr, playing)
	}
}

// scripted waits delay, then either fails with err or writes audio until ctx ends.
type scripted struct {
	delay time.Duration
	err   error
}

func (s *scripted) Kind() string  { return "radio" }
func (s *scripted) Pause() error  { return nil }
func (s *scripted) Resume() error { return nil }
func (s *scripted) Next() error   { return ErrUnsupported }
func (s *scripted) Run(ctx context.Context, out Sink, meta func(Track)) error {
	meta(Track{Station: "X"}) // a station name alone is not a start
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(s.delay):
	}
	if s.err != nil {
		return s.err
	}
	for ctx.Err() == nil {
		if err := out.WritePCM(make([]int16, 96)); err != nil {
			return nil
		}
	}
	return nil
}

func TestWaitStarted(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		src     *scripted
		started bool
		err     error
	}{
		{"fast", &scripted{delay: 10 * time.Millisecond}, true, nil},
		{"early failure", &scripted{delay: 10 * time.Millisecond, err: boom}, false, boom},
		{"slow", &scripted{delay: time.Second}, false, nil},
	}
	for _, c := range cases {
		p := NewPlayer(newFakeOut(), 4, 1)
		if err := p.Play(context.Background(), c.src); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		started, err := p.WaitStarted(ctx, c.src)
		cancel()
		if started != c.started || !errors.Is(err, c.err) {
			t.Errorf("%s: started %v err %v", c.name, started, err)
		}
		p.Close()
	}
	p := NewPlayer(newFakeOut(), 4, 1)
	defer p.Close()
	other := &scripted{delay: time.Hour}
	if started, err := p.WaitStarted(context.Background(), other); started || !errors.Is(err, ErrNothingPlaying) {
		t.Errorf("not current: %v %v", started, err)
	}
	src := &scripted{delay: time.Hour}
	if err := p.Play(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(20 * time.Millisecond); p.Stop() }()
	if started, err := p.WaitStarted(context.Background(), src); started || !errors.Is(err, ErrReplaced) || !errors.Is(err, ErrNothingPlaying) {
		t.Errorf("stopped: %v %v", started, err)
	}
}

// A command whose effect was not reported yet is worded as asked for, not as done.
func TestRequestedTexts(t *testing.T) {
	for action, want := range map[string]string{
		"pause":  "Pause angefordert.",
		"resume": "Fortsetzen angefordert.",
		"next":   "Nächster Titel angefordert.",
		"stop":   "Angefordert.",
		"":       "Angefordert.",
	} {
		if got := Requested(action); got != want {
			t.Errorf("Requested(%q) = %q, want %q", action, got, want)
		}
	}
}

// A source replaced or stopped before WaitStarted took it is told apart from one that failed on its
// own: the first is ErrReplaced, the second its own error, even after others played since.
func TestWaitStartedAfterItWasGone(t *testing.T) {
	p := NewPlayer(newFakeOut(), 4, 1)
	defer p.Close()
	a := &scripted{delay: time.Hour}
	b := &scripted{delay: time.Hour}
	if err := p.Play(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if started, err := p.WaitStarted(context.Background(), a); started || !errors.Is(err, ErrReplaced) {
		t.Errorf("replaced: %v %v", started, err)
	}
	p.Stop()
	if started, err := p.WaitStarted(context.Background(), b); started || !errors.Is(err, ErrReplaced) {
		t.Errorf("stopped: %v %v", started, err)
	}

	boom := errors.New("boom")
	c := &scripted{delay: time.Millisecond, err: boom}
	if err := p.Play(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for p.LastError() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	d := &scripted{delay: time.Hour}
	if err := p.Play(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if started, err := p.WaitStarted(context.Background(), c); started || !errors.Is(err, boom) || errors.Is(err, ErrReplaced) {
		t.Errorf("failed on its own: %v %v", started, err)
	}
	if started, err := p.WaitStarted(context.Background(), &scripted{}); started || !errors.Is(err, ErrNothingPlaying) || errors.Is(err, ErrReplaced) {
		t.Errorf("never played: %v %v", started, err)
	}
}
