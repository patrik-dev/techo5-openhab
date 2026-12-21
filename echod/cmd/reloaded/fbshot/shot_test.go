package main

import (
	"image/color"
	"testing"
)

// bgra is the Show 5's framebuffer layout: B, G, R, A in byte order.
var bgra = fbVar{Xres: 2, Yres: 4, XresVirtual: 2, YresVirtual: 8, BitsPerPixel: 32,
	Red: [3]uint32{16, 8, 0}, Green: [3]uint32{8, 8, 0}, Blue: [3]uint32{0, 8, 0}, Transp: [3]uint32{24, 8, 0}}

// panel makes a portrait panel buffer with pages pages and lineLen bytes per row; panel pixel (x, y)
// of page p is R=10*x+y+1, G=p, B=200.
func panel(v fbVar, lineLen, pages int) []byte {
	buf := make([]byte, lineLen*int(v.Yres)*pages)
	for p := 0; p < pages; p++ {
		for y := 0; y < int(v.Yres); y++ {
			for x := 0; x < int(v.Xres); x++ {
				i := (p*int(v.Yres)+y)*lineLen + x*4
				buf[i], buf[i+1], buf[i+2], buf[i+3] = 200, byte(p), byte(10*x+y+1), 0
			}
		}
	}
	return buf
}

func TestToCanvasRotates(t *testing.T) {
	const lineLen = 12 // 2 pixels and 4 bytes of padding
	buf := panel(bgra, lineLen, 2)
	img := toCanvas(buf, bgra, lineLen)
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 2 {
		t.Fatalf("bounds %v, want 4x2", b)
	}
	// canvas(x, y) = panel(panelW-1-y, x).
	px := func(x, y int) color.RGBA { return color.RGBA{R: byte(10*x + y + 1), G: 0, B: 200, A: 255} }
	cases := []struct{ cx, cy, px, py int }{
		{0, 0, 1, 0}, {3, 0, 1, 3}, {0, 1, 0, 0}, {3, 1, 0, 3}, {2, 1, 0, 2},
	}
	for _, c := range cases {
		if got, want := img.RGBAAt(c.cx, c.cy), px(c.px, c.py); got != want {
			t.Errorf("canvas(%d,%d) = %v, want panel(%d,%d) %v", c.cx, c.cy, got, c.px, c.py, want)
		}
	}

	// The visible page is the one at yoffset.
	v := bgra
	v.Yoffset = 4
	if got := toCanvas(buf, v, lineLen).RGBAAt(0, 0); got.G != 1 {
		t.Fatalf("page at yoffset 4 not read: %v", got)
	}
}

func TestToCanvasLandscapeAsIs(t *testing.T) {
	v := fbVar{Xres: 4, Yres: 2, BitsPerPixel: 32,
		Red: [3]uint32{0, 8, 0}, Green: [3]uint32{8, 8, 0}, Blue: [3]uint32{16, 8, 0}}
	buf := make([]byte, 16*2)
	buf[16+3*4] = 99 // pixel (3, 1), red
	img := toCanvas(buf, v, 16)
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 2 {
		t.Fatalf("bounds %v", b)
	}
	if got := img.RGBAAt(3, 1); got != (color.RGBA{R: 99, A: 255}) {
		t.Fatalf("pixel %v", got)
	}
}

func TestToCanvasHonoursXoffset(t *testing.T) {
	// A 4 px wide virtual screen showing its right half (Xoffset 2) on a 2x4 portrait panel.
	v := bgra
	v.XresVirtual, v.Xoffset = 4, 2
	const lineLen = 16
	buf := make([]byte, lineLen*4)
	buf[0*lineLen+3*4+2] = 77 // virtual (3, 0) = panel (1, 0), red
	buf[0*lineLen+1*4+2] = 11 // virtual (1, 0): left of the visible part
	img := toCanvas(buf, v, lineLen)
	// canvas (0, 0) = panel (1, 0).
	if got := img.RGBAAt(0, 0); got.R != 77 {
		t.Fatalf("canvas(0,0) = %v, want red 77 from the visible part", got)
	}
}
