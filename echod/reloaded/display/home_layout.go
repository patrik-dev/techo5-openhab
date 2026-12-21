package display

import "image"

// Geometry of the control panel (canvas 960x480).
const (
	homeMargin     = 16
	homeGap        = 12
	sidebarRight   = 300
	tileRadius     = 22
	tilePad        = 14 // inner padding of a tile
	iconCircle     = 44 // the circle behind a tile's icon
	tileIconSize   = 26
	nameSize       = 20 // a tile's name, bold, up to two lines
	nameStep       = 22 // from one line of a tile's name to the next
	nameLines      = 2  // the most lines a tile's name takes
	stateSize      = 20 // a tile's state
	zoneHeight     = 52 // a rollershutter's tap zones: the bottom of the tile
	dotSize        = 8
	dotStep        = 18 // from one page dot to the next (10 px between two)
	dotCenterY     = 466
	clockBaseline  = 104
	clockSize      = 96
	dateBaseline   = 140
	weatherBase    = 390
	maxTimerPills  = 3
	timerPillH     = 36
	timerPillsTop  = 170
	timerPillsBot  = 290
	powerTop       = 420
	powerBottom    = 460
	toastHeight    = 44
	toastBottomGap = 12 // between the toast and the bottom of the tile area
)

// clockSizeWithGear is the clock's size beside the settings gear: at 96 px the widest times
// ("04:44") reach x 272, into the gear's ink from x 262 (the baseline stays).
const clockSizeWithGear = 88

// homeGeom is where the panel's parts go.
type homeGeom struct {
	Sidebar image.Rectangle   // clock, date, timers, music, weather, power
	Area    image.Rectangle   // the tiles
	Tiles   []image.Rectangle // one page of tiles, row by row
	Radius  int               // corner radius of a tile
	Timers  []image.Rectangle // up to three timer pills
	Music   image.Rectangle   // the music pill
	Power   image.Rectangle   // the power pills (or "openHAB getrennt")
	Toast   image.Rectangle   // the widest a toast may be, at the bottom middle of the tile area
}

// homeLayout lays the panel out for cols x rows tiles per page: margin 16, gap 12, the sidebar at
// x 16-300, the tiles in x 312-944, y 16-452 (4x2: 149x212 each, the first at (312,16)-(461,228)).
// Where the space does not divide evenly the tiles are a pixel narrower and the rest stays empty.
func homeLayout(cols, rows int) homeGeom {
	g := homeGeom{
		Sidebar: image.Rect(homeMargin, homeMargin, sidebarRight, canvasH-homeMargin),
		Area:    image.Rect(sidebarRight+homeGap, homeMargin, canvasW-homeMargin, canvasH-homeMargin-homeGap),
		Radius:  tileRadius,
	}
	w := (g.Area.Dx() - (cols-1)*homeGap) / cols
	h := (g.Area.Dy() - (rows-1)*homeGap) / rows
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			min := g.Area.Min.Add(image.Pt(c*(w+homeGap), r*(h+homeGap)))
			g.Tiles = append(g.Tiles, image.Rectangle{Min: min, Max: min.Add(image.Pt(w, h))})
		}
	}
	gap := (timerPillsBot - timerPillsTop - maxTimerPills*timerPillH) / (maxTimerPills - 1)
	for i := 0; i < maxTimerPills; i++ {
		y := timerPillsTop + i*(timerPillH+gap)
		g.Timers = append(g.Timers, image.Rect(homeMargin, y, sidebarRight, y+timerPillH))
	}
	g.Music = image.Rect(homeMargin, 310, sidebarRight, 350)
	g.Power = image.Rect(homeMargin, powerTop, sidebarRight, powerBottom)
	g.Toast = image.Rect(g.Area.Min.X+homeMargin, g.Area.Max.Y-toastBottomGap-toastHeight,
		g.Area.Max.X-homeMargin, g.Area.Max.Y-toastBottomGap)
	return g
}

// zones are a rollershutter tile's three tap zones, left to right (up, stop, down): the bottom
// 52 px of the tile in three equal parts.
func (g homeGeom) zones(tile image.Rectangle) [3]image.Rectangle {
	var z [3]image.Rectangle
	top := tile.Max.Y - zoneHeight
	for i := range z {
		x0 := tile.Min.X + i*tile.Dx()/3
		x1 := tile.Min.X + (i+1)*tile.Dx()/3
		z[i] = image.Rect(x0, top, x1, tile.Max.Y)
	}
	return z
}

// pageDots are the dots of n pages (8 px, 18 apart, centred on the canvas at y 466, in the strip
// under the tiles and right of the power pills); closer together when that many do not fit between
// the sidebar and its mirror on the right. None for a single page.
func pageDots(n int) []image.Rectangle {
	if n <= 1 {
		return nil
	}
	room := canvasW - 2*(sidebarRight+homeGap) - dotSize // from the first dot's centre to the last's at most
	step := min(dotStep, room/(n-1))
	x := canvasW/2 - (n-1)*step/2
	out := make([]image.Rectangle, n)
	for i := range out {
		c := image.Pt(x+i*step, dotCenterY)
		out[i] = image.Rect(c.X-dotSize/2, c.Y-dotSize/2, c.X+dotSize/2, c.Y+dotSize/2)
	}
	return out
}
