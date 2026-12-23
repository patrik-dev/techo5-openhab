package display

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"
)

// The dark-glass look (docs/mockups/bedienfeld-apple.html, "Dunkel, Glas"): soft colored light on a
// near-black ground, and frosted white surfaces over it.
var (
	BaseColor = color.RGBA{R: 0x15, G: 0x17, B: 0x1c, A: 255} // the ground

	GlassColor      = color.NRGBA{R: 255, G: 255, B: 255, A: 33}  // a tile, a sheet
	IconCircleColor = color.NRGBA{R: 255, G: 255, B: 255, A: 46}  // the circle behind a tile's icon
	PillColor       = color.NRGBA{R: 255, G: 255, B: 255, A: 38}  // a pill (timer, music, power)
	GlassOnColor    = color.NRGBA{R: 255, G: 255, B: 255, A: 235} // a tile that is on
	OnTextColor     = color.NRGBA{R: 0x11, G: 0x11, B: 0x11, A: 255}
	OnIconColor     = color.NRGBA{R: 0xff, G: 0xcc, B: 0x00, A: 255} // the icon circle of a tile that is on
	TextColor       = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	SubTextColor    = color.NRGBA{R: 255, G: 255, B: 255, A: 166} // secondary text (states, dates)
)

// blob is one soft patch of light: CSS's radial-gradient(circle at X% Y%, c 0, transparent R%), whose
// radius is R% of the distance from its center to the farthest corner.
type blob struct {
	c          color.RGBA
	x, y, size float64 // center as a fraction of width and height; size as a fraction of the ray
}

// blobs are listed bottom first (CSS lists them top first).
var blobs = []blob{
	{color.RGBA{R: 0x2c, G: 0x6a, B: 0x66, A: 255}, 0.60, 0.10, 0.50},
	{color.RGBA{R: 0x6a, G: 0x4a, B: 0x6e, A: 255}, 0.85, 0.80, 0.55},
	{color.RGBA{R: 0x3b, G: 0x5a, B: 0x7a, A: 255}, 0.15, 0.20, 0.55},
}

var backgrounds struct {
	sync.Mutex
	m map[image.Point][]byte // size → pixels, Stride = 4*width
}

// Background paints the glass ground over the whole canvas. It is worked out once per canvas size;
// after that it is a copy.
func Background(cv *image.RGBA) {
	b := cv.Bounds()
	size := b.Size()
	pix := backgroundPix(size)
	row := size.X * 4
	for y := 0; y < size.Y; y++ {
		i := cv.PixOffset(b.Min.X, b.Min.Y+y)
		copy(cv.Pix[i:i+row], pix[y*row:(y+1)*row])
	}
}

// backgroundPix is the glass ground of a canvas of size, row after row (Stride = 4*width), worked out
// once per size. It must not be written to.
func backgroundPix(size image.Point) []byte {
	backgrounds.Lock()
	defer backgrounds.Unlock()
	pix, ok := backgrounds.m[size]
	if !ok {
		pix = makeBackground(size.X, size.Y)
		if backgrounds.m == nil {
			backgrounds.m = make(map[image.Point][]byte)
		}
		backgrounds.m[size] = pix
	}
	return pix
}

func makeBackground(w, h int) []byte {
	pix := make([]byte, w*h*4)
	type lit struct {
		cx, cy, radius float64
		r, g, b        float64
	}
	var ls []lit
	for _, bl := range blobs {
		cx, cy := bl.x*float64(w), bl.y*float64(h)
		far := math.Hypot(math.Max(cx, float64(w)-cx), math.Max(cy, float64(h)-cy))
		ls = append(ls, lit{cx, cy, bl.size * far, float64(bl.c.R), float64(bl.c.G), float64(bl.c.B)})
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := float64(BaseColor.R), float64(BaseColor.G), float64(BaseColor.B)
			for _, l := range ls {
				d := math.Hypot(float64(x)+0.5-l.cx, float64(y)+0.5-l.cy)
				a := 1 - d/l.radius
				if a <= 0 {
					continue
				}
				r, g, b = r+(l.r-r)*a, g+(l.g-g)*a, b+(l.b-b)*a
			}
			i := (y*w + x) * 4
			pix[i], pix[i+1], pix[i+2], pix[i+3] = uint8(r+0.5), uint8(g+0.5), uint8(b+0.5), 255
		}
	}
	return pix
}

var corners struct {
	sync.Mutex
	m map[int]*[4]*image.Alpha // radius → top-left, top-right, bottom-left, bottom-right
}

// cornerMasks is the smoothed coverage of the four radius×radius corners of a rounded rectangle,
// made once per radius (only a handful of radii are ever used).
func cornerMasks(radius int) *[4]*image.Alpha {
	corners.Lock()
	defer corners.Unlock()
	if c, ok := corners.m[radius]; ok {
		return c
	}
	var c [4]*image.Alpha
	for i := range c {
		c[i] = image.NewAlpha(image.Rect(0, 0, radius, radius))
	}
	rf := float64(radius)
	for y := 0; y < radius; y++ {
		for x := 0; x < radius; x++ {
			// Distance from the pixel's center to the corner circle's center.
			d := math.Hypot(rf-(float64(x)+0.5), rf-(float64(y)+0.5))
			a := uint8(math.Max(0, math.Min(1, rf-d+0.5))*255 + 0.5)
			fx, fy := radius-1-x, radius-1-y
			c[0].Pix[y*radius+x] = a
			c[1].Pix[y*radius+fx] = a
			c[2].Pix[fy*radius+x] = a
			c[3].Pix[fy*radius+fx] = a
		}
	}
	if corners.m == nil {
		corners.m = make(map[int]*[4]*image.Alpha)
	}
	corners.m[radius] = &c
	return &c
}

// FillRound lays c over r with rounded, smoothed corners of radius (at most half the shorter side).
// The inside is filled directly; only the corners use cached masks.
func FillRound(cv *image.RGBA, r image.Rectangle, radius int, c color.NRGBA) {
	if r.Empty() {
		return
	}
	radius = max(0, min(radius, r.Dx()/2, r.Dy()/2))
	src := image.NewUniform(c)
	t := overTable(c)
	fill := func(q image.Rectangle) { fillOver(cv, q, t) }
	if radius == 0 {
		fill(r)
		return
	}
	// Middle band full width, then the strips between the corners above and below it.
	fill(image.Rect(r.Min.X, r.Min.Y+radius, r.Max.X, r.Max.Y-radius))
	fill(image.Rect(r.Min.X+radius, r.Min.Y, r.Max.X-radius, r.Min.Y+radius))
	fill(image.Rect(r.Min.X+radius, r.Max.Y-radius, r.Max.X-radius, r.Max.Y))
	m := cornerMasks(radius)
	at := [4]image.Point{
		{r.Min.X, r.Min.Y}, {r.Max.X - radius, r.Min.Y},
		{r.Min.X, r.Max.Y - radius}, {r.Max.X - radius, r.Max.Y - radius},
	}
	for i, p := range at {
		q := image.Rectangle{Min: p, Max: p.Add(image.Pt(radius, radius))}
		draw.DrawMask(cv, q, src, image.Point{}, m[i], image.Point{}, draw.Over)
	}
}

// overLUT is, for one color laid over the canvas (draw.Over), what each byte value of the canvas
// becomes, one table per channel (R, G, B, A).
type overLUT [4][256]uint8

// overTables caches the tables of the colors drawn so far (a handful of constants); past
// maxOverTables colors a table is made for the call only.
var overTables = struct {
	sync.Mutex
	m map[color.NRGBA]*overLUT
}{m: map[color.NRGBA]*overLUT{}}

const maxOverTables = 64

// overTable returns c's table, worked out with the standard library's arithmetic for a uniform
// color over an RGBA canvas (image/draw drawFillOver, or drawFillSrc for an opaque one, which comes
// to the same bytes), so a fill with it gives the same bytes as draw.Draw.
func overTable(c color.NRGBA) *overLUT {
	overTables.Lock()
	defer overTables.Unlock()
	if t, ok := overTables.m[c]; ok {
		return t
	}
	const m = 1<<16 - 1
	sr, sg, sb, sa := c.RGBA()
	a := (m - sa) * 0x101
	s := [4]uint32{sr, sg, sb, sa}
	t := new(overLUT)
	for ch := range t {
		for v := range 256 {
			t[ch][v] = uint8((uint32(v)*a/m + s[ch]) >> 8)
		}
	}
	if len(overTables.m) < maxOverTables {
		overTables.m[c] = t
	}
	return t
}

// fillOver lays the color of t over q (clipped to the canvas). The same bytes as draw.Draw with a
// uniform color and draw.Over, but a table lookup per byte instead of the standard library's
// division per byte: on the device's cores the tile surfaces took about 19 ms of a 26 ms panel
// draw that way (Plan 4, Task 7).
func fillOver(cv *image.RGBA, q image.Rectangle, t *overLUT) {
	q = q.Intersect(cv.Rect)
	if q.Empty() {
		return
	}
	n := q.Dx() * 4
	for y := q.Min.Y; y < q.Max.Y; y++ {
		i := cv.PixOffset(q.Min.X, y)
		row := cv.Pix[i : i+n : i+n]
		for len(row) >= 4 {
			p := row[:4:4]
			p[0], p[1], p[2], p[3] = t[0][p[0]], t[1][p[1]], t[2][p[2]], t[3][p[3]]
			row = row[4:]
		}
	}
}

// surfaces caches rounded surfaces already laid over the background: such a surface (a tile) is
// the same bytes at every draw, so it is copied instead of blended again. A few dozen at most (the
// tiles of a page, off and on); past maxSurfaces a surface is blended in place, as FillRound does.
var surfaces = struct {
	sync.Mutex
	m map[surfaceKey][]byte
}{m: map[surfaceKey][]byte{}}

type surfaceKey struct {
	canvas, r image.Rectangle
	radius    int
	c         color.NRGBA
}

const maxSurfaces = 48

// FillRoundOnBackground is FillRound for an area of cv that shows nothing but the background yet
// (Background, nothing drawn there since): the same bytes, copied from a cache after the first time.
func FillRoundOnBackground(cv *image.RGBA, r image.Rectangle, radius int, c color.NRGBA) {
	in := r.Intersect(cv.Rect) // FillRound rounds r itself, also where it reaches past the canvas
	if in.Empty() {
		return
	}
	k := surfaceKey{canvas: cv.Rect, r: r, radius: radius, c: c}
	surfaces.Lock()
	pix, ok := surfaces.m[k]
	surfaces.Unlock()
	n := in.Dx() * 4
	if !ok {
		surfaces.Lock()
		full := len(surfaces.m) >= maxSurfaces
		surfaces.Unlock()
		if full {
			// Not kept anyway: blending in place is cheaper than a whole background copy.
			FillRound(cv, r, radius, c)
			return
		}
		tmp := image.NewRGBA(cv.Rect)
		Background(tmp)
		FillRound(tmp, r, radius, c)
		pix = make([]byte, 0, n*in.Dy())
		for y := in.Min.Y; y < in.Max.Y; y++ {
			i := tmp.PixOffset(in.Min.X, y)
			pix = append(pix, tmp.Pix[i:i+n]...)
		}
		surfaces.Lock()
		if len(surfaces.m) < maxSurfaces {
			surfaces.m[k] = pix
		}
		surfaces.Unlock()
	}
	for y := in.Min.Y; y < in.Max.Y; y++ {
		i := cv.PixOffset(in.Min.X, y)
		j := (y - in.Min.Y) * n
		copy(cv.Pix[i:i+n], pix[j:j+n])
	}
}

// Glass is a frosted surface (a tile that is off, a sheet).
func Glass(cv *image.RGBA, r image.Rectangle, radius int) { FillRound(cv, r, radius, GlassColor) }

// GlassOn is the bright surface of a tile that is on; text on it is OnTextColor.
func GlassOn(cv *image.RGBA, r image.Rectangle, radius int) { FillRound(cv, r, radius, GlassOnColor) }

// Pill is a rounded strip with an icon at the left (none when icon is "" or unknown) and text after
// it, cut with an ellipsis to fit.
func Pill(cv *image.RGBA, r image.Rectangle, icon, text string, f font.Face) {
	pillIn(cv, r, icon, text, f, PillColor, TextColor)
}

// pillIn is Pill in other colors.
func pillIn(cv *image.RGBA, r image.Rectangle, icon, text string, f font.Face, bg, fg color.NRGBA) {
	h := r.Dy()
	FillRound(cv, r, h/2, bg)
	pad := h / 2
	x := r.Min.X + pad
	if icon != "" && Icon(cv, icon, image.Pt(r.Min.X+h/2+h/8, r.Min.Y+h/2), float64(h)*0.55, fg) {
		x = r.Min.X + h + h/8
	}
	m := f.Metrics()
	baseline := r.Min.Y + (h-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
	DrawText(cv, f, fg, Ellipsize(f, text, r.Max.X-pad-x), x, baseline)
}

var icons struct {
	sync.Mutex
	parsed *opentype.Font
	failed bool
	faces  map[float64]font.Face
}

// iconFace is the icon font at size pixels, or nil when the font cannot be read.
func iconFace(size float64) font.Face {
	icons.Lock()
	defer icons.Unlock()
	if icons.failed {
		return nil
	}
	if icons.parsed == nil {
		f, err := opentype.Parse(mdi.Font)
		if err != nil {
			icons.failed = true
			return nil
		}
		icons.parsed = f
		icons.faces = make(map[float64]font.Face)
	}
	if f, ok := icons.faces[size]; ok {
		return f
	}
	f, err := opentype.NewFace(icons.parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil
	}
	icons.faces[size] = f
	return f
}

// Icon draws the Material Design icon name ("lightbulb", "mdi:lightbulb") size pixels tall, centered
// on center, in c. false: there is no such icon (nothing drawn).
func Icon(cv *image.RGBA, name string, center image.Point, size float64, c color.Color) bool {
	r, ok := mdi.Rune(name)
	if !ok {
		return false
	}
	f := iconFace(size)
	if f == nil {
		return false
	}
	// The icons sit on an em square: center the em box, not the ink, so icons line up alike.
	adv, ok := f.GlyphAdvance(r)
	if !ok {
		return false
	}
	m := f.Metrics()
	emH := m.Ascent + m.Descent
	dot := fixed.Point26_6{
		X: fixed.I(center.X) - adv/2,
		Y: fixed.I(center.Y) - emH/2 + m.Ascent,
	}
	dr, mask, mp, _, ok := f.Glyph(dot, r)
	if !ok {
		return false
	}
	draw.DrawMask(cv, dr, image.NewUniform(c), image.Point{}, mask, mp, draw.Over)
	return true
}

type faceKey struct {
	bold bool
	size float64
}

var faces struct {
	sync.Mutex
	m map[faceKey]font.Face
}

// Face is the panel's typeface (Inter) at size pixels, made once per weight and size and shared.
// A face is NOT safe for use from two goroutines at once: only code that draws from Display.Run
// (scenes' Draw) may use Face. Code that draws on another goroutine (the camera's own drawing, tests
// drawing a scene by hand meanwhile) makes its own with NewFace.
func Face(bold bool, size float64) font.Face {
	k := faceKey{bold, size}
	faces.Lock()
	defer faces.Unlock()
	if f, ok := faces.m[k]; ok {
		return f
	}
	f := NewFace(bold, size)
	if faces.m == nil {
		faces.m = make(map[faceKey]font.Face)
	}
	faces.m[k] = f
	return f
}

// DrawText draws s in c with its baseline starting at (x, baseline).
func DrawText(cv *image.RGBA, f font.Face, c color.Color, s string, x, baseline int) {
	fonts.DrawString(cv, image.NewUniform(c), f, fixed.P(x, baseline), s)
}

// ellipsisRune marks text cut by Ellipsize.
const ellipsisRune = "…"

// Ellipsize is s if it fits in width pixels in f, otherwise as many of its first characters as fit
// with "…" after them ("" when not even that fits).
func Ellipsize(f font.Face, s string, width int) string {
	if fonts.MeasureString(f, s).Ceil() <= width {
		return s
	}
	fits := func(n int) bool { return fonts.MeasureString(f, cutRunes(s, n)+ellipsisRune).Ceil() <= width }
	if !fits(0) {
		return ""
	}
	lo, hi := 0, utf8.RuneCountInString(s) // fits(lo); the answer is below hi
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return cutRunes(s, lo) + ellipsisRune
}

// cutRunes is the first n runes of s, without a trailing space or joiner.
func cutRunes(s string, n int) string {
	i := len(s)
	for j := range s {
		if n == 0 {
			i = j
			break
		}
		n--
	}
	out := s[:i]
	for len(out) > 0 {
		r, sz := utf8.DecodeLastRuneInString(out)
		if r != ' ' && r != 0x200D {
			break
		}
		out = out[:len(out)-sz]
	}
	return out
}
