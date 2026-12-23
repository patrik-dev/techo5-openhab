package display

import (
	"image"
	"image/color"
	"image/draw"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// The detail sheet: a long press on a tile (a tap on a dimmer or beside a rollershutter's zones) opens a glass sheet over the panel with the tile's name,
// its value large and the buttons for it (panel.SheetRows). It is a state of the control panel, not a
// scene of its own: it has no priority, and what covers the panel covers it.
const (
	sheetIdleAfter = 20 * time.Second // without a touch the sheet closes
	sheetRadius    = 28
	sheetPad       = 24
	sheetTitleSize = 32
	sheetValueSize = 64
	sheetTitleBase = 84  // baseline of the title
	sheetValueBase = 154 // baseline of the value
	sheetRowsTop   = 176
	buttonW        = 120
	buttonH        = 64
	buttonGap      = 12
	buttonRadius   = 18
	buttonTextSize = 24
	closeIconSize  = 28
)

var (
	sheetRect  = image.Rect(160, 40, 800, 440)
	sheetClose = image.Rect(728, 56, 784, 112)
	// sheetToast is where a refusal or failure is told: the strip under the last row of buttons.
	sheetToast = image.Rect(sheetRect.Min.X+sheetPad, 396, sheetRect.Max.X-sheetPad, 436)

	sheetShade  = color.NRGBA{A: 150}                            // over the panel behind the sheet
	sheetGround = color.NRGBA{R: 0x15, G: 0x17, B: 0x1c, A: 255} // under the glass, so the tiles do not show through; must stay opaque (drawSheetBase)
	buttonColor = color.NRGBA{R: 255, G: 255, B: 255, A: 46}
)

// sheetState is the open sheet: the tile it is for, and the labels of the buttons as last drawn (a
// tap acts only on a button that is still the one the person saw).
type sheetState struct {
	tile  panel.Tile
	drawn []string
}

// sheetButton is a button placed on the sheet.
type sheetButton struct {
	panel.Button
	r image.Rectangle
}

// sheetLayout places rows of buttons: 120x64, 12 apart (a wide one is two buttons and a gap wide),
// each row centered on the sheet, the first at y 176.
func sheetLayout(rows [][]panel.Button) []sheetButton {
	var out []sheetButton
	cx := (sheetRect.Min.X + sheetRect.Max.X) / 2
	for i, row := range rows {
		width := -buttonGap
		for _, b := range row {
			width += buttonGap + buttonWidth(b)
		}
		x := cx - width/2
		y := sheetRowsTop + i*(buttonH+buttonGap)
		for _, b := range row {
			w := buttonWidth(b)
			out = append(out, sheetButton{b, image.Rect(x, y, x+w, y+buttonH)})
			x += w + buttonGap
		}
	}
	return out
}

func buttonWidth(b panel.Button) int {
	if b.Wide {
		return 2*buttonW + buttonGap
	}
	return buttonW
}

// sheetButtons are the open sheet's buttons for the state now.
func (h *home) sheetButtons() []sheetButton {
	if h.sheet == nil {
		return nil
	}
	raw, _ := h.m.Store.Get(h.sheet.tile.Item)
	return sheetLayout(panel.SheetRows(h.sheet.tile, raw, h.m.Store.LastLevel(h.sheet.tile.Item)))
}

func labelsOf(bs []sheetButton) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.Label
	}
	return out
}

func sameLabels(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// openSheetAt opens the sheet of the tile under p on the page shown, if there is one (a read-only
// Group tile has none).
func (h *home) openSheetAt(p image.Point) {
	for i, r := range h.geom.Tiles {
		if !p.In(r) {
			continue
		}
		if n := h.page*h.perPage() + i; n < len(h.m.Tiles) && !h.m.Tiles[n].ReadOnly {
			h.sheet = &sheetState{tile: h.m.Tiles[n]}
			h.poke()
		}
		return
	}
}

func (h *home) closeSheet() {
	h.sheet = nil
	h.poke()
}

// sheetTap handles a tap while the sheet is open: the close button closes it, a button sends its
// command through the commander (the sheet stays open), a tap on the glass does nothing, and a tap
// outside closes the sheet and nothing else.
func (h *home) sheetTap(p image.Point) {
	switch {
	case p.In(sheetClose):
		h.closeSheet()
	case !p.In(sheetRect):
		h.closeSheet()
	default:
		if h.m.Cmd == nil {
			return
		}
		bs := h.sheetButtons()
		if !sameLabels(labelsOf(bs), h.sheet.drawn) {
			return // the buttons changed since they were drawn
		}
		for _, b := range bs {
			if p.In(b.r) {
				t, cmd := h.sheet.tile, b.Cmd
				safego.Go("panel sheet tap", func() { h.send(t, cmd) })
				return
			}
		}
	}
}

// drawSheetBase shades the panel behind a sheet and lays the sheet's opaque ground with the glass
// on it at r: the same bytes as shading the whole canvas (sheetShade), then FillRound(r,
// sheetGround) and Glass(r). Inside the rounded corners those layers end in one color whatever was
// under them, so that part is filled with it once; only the rest is blended. Blending all three
// layers took about 25 ms of a 33 ms sheet draw on the device (Plan 4, Task 7).
func drawSheetBase(cv *image.RGBA, r image.Rectangle, radius int) {
	radius = max(0, min(radius, r.Dx()/2, r.Dy()/2))
	shade, ground, glass := overTable(sheetShade), overTable(sheetGround), overTable(GlassColor)
	b := cv.Rect
	fillOver(cv, image.Rect(b.Min.X, b.Min.Y, b.Max.X, r.Min.Y), shade)
	fillOver(cv, image.Rect(b.Min.X, r.Max.Y, b.Max.X, b.Max.Y), shade)
	fillOver(cv, image.Rect(b.Min.X, r.Min.Y, r.Min.X, r.Max.Y), shade)
	fillOver(cv, image.Rect(r.Max.X, r.Min.Y, b.Max.X, r.Max.Y), shade)
	at := [4]image.Point{
		{r.Min.X, r.Min.Y}, {r.Max.X - radius, r.Min.Y},
		{r.Min.X, r.Max.Y - radius}, {r.Max.X - radius, r.Max.Y - radius},
	}
	corner := func(i int) image.Rectangle {
		return image.Rectangle{Min: at[i], Max: at[i].Add(image.Pt(radius, radius))}
	}
	for i := range at {
		fillOver(cv, corner(i), shade)
	}
	// The ground is opaque: under the glass every pixel inside comes out the same.
	var px [4]uint8
	for ch := range px {
		px[ch] = glass[ch][ground[ch][0]]
	}
	for _, q := range []image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y+radius, r.Max.X, r.Max.Y-radius),
		image.Rect(r.Min.X+radius, r.Min.Y, r.Max.X-radius, r.Min.Y+radius),
		image.Rect(r.Min.X+radius, r.Max.Y-radius, r.Max.X-radius, r.Max.Y),
	} {
		fillSolid(cv, q, px)
	}
	if radius == 0 {
		return
	}
	m := cornerMasks(radius)
	for _, c := range []color.NRGBA{sheetGround, GlassColor} {
		src := image.NewUniform(c)
		for i := range at {
			draw.DrawMask(cv, corner(i), src, image.Point{}, m[i], image.Point{}, draw.Over)
		}
	}
}

// fillSolid sets every pixel of q (clipped to the canvas) to px.
func fillSolid(cv *image.RGBA, q image.Rectangle, px [4]uint8) {
	q = q.Intersect(cv.Rect)
	if q.Empty() {
		return
	}
	n := q.Dx() * 4
	first := cv.PixOffset(q.Min.X, q.Min.Y)
	row := cv.Pix[first : first+n]
	for j := 0; j < n; j += 4 {
		copy(row[j:j+4], px[:])
	}
	for y := q.Min.Y + 1; y < q.Max.Y; y++ {
		i := cv.PixOffset(q.Min.X, y)
		copy(cv.Pix[i:i+n], row)
	}
}

// drawSheet draws the sheet over the panel.
func (h *home) drawSheet(cv *image.RGBA, now time.Time) {
	t := h.sheet.tile
	drawSheetBase(cv, sheetRect, sheetRadius)

	FillRound(cv, sheetClose, sheetClose.Dx()/2, IconCircleColor)
	Icon(cv, "close", center(sheetClose), closeIconSize, TextColor)

	left := sheetRect.Min.X + sheetPad
	tf := Face(true, sheetTitleSize)
	DrawText(cv, tf, TextColor, Ellipsize(tf, CleanText(t.Label), sheetClose.Min.X-12-left), left, sheetTitleBase)

	raw, _ := h.m.Store.Get(t.Item)
	var state string
	switch {
	case h.m.Store.Pending(t.Item, now):
		state = pendingText
	case t.Kind == panel.KindScene:
		if h.m.Cmd != nil && h.m.Cmd.Triggered(t.Item, now) {
			state = i18n.T(triggeredText)
		}
	default:
		state = CleanText(panel.Format(t.Kind, raw))
	}
	vf := Face(false, sheetValueSize)
	DrawText(cv, vf, TextColor, Ellipsize(vf, state, sheetClose.Min.X-12-left), left, sheetValueBase)

	bs := h.sheetButtons()
	h.sheet.drawn = labelsOf(bs)
	bf := Face(true, buttonTextSize)
	m := bf.Metrics()
	for _, b := range bs {
		FillRound(cv, b.r, buttonRadius, buttonColor)
		s := Ellipsize(bf, CleanText(b.Label), b.r.Dx()-16)
		w := fonts.MeasureString(bf, s).Ceil()
		base := b.r.Min.Y + (b.r.Dy()-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
		DrawText(cv, bf, TextColor, s, b.r.Min.X+(b.r.Dx()-w)/2, base)
	}
}
