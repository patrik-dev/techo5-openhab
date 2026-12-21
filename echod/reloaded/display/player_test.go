package display

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// fakeMC is a MusicControl that records the commands it got.
type fakeMC struct {
	mu      sync.Mutex
	track   music.Track
	playing bool
	level   int
	err     error // returned by Pause, Resume, Next
	calls   chan string
}

func newFakeMC(t music.Track, playing bool) *fakeMC {
	return &fakeMC{track: t, playing: playing, level: 5, calls: make(chan string, 16)}
}

func (f *fakeMC) cmd(name string) error {
	f.calls <- name
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeMC) Pause(context.Context) error  { return f.cmd("pause") }
func (f *fakeMC) Resume(context.Context) error { return f.cmd("resume") }
func (f *fakeMC) Next(context.Context) error   { return f.cmd("next") }
func (f *fakeMC) Stop(context.Context) error   { return f.cmd("stop") }

func (f *fakeMC) Volume(level, delta *int) int {
	f.mu.Lock()
	switch {
	case level != nil:
		f.level = *level
	case delta != nil:
		f.level += *delta
	}
	f.level = max(0, min(music.MaxLevel, f.level))
	v := f.level
	f.mu.Unlock()
	switch {
	case level != nil:
		f.calls <- "level " + itoa(*level)
	case delta != nil:
		f.calls <- "delta " + itoa(*delta)
	}
	return v
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + itoa(n%10)
}

func (f *fakeMC) Now() (music.Track, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.track, f.playing
}

func (f *fakeMC) wait(t *testing.T) string {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("no command")
	}
	return ""
}

func (f *fakeMC) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-f.calls:
		t.Fatalf("unexpected command %q", c)
	case <-time.After(100 * time.Millisecond):
	}
}

type playerEnv struct {
	p         *playerView
	mc        *fakeMC
	cv        *image.RGBA
	changed   chan struct{}
	dismissed int
}

func newPlayerEnv(t *testing.T, tr music.Track, playing bool) *playerEnv {
	t.Helper()
	e := &playerEnv{mc: newFakeMC(tr, playing), cv: image.NewRGBA(image.Rect(0, 0, canvasW, canvasH)),
		changed: make(chan struct{}, 1)}
	t.Cleanup(func() { close(e.changed) })
	sentence := func(err error) string { return "Fehler: " + err.Error() }
	e.p = NewPlayerView(e.mc, e.changed, NewCovers(), func() { e.dismissed++ }, sentence, nil).(*playerView)
	e.draw()
	return e
}

func (e *playerEnv) draw() { e.p.Draw(e.cv, time.Now()) }

var radioTrack = music.Track{Source: "radio", Station: "SWR3", Title: "Lied", Artist: "Band"}

func TestPlayerLayoutInside(t *testing.T) {
	g := playerLayout()
	canvas := image.Rect(0, 0, canvasW, canvasH)
	buttons := append([]image.Rectangle{g.Dismiss, g.Stop, g.PlayPause, g.Next, g.Minus, g.Plus}, g.Segments[:]...)
	for i, b := range buttons {
		if !b.In(canvas) {
			t.Errorf("button %d %v outside the canvas", i, b)
		}
		if i < 6 && (b.Dx() < 56 || b.Dy() < 56) {
			t.Errorf("button %d %v smaller than 56 px", i, b)
		}
		if i >= 6 && b.Dy() < 56 {
			t.Errorf("segment %v lower than 56 px", b)
		}
		for j, c := range buttons[:i] {
			if b.Overlaps(c) {
				t.Errorf("button %d %v overlaps %d %v", i, b, j, c)
			}
		}
		if b.Overlaps(g.Cover) {
			t.Errorf("button %d %v overlaps the cover", i, b)
		}
	}
	if g.Dismiss != image.Rect(16, 16, 72, 72) || g.Cover != image.Rect(48, 96, 288, 336) {
		t.Errorf("dismiss %v cover %v", g.Dismiss, g.Cover)
	}
	if center(g.PlayPause).Y != 330 || g.PlayPause.Dx() != 96 || g.Stop.Dx() != 72 || g.Next.Dx() != 72 {
		t.Errorf("play %v stop %v next %v", g.PlayPause, g.Stop, g.Next)
	}
	if center(g.Minus).Y != 420 || g.Text.Min.X != 328 || g.Text.Max.X != 928 {
		t.Errorf("minus %v text %v", g.Minus, g.Text)
	}
}

func TestPlayerTapPlayPause(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	e.p.Tap(center(e.p.geom.PlayPause))
	if c := e.mc.wait(t); c != "pause" {
		t.Fatalf("playing: %q", c)
	}
	e.mc.mu.Lock()
	e.mc.playing = false
	e.mc.mu.Unlock()
	e.draw()
	e.p.Tap(center(e.p.geom.PlayPause))
	if c := e.mc.wait(t); c != "resume" {
		t.Fatalf("paused: %q", c)
	}
	e.p.Tap(center(e.p.geom.Stop))
	if c := e.mc.wait(t); c != "stop" {
		t.Fatalf("stop: %q", c)
	}
}

func TestPlayerNextRadioNoop(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	e.p.Tap(center(e.p.geom.Next))
	e.mc.none(t)
}

// nextRing is a pixel of the Next button's circle, away from its glyph.
func nextRing(e *playerEnv) [4]uint8 {
	r := e.p.geom.Next
	c := e.cv.RGBAAt(center(r).X, r.Min.Y+5)
	return [4]uint8{c.R, c.G, c.B, c.A}
}

// A sender on AirPlay other than Music Assistant (an iPhone) skips only on itself: Next is drawn pale,
// as for radio, and a tap there does nothing.
func TestNextPaleForForeignAirPlay(t *testing.T) {
	radio := newPlayerEnv(t, radioTrack, true)
	e := newPlayerEnv(t, music.Track{Source: "airplay", Title: "Eins", Sender: "Mein iPhone"}, true)
	e.p.Tap(center(e.p.geom.Next))
	e.mc.none(t)
	if nextRing(e) != nextRing(radio) {
		t.Errorf("next for a foreign sender %v, radio's pale %v", nextRing(e), nextRing(radio))
	}
}

// With Music Assistant as the sender Next is lit and a tap asks for the next title.
func TestNextActiveForMA(t *testing.T) {
	radio := newPlayerEnv(t, radioTrack, true)
	e := newPlayerEnv(t, music.Track{Source: "airplay", Title: "Eins", FromMA: true}, true)
	e.p.Tap(center(e.p.geom.Next))
	if c := e.mc.wait(t); c != "next" {
		t.Fatalf("MA: %q", c)
	}
	if nextRing(e) == nextRing(radio) {
		t.Errorf("next for MA drawn pale %v", nextRing(e))
	}
}

// The source line names Music Assistant, or AirPlay and the sender, cleaned; without a sender just
// AirPlay. The icon on glass (no cover) is AirPlay's.
func TestSourceTextAirPlay(t *testing.T) {
	for _, c := range []struct {
		tr   music.Track
		want string
	}{
		{music.Track{Source: "airplay", FromMA: true, Sender: "music-assistant"}, "Music Assistant"},
		{music.Track{Source: "airplay", Sender: "Mein\u202E iPhone\n"}, "AirPlay · " + CleanText("Mein\u202E iPhone\n")},
		{music.Track{Source: "airplay", Sender: "\u200F\t"}, "AirPlay"},
		{music.Track{Source: "airplay"}, "AirPlay"},
		{music.Track{Source: "radio", Station: "SWR3"}, "Radio · SWR3"},
	} {
		if got := sourceText(c.tr); got != c.want {
			t.Errorf("sourceText(%+v) = %q, want %q", c.tr, got, c.want)
		}
	}
	if got := CleanText("Mein\u202E iPhone\n"); strings.ContainsAny(got, "\u202E\n") {
		t.Fatalf("CleanText left control characters: %q", got)
	}
	e := newPlayerEnv(t, music.Track{Source: "airplay", Sender: "Handy"}, true)
	if e.p.drawnSource != "AirPlay · Handy" {
		t.Errorf("drawn source %q", e.p.drawnSource)
	}
	if sourceIcon("airplay") != airplayIcon || sourceIcon("radio") != "radio" {
		t.Errorf("icons %q %q", sourceIcon("airplay"), sourceIcon("radio"))
	}
}

// A cover from the AirPlay stream (bytes put under the track's key) is drawn, and a draw with it
// stays well inside a frame's time.
func TestPlayerDrawWithByteCover(t *testing.T) {
	e := newPlayerEnv(t, music.Track{Source: "airplay", Title: "Eins", Cover: "airplay-1"}, true)
	e.p.covers.Put("airplay-1", jpegOf(t, 1000, 1000))
	best := time.Hour
	for range 5 {
		start := time.Now()
		e.draw()
		best = min(best, time.Since(start))
	}
	if best > 40*time.Millisecond {
		t.Errorf("draw took %v", best)
	}
	// The middle of the cover is the picture (gray 0 from jpegOf), not the glass with the icon.
	c := e.cv.RGBAAt(center(e.p.geom.Cover).X, center(e.p.geom.Cover).Y)
	if c.R > 8 || c.G > 8 || c.B > 8 || c.A != 255 {
		t.Errorf("cover middle %v", c)
	}
	// Without the cover in store: glass and the AirPlay icon, no panic.
	f := newPlayerEnv(t, music.Track{Source: "airplay", Cover: "airplay-9"}, true)
	if c := f.cv.RGBAAt(center(f.p.geom.Cover).X, center(f.p.geom.Cover).Y); c == e.cv.RGBAAt(center(e.p.geom.Cover).X, center(e.p.geom.Cover).Y) {
		t.Errorf("missing cover drawn like the picture")
	}
}

func TestPlayerVolumeSegments(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	e.p.Tap(center(e.p.geom.Segments[6]))
	if c := e.mc.wait(t); c != "level 7" {
		t.Fatalf("segment 7: %q", c)
	}
	e.mc.mu.Lock()
	e.mc.level = 10
	e.mc.mu.Unlock()
	e.draw()
	e.p.Tap(center(e.p.geom.Plus))
	e.mc.wait(t)
	if v := e.mc.Volume(nil, nil); v != 10 {
		t.Fatalf("+ at 10 gave %d", v)
	}
	e.p.Tap(center(e.p.geom.Minus))
	if c := e.mc.wait(t); c != "delta -1" {
		t.Fatalf("minus: %q", c)
	}
}

func TestPlayerPendingShowsRequested(t *testing.T) {
	e := newPlayerEnv(t, music.Track{Source: "airplay", Title: "Eins", FromMA: true}, true)
	e.mc.err = music.ErrPending
	e.p.Tap(center(e.p.geom.PlayPause))
	e.mc.wait(t)
	waitStatus(t, e.p, music.Requested("pause"))
	e.mc.mu.Lock()
	e.mc.err = errors.New("kaputt")
	e.mc.mu.Unlock()
	e.p.Tap(center(e.p.geom.Next))
	e.mc.wait(t)
	waitStatus(t, e.p, "Fehler: kaputt")
	// The status line goes after 4 s.
	e.p.mu.Lock()
	until := e.p.statusUntil
	e.p.mu.Unlock()
	e.p.Draw(e.cv, until.Add(time.Millisecond))
	if e.p.drawnStatus != "" {
		t.Errorf("status still drawn: %q", e.p.drawnStatus)
	}
}

func waitStatus(t *testing.T, p *playerView, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-p.Ready():
		case <-time.After(20 * time.Millisecond):
		}
		p.Draw(image.NewRGBA(image.Rect(0, 0, canvasW, canvasH)), time.Now())
		if p.drawnStatus == want {
			return
		}
	}
	t.Fatalf("status %q, want %q", p.drawnStatus, want)
}

func TestPlayerCleansTitle(t *testing.T) {
	weird := "Ab\u202Ec\nd  e"
	e := newPlayerEnv(t, music.Track{Source: "radio", Station: "SW\u202ER3\n", Title: weird, Artist: "X\u200Fy"}, true)
	if got := strings.Join(e.p.drawnTitle, " "); got != CleanText(weird) {
		t.Errorf("title drawn %q, want %q", got, CleanText(weird))
	}
	if e.p.drawnSource != "Radio · "+CleanText("SW\u202ER3\n") || e.p.drawnArtist != "Xy" {
		t.Errorf("source %q artist %q", e.p.drawnSource, e.p.drawnArtist)
	}
	for _, long := range []string{strings.Repeat("W", 500), strings.Repeat("Wort ", 100)} {
		f := newPlayerEnv(t, music.Track{Source: "airplay", Title: long, Artist: long}, true)
		lines := f.p.drawnTitle
		if len(lines) == 0 || len(lines) > 2 || !strings.HasSuffix(lines[len(lines)-1], "…") {
			t.Errorf("long title drawn as %q", lines)
		}
		if !strings.HasSuffix(f.p.drawnArtist, "…") {
			t.Errorf("long artist drawn as %q", f.p.drawnArtist)
		}
	}
}

// The chevron lays the player down; other taps keep it.
func TestPlayerDismiss(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	if !e.p.Tap(center(e.p.geom.Dismiss)) || e.dismissed != 1 {
		t.Fatalf("dismiss: dismissed %d", e.dismissed)
	}
	// Taps elsewhere keep it open.
	f := newPlayerEnv(t, radioTrack, true)
	if f.p.Tap(image.Pt(600, 20)) || f.dismissed != 0 {
		t.Fatal("a tap on nothing closed the player")
	}
}

// The view is redrawn when what plays changes.
func TestPlayerRedrawsOnChange(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	e.changed <- struct{}{}
	select {
	case <-e.p.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("no redraw signal")
	}
}

// A swipe to the right opens the radio view and closes the player, like the chevron (P8-PF4); a hold
// still counts as a tap.
func TestPlayerSwipeRightOpensRadio(t *testing.T) {
	e := newPlayerEnv(t, radioTrack, true)
	if _, ok := Scene(e.p).(Gesturer); !ok {
		t.Fatal("player is not a Gesturer")
	}
	if e.p.Gesture(Gesture{Kind: GestureSwipeRight}) {
		t.Fatal("without onRadio a swipe closed the player")
	}
	if e.p.Gesture(Gesture{Kind: GestureHold, At: center(e.p.geom.Stop)}) {
		t.Fatal("hold on stop closed the player")
	}
	if got := e.mc.wait(t); got != "stop" {
		t.Fatalf("hold on stop sent %q", got)
	}

	radio := 0
	sentence := func(err error) string { return err.Error() }
	changed := make(chan struct{})
	t.Cleanup(func() { close(changed) })
	p := NewPlayerView(e.mc, changed, nil, nil, sentence, func() { radio++ }).(*playerView)
	if p.Gesture(Gesture{Kind: GestureSwipeLeft}) || radio != 0 {
		t.Fatal("swipe left opened the radio")
	}
	if !p.Gesture(Gesture{Kind: GestureSwipeRight}) || radio != 1 {
		t.Fatalf("swipe right: radio %d, want 1 and the player closed", radio)
	}
}
