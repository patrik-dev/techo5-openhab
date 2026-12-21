package display

import (
	"image"
	"image/color"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

func TestEaseOut(t *testing.T) {
	for _, c := range []struct{ p, want float64 }{{-1, 0}, {0, 0}, {0.5, 0.875}, {1, 1}, {2, 1}} {
		if got := easeOut(c.p); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("easeOut(%v) = %v, want %v", c.p, got, c.want)
		}
	}
	// Fast at first, soft at the end: past the middle of the way before a third of the time.
	if easeOut(1.0/3) < 0.5 {
		t.Errorf("easeOut(1/3) = %v, want past half", easeOut(1.0/3))
	}
	prev := 0.0
	for i := 1; i <= 100; i++ {
		got := easeOut(float64(i) / 100)
		if got < prev {
			t.Fatalf("easeOut goes back at %d", i)
		}
		prev = got
	}
}

// The four-lane saturating add and subtract agree with the byte-wise ones.
func TestSatLanes(t *testing.T) {
	vals := []uint8{0, 1, 2, 63, 64, 100, 127, 128, 129, 200, 254, 255}
	for _, a := range vals {
		for _, b := range vals {
			for _, c := range vals {
				x := uint32(a) | uint32(b)<<8 | uint32(c)<<16 | uint32(b)<<24
				y := uint32(c) | uint32(a)<<8 | uint32(b)<<16 | uint32(a)<<24
				var add, sub uint32
				for k := 0; k < 4; k++ {
					p, q := int(x>>(8*k)&0xff), int(y>>(8*k)&0xff)
					add |= uint32(min(p+q, 255)) << (8 * k)
					sub |= uint32(max(p-q, 0)) << (8 * k)
				}
				if got := addSat(x, y); got != add {
					t.Fatalf("addSat(%08x, %08x) = %08x, want %08x", x, y, got, add)
				}
				if got := subSat(x, y); got != sub {
					t.Fatalf("subSat(%08x, %08x) = %08x, want %08x", x, y, got, sub)
				}
			}
		}
	}
}

func clampByte(v int) uint8 { return uint8(min(max(v, 0), 255)) }

// slidePics are the ground with a white square at 100-140 (old) and a red one at 600-660 (new),
// both with a dot at the bottom that stays still.
func slidePics() (old, nw *image.RGBA, dots image.Rectangle) {
	old, nw = background(), background()
	fill := func(cv *image.RGBA, r image.Rectangle, c color.NRGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				cv.Set(x, y, blend(cv.RGBAAt(x, y), c))
			}
		}
	}
	fill(old, image.Rect(100, 50, 140, 90), color.NRGBA{R: 255, G: 255, B: 255, A: 33})
	fill(nw, image.Rect(600, 200, 660, 260), color.NRGBA{R: 255, A: 255})
	dots = image.Rect(470, 460, 490, 470)
	fill(old, image.Rect(470, 460, 478, 468), TextColor)
	fill(nw, image.Rect(482, 460, 490, 468), TextColor)
	return old, nw, dots
}

func blend(dst color.RGBA, c color.NRGBA) color.RGBA {
	a := uint32(c.A)
	mix := func(d, s uint8) uint8 { return uint8((uint32(d)*(255-a) + uint32(s)*a + 127) / 255) }
	return color.RGBA{R: mix(dst.R, c.R), G: mix(dst.G, c.G), B: mix(dst.B, c.B), A: 255}
}

// wantPixel is composeSlide's frame at (x, y), worked out pixel by pixel.
func wantPixel(bg, old, nw, static *image.RGBA, clip, still image.Rectangle, dir, moved, x, y int) color.RGBA {
	if !image.Pt(x, y).In(clip) {
		return nw.RGBAAt(x, y)
	}
	if image.Pt(x, y).In(still) {
		return static.RGBAAt(x, y)
	}
	src, sx := old, x-dir*moved
	if sx < clip.Min.X || sx >= clip.Max.X {
		src, sx = nw, x-dir*(moved-clip.Dx())
	}
	g, s, u := bg.RGBAAt(x, y), src.RGBAAt(sx, y), bg.RGBAAt(sx, y)
	if s == u || image.Pt(sx, y).In(still) {
		return g // the page's ground there: the ground stays put
	}
	c := func(a, b, c uint8) uint8 { return clampByte(int(a) + int(b) - int(c)) }
	return color.RGBA{R: c(g.R, s.R, u.R), G: c(g.G, s.G, u.G), B: c(g.B, s.B, u.B), A: 255}
}

func TestComposeSlide(t *testing.T) {
	old, nw, dots := slidePics()
	bg := background()
	for _, c := range []struct {
		name string
		clip image.Rectangle
		dir  int
	}{
		{"whole, left", bg.Bounds(), -1},
		{"whole, right", bg.Bounds(), 1},
		{"tile area, left", image.Rect(306, 0, canvasW, canvasH), -1},
		{"tile area, right", image.Rect(306, 0, canvasW, canvasH), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			still := dots.Intersect(c.clip)
			var os, ns spans
			os.find(old, bg.Pix, c.clip, still)
			ns.find(nw, bg.Pix, c.clip, still)
			dst := image.NewRGBA(bg.Bounds())
			for _, moved := range []int{0, 1, 37, c.clip.Dx() / 2, c.clip.Dx() - 3, c.clip.Dx()} {
				static := old
				if moved > c.clip.Dx()/2 {
					static = nw
				}
				composeSlide(dst, bg.Pix, &os, &ns, nw, c.clip, still, static, c.dir, moved)
				bad := 0
				for y := 0; y < canvasH; y++ {
					for x := 0; x < canvasW; x++ {
						want := wantPixel(bg, old, nw, static, c.clip, still, c.dir, moved, x, y)
						if got := dst.RGBAAt(x, y); got != want {
							if bad < 3 {
								t.Errorf("moved %d: (%d,%d) = %v, want %v", moved, x, y, got, want)
							}
							bad++
						}
					}
				}
				if bad > 0 {
					t.Fatalf("moved %d: %d pixels wrong", moved, bad)
				}
				// Not moved it is the old picture (in the clip), moved all the way the new one.
				if moved == 0 && changedIn(dst, old, c.clip) != 0 {
					t.Error("not moved: not the old picture")
				}
				if moved == c.clip.Dx() && changedIn(dst, nw, bg.Bounds()) != 0 {
					t.Error("moved all the way: not the new picture")
				}
			}
		})
	}
}

// The square moves with the page: halfway to the left the old one is left of where it was.
func TestComposeSlideMovesContent(t *testing.T) {
	old, nw, dots := slidePics()
	bg := background()
	var os, ns spans
	os.find(old, bg.Pix, bg.Bounds(), dots)
	ns.find(nw, bg.Pix, bg.Bounds(), dots)
	dst := image.NewRGBA(bg.Bounds())
	composeSlide(dst, bg.Pix, &os, &ns, nw, bg.Bounds(), dots, old, 1, 200)
	if changedIn(dst, bg, image.Rect(300, 50, 340, 90)) != 40*40 || changedIn(dst, bg, image.Rect(100, 50, 140, 90)) != 0 {
		t.Error("old square not moved 200 px to the right")
	}
	// The new one comes from the left: 960 - 200 = 760 px left of its place, off the canvas.
	if changedIn(dst, bg, image.Rect(0, 200, canvasW, 260)) != 0 {
		t.Error("new square on the canvas already")
	}
	composeSlide(dst, bg.Pix, &os, &ns, nw, bg.Bounds(), dots, nw, 1, 900)
	if changedIn(dst, bg, image.Rect(540, 200, 600, 260)) != 60*60 {
		t.Error("new square not 60 px left of its place")
	}
	// The dots stay where they are.
	if changedIn(dst, nw, dots) != 0 {
		t.Error("dots moved")
	}
}

// slideEnv is a panel with 20 tiles (three pages), animating, drawn once.
func slideEnv(t testing.TB, mod func(*HomeModel)) *homeEnv {
	e := newHomeEnv(t, switchTiles(20), mod)
	e.store.Set("T1", "ON")
	e.store.Set("T10", "ON")
	e.h.Animate(true)
	e.h.Draw(e.cv, e.clk.Now())
	return e
}

// plainPage draws a fresh panel like e's (no animation) on page, at e's time.
func plainPage(t testing.TB, e *homeEnv, page int, mod func(*HomeModel)) *image.RGBA {
	p := newHomeEnv(t, switchTiles(20), mod)
	p.store.Set("T1", "ON")
	p.store.Set("T10", "ON")
	p.clk.t = e.clk.Now()
	p.h.page = page
	p.h.lastTouch = e.h.lastTouch
	p.h.Draw(p.cv, p.clk.Now())
	return p.cv
}

func clone(cv *image.RGBA) *image.RGBA {
	c := image.NewRGBA(cv.Bounds())
	copy(c.Pix, cv.Pix)
	return c
}

// A swipe to the left slides page 2 in from the right over 250 ms; the frames in between are put
// together from the two pages, the sidebar and the ground stay still, and the last frame is page 2 as
// drawn plainly.
func TestHomeSlideBetweenTilePages(t *testing.T) {
	e := slideEnv(t, nil)
	page1 := clone(e.cv)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	page2 := plainPage(t, e, 1, nil)
	g := homeLayout(4, 2)
	next := e.h.Draw(e.cv, e.clk.Now())
	if !e.h.slide.running || next != slideStep {
		t.Fatalf("running %v, next %v after a swipe, want a slide", e.h.slide.running, next)
	}
	if e.h.slide.dir != -1 || e.h.slide.clip != image.Rect(306, 0, canvasW, canvasH) {
		t.Fatalf("dir %d clip %v, want -1 and the tile area", e.h.slide.dir, e.h.slide.clip)
	}
	if changedIn(e.h.slide.pics[e.h.slide.from], page1, page1.Bounds()) != 0 {
		t.Fatal("the slide's old page is not the picture shown before")
	}
	if changedIn(e.h.slide.pics[1-e.h.slide.from], page2, page2.Bounds()) != 0 {
		t.Fatal("the slide's new page is not page 2 as drawn")
	}
	frames := 1
	for e.h.slide.running {
		// The sidebar stays, and the frame is neither page.
		if changedIn(e.cv, page1, image.Rect(0, 0, 306, canvasH)) != 0 {
			t.Fatal("sidebar moved")
		}
		// Page 1's lit first tile (T1) moves out to the left, page 2's lit second one (T10) comes in
		// from the right, both by the slide's way so far.
		s := &e.h.slide
		moved := int(math.Round(easeOut(float64(e.clk.Now().Sub(s.start))/float64(slideFor)) * float64(s.clip.Dx())))
		if moved > 0 && moved < s.clip.Dx() && (changedIn(e.cv, page1, g.Area) == 0 || changedIn(e.cv, page2, g.Area) == 0) {
			t.Fatalf("frame %d (moved %d) is a page as drawn", frames, moved)
		}
		y := g.Tiles[0].Min.Y + 30
		lit := func(x int) bool { c := e.cv.RGBAAt(x, y); return c.R > 200 && c.G > 200 }
		if x := g.Tiles[0].Max.X - 5 - moved; x >= 306 && !lit(x) {
			t.Fatalf("frame %d (moved %d): T1 not at x %d", frames, moved, x)
		}
		if moved > 10 && lit(g.Tiles[0].Max.X-5) {
			t.Fatalf("frame %d (moved %d): T1 still in its place", frames, moved)
		}
		if x := g.Tiles[1].Min.X + 5 + s.clip.Dx() - moved; x < canvasW && !lit(x) {
			t.Fatalf("frame %d (moved %d): T10 not at x %d", frames, moved, x)
		}
		e.clk.add(20 * time.Millisecond)
		next = e.h.Draw(e.cv, e.clk.Now())
		frames++
	}
	if frames < 10 || frames > 14 {
		t.Errorf("%d frames in 20 ms steps, want about 12", frames)
	}
	if changedIn(e.cv, page2, page2.Bounds()) != 0 {
		t.Fatal("last frame is not page 2 as drawn")
	}
	if next <= 0 || next > 60*time.Second {
		t.Errorf("next %v after the slide, want the page's own", next)
	}
	// A draw after: page 2 again, plainly.
	e.clk.add(time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.slide.running {
		t.Fatal("slides again without a page change")
	}
}

// A state that changes while sliding is on the last frame: the panel is drawn anew then.
func TestHomeSlideEndsWithNewState(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.h.Draw(e.cv, e.clk.Now())
	e.store.Set("T10", "OFF")
	deadline := time.Now().Add(2 * time.Second)
	for !e.h.pending.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	e.clk.add(100 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	if !e.h.slide.running {
		t.Fatal("a change ended the slide before its time")
	}
	e.clk.add(200 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	p := newHomeEnv(t, switchTiles(20), nil)
	p.store.Set("T1", "ON")
	p.store.Set("T10", "OFF")
	p.clk.t, p.h.page, p.h.lastTouch = e.clk.Now(), 1, e.h.lastTouch
	p.h.Draw(p.cv, p.clk.Now())
	if e.h.slide.running || changedIn(e.cv, p.cv, p.cv.Bounds()) != 0 {
		t.Fatalf("last frame is not page 2 with T10 off: running %v, %d pixels differ, pending %v", e.h.slide.running, changedIn(e.cv, p.cv, p.cv.Bounds()), e.h.pending.Load())
	}
}

// Getting the pages ready takes time (on the Show longer than a frame): the first frame, shown when
// they are, already moves.
func TestHomeSlideFirstFrameMoves(t *testing.T) {
	var slow atomic.Bool
	var e *homeEnv
	e = slideEnv(t, func(m *HomeModel) {
		m.Timers = func() []timer.Timer {
			if slow.Load() {
				e.clk.add(50 * time.Millisecond) // drawing the new page takes 50 ms
			}
			return nil
		}
	})
	page1 := clone(e.cv)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	slow.Store(true)
	e.h.Draw(e.cv, e.clk.Now())
	slow.Store(false)
	if !e.h.slide.running {
		t.Fatal("no slide")
	}
	if changedIn(e.cv, page1, homeLayout(4, 2).Area) == 0 {
		t.Fatal("first frame shows the old page unmoved")
	}
}

// Halfway through, the ground is the ground wherever no page lies, and the page dots stand still,
// the new one filled from halfway on.
func TestHomeSlideKeepsGroundAndDots(t *testing.T) {
	e := slideEnv(t, nil)
	page1 := clone(e.cv)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	page2 := plainPage(t, e, 1, nil)
	e.h.Draw(e.cv, e.clk.Now()) // 16 ms in
	strip := e.h.slide.strip
	if strip.Empty() || changedIn(e.cv, page1, strip) != 0 {
		t.Fatalf("dots %v not the old page's at first", strip)
	}
	e.clk.add(110 * time.Millisecond) // 126 ms in: past halfway
	e.h.Draw(e.cv, e.clk.Now())
	if changedIn(e.cv, page2, strip) != 0 {
		t.Fatal("dots not the new page's after halfway")
	}
	bg := background()
	s := &e.h.slide
	moved := int(math.Round(easeOut(126.0/250) * float64(s.clip.Dx())))
	bad := 0
	for y := 0; y < canvasH; y++ {
		for x := s.clip.Min.X; x < canvasW; x++ {
			if want := wantPixel(bg, page1, page2, page2, s.clip, strip, s.dir, moved, x, y); e.cv.RGBAAt(x, y) != want {
				bad++
			}
		}
	}
	if bad != 0 {
		t.Fatalf("%d pixels not as put together from the pages over the still ground", bad)
	}
}

// The return to page 1 after a minute slides the other way, like a swipe to the right.
func TestHomeSlideBackToPageOne(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.h.endSlide(true)
	e.h.Animate(false)
	e.h.Draw(e.cv, e.clk.Now()) // page 2, plain
	e.h.Animate(true)
	e.clk.add(pageBackAfter)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.page != 0 || !e.h.slide.running || e.h.slide.dir != 1 {
		t.Fatalf("page %d running %v dir %d, want page 1 sliding to the right", e.h.page+1, e.h.slide.running, e.h.slide.dir)
	}
}

// A second swipe while sliding ends the slide at once and slides on from the page it was sliding
// to (not from the frame in between).
func TestHomeSlideSecondSwipe(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	page2 := plainPage(t, e, 1, nil)
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(60 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	if e.h.slide.running || e.h.page != 2 {
		t.Fatalf("running %v page %d after the second swipe, want ended, page 3", e.h.slide.running, e.h.page+1)
	}
	page3 := plainPage(t, e, 2, nil)
	e.h.Draw(e.cv, e.clk.Now())
	s := &e.h.slide
	if !s.running || s.dir != -1 {
		t.Fatal("no slide to page 3")
	}
	if changedIn(s.pics[s.from], page2, page2.Bounds()) != 0 {
		t.Fatal("the second slide does not start from page 2 as drawn")
	}
	if changedIn(s.pics[1-s.from], page3, page3.Bounds()) != 0 {
		t.Fatal("the second slide does not go to page 3 as drawn")
	}
	for s.running {
		e.clk.add(50 * time.Millisecond)
		e.h.Draw(e.cv, e.clk.Now())
	}
	if changedIn(e.cv, page3, page3.Bounds()) != 0 {
		t.Fatal("not page 3 at the end")
	}
}

// A tap while sliding ends the slide at once, hits the tile of the page it was sliding to, and the
// next draw shows that page.
func TestHomeSlideTap(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	page2 := plainPage(t, e, 1, nil)
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(40 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(center(homeLayout(4, 2).Tiles[5]))
	if got := e.sw.wait(t); got != "T14=ON" {
		t.Fatalf("sent %s, want T14=ON (tile 6 on page 2)", got)
	}
	if e.h.slide.running {
		t.Fatal("still sliding after a tap")
	}
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.slide.running {
		t.Fatal("slides again after the tap")
	}
	// Page 2 (the tapped tile shows "…" now: compare the sidebar and the other tiles).
	if changedIn(e.cv, page2, homeLayout(4, 2).Tiles[0]) != 0 || changedIn(e.cv, page2, image.Rect(0, 0, 300, canvasH)) != 0 {
		t.Fatal("not page 2 after the tap")
	}
}

// Covered while sliding (another scene on top, Animate(false)): the next draw is the page it slid
// to, plainly; so is a page change while the screen is dark.
func TestHomeSlideCoveredAndDark(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	page2 := plainPage(t, e, 1, nil)
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(40 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Animate(false)
	e.clk.add(40 * time.Millisecond)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.slide.running || changedIn(e.cv, page2, page2.Bounds()) != 0 {
		t.Fatal("not page 2 at once when covered")
	}
	// Dark: the return to page 1 is not animated.
	e.clk.add(pageBackAfter)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.page != 0 || e.h.slide.running {
		t.Fatalf("page %d running %v in the dark", e.h.page+1, e.h.slide.running)
	}
}

// With a sheet open there is no slide (the page under it does not change by a swipe; a sheet that
// closes with the return to page 1 goes at once).
func TestHomeSlideNotUnderSheet(t *testing.T) {
	e := slideEnv(t, nil)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.h.endSlide(true)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.endSlide(true)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Gesture(Gesture{Kind: GestureHold, At: center(homeLayout(4, 2).Tiles[0])})
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.sheet == nil || e.h.slide.running {
		t.Fatal("no sheet, or sliding")
	}
	e.clk.add(pageBackAfter)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.page != 0 || e.h.sheet != nil || e.h.slide.running {
		t.Fatalf("page %d sheet %v running %v, want page 1 at once", e.h.page+1, e.h.sheet != nil, e.h.slide.running)
	}
}

// The radio view and the calendar page slide as a whole picture: the radio from the left, the
// calendar from the right.
func TestHomeSlideRadioAndCalendar(t *testing.T) {
	r := newFakeRadio(stations("SWR3")...)
	c := newFakeCal(testAgenda())
	mod := func(m *HomeModel) { m.Radio, m.Calendar = r.model(), c.model() }
	e := newHomeEnv(t, switchTiles(10), mod) // two pages
	e.clk.t = calNow(time.Local)
	e.h.Animate(true)
	e.h.Draw(e.cv, e.clk.Now())
	full := image.Rect(0, 0, canvasW, canvasH)
	steps := []struct {
		k    GestureKind
		dir  int
		name string
	}{
		{GestureSwipeRight, 1, "to the radio"},
		{GestureSwipeLeft, -1, "radio to page 1"},
		{GestureSwipeLeft, -1, "page 1 to 2"},
		{GestureSwipeLeft, -1, "page 2 to the calendar"},
		{GestureSwipeRight, 1, "calendar to page 2"},
	}
	for _, st := range steps {
		e.h.Gesture(Gesture{Kind: st.k})
		e.h.Draw(e.cv, e.clk.Now())
		s := &e.h.slide
		wantClip := full
		if st.name == "page 1 to 2" {
			wantClip = image.Rect(306, 0, canvasW, canvasH)
		}
		if !s.running || s.dir != st.dir || s.clip != wantClip {
			t.Fatalf("%s: running %v dir %d clip %v", st.name, s.running, s.dir, s.clip)
		}
		for s.running {
			e.clk.add(25 * time.Millisecond)
			e.h.Draw(e.cv, e.clk.Now())
		}
	}
}

// slidePNGs keeps the start, the middle and the end of a slide from a tile page to the calendar page
// for a look when CALENDAR_PNG names a folder.
func TestHomeSlidePictures(t *testing.T) {
	c := newFakeCal(testAgenda())
	e := newCalEnv(t, 6, c)
	e.h.Animate(true)
	e.h.Draw(e.cv, e.clk.Now())
	writePNG(t, e.cv, "slide-0-start.png")
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(60 * time.Millisecond) // 76 ms in: about two thirds of the way
	e.h.Draw(e.cv, e.clk.Now())
	writePNG(t, e.cv, "slide-1-middle.png")
	for e.h.slide.running {
		e.clk.add(50 * time.Millisecond)
		e.h.Draw(e.cv, e.clk.Now())
	}
	if e.h.cal == nil {
		t.Fatal("calendar not open")
	}
	writePNG(t, e.cv, "slide-2-end.png")
}

// animScene records what Animate said before each draw; it asks to be drawn again after 10 ms.
type animScene struct {
	mu   sync.Mutex
	said []bool
	ok   bool
}

func (s *animScene) Priority() Priority { return Idle }
func (s *animScene) Draw(cv *image.RGBA, _ time.Time) time.Duration {
	s.mu.Lock()
	s.said = append(s.said, s.ok)
	s.mu.Unlock()
	cv.SetRGBA(0, 0, color.RGBA{R: 33, A: 255})
	return 10 * time.Millisecond
}
func (s *animScene) Tap(image.Point) bool { return false }
func (s *animScene) Animate(ok bool)      { s.ok = ok }
func (s *animScene) draws() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]bool(nil), s.said...)
}

// Run lets a scene animate only while it stayed on top on a lit screen: not on its first draw, not
// on the first after another scene covered it, not while the policy says Wake or the light is off.
func TestDisplayAnimateOnlyWhenShownAndLit(t *testing.T) {
	clk := newFakeClock()
	hw := newFakeHW()
	d := New(hw, testCfg, clk.now)
	d.recheck = 2 * time.Millisecond
	var mu sync.Mutex
	light := Light{Level: 100}
	d.SetPolicy(func(time.Time, Priority, time.Duration) Light { mu.Lock(); defer mu.Unlock(); return light })
	s := &animScene{}
	d.SetIdle(s)
	defer startWith(t, d)()
	waitFor(t, "first draw", func() bool { return len(s.draws()) == 1 })
	// next draws one after another, with the light l.
	next := func(l Light) bool {
		mu.Lock()
		light = l
		mu.Unlock()
		n := len(s.draws())
		clk.add(10 * time.Millisecond)
		var got []bool
		waitFor(t, "a draw", func() bool { got = s.draws(); return len(got) > n })
		return got[n]
	}
	lit := Light{Level: 100}
	if !next(lit) {
		t.Error("not ok on a lit screen, on top since")
	}
	if next(Light{Level: 100, Wake: true}) {
		t.Error("ok under Wake")
	}
	if next(Light{Level: 0}) {
		t.Error("ok with the light off")
	}
	if !next(lit) {
		t.Error("not ok when lit again")
	}
	closeBanner := d.Show(&testScene{prio: Banner, mark: 10})
	waitFor(t, "banner", presented(hw, 10))
	n := len(s.draws())
	closeBanner()
	waitFor(t, "back", func() bool { return len(s.draws()) > n })
	if s.draws()[n] {
		t.Error("ok on the first draw after a banner")
	}
	if !next(lit) {
		t.Error("not ok after the first draw back")
	}
	if got := s.draws(); got[0] {
		t.Errorf("ok on the very first draw: %v", got)
	}
}

// BenchmarkSlideFrame puts one frame of a slide together, the whole picture moving (the most work:
// a tile page to the calendar page), halfway.
func BenchmarkSlideFrame(b *testing.B) {
	c := newFakeCal(testAgenda())
	e := newHomeEnv(b, switchTiles(8), func(m *HomeModel) { m.Calendar = c.model() })
	e.store.Set("T1", "ON")
	e.clk.t = calNow(time.Local)
	e.h.Draw(e.cv, e.clk.Now())
	tiles := clone(e.cv)
	e.h.Gesture(Gesture{Kind: GestureSwipeLeft})
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.cal == nil {
		b.Fatal("calendar not open")
	}
	cal := clone(e.cv)
	bg := backgroundPix(e.cv.Bounds().Size())
	clip := e.cv.Bounds()
	var os, ns spans
	os.find(tiles, bg, clip, image.Rectangle{})
	ns.find(cal, bg, clip, image.Rectangle{})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		composeSlide(e.cv, bg, &os, &ns, cal, clip, image.Rectangle{}, cal, -1, clip.Dx()/2)
	}
}

// BenchmarkSlideStart is what a slide costs once, besides drawing the new page: copying both pages
// and finding where they differ from the ground.
func BenchmarkSlideStart(b *testing.B) {
	e := newHomeEnv(b, switchTiles(16), nil)
	e.h.Draw(e.cv, e.clk.Now())
	pic := clone(e.cv)
	bg := backgroundPix(e.cv.Bounds().Size())
	var sp [2]spans
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := range sp {
			copyPic(pic, e.cv)
			sp[k].find(pic, bg, pic.Bounds(), image.Rectangle{})
		}
	}
}
