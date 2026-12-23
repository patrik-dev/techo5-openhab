package display

import (
	"image"
	"image/color"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// VoiceState is what a voice round is doing.
type VoiceState int

const (
	VoiceListening VoiceState = iota // after the wake word: the question is being heard
	VoiceThinking                    // the question is heard: thinking and answering
)

// The voice scene: a glass circle 160 px across in the middle (center y 200), a microphone in it
// while listening, three dots while thinking, the text under it.
const (
	voiceCircleY  = 200
	voiceCircleD  = 160
	voiceIconSize = 72
	voiceDotD     = 16 // a thinking dot, px across
	voiceDotGap   = 30 // from dot center to dot center
	voiceTextSize = 36
	voiceTextBase = 340
	listeningText = "Ich höre …"
	thinkingText  = "Einen Moment …"
)

type voice struct{ st VoiceState }

// NewVoice is the scene of a voice round in state st on the glass background. Taps do nothing; the
// voice loop closes it when the round ends.
func NewVoice(st VoiceState) Scene { return &voice{st: st} }

func (*voice) Priority() Priority { return Voice }

func (*voice) Tap(image.Point) bool { return false }

func (v *voice) Draw(cv *image.RGBA, _ time.Time) time.Duration {
	Background(cv)
	b := cv.Bounds()
	c := image.Pt(b.Min.X+b.Dx()/2, b.Min.Y+voiceCircleY)
	r := voiceCircleD / 2
	Glass(cv, image.Rect(c.X-r, c.Y-r, c.X+r, c.Y+r), r)
	text := i18n.T(thinkingText)
	if v.st == VoiceListening {
		text = i18n.T(listeningText)
		Icon(cv, "microphone", c, voiceIconSize, TextColor)
	} else {
		for i := -1; i <= 1; i++ {
			x := c.X + i*voiceDotGap
			dot := image.Rect(x-voiceDotD/2, c.Y-voiceDotD/2, x+voiceDotD/2, c.Y+voiceDotD/2)
			FillRound(cv, dot, voiceDotD/2, TextColor)
		}
	}
	drawCentered(cv, Face(false, voiceTextSize), TextColor, text, b.Min.Y+voiceTextBase)
	return 0
}

// The exchange: what was heard and the answer, on glass, after a voice round.
const (
	exchangePad       = 40
	exchangeHeardSize = 28
	exchangeHeardRows = 2
	exchangeSize      = 34
	exchangeRows      = 4
	exchangeGap       = 20 // between what was heard and the answer
	exchangeRadius    = 28
)

var exchangeRect = image.Rect(80, 60, 880, 420)

type exchange struct {
	heard, answer string
	until         time.Time
}

// NewExchange shows what was heard (in quotes, secondary text, two lines at most) and the answer
// (bold, four lines at most) on glass until the given time; a tap closes it early. Both texts are
// cleaned (CleanText); an empty one is left out.
func NewExchange(heard, answer string, until time.Time) Scene {
	return &exchange{heard: CleanText(heard), answer: CleanText(answer), until: until}
}

func (*exchange) Priority() Priority { return Voice }

func (*exchange) Tap(image.Point) bool { return true }

func (e *exchange) Expired(now time.Time) bool { return !now.Before(e.until) }

func (e *exchange) Draw(cv *image.RGBA, now time.Time) time.Duration {
	Background(cv)
	Glass(cv, exchangeRect, exchangeRadius)
	width := exchangeRect.Dx() - 2*exchangePad
	hf, af := Face(false, exchangeHeardSize), Face(true, exchangeSize)
	var heard, answer []string
	if e.heard != "" {
		heard = fitQuoted(hf, e.heard, width, exchangeHeardRows)
	}
	if e.answer != "" {
		answer = fitLines(af, e.answer, width, exchangeRows)
	}
	hh, ah := blockHeight(hf, len(heard)), blockHeight(af, len(answer))
	h := hh + ah
	if hh > 0 && ah > 0 {
		h += exchangeGap
	}
	y := exchangeRect.Min.Y + (exchangeRect.Dy()-h)/2
	y = drawBlock(cv, hf, SubTextColor, heard, exchangeRect, y)
	if hh > 0 {
		y += exchangeGap
	}
	drawBlock(cv, af, TextColor, answer, exchangeRect, y)
	return e.until.Sub(now)
}

// fitQuoted is fitLines for s in German quotes („…“): when s is cut, the closing quote still ends
// the last line, after the ellipsis.
func fitQuoted(f font.Face, s string, width, maxRows int) []string {
	open, closeQuote, _ := strings.Cut(i18n.T("„%s“"), "%s")
	lines := fitLines(f, open+s+closeQuote, width, maxRows)
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], closeQuote) {
		q := fonts.MeasureString(f, closeQuote).Ceil()
		lines[n-1] = Ellipsize(f, lines[n-1], width-q) + closeQuote
	}
	return lines
}

// blockHeight is the height of n lines in f.
func blockHeight(f font.Face, n int) int { return n * f.Metrics().Height.Ceil() }

// drawBlock draws lines from top down, each centered in r, and returns where a next line would start.
func drawBlock(cv *image.RGBA, f font.Face, c color.Color, lines []string, r image.Rectangle, top int) int {
	m := f.Metrics()
	lh := m.Height.Ceil()
	for _, l := range lines {
		w := fonts.MeasureString(f, l).Ceil()
		DrawText(cv, f, c, l, r.Min.X+(r.Dx()-w)/2, top+m.Ascent.Ceil())
		top += lh
	}
	return top
}
