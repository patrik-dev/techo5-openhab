package display

import (
	"image"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
)

// The banner: glass with a bell on top and the text under it.
const (
	bannerSize     = 40 // text size, px
	bannerPad      = 40
	bannerWidth    = 800 - 2*bannerPad // widest line, px (bannerRect's width less the padding)
	bannerMaxRow   = 4                 // lines shown at most
	bannerRadius   = 28
	bannerIconSize = 56
	bannerIconY    = 140 // center of the bell
	bannerTextTop  = 176 // the text is centered between here
	bannerTextEnd  = 378 // and here
)

var bannerRect = image.Rect(80, 90, 880, 390)

type banner struct {
	text  string
	until time.Time
}

// NewBanner shows text (cleaned, wrapped, centered, at most four lines) on glass with a bell until
// the given time. A tap closes it early.
func NewBanner(text string, until time.Time) Scene {
	return &banner{text: CleanText(text), until: until}
}

func (*banner) Priority() Priority { return Banner }

func (*banner) Tap(image.Point) bool { return true }

func (b *banner) Expired(now time.Time) bool { return !now.Before(b.until) }

func (b *banner) Draw(cv *image.RGBA, now time.Time) time.Duration {
	Background(cv)
	Glass(cv, bannerRect, bannerRadius)
	Icon(cv, "bell-ring-outline", image.Pt((bannerRect.Min.X+bannerRect.Max.X)/2, bannerIconY), bannerIconSize, TextColor)
	f := Face(true, bannerSize)
	lines := bannerLines(f, b.text)
	top := bannerTextTop + (bannerTextEnd-bannerTextTop-blockHeight(f, len(lines)))/2
	drawBlock(cv, f, TextColor, lines, bannerRect, top)
	return b.until.Sub(now)
}

// bannerLines is how s is broken for the banner.
func bannerLines(f font.Face, s string) []string { return fitLines(f, s, bannerWidth, bannerMaxRow) }

// ellipsis marks text cut off after the last line.
const ellipsis = " …"

// fitLines wraps s to width and keeps at most maxRows lines. When text is cut, the last line ends in
// an ellipsis and drops words until it fits in width again. A line still too wide (one long word)
// is cut with Ellipsize.
func fitLines(f font.Face, s string, width, maxRows int) []string {
	lines := WrapText(f, s, width)
	if len(lines) > maxRows {
		lines = lines[:maxRows]
		last := lines[maxRows-1]
		for fonts.MeasureString(f, last+ellipsis).Ceil() > width {
			i := strings.LastIndexByte(last, ' ')
			if i < 0 {
				break
			}
			last = last[:i]
		}
		lines[maxRows-1] = last + ellipsis
	}
	for i, l := range lines {
		lines[i] = Ellipsize(f, l, width)
	}
	return lines
}
