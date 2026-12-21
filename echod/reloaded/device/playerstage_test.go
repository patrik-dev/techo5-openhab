package device

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// stageMusic is the music as the stage sees it; set changes it and signals.
type stageMusic struct {
	mu      sync.Mutex
	track   music.Track
	playing bool
	changed chan struct{}
}

func (m *stageMusic) Pause(context.Context) error  { return nil }
func (m *stageMusic) Resume(context.Context) error { return nil }
func (m *stageMusic) Next(context.Context) error   { return nil }
func (m *stageMusic) Stop(context.Context) error   { m.set(music.Track{}, false); return nil }
func (m *stageMusic) Volume(_, _ *int) int         { return 5 }
func (m *stageMusic) Now() (music.Track, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.track, m.playing
}

func (m *stageMusic) set(t music.Track, playing bool) {
	m.mu.Lock()
	m.track, m.playing = t, playing
	m.mu.Unlock()
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

// stageScreen records the scenes shown and not closed.
type stageScreen struct {
	mu     sync.Mutex
	shown  map[int]display.Scene
	n      int
	opened int
}

func (s *stageScreen) show(sc display.Scene) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	s.opened++
	id := s.n
	s.shown[id] = sc
	return func() { s.mu.Lock(); delete(s.shown, id); s.mu.Unlock() }
}

func (s *stageScreen) top() display.Scene {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best display.Scene
	bestID := 0
	for id, sc := range s.shown {
		if id > bestID {
			best, bestID = sc, id
		}
	}
	return best
}

func (s *stageScreen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.shown)
}

func (s *stageScreen) openedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opened
}

func newStageEnv(t *testing.T) (*playerStage, *stageMusic, *stageScreen) {
	t.Helper()
	m := &stageMusic{changed: make(chan struct{}, 1)}
	scr := &stageScreen{shown: map[int]display.Scene{}}
	st := newPlayerStage(scr.show, m, m.changed, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = st.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return st, m, scr
}

// settleSignal waits until the stage took the signal on ch and had a moment to act on it.
func settleSignal(t *testing.T, ch chan struct{}) {
	t.Helper()
	waitUntil(t, "signal taken", func() bool { return len(ch) == 0 })
	time.Sleep(50 * time.Millisecond)
}

var swr3 = music.Track{Source: "radio", Station: "SWR3", Title: "Lied"}

// dismissNow taps the chevron of the player on top, as the display would (draw first).
func dismissNow(t *testing.T, scr *stageScreen) {
	t.Helper()
	sc := scr.top()
	if sc == nil {
		t.Fatal("no player shown")
	}
	sc.Draw(image.NewRGBA(image.Rect(0, 0, 960, 480)), time.Now())
	if !sc.Tap(image.Pt(40, 40)) {
		t.Fatal("chevron did not close the player")
	}
}

func TestPlayerStageShowsOnStart(t *testing.T) {
	st, m, scr := newStageEnv(t)
	if scr.count() != 0 {
		t.Fatal("player shown with nothing playing")
	}
	m.set(swr3, true)
	waitUntil(t, "player shown", func() bool { return scr.count() == 1 })
	if p := scr.top().Priority(); p != display.Player {
		t.Fatalf("priority %d", p)
	}
	tr, playing, dismissed := st.Active()
	if tr.Station != "SWR3" || !playing || dismissed {
		t.Fatalf("active %v %v %v", tr, playing, dismissed)
	}
	// A new title on the same station does not open a second player.
	m.set(music.Track{Source: "radio", Station: "SWR3", Title: "Anderes"}, true)
	settleSignal(t, m.changed)
	if scr.openedCount() != 1 || scr.count() != 1 {
		t.Fatalf("opened %d shown %d", scr.openedCount(), scr.count())
	}
}

func TestDismissHoldsUntilNewSource(t *testing.T) {
	st, m, scr := newStageEnv(t)
	m.set(swr3, true)
	waitUntil(t, "player shown", func() bool { return scr.count() == 1 })
	dismissNow(t, scr)
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	if _, _, dismissed := st.Active(); !dismissed {
		t.Fatal("not dismissed")
	}
	// New titles, pause and resume keep it laid down.
	m.set(music.Track{Source: "radio", Station: "SWR3", Title: "Zwei"}, false)
	m.set(music.Track{Source: "radio", Station: "SWR3", Title: "Drei"}, true)
	settleSignal(t, m.changed)
	if scr.count() != 0 {
		t.Fatal("player back after a new title")
	}
	// The pill opens it again.
	st.Open()
	waitUntil(t, "player reopened", func() bool { return scr.count() == 1 })
	dismissNow(t, scr)
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	// Another station brings it back.
	m.set(music.Track{Source: "radio", Station: "SWR1"}, true)
	waitUntil(t, "player for the new station", func() bool { return scr.count() == 1 })
	dismissNow(t, scr)
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	// So does another source.
	m.set(music.Track{Source: "airplay", Title: "Eins"}, true)
	waitUntil(t, "player for AirPlay", func() bool { return scr.count() == 1 })
}

func TestStageClosesWhenStopped(t *testing.T) {
	st, m, scr := newStageEnv(t)
	m.set(swr3, true)
	waitUntil(t, "player shown", func() bool { return scr.count() == 1 })
	m.set(music.Track{}, false)
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	// Open with nothing playing shows nothing.
	st.Open()
	settleSignal(t, st.wake)
	if scr.count() != 0 {
		t.Fatal("player shown with nothing playing")
	}
	// Stopped after a dismissal: the same station later shows the player again.
	m.set(swr3, true)
	waitUntil(t, "player shown", func() bool { return scr.count() == 1 })
	dismissNow(t, scr)
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	m.set(music.Track{}, false)
	settleSignal(t, m.changed) // the stage saw the music stop
	m.set(swr3, true)
	waitUntil(t, "player shown again", func() bool { return scr.count() == 1 })
}

// The panel's pill hears of every change.
func TestStageSignalsHome(t *testing.T) {
	st, m, _ := newStageEnv(t)
	m.set(swr3, true)
	waitUntil(t, "home signalled", func() bool { return len(st.HomeChanged()) == 1 })
}

// The receiver's covers go to the store off its goroutine: Put returns at once while a decode takes
// long, and of the covers that arrive meanwhile only the latest is decoded.
func TestCoverFeedNeverBlocks(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var got []string
	f := newCoverFeed(func(key string, _ []byte) {
		mu.Lock()
		got = append(got, key)
		mu.Unlock()
		<-release
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = f.Run(ctx); close(done) }()
	f.Put("airplay-1", []byte{1})
	for i := 0; ; i++ { // the first decode has begun and hangs
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 1 {
			break
		}
		if i > 400 {
			t.Fatal("first cover not decoded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	for _, k := range []string{"airplay-2", "airplay-3", "airplay-4"} {
		f.Put(k, []byte{2})
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("Put waited %v", d)
	}
	close(release)
	for i := 0; ; i++ {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 {
			break
		}
		if i > 400 {
			t.Fatal("latest cover not decoded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "airplay-1" || got[1] != "airplay-4" {
		t.Fatalf("decoded %v", got)
	}
}

// While the radio view is open the player stays down; once it closes the station playing stays laid
// down, and the next source or station brings the player back.
func TestStageHeldWhileRadioOpen(t *testing.T) {
	st, m, scr := newStageEnv(t)
	st.Hold(true)
	m.set(swr3, true)
	settleSignal(t, m.changed)
	if scr.count() != 0 {
		t.Fatal("player shown over the radio view")
	}
	if _, _, down := st.Active(); !down {
		t.Error("held but not reported laid down")
	}
	st.Hold(false)
	settleSignal(t, st.wake)
	if scr.count() != 0 {
		t.Fatal("player shown when the radio view closed")
	}
	if _, _, down := st.Active(); !down {
		t.Error("not laid down after the radio view")
	}
	m.set(music.Track{Source: "radio", Station: "SWR1"}, true)
	waitUntil(t, "player for the next station", func() bool { return scr.count() == 1 })

	// A player shown when the view opens goes away.
	st.Hold(true)
	waitUntil(t, "player gone for the view", func() bool { return scr.count() == 0 })
	st.Hold(false)
}

// A hold whose end is never told (the view not drawn to close) ends by itself after holdMax.
func TestStageHoldEnds(t *testing.T) {
	st, m, scr := newStageEnv(t)
	st.mu.Lock()
	st.holdMax = 100 * time.Millisecond
	st.mu.Unlock()
	st.Hold(true)
	m.set(swr3, true)
	settleSignal(t, m.changed)
	time.Sleep(200 * time.Millisecond)
	if scr.count() != 0 {
		t.Fatal("the expired hold showed the station playing")
	}
	m.set(music.Track{Source: "airplay", Title: "Eins"}, true)
	waitUntil(t, "player after the hold ran out", func() bool { return scr.count() == 1 })
}

// A swipe to the right on the player closes it and opens the radio view.
func TestStageSwipeOpensRadio(t *testing.T) {
	st, m, scr := newStageEnv(t)
	var opened atomic.Int32
	st.setRadio(func() { opened.Add(1) })
	m.set(swr3, true)
	waitUntil(t, "player shown", func() bool { return scr.count() == 1 })
	sc := scr.top()
	g, ok := sc.(display.Gesturer)
	if !ok {
		t.Fatal("player takes no gestures")
	}
	if !g.Gesture(display.Gesture{Kind: display.GestureSwipeRight, At: image.Pt(200, 240)}) {
		t.Fatal("swipe not taken")
	}
	waitUntil(t, "player gone", func() bool { return scr.count() == 0 })
	if opened.Load() != 1 {
		t.Errorf("radio opened %d times", opened.Load())
	}
	if _, _, down := st.Active(); !down {
		t.Error("the station playing would bring the player back")
	}
}

// Hold and setRadio come from the display's and the start's goroutines while the stage runs (race test).
func TestStageHoldConcurrent(t *testing.T) {
	st, m, _ := newStageEnv(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				switch (i + j) % 4 {
				case 0:
					st.Hold(true)
				case 1:
					st.Hold(false)
				case 2:
					st.setRadio(func() {})
				default:
					m.set(music.Track{Source: "radio", Station: "S" + string(rune('A'+j%3))}, true)
				}
			}
		}()
	}
	wg.Wait()
	st.Hold(false)
}
