package display

import (
	"image"
	"image/color"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
)

// fontFamily is the family every scene draws with.
const fontFamily = "inter"

// WrapText breaks s at spaces into lines no wider than width pixels in face. A word wider than width
// on its own gets a line of its own rather than being cut. Every word of s appears, in order.
func WrapText(face font.Face, s string, width int) []string {
	var lines []string
	cur := ""
	for _, w := range strings.Fields(s) {
		if cur == "" {
			cur = w
			continue
		}
		try := cur + " " + w
		if fonts.MeasureString(face, try).Ceil() <= width {
			cur = try
			continue
		}
		lines = append(lines, cur)
		cur = w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// NewFace is the panel's typeface (Inter) at size, falling back to Go's built-in font, made anew on
// every call (not cached, not shared): for drawing outside Display.Run, where Face's shared faces must
// not be used.
func NewFace(bold bool, size float64) font.Face {
	if f, err := fonts.Face(fontFamily, bold, size); err == nil {
		return f
	}
	f, err := fonts.Face("", bold, size)
	if err != nil {
		panic("display: no font: " + err.Error())
	}
	return f
}

// drawCentered draws s horizontally centered on the canvas with its baseline at y.
func drawCentered(cv *image.RGBA, f font.Face, c color.Color, s string, y int) {
	w := fonts.MeasureString(f, s).Ceil()
	x := cv.Bounds().Min.X + (cv.Bounds().Dx()-w)/2
	fonts.DrawString(cv, image.NewUniform(c), f, fixed.P(x, y), s)
}
