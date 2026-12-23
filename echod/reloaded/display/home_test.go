package display

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

func checkLayout(t *testing.T, g homeGeom, n int) {
	t.Helper()
	screen := image.Rect(0, 0, canvasW, canvasH)
	if len(g.Tiles) != n {
		t.Fatalf("%d tile slots, want %d", len(g.Tiles), n)
	}
	if !g.Sidebar.In(screen) || g.Sidebar.Min.X != 16 || g.Sidebar.Max.X != 300 {
		t.Errorf("sidebar %v", g.Sidebar)
	}
	if g.Area != image.Rect(312, 16, 944, 452) {
		t.Errorf("tile area %v, want (312,16)-(944,452)", g.Area)
	}
	if g.Radius != 22 {
		t.Errorf("corner radius %d", g.Radius)
	}
	for i, r := range g.Tiles {
		if r.Empty() || !r.In(screen) || !r.In(g.Area) {
			t.Errorf("tile %d %v outside the tile area or screen", i, r)
		}
		if r.Overlaps(g.Sidebar) {
			t.Errorf("tile %d %v overlaps the sidebar", i, r)
		}
		if r.Size() != g.Tiles[0].Size() {
			t.Errorf("tile %d is %v, tile 0 %v", i, r.Size(), g.Tiles[0].Size())
		}
		for j, q := range g.Tiles[:i] {
			if r.Overlaps(q) {
				t.Errorf("tile %d %v overlaps tile %d %v", i, r, j, q)
			}
		}
		zs := g.zones(r)
		for k, z := range zs {
			if !z.In(r) || z.Dy() != 52 || z.Max.Y != r.Max.Y {
				t.Errorf("tile %d zone %d %v: not the bottom 52 px of %v", i, k, z, r)
			}
		}
		if zs[0].Min.X != r.Min.X || zs[2].Max.X != r.Max.X || zs[0].Max.X != zs[1].Min.X || zs[1].Max.X != zs[2].Min.X {
			t.Errorf("tile %d zones %v do not split %v", i, zs, r)
		}
		if w0, w1, w2 := zs[0].Dx(), zs[1].Dx(), zs[2].Dx(); max(w0, w1, w2)-min(w0, w1, w2) > 1 {
			t.Errorf("tile %d zones not equal: %d %d %d", i, w0, w1, w2)
		}
	}
}

func TestHomeLayout4x2(t *testing.T) {
	g := homeLayout(4, 2)
	checkLayout(t, g, 8)
	if g.Tiles[0] != image.Rect(312, 16, 461, 228) {
		t.Errorf("first tile %v, want (312,16)-(461,228)", g.Tiles[0])
	}
	if g.Tiles[0].Dx() != 149 || g.Tiles[0].Dy() != 212 {
		t.Errorf("tile size %v, want 149x212", g.Tiles[0].Size())
	}
	if g.Tiles[1].Min.X-g.Tiles[0].Max.X != 12 || g.Tiles[4].Min.Y-g.Tiles[0].Max.Y != 12 {
		t.Errorf("gaps: %d across, %d down", g.Tiles[1].Min.X-g.Tiles[0].Max.X, g.Tiles[4].Min.Y-g.Tiles[0].Max.Y)
	}
	if g.Tiles[7].Max != image.Pt(944, 452) {
		t.Errorf("last tile %v, want to end at (944,452)", g.Tiles[7])
	}
}

func TestHomeLayout5x3(t *testing.T) {
	g := homeLayout(5, 3)
	checkLayout(t, g, 15)
	for _, cr := range [][2]int{{3, 2}, {3, 3}, {4, 3}, {5, 2}} {
		checkLayout(t, homeLayout(cr[0], cr[1]), cr[0]*cr[1])
	}
}

// fakeSwitch is the switcher behind the home's commander.
type fakeSwitch struct {
	mu    sync.Mutex
	allow bool
	sends []string
	sent  chan string
}

func (f *fakeSwitch) CanSwitch(context.Context, string) (ok, known bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.allow, true
}

func (f *fakeSwitch) CanSend(ctx context.Context, name, cmd string) (norm string, ok, known bool) {
	ok, known = f.CanSwitch(ctx, name)
	if !ok {
		return "", ok, known
	}
	return strings.ToUpper(strings.TrimSpace(cmd)), true, true
}

func (f *fakeSwitch) Send(_ context.Context, name, cmd string) error {
	f.mu.Lock()
	f.sends = append(f.sends, name+"="+cmd)
	f.mu.Unlock()
	f.sent <- name + "=" + cmd
	return nil
}

func (f *fakeSwitch) wait(t *testing.T) string {
	t.Helper()
	select {
	case s := <-f.sent:
		return s
	case <-time.After(2 * time.Second):
		t.Fatal("no command sent")
	}
	return ""
}

func (f *fakeSwitch) none(t *testing.T) {
	t.Helper()
	select {
	case s := <-f.sent:
		t.Fatalf("sent %s, want nothing", s)
	case <-time.After(100 * time.Millisecond):
	}
}

// clockHand is a clock moved by hand, shared by the home and its commander.
type clockHand struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clockHand) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clockHand) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type homeEnv struct {
	h     *home
	sw    *fakeSwitch
	store *panel.Store
	clk   *clockHand
	cv    *image.RGBA
}

func switchTiles(n int) []panel.Tile {
	var ts []panel.Tile
	for i := 1; i <= n; i++ {
		ts = append(ts, panel.Tile{Item: fmt.Sprintf("T%d", i), Label: fmt.Sprintf("Kachel %d", i), Icon: "lightbulb", Kind: panel.KindSwitch})
	}
	return ts
}

func newHomeEnv(t testing.TB, tiles []panel.Tile, mod func(*HomeModel)) *homeEnv {
	t.Helper()
	var names []string
	for _, tl := range tiles {
		names = append(names, tl.Item)
	}
	store := panel.NewStore(names)
	clk := &clockHand{t: time.Date(2026, 12, 19, 12, 0, 30, 500e6, time.Local)}
	sw := &fakeSwitch{allow: true, sent: make(chan string, 16)}
	m := HomeModel{Tiles: tiles, Store: store, Cmd: panel.NewCommander(sw, store, clk.Now), Columns: 4, Rows: 2}
	if mod != nil {
		mod(&m)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := NewHome(ctx, m).(*home)
	h.now = clk.Now
	return &homeEnv{h: h, sw: sw, store: store, clk: clk, cv: image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))}
}

func TestHomeTapHitsTile(t *testing.T) {
	e := newHomeEnv(t, switchTiles(20), nil)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.Gesture(Gesture{Kind: GestureSwipeLeft}) {
		t.Fatal("swipe closed the idle scene")
	}
	e.h.Draw(e.cv, e.clk.Now())
	g := homeLayout(4, 2)
	if e.h.Tap(center(g.Tiles[5])) {
		t.Fatal("tap closed the idle scene")
	}
	if got := e.sw.wait(t); got != "T14=ON" {
		t.Fatalf("sent %s, want T14=ON (tile 6 on page 2)", got)
	}
	// A tap between tiles or on the sidebar does nothing.
	e.clk.add(time.Second)
	e.h.Tap(image.Pt(g.Tiles[0].Max.X+6, center(g.Tiles[0]).Y))
	e.h.Tap(image.Pt(100, 100))
	e.sw.none(t)
	// A tile that is on goes off.
	e.store.Set("T13", "ON")
	e.h.Tap(center(g.Tiles[4]))
	if got := e.sw.wait(t); got != "T13=OFF" {
		t.Fatalf("sent %s, want T13=OFF", got)
	}
}

func TestHomeDisplayTileDoesNothing(t *testing.T) {
	tiles := []panel.Tile{{Item: "Temp", Label: "Temperatur", Icon: "gauge", Kind: panel.KindNumber}}
	e := newHomeEnv(t, tiles, nil)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(center(homeLayout(4, 2).Tiles[0]))
	e.sw.none(t)
}

// A Group tile (read-only: no command fits a Group, as for voice) sends nothing on a tap, in a
// shutter zone or not, and opens no sheet on a hold.
func TestReadOnlyGroupTile(t *testing.T) {
	tiles := []panel.Tile{
		{Item: "Alle", Label: "Lichter Demo", Icon: "lightbulb", Kind: panel.KindSwitch, ReadOnly: true},
		{Item: "Rolls", Label: "Alle Rollläden", Icon: "window-shutter", Kind: panel.KindRollershutter, ReadOnly: true},
	}
	e := newHomeEnv(t, tiles, nil)
	e.h.Draw(e.cv, e.clk.Now())
	g := homeLayout(4, 2)
	e.h.Tap(center(g.Tiles[0]))
	e.h.Tap(center(g.zones(g.Tiles[1])[0]))
	e.h.Tap(image.Pt(center(g.Tiles[1]).X, g.Tiles[1].Min.Y+30))
	e.sw.none(t)
	e.h.Gesture(Gesture{Kind: GestureHold, At: center(g.Tiles[0])})
	if e.h.sheet != nil {
		t.Fatal("sheet opened on a read-only group tile")
	}
}

func TestRollershutterZones(t *testing.T) {
	tiles := []panel.Tile{{Item: "Roll", Label: "Rollladen", Icon: "window-shutter", Kind: panel.KindRollershutter}}
	e := newHomeEnv(t, tiles, nil)
	e.h.Draw(e.cv, e.clk.Now())
	g := homeLayout(4, 2)
	zs := g.zones(g.Tiles[0])
	for i, want := range []string{"Roll=UP", "Roll=STOP", "Roll=DOWN"} {
		e.h.Tap(center(zs[i]))
		if got := e.sw.wait(t); got != want {
			t.Errorf("zone %d sent %s, want %s", i, got, want)
		}
		e.clk.add(time.Second) // past the debounce
	}
	// Above the zones a tap sends nothing and opens the tile's detail sheet (P4-R3).
	e.h.Tap(image.Pt(center(g.Tiles[0]).X, g.Tiles[0].Min.Y+30))
	e.sw.none(t)
	if e.h.sheet == nil || e.h.sheet.tile.Item != "Roll" {
		t.Fatalf("sheet %+v after a tap beside the zones, want the shutter's", e.h.sheet)
	}
}

func TestSwipePages(t *testing.T) {
	e := newHomeEnv(t, switchTiles(20), nil) // 8 + 8 + 4: three pages
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	if e.h.page != 0 {
		t.Fatalf("swipe right on page 1 went to page %d", e.h.page+1)
	}
	for _, want := range []int{1, 2, 2} {
		e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
		if e.h.page != want {
			t.Fatalf("page %d after swipe left, want %d", e.h.page+1, want+1)
		}
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	if e.h.page != 1 {
		t.Fatalf("page %d after swipe right, want 2", e.h.page+1)
	}
	next := e.h.Draw(e.cv, e.clk.Now())
	if next <= 0 || next > 60*time.Second {
		t.Errorf("next draw in %v on page 2, want at most 60 s", next)
	}
	e.clk.add(59 * time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.page != 1 {
		t.Fatal("back to page 1 before 60 s")
	}
	e.clk.add(time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.page != 0 {
		t.Fatalf("page %d 60 s after the last touch, want 1", e.h.page+1)
	}
	// One page only: no paging.
	one := newHomeEnv(t, switchTiles(8), nil)
	one.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	if one.h.page != 0 {
		t.Fatal("paged with a single page")
	}
}

// background is the bare glass ground.
func background() *image.RGBA {
	cv := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	Background(cv)
	return cv
}

// changedIn counts the pixels in r where a and b differ.
func changedIn(a, b *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// Without openHAB at boot the panel is up at once with no tiles ("Kacheln werden geladen …"); the
// tiles come in later (SetTiles) at the next draw, and only then does a tap reach them.
func TestHomeTilesLater(t *testing.T) {
	e := newHomeEnv(t, nil, func(m *HomeModel) { m.Loading = true })
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.m.Loading != true || len(e.h.m.Tiles) != 0 {
		t.Fatal("tiles before SetTiles")
	}
	g := homeLayout(4, 2)
	e.h.SetTiles(switchTiles(3))
	select {
	case <-e.h.Ready():
	case <-time.After(time.Second):
		t.Fatal("SetTiles did not ask for a draw")
	}
	e.h.Tap(center(g.Tiles[0])) // not drawn yet: the finger was on the empty area
	e.sw.none(t)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.m.Loading || len(e.h.m.Tiles) != 3 {
		t.Fatalf("after the draw: loading %v, %d tiles", e.h.m.Loading, len(e.h.m.Tiles))
	}
	e.h.Tap(center(g.Tiles[0]))
	if got := e.sw.wait(t); got != "T1=ON" {
		t.Fatalf("sent %s, want T1=ON", got)
	}
}

func TestHomeNoTiles(t *testing.T) {
	e := newHomeEnv(t, nil, nil)
	e.h.Draw(e.cv, e.clk.Now())
	bg := background()
	g := homeLayout(4, 2)
	// No glass where the first tile would be, but the message in the middle of the area.
	if n := changedIn(e.cv, bg, image.Rect(g.Area.Min.X, g.Area.Min.Y, g.Area.Max.X, g.Area.Min.Y+100)); n != 0 {
		t.Errorf("%d pixels drawn at the top of an empty tile area", n)
	}
	mid := image.Rect(g.Area.Min.X, center(g.Area).Y-30, g.Area.Max.X, center(g.Area).Y+30)
	if changedIn(e.cv, bg, mid) == 0 {
		t.Error("no message in an empty tile area")
	}
	e.h.Tap(center(g.Tiles[0]))
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.sw.none(t)
}

func TestHomeRedrawsOnStoreChange(t *testing.T) {
	e := newHomeEnv(t, switchTiles(2), nil)
	n, ok := Scene(e.h).(Notifier)
	if !ok {
		t.Fatal("home is not a Notifier")
	}
	if _, ok := Scene(e.h).(Gesturer); !ok {
		t.Fatal("home is not a Gesturer")
	}
	if e.h.Priority() != Idle {
		t.Fatalf("priority %d", e.h.Priority())
	}
	e.store.Set("T1", "ON")
	select {
	case <-n.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("no Ready after Store.Set")
	}
}

func TestHomeTimerTicksOnlyWithTimers(t *testing.T) {
	var timers []timer.Timer
	e := newHomeEnv(t, switchTiles(2), func(m *HomeModel) {
		m.Timers = func() []timer.Timer { return timers }
	})
	now := e.clk.Now() // 12:00:30.5
	if next := e.h.Draw(e.cv, now); next != 29500*time.Millisecond {
		t.Errorf("no timers: next draw in %v, want 29.5 s (the full minute)", next)
	}
	timers = []timer.Timer{{Name: "Nudeln", Ends: now.Add(4*time.Minute + 59*time.Second + 300*time.Millisecond)}}
	next := e.h.Draw(e.cv, now)
	if next <= 0 || next > time.Second {
		t.Errorf("one timer: next draw in %v, want at most 1 s", next)
	}
	if got := timerText(timers[0], now); got != "Nudeln 5:00" {
		t.Errorf("timer text %q", got)
	}
	if got := timerText(timer.Timer{Name: "Lang", Ends: now.Add(time.Hour + 2*time.Minute + 3*time.Second)}, now); got != "Lang 1:02:03" {
		t.Errorf("timer text %q", got)
	}
	if got := timerText(timer.Timer{Name: "x", Ends: now.Add(-time.Second)}, now); got != "x 0:00" {
		t.Errorf("timer text %q", got)
	}
}

func TestHomeDrawsWithinBounds(t *testing.T) {
	// 4x2, and 5x3, where the shutter (tile 4) takes the low-tile layout.
	for _, cr := range [][2]int{{4, 2}, {5, 3}} {
		t.Run(fmt.Sprintf("%dx%d", cr[0], cr[1]), func(t *testing.T) { drawsWithinBounds(t, cr[0], cr[1]) })
	}
}

func drawsWithinBounds(t *testing.T, cols, rows int) {
	long := strings.Repeat("W", 500)
	weird := strings.Repeat("Ä\u202e😀\n", 125) // 500 runes: bidi override, emoji, line breaks
	kinds := []panel.Kind{panel.KindSwitch, panel.KindSwitch, panel.KindDimmer, panel.KindRollershutter,
		panel.KindNumber, panel.KindString, panel.KindContact, panel.KindScene}
	mk := func(label string) []panel.Tile {
		var ts []panel.Tile
		for i, k := range kinds {
			ts = append(ts, panel.Tile{Item: fmt.Sprintf("I%d", i), Label: label, Icon: "lightbulb", Kind: k})
		}
		return ts
	}
	states := []string{"ON", "OFF", "60", "50", long, weird, "OPEN", "ON"}
	draw := func(tiles []panel.Tile, set bool, now time.Time) *image.RGBA {
		e := newHomeEnv(t, tiles, func(m *HomeModel) { m.Columns, m.Rows = cols, rows })
		if set {
			for i, s := range states {
				e.store.Set(fmt.Sprintf("I%d", i), s)
			}
		} else {
			for i, s := range states[:4] { // on/off look the same; only the text differs
				e.store.Set(fmt.Sprintf("I%d", i), s)
			}
			e.store.Set("I6", "OPEN")
		}
		e.h.Draw(e.cv, now)
		return e.cv
	}
	now := time.Date(2026, 12, 19, 12, 0, 30, 0, time.Local)
	empty := draw(mk(""), false, now)
	for _, label := range []string{long, weird} {
		full := draw(mk(label), true, now)
		g := homeLayout(cols, rows)
		for y := 0; y < canvasH; y++ {
			for x := 0; x < canvasW; x++ {
				p := image.Pt(x, y)
				in := false
				for _, r := range g.Tiles {
					if p.In(r) {
						in = true
					}
				}
				if !in && full.RGBAAt(x, y) != empty.RGBAAt(x, y) {
					t.Fatalf("pixel (%d,%d) outside every tile changed by long texts", x, y)
				}
			}
		}
	}
}

func TestHomeMusicPill(t *testing.T) {
	opened := 0
	e := newHomeEnv(t, nil, func(m *HomeModel) {
		m.Music = func() (music.Track, bool) { return music.Track{Source: "radio", Station: "SWR3", Title: "Lied"}, true }
		m.OpenPlayer = func() { opened++ }
	})
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(center(homeLayout(4, 2).Music))
	if opened != 1 {
		t.Fatalf("player opened %d times", opened)
	}
	// Without OpenPlayer a tap there does nothing (and does not panic).
	f := newHomeEnv(t, nil, func(m *HomeModel) {
		m.Music = func() (music.Track, bool) { return music.Track{Source: "airplay", Title: "Lied"}, true }
	})
	f.h.Draw(f.cv, f.clk.Now())
	f.h.Tap(center(homeLayout(4, 2).Music))
}

// The music pill for AirPlay: AirPlay's icon, the title, and without one what the player's source
// line says.
func TestPillAirPlay(t *testing.T) {
	for _, c := range []struct {
		tr         music.Track
		icon, text string
	}{
		{music.Track{Source: "airplay", Title: "Lied", Sender: "Handy"}, airplayIcon, "Lied"},
		{music.Track{Source: "airplay", Sender: "Handy\u202E"}, airplayIcon, "AirPlay · Handy"},
		{music.Track{Source: "airplay", FromMA: true}, airplayIcon, "Music Assistant"},
		{music.Track{Source: "radio", Station: "SWR3"}, "radio", "SWR3"},
	} {
		e := newHomeEnv(t, nil, func(m *HomeModel) {
			m.Music = func() (music.Track, bool) { return c.tr, true }
		})
		e.h.Draw(e.cv, e.clk.Now())
		if e.h.musicIcon != c.icon || e.h.musicLabel != c.text {
			t.Errorf("%+v: pill %q %q, want %q %q", c.tr, e.h.musicIcon, e.h.musicLabel, c.icon, c.text)
		}
	}
}

func TestHomeToastAndLock(t *testing.T) {
	e := newHomeEnv(t, switchTiles(2), nil)
	e.sw.allow = false
	e.h.Draw(e.cv, e.clk.Now())
	g := homeLayout(4, 2)
	e.h.Tap(center(g.Tiles[0]))
	select {
	case <-e.h.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("no redraw after the refused tap")
	}
	before := image.NewRGBA(e.cv.Bounds())
	copy(before.Pix, e.cv.Pix)
	next := e.h.Draw(e.cv, e.clk.Now())
	if e.h.toast != "Nicht freigegeben" {
		t.Fatalf("toast %q", e.h.toast)
	}
	if next <= 0 || next > 2500*time.Millisecond {
		t.Errorf("next draw in %v while a toast shows, want at most 2.5 s", next)
	}
	if changedIn(before, e.cv, g.Toast) == 0 {
		t.Error("toast not drawn")
	}
	lock := image.Rect(g.Tiles[0].Max.X-40, g.Tiles[0].Min.Y, g.Tiles[0].Max.X, g.Tiles[0].Min.Y+40)
	if changedIn(before, e.cv, lock) == 0 {
		t.Error("no lock on the refused tile")
	}
	e.clk.add(2500 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.toast != "" {
		t.Errorf("toast %q still shown after 2.5 s", e.h.toast)
	}
}

func TestHomeDisconnectedPill(t *testing.T) {
	e := newHomeEnv(t, nil, nil)
	t0 := e.clk.Now().Add(-25 * time.Second) // 12:00:05.5: the full minute is not the next thing due
	e.store.SetConnected(false, t0)
	if next := e.h.Draw(e.cv, t0.Add(10*time.Second)); next < 20*time.Second || next > 20*time.Second+100*time.Millisecond {
		t.Errorf("next draw in %v, want when the 30 s are up", next)
	}
	if e.h.disconnected(t0.Add(30 * time.Second)) {
		t.Error("shown at 30 s")
	}
	if !e.h.disconnected(t0.Add(30*time.Second + time.Millisecond)) {
		t.Error("not shown after 30 s")
	}
	e.store.SetConnected(true, t0.Add(time.Minute))
	if e.h.disconnected(t0.Add(2 * time.Minute)) {
		t.Error("shown while connected")
	}
}

func TestDegrees(t *testing.T) {
	for v, want := range map[float64]string{4.4: "4°", -3.6: "−4°", -0.4: "0°", 0: "0°", 12.5: "13°"} {
		if got := degrees(v); got != want {
			t.Errorf("degrees(%v) = %q, want %q", v, got, want)
		}
	}
	w := panel.Weather{Icon: "weather-cloudy", Temp: 4, High: 6, Low: 1, OK: true, HaveHighLow: true}
	hot := panel.Weather{OK: true, Temp: 24, High: 26, Low: 14, HaveHighLow: true}
	if got := fitWeather(Face(false, 26), hot, 248); got != "24° · 26° / 14°" {
		t.Errorf("a warm day: %q", got)
	}
	if got := weatherText(w); got != "4° · max 6° min 1°" {
		t.Errorf("weather %q", got)
	}
	w.HaveHighLow = false
	if got := weatherText(w); got != "4°" {
		t.Errorf("weather without high/low %q", got)
	}
}

// BenchmarkHomeDraw draws a full page: 8 tiles, timers, music, weather line and power pills.
func BenchmarkHomeDraw(b *testing.B) {
	tiles := switchTiles(8)
	tiles[3].Kind = panel.KindRollershutter
	var names []string
	for _, tl := range tiles {
		names = append(names, tl.Item)
	}
	store := panel.NewStore(append(names, "P1", "P2"))
	store.Set("T1", "ON")
	store.Set("P1", "2400")
	store.Set("P2", "850")
	now := time.Date(2026, 12, 19, 12, 0, 30, 0, time.Local)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := NewHome(ctx, HomeModel{
		Tiles: tiles, Store: store,
		Power:  []config.PowerItem{{Item: "P1", Icon: "solar-power-variant"}, {Item: "P2", Icon: "transmission-tower"}},
		Timers: func() []timer.Timer { return []timer.Timer{{Name: "Nudeln", Ends: now.Add(5 * time.Minute)}} },
		Music:  func() (music.Track, bool) { return music.Track{Source: "radio", Station: "SWR3"}, true },
	})
	cv := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	h.Draw(cv, now)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Draw(cv, now)
	}
}

// The signal merger ends with its context.
func TestHomeStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := NewHome(ctx, HomeModel{Store: panel.NewStore([]string{"A"})}).(*home)
	cancel()
	select {
	case <-h.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("merge goroutine still running after its context ended")
	}
}

// The music pill follows the music without waiting for the next minute.
func TestHomeRedrawsOnMusicChange(t *testing.T) {
	ch := make(chan struct{}, 1)
	e := newHomeEnv(t, nil, func(m *HomeModel) { m.MusicChanged = ch })
	drain(e.h.Ready())
	ch <- struct{}{}
	select {
	case <-e.h.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("no Ready after a music change")
	}
}

// The page dots are 8 px, 18 apart (10 between two), centred on the canvas at y 466: in the strip
// under the tiles, clear of the tiles, the sidebar's pills and the radio view's card and buttons in
// every layout, also with many pages (then closer together). None for a single page.
func TestPageDotsLayout(t *testing.T) {
	screen := image.Rect(0, 0, canvasW, canvasH)
	var keepOut []image.Rectangle
	for _, cr := range [][2]int{{4, 2}, {3, 2}, {4, 3}, {5, 2}, {5, 3}, {3, 3}} {
		g := homeLayout(cr[0], cr[1])
		keepOut = append(keepOut, g.Tiles...)
		keepOut = append(keepOut, g.Area, g.Power, g.Music, g.Toast)
		keepOut = append(keepOut, g.Timers...)
	}
	keepOut = append(keepOut, radioCard, radioFavButton)
	for i := 0; i < RadioSlots; i++ {
		keepOut = append(keepOut, radioSlotRect(i))
	}
	for i := 0; i < RadioRecent; i++ {
		keepOut = append(keepOut, radioChipRect(i))
	}
	for _, n := range []int{2, 3, 4, 7, 12, 30} {
		ds := pageDots(n)
		if len(ds) != n {
			t.Fatalf("%d dots for %d pages", len(ds), n)
		}
		for i, d := range ds {
			if d.Dx() != 8 || d.Dy() != 8 || (d.Min.Y+d.Max.Y)/2 != 466 || !d.In(screen) {
				t.Errorf("%d pages: dot %d %v", n, i, d)
			}
			if i > 0 {
				step := d.Min.X - ds[i-1].Min.X
				if n <= 12 && step != 18 {
					t.Errorf("%d pages: dots %d and %d are %d apart, want 18", n, i-1, i, step)
				}
				if step <= 8 {
					t.Errorf("%d pages: dots %d and %d touch (%d apart)", n, i-1, i, step)
				}
			}
			for _, r := range keepOut {
				if d.Overlaps(r) {
					t.Errorf("%d pages: dot %d %v overlaps %v", n, i, d, r)
				}
			}
		}
		if mid := (ds[0].Min.X + ds[n-1].Max.X) / 2; mid-canvasW/2 > 1 || canvasW/2-mid > 1 {
			t.Errorf("%d pages: dots centred on %d, want %d", n, mid, canvasW/2)
		}
	}
	if len(pageDots(1)) != 0 || len(pageDots(0)) != 0 {
		t.Error("dots for a single page")
	}
}

// drawnDots reports which of n page dots cv shows filled; it fails when one is missing.
func drawnDots(t *testing.T, cv *image.RGBA, n int) []bool {
	t.Helper()
	bg := image.NewRGBA(cv.Bounds())
	Background(bg)
	var out []bool
	for i, d := range pageDots(n) {
		c := cv.RGBAAt(center(d).X, center(d).Y)
		switch {
		case c.R == 255 && c.G == 255 && c.B == 255:
			out = append(out, true)
		case c.R > bg.RGBAAt(center(d).X, center(d).Y).R+30 && c.R < 200:
			out = append(out, false)
		default:
			t.Fatalf("%d dots: dot %d not drawn (%v)", n, i, c)
		}
	}
	return out
}

// noDots fails when anything is drawn in the dots' strip under the tiles.
func noDots(t *testing.T, cv *image.RGBA) {
	t.Helper()
	bg := image.NewRGBA(cv.Bounds())
	Background(bg)
	if strip := image.Rect(sidebarRight+homeGap, 456, canvasW-sidebarRight-homeGap, canvasH); !same(cv, bg, strip) {
		t.Fatal("dots drawn")
	}
}

func filled(n, cur int) []bool {
	out := make([]bool, n)
	out[cur] = true
	return out
}

// The page dots show where one is: the radio view first (left of page 1), then the tile pages; the
// one shown filled. Without a radio only the tile pages count, and a single page has none.
func TestHomePageDots(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	e := newRadioEnv(t, r) // 20 tiles at 4x2: three pages, and the radio view
	if got, want := drawnDots(t, e.cv, 4), filled(4, 1); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("page 1: dots %v, want %v", got, want)
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.draw()
	if got, want := drawnDots(t, e.cv, 4), filled(4, 2); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("page 2: dots %v, want %v", got, want)
	}
	e.h.Gesture(Gesture{Kind: GestureSwipeRight})
	e.open(t)
	if got, want := drawnDots(t, e.cv, 4), filled(4, 0); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("radio view: dots %v, want %v", got, want)
	}

	// Without a radio: the tile pages alone.
	h := newHomeEnv(t, switchTiles(10), nil) // two pages
	h.h.Draw(h.cv, h.clk.Now())
	if got, want := drawnDots(t, h.cv, 2), filled(2, 0); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("no radio, page 1: dots %v, want %v", got, want)
	}
	h.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	h.h.Draw(h.cv, h.clk.Now())
	if got, want := drawnDots(t, h.cv, 2), filled(2, 1); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("no radio, page 2: dots %v, want %v", got, want)
	}
	one := newHomeEnv(t, switchTiles(5), nil)
	one.h.Draw(one.cv, one.clk.Now())
	noDots(t, one.cv)

	// With a radio a single tile page still has two: the radio view and it, also before tiles come.
	for _, n := range []int{5, 0} {
		w := newHomeEnv(t, switchTiles(n), func(m *HomeModel) { m.Radio = newFakeRadio().model() })
		w.h.Draw(w.cv, w.clk.Now())
		if got, want := drawnDots(t, w.cv, 2), filled(2, 1); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%d tiles and a radio: dots %v, want %v", n, got, want)
		}
	}
}
