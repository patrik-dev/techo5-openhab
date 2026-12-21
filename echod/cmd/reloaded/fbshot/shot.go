package main

import "image"

// fbVar is the kernel's fb_var_screeninfo: 160 bytes on every ABI, all u32.
type fbVar struct {
	Xres, Yres, XresVirtual, YresVirtual, Xoffset, Yoffset uint32
	BitsPerPixel, Grayscale                                uint32
	Red, Green, Blue, Transp                               [3]uint32 // bit offset, length, msb_right
	Nonstd, Activate, Height, Width, AccelFlags            uint32
	Pixclock, LeftMargin, RightMargin, UpperMargin         uint32
	LowerMargin, HsyncLen, VsyncLen, Sync, Vmode, Rotate   uint32
	Colorspace                                             uint32
	Reserved                                               [4]uint32
}

// toCanvas turns the framebuffer memory buf (from its start, lineLen bytes per row, 32 bits per pixel)
// into the picture the screen shows: the page that starts at row v.Yoffset, colors taken from the
// channel offsets in v, starting at column v.Xoffset of each row. A portrait panel (taller than wide, as the Show 5's 480x960) is turned into the
// landscape canvas the daemon draws: canvas (x, y) = panel (Xres-1-y, x), as screen/frame.go places
// it. Rows missing from buf stay black.
func toCanvas(buf []byte, v fbVar, lineLen int) *image.RGBA {
	pw, ph := int(v.Xres), int(v.Yres)
	rotate := ph > pw
	w, h := pw, ph
	if rotate {
		w, h = ph, pw
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	ri, gi, bi := int(v.Red[0]/8), int(v.Green[0]/8), int(v.Blue[0]/8)
	base := int(v.Yoffset)*lineLen + int(v.Xoffset)*4
	for py := 0; py < ph; py++ {
		row := base + py*lineLen
		if row+pw*4 > len(buf) || int(v.Xoffset+v.Xres)*4 > lineLen {
			break
		}
		for px := 0; px < pw; px++ {
			p := buf[row+px*4 : row+px*4+4]
			x, y := px, py
			if rotate {
				// panel (px, py) = canvas (py, pw-1-px)
				x, y = py, pw-1-px
			}
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = p[ri], p[gi], p[bi], 255
		}
	}
	return img
}
