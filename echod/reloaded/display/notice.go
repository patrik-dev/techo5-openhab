package display

import (
	"image"
	"image/color"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// The message of the house: an orange pill in the sidebar while there is one, and the whole text on glass
// with a button to have it read out and one to dismiss it.
const (
	noticeTitle = "Nachricht"
	noticeRead  = "Vorlesen"
	noticeDone  = "Erledigt"

	noticeSize  = 34
	noticeRows  = 5
	noticePad   = 40
	noticeIconD = 56
)

var (
	noticeRect  = image.Rect(80, 40, 880, 440)
	noticeClose = image.Rect(808, 56, 864, 112)
	noticeLeft  = image.Rect(120, 352, 464, 416)
	noticeRight = image.Rect(496, 352, 840, 416)

	// NoticeColor marks a message, on the screen as on the ring.
	NoticeColor = color.NRGBA{R: 0xff, G: 0xa0, B: 0x1e, A: 255}
)

type notice struct {
	text       string
	until      time.Time
	read, done func()
}

// NewNotice shows a message until the given time. Its buttons call read and done and close it; so does a tap
// on the cross or beside it, which leaves the message where it is.
func NewNotice(text string, until time.Time, read, done func()) Scene {
	return &notice{text: CleanText(text), until: until, read: read, done: done}
}

func (*notice) Priority() Priority { return Banner }

func (n *notice) Expired(now time.Time) bool { return !now.Before(n.until) }

func (n *notice) Tap(p image.Point) bool {
	switch {
	case p.In(noticeLeft):
		n.read()
	case p.In(noticeRight):
		n.done()
	case p.In(noticeRect) && !p.In(noticeClose):
		return false
	}
	return true
}

func (n *notice) Draw(cv *image.RGBA, now time.Time) time.Duration {
	Background(cv)
	Glass(cv, noticeRect, 28)
	ic := image.Rect(noticeRect.Min.X+noticePad, 60, noticeRect.Min.X+noticePad+noticeIconD, 60+noticeIconD)
	FillRound(cv, ic, noticeIconD/2, NoticeColor)
	Icon(cv, "bell-ring-outline", center(ic), 32, OnTextColor)
	tf := Face(true, 28)
	DrawText(cv, tf, SubTextColor, i18n.T(noticeTitle), ic.Max.X+18, baselineIn(tf, ic))
	FillRound(cv, noticeClose, noticeClose.Dx()/2, IconCircleColor)
	Icon(cv, "close", center(noticeClose), closeIconSize, TextColor)

	f := Face(true, noticeSize)
	lines := fitLines(f, n.text, noticeRect.Dx()-2*noticePad, noticeRows)
	box := image.Rect(noticeRect.Min.X, ic.Max.Y+8, noticeRect.Max.X, noticeLeft.Min.Y-8)
	drawBlock(cv, f, TextColor, lines, noticeRect, box.Min.Y+(box.Dy()-blockHeight(f, len(lines)))/2)

	bf := Face(true, 26)
	button := func(r image.Rectangle, bg, fg color.NRGBA, s string) {
		FillRound(cv, r, r.Dy()/2, bg)
		s = Ellipsize(bf, s, r.Dx()-32)
		DrawText(cv, bf, fg, s, r.Min.X+(r.Dx()-fonts.MeasureString(bf, s).Ceil())/2, baselineIn(bf, r))
	}
	button(noticeLeft, NoticeColor, OnTextColor, i18n.T(noticeRead))
	button(noticeRight, IconCircleColor, TextColor, i18n.T(noticeDone))
	return n.until.Sub(now)
}
