package display

import (
	"image"
	"log/slog"
	"math"
	"time"
	"unsafe"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// The page slide: when the panel turns to another page (a swipe, the return to page 1 after a minute,
// the radio view or the calendar page opening or closing), the old page slides out and the new one in,
// in the direction of the swipe, over slideFor with an ease-out. The glass ground stays still; so do
// the page dots, which switch halfway. Between two tile pages only the tile area moves (the sidebar is
// the same on both); to and from the radio view and the calendar page the whole picture does.
//
// Each page is drawn once per slide: the old one is what the canvas holds, the new one is drawn as
// always. The frames in between are put together from these two pictures, row by row: a pixel of
// a page that differs from the ground is laid over the ground where it has moved to, as the
// difference it made there (so a frosted tile keeps its frosting over the brighter or darker ground
// it passes). The last frame is the new page as drawn, or drawn anew when something changed meanwhile.
// A gesture ends a slide at once (a tap then hits the page it was sliding to), and so does another
// scene coming on top (Animator); the screen dark or at night, nothing slides. The time a slide takes
// stays the same on a slow device, with fewer frames; it is left out when drawing the new page alone
// took longer than slideSkip. Each slide is logged once, with its frames and how long they took.
const (
	slideFor  = 250 * time.Millisecond // how long a slide takes
	slideStep = 16 * time.Millisecond  // asked between two frames; the frames come as fast as they are made
	// slideSkip: a new page that took longer to draw is shown at once, without a slide: the screen
	// already lagged behind the finger that long.
	slideSkip = 150 * time.Millisecond
)

// easeOut is the cubic ease-out of p (0 to 1): fast at first, soft at the end.
func easeOut(p float64) float64 {
	p = min(max(p, 0), 1)
	q := 1 - p
	return 1 - q*q*q
}

// The kinds of page the panel shows, in the order the swipes go through them.
const (
	pageRadio = iota
	pageTiles
	pageCal
)

// shownPage is what one picture of the panel showed, as far as sliding goes.
type shownPage struct {
	valid   bool
	kind    int
	page    int             // the tile page, for pageTiles
	covered bool            // a sheet was open (the detail sheet, the settings, the radio's hold sheet)
	toast   bool            // a toast was up (on the radio view and the calendar page it covers the dots)
	dots    image.Rectangle // around the page dots, empty without
}

// order is where the page stands among the panel's pages, left to right.
func (s shownPage) order() int {
	switch s.kind {
	case pageRadio:
		return -1
	case pageCal:
		return math.MaxInt
	}
	return s.page
}

// slidesTo says whether going from s to t slides: another page, both pictures without a sheet.
func (s shownPage) slidesTo(t shownPage) bool {
	return s.valid && t.valid && !s.covered && !t.covered && (s.kind != t.kind || s.page != t.page)
}

// shownNow is what the panel shows now. Draw only.
func (h *home) shownNow() shownPage {
	s := shownPage{valid: true, kind: pageTiles, page: h.page, toast: h.toast != "",
		covered: h.sheet != nil || h.settings != nil}
	switch {
	case h.radio != nil:
		s.kind, s.page, s.covered = pageRadio, 0, h.radio.hold != nil
	case h.cal != nil:
		s.kind, s.page = pageCal, 0
	}
	n, _ := h.dots()
	for _, d := range pageDots(n) {
		s.dots = s.dots.Union(d)
	}
	if !s.dots.Empty() {
		s.dots = s.dots.Inset(-1) // the dots' soft edges
	}
	return s
}

// slide is the page slide's state and its buffers, kept from one slide to the next. Draw only.
type slide struct {
	running bool
	pics    [2]*image.RGBA // the two pages as drawn
	spans   [2]spans       // where each differs from the ground
	from    int            // index of the old page in pics, the new one is 1-from
	// last is the index in pics of the last full picture when the canvas holds a frame of a slide that
	// was ended early; -1 when the canvas holds the last full picture itself.
	last  int
	dir   int             // -1: the pages move to the left (a swipe to the left), 1: to the right
	clip  image.Rectangle // what moves
	strip image.Rectangle // stays still: the page dots, from the old page and halfway from the new
	start time.Time       // when the slide began, in Draw's time
	after time.Time       // when the new page wants to be drawn again by itself

	// For the log: real time.
	began, first time.Time
	drawn, prep  time.Duration // drawing the new page; that and getting both pages ready
	frames       int
}

// Animate implements Animator.
func (h *home) Animate(ok bool) { h.animOK = ok }

// startSlide draws the new page and starts sliding to it from the one the canvas shows. Draw only.
//
// Where the old page differs from the ground is worked out on another core while the new page is
// drawn; the new page's afterwards.
func (h *home) startSlide(cv *image.RGBA, now time.Time, from, to shownPage) time.Duration {
	s := &h.slide
	began, t0 := time.Now(), h.now()
	b := cv.Bounds()
	for i, p := range s.pics {
		if p == nil || p.Bounds() != b {
			s.pics[i] = image.NewRGBA(b)
		}
	}
	old := s.last
	if old < 0 {
		old = 0
		copyPic(s.pics[old], cv)
	}
	s.from, s.last = old, -1
	s.dir = 1
	if to.order() > from.order() {
		s.dir = -1
	}
	s.clip = b
	if from.kind == pageTiles && to.kind == pageTiles {
		s.clip.Min.X = sidebarRight + homeGap/2
	}
	s.strip = image.Rectangle{}
	if !from.dots.Empty() && !to.dots.Empty() && !from.toast && !to.toast {
		s.strip = from.dots.Union(to.dots).Intersect(s.clip)
	}
	bg := backgroundPix(b.Size())
	found, oldOK := make(chan struct{}), false
	safego.Go("page slide", func() { // only the old page's picture and spans, untouched here until found
		defer close(found)
		s.spans[old].find(s.pics[old], bg, s.clip, s.strip)
		oldOK = true
	})
	next := h.paint(cv, now)
	drawn := h.now().Sub(t0)
	copyPic(s.pics[1-old], cv)
	s.spans[1-old].find(s.pics[1-old], bg, s.clip, s.strip)
	<-found
	if drawn > slideSkip || !oldOK {
		slog.Info("display: page slide skipped", "draw_ms", ms(drawn))
		return next
	}
	prep := h.now().Sub(t0)
	s.running = true
	s.start = now.Add(prep - slideStep) // the first frame already moves
	s.after = now.Add(next)
	s.began, s.first, s.drawn, s.prep, s.frames = began, time.Now(), drawn, prep, 0
	return h.slideFrame(cv, now.Add(prep)) // the time it is now, the pages ready
}

// slideFrame draws the slide's frame for now, the new page as drawn once it is over. Draw only.
func (h *home) slideFrame(cv *image.RGBA, now time.Time) time.Duration {
	s := &h.slide
	s.frames++
	t := now.Sub(s.start)
	if t >= slideFor {
		copyPic(cv, s.pics[1-s.from])
		s.running = false
		s.log(false)
		return max(s.after.Sub(now), time.Millisecond)
	}
	moved := int(math.Round(easeOut(float64(t)/float64(slideFor)) * float64(s.clip.Dx())))
	static := s.pics[s.from]
	if 2*t >= slideFor {
		static = s.pics[1-s.from]
	}
	composeSlide(cv, backgroundPix(cv.Bounds().Size()), &s.spans[s.from], &s.spans[1-s.from], s.pics[1-s.from],
		s.clip, s.strip, static, s.dir, moved)
	return slideStep
}

// endSlide ends a running slide (cut: at once, by a gesture or because the panel was covered): the
// next Draw draws the page it was sliding to. Display.Run only.
func (h *home) endSlide(cut bool) {
	s := &h.slide
	if !s.running {
		return
	}
	s.running = false
	s.last = 1 - s.from // the canvas holds a frame in between
	s.log(cut)
}

// log logs the slide once, when it is over or cut short (Info: frames per second on the device).
func (s *slide) log(cut bool) {
	end := time.Now()
	mean := 0.0
	if s.frames > 0 {
		mean = ms(end.Sub(s.first)) / float64(s.frames)
	}
	slog.Info("display: page slide", "frames", s.frames, "ms", ms(end.Sub(s.began)),
		"draw_ms", ms(s.drawn), "prep_ms", ms(s.prep), "mean_ms", math.Round(mean*10)/10, "cut", cut)
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// copyPic copies src onto dst, both of the same bounds.
func copyPic(dst, src *image.RGBA) {
	b := dst.Bounds()
	if dst.Stride == src.Stride && dst.Stride == 4*b.Dx() {
		copy(dst.Pix, src.Pix)
		return
	}
	row := 4 * b.Dx()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		i, j := dst.PixOffset(b.Min.X, y), src.PixOffset(b.Min.X, y)
		copy(dst.Pix[i:i+row], src.Pix[j:j+row])
	}
}

// spans are, row by row, the runs of a picture's pixels inside a clip that differ from the ground,
// with those differences: row y (from the picture's top) has the runs xs[at[y]:at[y+1]], as start, end
// pairs in x, and their pixels' differences begin at up[px[y]] and down[px[y]], run after run. A
// difference is a pixel as four byte lanes: up what the page adds to the ground there, down what it
// takes away (in each channel one of them is 0).
type spans struct {
	at, xs, px []int32
	up, down   []uint32
}

// find works out p's spans inside clip, leaving out still (the page dots, which do not move). bg is
// the ground (Stride 4*width). Both are opaque, so only colour channels differ.
func (sp *spans) find(p *image.RGBA, bg []byte, clip, still image.Rectangle) {
	b := p.Bounds()
	clip = clip.Intersect(b)
	if need := clip.Dx() * clip.Dy(); cap(sp.up) < need {
		sp.up, sp.down = make([]uint32, need), make([]uint32, need)
	}
	sp.up, sp.down = sp.up[:cap(sp.up)], sp.down[:cap(sp.down)]
	sp.at, sp.xs, sp.px = sp.at[:0], sp.xs[:0], sp.px[:0]
	bgStride := 4 * b.Dx()
	n := 0 // pixels in runs so far
	for y := b.Min.Y; y < b.Max.Y; y++ {
		sp.at = append(sp.at, int32(len(sp.xs)))
		sp.px = append(sp.px, int32(n))
		if y < clip.Min.Y || y >= clip.Max.Y {
			continue
		}
		row := words(p.Pix[p.PixOffset(clip.Min.X, y):p.PixOffset(clip.Max.X, y)])
		ground := words(bg[(y-b.Min.Y)*bgStride+4*(clip.Min.X-b.Min.X):])[:len(row)]
		if s := still.Intersect(clip); y >= s.Min.Y && y < s.Max.Y && !s.Empty() {
			n = sp.scan(row, ground, 0, s.Min.X-clip.Min.X, clip.Min.X, n)
			n = sp.scan(row, ground, s.Max.X-clip.Min.X, len(row), clip.Min.X, n)
		} else {
			n = sp.scan(row, ground, 0, len(row), clip.Min.X, n)
		}
	}
	sp.at = append(sp.at, int32(len(sp.xs)))
	sp.px = append(sp.px, int32(n))
	sp.up, sp.down = sp.up[:n], sp.down[:n]
}

// scan adds the runs of row[from:to] that differ from ground (x of row[0] is x0), their differences
// from up[n] and down[n] on, and returns n past them.
func (sp *spans) scan(row, ground []uint32, from, to, x0, n int) int {
	row, ground = row[:to], ground[:to]
	up, down := sp.up[n:], sp.down[n:]
	k := 0
	for i := from; i < to; {
		for i < to && row[i] == ground[i] {
			i++
		}
		if i == to {
			break
		}
		start := i
		for ; i < to; i++ {
			f, u := row[i], ground[i]
			if f == u {
				break
			}
			a := subSat(f, u)
			up[k], down[k] = a, u+a-f // per lane u+a is max(f, u): no lane carries or borrows
			k++
		}
		sp.xs = append(sp.xs, int32(x0+start), int32(x0+i))
	}
	return n + k
}

// composeSlide puts one frame of a slide together in dst: outside clip the new page; inside the
// ground, with the old page moved by dir*moved and the new one following it at a distance of the
// clip's width (each pixel of a page that differs from the ground laid over it as that difference);
// still (inside clip) from static. dst, the pictures and bg (the ground, Stride 4*width) have the same
// bounds; oldSp and newSp are the pictures' spans for clip and still.
func composeSlide(dst *image.RGBA, bg []byte, oldSp, newSp *spans, nw *image.RGBA,
	clip, still image.Rectangle, static *image.RGBA, dir, moved int) {
	b := dst.Bounds()
	bgStride := 4 * b.Dx()
	oldOff := dir * moved
	newOff := dir * (moved - clip.Dx())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if y < clip.Min.Y || y >= clip.Max.Y {
			copyRow(dst, nw, b.Min.X, b.Max.X, y)
			continue
		}
		copyRow(dst, nw, b.Min.X, clip.Min.X, y)
		copyRow(dst, nw, clip.Max.X, b.Max.X, y)
		ground := words(bg[(y-b.Min.Y)*bgStride:][:bgStride])
		d := words(dst.Pix[dst.PixOffset(b.Min.X, y):][:bgStride])
		r := y - b.Min.Y
		// Where each page lands in the clip: the old one on the side it moves to, the new one on the
		// other; each fills its part, the ground between its runs.
		split := clip.Max.X - moved // dir -1: old left of split, new right of it
		if dir > 0 {
			split = clip.Min.X + moved // new left, old right
			newSp.lay(d, ground, r, newOff, clip.Min.X, split, b.Min.X)
			oldSp.lay(d, ground, r, oldOff, split, clip.Max.X, b.Min.X)
		} else {
			oldSp.lay(d, ground, r, oldOff, clip.Min.X, split, b.Min.X)
			newSp.lay(d, ground, r, newOff, split, clip.Max.X, b.Min.X)
		}
		if y >= still.Min.Y && y < still.Max.Y {
			copyRow(dst, static, still.Min.X, still.Max.X, y)
		}
	}
}

// copyRow copies x0 to x1 of row y from src to dst.
func copyRow(dst, src *image.RGBA, x0, x1, y int) {
	if x1 <= x0 {
		return
	}
	i, j := dst.PixOffset(x0, y), src.PixOffset(x0, y)
	n := 4 * (x1 - x0)
	copy(dst.Pix[i:i+n], src.Pix[j:j+n])
}

// lay fills lo-hi of the row d (x from minX) with row r of the page moved by off: the ground (the
// row ground) with, where the page's runs land, the differences they make laid over it.
func (sp *spans) lay(d, ground []uint32, r, off, lo, hi, minX int) {
	if hi <= lo {
		return
	}
	xs := sp.xs[sp.at[r]:sp.at[r+1]]
	k0 := int(sp.px[r]) // the first pixel of the run in up and down
	at := lo            // filled up to here
	for k := 0; k+1 < len(xs); k += 2 {
		s0, s1 := int(xs[k]), int(xs[k+1])
		x0, x1 := max(s0+off, lo), min(s1+off, hi) // where the run lands, cut to lo-hi
		if x1 > x0 {
			copy(d[at-minX:x0-minX], ground[at-minX:x0-minX])
			i := k0 + x0 - off - s0
			n := x1 - x0
			layRun(d[x0-minX:][:n], ground[x0-minX:][:n], sp.up[i:i+n], sp.down[i:i+n])
			at = x1
		}
		k0 += s1 - s0
	}
	copy(d[at-minX:hi-minX], ground[at-minX:hi-minX])
}

// layRun lays differences over the ground: d = ground + up - down in each byte lane, held to 0-255.
func layRun(d, ground, up, down []uint32) {
	ground, up, down = ground[:len(d)], up[:len(d)], down[:len(d)]
	for i, g := range ground {
		if dn := down[i]; dn != 0 {
			d[i] = subSat(addSat(g, up[i]), dn)
		} else if u := up[i]; (g&^alphaLane|u)&hi1 == 0 {
			d[i] = g + u // no lane can pass 255: the most of a page (frosted glass on the dark ground)
		} else {
			d[i] = addSat(g, u)
		}
	}
}

// Four bytes at once (SWAR): lo7 has the low seven bits of each byte lane, hi the top one.
const (
	lo7 = 0x7f7f7f7f
	hi1 = 0x80808080
)

// alphaLane is the alpha byte's lane in a pixel's word (the top one on little-endian machines).
var alphaLane = words([]byte{0, 0, 0, 0xff})[0]

// addSat adds the byte lanes of a and b, each held to 255.
func addSat(a, b uint32) uint32 {
	s := (a & lo7) + (b & lo7) // no lane carries into the next
	s ^= (a ^ b) & hi1         // each lane's top bit
	c := ((a & b) | ((a | b) &^ s)) & hi1
	return s | (c>>7)*0xff
}

// subSat subtracts the byte lanes of b from a's, each held to 0.
func subSat(a, b uint32) uint32 {
	d := (a | hi1) - (b & lo7) // no lane borrows from the next
	d ^= (a ^ ^b) & hi1        // each lane's top bit
	borrow := ((^a & b) | (^(a ^ b) & d)) & hi1
	return d &^ ((borrow >> 7) * 0xff)
}

// words is b (whole pixels, 4-byte aligned as image.RGBA's are) as 32-bit words, one per pixel.
func words(b []byte) []uint32 {
	if len(b) < 4 {
		return nil
	}
	return unsafe.Slice((*uint32)(unsafe.Pointer(&b[0])), len(b)/4)
}
