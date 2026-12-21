package display

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
)

func TestEllipsizeFits(t *testing.T) {
	s := "Wohnzimmer Deckenleuchte über dem großen Esstisch 💡 am Fenster"
	for _, size := range []float64{20, 28, 40} {
		f := Face(true, size)
		for _, width := range []int{40, 120, 300} {
			got := Ellipsize(f, s, width)
			if w := fonts.MeasureString(f, got).Ceil(); w > width {
				t.Errorf("size %v width %d: %q is %d px", size, width, got, w)
			}
			if got != "" && got != s && !strings.HasSuffix(got, "…") {
				t.Errorf("size %v width %d: cut without ellipsis: %q", size, width, got)
			}
		}
		if got := Ellipsize(f, "kurz", 900); got != "kurz" {
			t.Errorf("short text changed: %q", got)
		}
	}
}

func TestFillRoundCornersTransparent(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 40, 40))
	bg := color.RGBA{R: 21, G: 23, B: 28, A: 255}
	for i := 0; i < len(cv.Pix); i += 4 {
		cv.Pix[i], cv.Pix[i+1], cv.Pix[i+2], cv.Pix[i+3] = bg.R, bg.G, bg.B, bg.A
	}
	Glass(cv, cv.Bounds(), 12)
	if got := cv.RGBAAt(0, 0); got != bg {
		t.Fatalf("corner pixel %v, want background %v", got, bg)
	}
	want := over(bg, GlassColor)
	if got := cv.RGBAAt(20, 20); got != want {
		t.Fatalf("middle pixel %v, want glass %v", got, want)
	}
	// The edge between is smoothed: some pixel on the diagonal through the corner is partly covered.
	partial := false
	for x := 0; x < 12; x++ {
		c := cv.RGBAAt(x, x)
		if c != bg && c != want {
			partial = true
		}
	}
	if !partial {
		t.Error("corner is not smoothed")
	}
}

// differ is whether a and b differ by more than one step.
func differ(a, b uint8) bool { return int(a)-int(b) > 1 || int(b)-int(a) > 1 }

// over is c laid over bg, as draw.Over does it.
func over(bg color.RGBA, c color.NRGBA) color.RGBA {
	cv := image.NewRGBA(image.Rect(0, 0, 1, 1))
	cv.SetRGBA(0, 0, bg)
	FillRound(cv, cv.Bounds(), 0, c)
	return cv.RGBAAt(0, 0)
}

// planIcons are the icon names Plan 4 draws.
var planIcons = []string{
	"solar-power-variant", "home-lightning-bolt-outline", "transmission-tower",
	"power", "lightbulb", "window-shutter", "thermostat", "gauge", "window-closed-variant",
	"window-open-variant", "text", "palette",
	"weather-sunny", "weather-night", "weather-partly-cloudy", "weather-cloudy", "weather-fog",
	"weather-rainy", "weather-pouring", "weather-snowy", "weather-snowy-rainy", "weather-lightning",
	"weather-lightning-rainy", "weather-hail", "weather-windy", "thermometer",
	"radio", "lock-outline", "close", "chevron-down", "stop", "play", "pause", "skip-next",
	"minus", "plus", "microphone", "bell-ring-outline", "timer-outline", "doorbell-video",
	"chevron-up", "lan-disconnect", "cog-outline",
	airplayIcon, // Plan 6: the player and the pill for AirPlay
}

func TestIconNamesExist(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for _, n := range planIcons {
		if !Icon(cv, n, image.Pt(50, 50), 40, color.White) {
			t.Errorf("icon %q missing", n)
		}
	}
	if Icon(cv, "gibtsnicht", image.Pt(50, 50), 40, color.White) {
		t.Error("unknown icon drawn")
	}
}

func TestIconDrawsCentered(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 100, 100))
	Icon(cv, "lightbulb", image.Pt(50, 50), 40, color.White)
	minX, minY, maxX, maxY := 100, 100, 0, 0
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			if cv.RGBAAt(x, y).A > 0 {
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}
	if minX > maxX || minX < 25 || maxX > 75 || minY < 25 || maxY > 75 {
		t.Fatalf("ink at (%d,%d)-(%d,%d)", minX, minY, maxX, maxY)
	}
	if cx, cy := (minX+maxX)/2, (minY+maxY)/2; cx < 45 || cx > 55 || cy < 45 || cy > 55 {
		t.Fatalf("ink centered at (%d,%d)", cx, cy)
	}
}

func TestBackgroundIsGlassBase(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 960, 480))
	Background(a)
	// A corner far from every blob is close to the base #15171c; near (15%, 20%) it is bluish.
	c := a.RGBAAt(959, 0)
	if c.A != 255 {
		t.Fatalf("alpha %d", c.A)
	}
	blue := a.RGBAAt(144, 96)
	if differ(blue.R, 0x3b) || differ(blue.G, 0x5a) || differ(blue.B, 0x7a) {
		t.Fatalf("blob center %v", blue)
	}
	b := image.NewRGBA(image.Rect(0, 0, 960, 480))
	Background(b)
	if string(a.Pix) != string(b.Pix) {
		t.Fatal("Background differs between calls")
	}
}

func TestPillDrawsWithinItsRect(t *testing.T) {
	cv := image.NewRGBA(image.Rect(0, 0, 300, 100))
	r := image.Rect(20, 30, 200, 70)
	Pill(cv, r, "radio", strings.Repeat("Sehr langer Sendername ", 10), Face(false, 22))
	for y := 0; y < 100; y++ {
		for x := 0; x < 300; x++ {
			if !image.Pt(x, y).In(r) && cv.RGBAAt(x, y).A != 0 {
				t.Fatalf("ink outside the pill at (%d,%d)", x, y)
			}
		}
	}
}

// fillOver gives the same bytes as the standard library's draw.Draw with draw.Over and a uniform
// color, for translucent, opaque and invisible colors and a rectangle reaching past the canvas.
func TestFillOverMatchesDraw(t *testing.T) {
	colors := []color.NRGBA{GlassColor, GlassOnColor, PillColor, IconCircleColor,
		{R: 10, G: 200, B: 30, A: 1}, {R: 0x11, G: 0x22, B: 0x33, A: 128}, {R: 255, G: 255, B: 255, A: 255}, {}}
	base := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range base.Pix {
		base.Pix[i] = uint8(i*131 + i/7)
	}
	for i := 3; i < len(base.Pix); i += 4 {
		base.Pix[i] = 255 // the canvas is opaque, as on the device
	}
	r := image.Rect(-5, 7, 50, 60)
	for _, c := range colors {
		want := image.NewRGBA(base.Rect)
		copy(want.Pix, base.Pix)
		draw.Draw(want, r, image.NewUniform(c), image.Point{}, draw.Over)
		got := image.NewRGBA(base.Rect)
		copy(got.Pix, base.Pix)
		fillOver(got, r, overTable(c))
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("color %v: fillOver differs from draw.Draw", c)
		}
	}
}

// BenchmarkFillRound fills one 4x2 page's tile surfaces.
func BenchmarkFillRound(b *testing.B) {
	cv := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	g := homeLayout(4, 2)
	for i := 0; i < b.N; i++ {
		for _, r := range g.Tiles {
			FillRound(cv, r, g.Radius, GlassColor)
		}
	}
}

// A surface laid on the background comes out as FillRound draws it, the first time (blended) and
// every time after (copied), also when the rectangle reaches past the canvas.
func TestFillRoundOnBackgroundMatchesFillRound(t *testing.T) {
	for _, r := range []image.Rectangle{image.Rect(312, 16, 461, 228), image.Rect(900, 400, 1000, 500)} {
		for _, c := range []color.NRGBA{GlassColor, GlassOnColor} {
			want := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
			Background(want)
			FillRound(want, r, tileRadius, c)
			for round := 0; round < 2; round++ {
				got := image.NewRGBA(want.Rect)
				Background(got)
				FillRoundOnBackground(got, r, tileRadius, c)
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Errorf("rect %v color %v round %d: differs from FillRound", r, c, round)
				}
			}
		}
	}
}

// With the cache full a surface is blended in place and still comes out as FillRound draws it.
func TestFillRoundOnBackgroundCacheFull(t *testing.T) {
	surfaces.Lock()
	saved := surfaces.m
	surfaces.m = map[surfaceKey][]byte{}
	for i := 0; i < maxSurfaces; i++ {
		surfaces.m[surfaceKey{r: image.Rect(i, 0, i+1, 1)}] = nil
	}
	surfaces.Unlock()
	defer func() { surfaces.Lock(); surfaces.m = saved; surfaces.Unlock() }()

	r := image.Rect(312, 16, 461, 228)
	want := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	Background(want)
	FillRound(want, r, tileRadius, GlassColor)
	got := image.NewRGBA(want.Rect)
	Background(got)
	FillRoundOnBackground(got, r, tileRadius, GlassColor)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("differs from FillRound with the cache full")
	}
	surfaces.Lock()
	n := len(surfaces.m)
	surfaces.Unlock()
	if n != maxSurfaces {
		t.Fatalf("cache grew to %d", n)
	}
}
