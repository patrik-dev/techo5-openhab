package display

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"time"
	"unicode"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

// The radio view: a swipe from left to right on the first tile page lays it over the panel (variant B
// of the radio-view design): on the left the card "now playing" (logo, station, title, "−", stop or
// play, "+", "☆ Als Favorit speichern"), on the right the six favorite buttons in 3x2 and the
// stations heard last. Like the sheets it is a state of the control panel, not a scene of its own: it
// has the panel's priority, so everything more important stays above it.
const (
	// RadioSlots is how many favorites have a button; RadioRecent how many stations heard last are shown.
	RadioSlots, RadioRecent = 6, 4

	radioTitleBase  = 40
	radioLeft       = 24
	radioRight      = 936
	radioCardRadius = 26
	radioLogoBig    = 140
	radioNameBase   = 252
	radioSongBase   = 284
	radioCtlY       = 352
	radioSlotW      = 175
	radioSlotH      = 96
	radioSlotRadius = 18
	radioSlotLogo   = 44
	radioSlotLogoY  = 12 // the logo's top below the button's
	radioSlotName   = 80 // the name's baseline below the button's top
	radioChipW      = 269
	radioChipH      = 50
	radioChipLogo   = 32
	radioRowH       = 56 // a row of the hold sheet
	radioRowGap     = 4
	radioRowFont    = 20 // the hold sheet's rows (bold)
	radioHoldHead   = 72 // the hold sheet's top to its first row (place and name above)
	radioHoldFoot   = 16 // its last row to its bottom
	radioTimerTop   = 12 // running timers' pills in the head, centred on the title
	radioTimerGap   = 12
	radioLogoKeep   = 32 // scaled logos kept

	radioTitle      = "Radio"
	radioHint       = "Sag: „Alexa, spiele SWR3“"
	radioLastText   = "Zuletzt gehört"
	radioFavText    = "Als Favorit speichern"
	radioEmptyText  = "Halten = speichern"
	toastPlayFirst  = "Erst einen Sender spielen"
	toastIsFavorite = "Schon Favorit"
	toastChanged    = "Die Favoriten wurden inzwischen geändert"
	toastNotSaved   = "Nicht gespeichert"
	toastNotRemoved = "Nicht entfernt"
	toastSaved      = "Gespeichert"
	toastRemoved    = "Entfernt"
	toastNoStart    = "Sender nicht gestartet"
	toastNoStop     = "Nicht gestoppt"
	toastHoldToSave = "Halten speichert den laufenden Sender"
)

var (
	// ErrRadioChanged says a hold acted on favorites that changed since they were drawn: nothing was saved.
	ErrRadioChanged = errors.New("display: radio favorites changed meanwhile")
	// ErrRadioDuplicate says the station is a favorite already: nothing was saved.
	ErrRadioDuplicate = errors.New("display: station already a favorite")
)

var (
	radioCard      = image.Rect(24, 56, 366, 444)
	radioLogoAt    = image.Rect(125, 76, 125+radioLogoBig, 76+radioLogoBig)
	radioMinus     = circleAt(115, radioCtlY, 56)
	radioPlay      = circleAt(195, radioCtlY, 72)
	radioPlus      = circleAt(275, radioCtlY, 56)
	radioFavButton = image.Rect(48, 392, 342, 432)
	radioSheet     = image.Rect(300, 120, 660, 384) // the hold sheet with three rows; fewer make it shorter
	radioToast     = image.Rect(386, 428, 936, 472) // over the stations heard last

	radioSlotX = [3]int{386, 573, 760}
	radioSlotY = [2]int{84, 192}
	radioChipX = [2]int{386, 667}
	radioChipY = [2]int{330, 392}

	radioRemoveColor = color.NRGBA{R: 0xff, G: 0x45, B: 0x3a, A: 255}
	radioEmptyColor  = color.NRGBA{R: 255, G: 255, B: 255, A: 12}
)

// radioSlotRect is favorite button i (0-5), row by row.
func radioSlotRect(i int) image.Rectangle {
	x, y := radioSlotX[i%3], radioSlotY[i/3]
	return image.Rect(x, y, x+radioSlotW, y+radioSlotH)
}

// radioChipRect is the button of station heard last i (0-3), row by row.
func radioChipRect(i int) image.Rectangle {
	x, y := radioChipX[i%2], radioChipY[i/2]
	return image.Rect(x, y, x+radioChipW, y+radioChipH)
}

// RadioModel is what the radio view shows and starts (device.radioCtl). Every func is called on
// the drawing goroutine, and must not block, except Play, Stop, Step, Save and Remove, which are
// called from a goroutine of their own. Favorites is the whole list (the first six have buttons),
// Recent the stations heard last, newest first. Save puts st at slot (≥ the list's length: at its
// end) if the slot still holds the address was ("" when appending), Remove takes slot out if it
// still holds was; either returns ErrRadioChanged when it does not, ErrRadioDuplicate when the
// address is a favorite already. Logo returns a station logo by its address, if there is one by now.
// Changed signals that favorites, stations heard last or logos changed. OnOpen is told when the view
// opens and closes. Logo, Changed and OnOpen may be nil.
type RadioModel struct {
	Favorites func() []config.RadioStation
	Recent    func() []config.RadioStation
	Last      func() (config.RadioStation, bool)
	Playing   func() (st config.RadioStation, title string, ok bool)
	Play      func(ctx context.Context, st config.RadioStation) error
	Stop      func(ctx context.Context) error
	Step      func(delta int) int
	Save      func(slot int, was string, st config.RadioStation) error
	Remove    func(slot int, was string) error
	Logo      func(url string) (image.Image, bool)
	Changed   <-chan struct{}
	OnOpen    func(open bool)
}

// radioButton is a favorite or a station heard last as it was drawn.
type radioButton struct {
	r    image.Rectangle
	st   config.RadioStation
	used bool // an empty favorite button is not
	on   bool // it is the station playing
}

// radioState is the open radio view and what it showed last (taps act on that).
type radioState struct {
	drawn     bool
	slots     []radioButton // RadioSlots, empty ones included
	chips     []radioButton // at most RadioRecent
	favs      []config.RadioStation
	playing   bool
	cur       config.RadioStation // the station playing, or the last one; valid with card
	title     string              // what the station playing says it plays
	card      bool                // the card shows a station (playing or last)
	favButton bool
	hold      *radioHold
}

// radioHold is the sheet a hold on a favorite button opened: its rows act on the state of then.
type radioHold struct {
	slot  int
	was   config.RadioStation
	with  config.RadioStation // the station that would replace it
	rows  []radioRow
	sheet image.Rectangle // laid out for its rows (radioHoldSheet)
}

type radioAction int

const (
	radioReplace radioAction = iota
	radioRemove
	radioCancel
)

type radioRow struct {
	r     image.Rectangle
	label string
	act   radioAction
}

type logoKey struct {
	url  string
	size int
}

// sameURL compares two stream addresses as the favorites list does (spaces at the ends do not count).
func sameURL(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }

func isFavorite(favs []config.RadioStation, url string) bool {
	for _, f := range favs {
		if sameURL(f.URL, url) {
			return true
		}
	}
	return false
}

// OpenRadio implements Home: the radio view opens at the next draw (on page 1, sheets closed). It does
// nothing without a radio model.
func (h *home) OpenRadio() {
	if h.m.Radio == nil {
		return
	}
	h.radioAsked.Store(true)
	h.poke()
}

// openRadio opens the view. Display.Run only.
func (h *home) openRadio() {
	h.page, h.sheet, h.settings, h.cal = 0, nil, nil, nil
	if h.radio != nil {
		return
	}
	h.radio = &radioState{}
	if f := h.m.Radio.OnOpen; f != nil {
		f(true)
	}
	h.poke()
}

// closeRadio closes the view, back on page 1. Display.Run only.
func (h *home) closeRadio() {
	if h.radio == nil {
		return
	}
	h.radio, h.page = nil, 0
	if f := h.m.Radio.OnOpen; f != nil {
		f(false)
	}
	h.poke()
}

// queueToast shows s at the next draw; from any goroutine.
func (h *home) queueToast(s string) {
	s = i18n.T(s)
	h.toastMu.Lock()
	h.nextToast = s
	h.toastMu.Unlock()
	h.poke()
}

// radioGesture is a gesture while the view is open: a swipe to the left closes it, a hold on a
// button saves or asks; while the hold sheet is open only taps count.
func (h *home) radioGesture(g Gesture) {
	rs := h.radio
	if rs.hold != nil {
		return
	}
	switch g.Kind {
	case GestureSwipeLeft:
		h.closeRadio()
	case GestureHold:
		if !rs.drawn {
			return
		}
		for i, b := range rs.slots {
			if g.At.In(b.r) {
				h.radioHoldSlot(i, b)
				return
			}
		}
		for _, b := range rs.chips {
			if g.At.In(b.r) {
				h.radioSave(len(rs.favs), "", b.st)
				return
			}
		}
	}
}

// radioHoldSlot: an empty button saves the station playing at the end of the list, a used one opens
// the sheet that asks.
func (h *home) radioHoldSlot(i int, b radioButton) {
	rs := h.radio
	if !b.used {
		switch {
		case !rs.playing:
			h.queueToast(toastPlayFirst)
		case isFavorite(rs.favs, rs.cur.URL):
			h.queueToast(toastIsFavorite)
		default:
			h.radioSave(len(rs.favs), "", rs.cur)
		}
		return
	}
	hs := &radioHold{slot: i, was: b.st}
	var labels []radioRow
	if rs.playing && !isFavorite(rs.favs, rs.cur.URL) {
		hs.with = rs.cur
		labels = append(labels, radioRow{label: replaceLabel(CleanText(rs.cur.Name), radioSheet.Dx()-48-24), act: radioReplace})
	}
	labels = append(labels, radioRow{label: i18n.T("Entfernen"), act: radioRemove}, radioRow{label: i18n.T("Abbrechen"), act: radioCancel})
	hs.sheet = radioHoldSheet(len(labels))
	y := hs.sheet.Min.Y + radioHoldHead
	for k := range labels {
		labels[k].r = image.Rect(hs.sheet.Min.X+24, y, hs.sheet.Max.X-24, y+radioRowH)
		y += radioRowH + radioRowGap
	}
	hs.rows = labels
	rs.hold = hs
	h.poke()
}

// radioHoldSheet is the hold sheet for n rows: as wide as radioSheet and centred where it is, as tall
// as its head, the rows and the margin under them (three rows fill radioSheet).
func radioHoldSheet(n int) image.Rectangle {
	h := radioHoldHead + n*radioRowH + (n-1)*radioRowGap + radioHoldFoot
	top := (radioSheet.Min.Y+radioSheet.Max.Y)/2 - h/2
	return image.Rect(radioSheet.Min.X, top, radioSheet.Max.X, top+h)
}

// replaceLabel is "Durch <name> ersetzen" in width px of the row font: only the name is cut, so the
// verb always shows what the row does.
func replaceLabel(name string, width int) string {
	pre, post, _ := strings.Cut(i18n.T("Durch %s ersetzen"), "%s")
	f := Face(true, radioRowFont)
	if full := pre + name + post; fonts.MeasureString(f, full).Ceil() <= width {
		return full
	}
	rest := width - fonts.MeasureString(f, pre).Ceil() - fonts.MeasureString(f, post).Ceil() - 2 // 2: kerning across the joins
	return pre + Ellipsize(f, name, rest) + post
}

// radioTap is a tap while the view is open.
func (h *home) radioTap(p image.Point) {
	rs := h.radio
	if hs := rs.hold; hs != nil {
		if !p.In(hs.sheet) {
			rs.hold = nil
			h.poke()
			return
		}
		for _, row := range hs.rows {
			if !p.In(row.r) {
				continue
			}
			rs.hold = nil
			switch row.act {
			case radioReplace:
				h.radioSave(hs.slot, hs.was.URL, hs.with)
			case radioRemove:
				h.radioRemove(hs.slot, hs.was.URL)
			}
			h.poke()
			return
		}
		return
	}
	if !rs.drawn {
		return
	}
	m := h.m.Radio
	if rs.card {
		switch {
		case p.In(radioPlay):
			if rs.playing {
				h.radioRun(toastNoStop, m.Stop)
			} else {
				st := rs.cur
				h.radioRun(toastNoStart, func(ctx context.Context) error { return m.Play(ctx, st) })
			}
			return
		case p.In(radioMinus):
			h.radioStep(-1)
			return
		case p.In(radioPlus):
			h.radioStep(1)
			return
		}
	}
	if rs.favButton && p.In(radioFavButton) {
		h.radioSave(len(rs.favs), "", rs.cur)
		return
	}
	for _, b := range append(rs.slots[:len(rs.slots):len(rs.slots)], rs.chips...) {
		if !p.In(b.r) {
			continue
		}
		if !b.used {
			h.queueToast(toastHoldToSave)
			return
		}
		st := b.st
		h.radioRun(toastNoStart, func(ctx context.Context) error { return m.Play(ctx, st) })
		return
	}
}

// radioRun runs a command off the drawing goroutine; failed says it failed.
func (h *home) radioRun(failed string, f func(context.Context) error) {
	if f == nil {
		return
	}
	safego.Go("radio command", func() {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		if err := f(ctx); err != nil {
			h.queueToast(failed)
			return
		}
		h.poke()
	})
}

func (h *home) radioStep(delta int) {
	step := h.m.Radio.Step
	if step == nil {
		return
	}
	safego.Go("radio volume", func() {
		h.queueToast(i18n.F("Lautstärke %d", step(delta)))
	})
}

// radioSave saves st at slot (was: the address it held when drawn, "" to append) and tells how it went.
func (h *home) radioSave(slot int, was string, st config.RadioStation) {
	save := h.m.Radio.Save
	if save == nil {
		return
	}
	safego.Go("radio save", func() {
		err := save(slot, was, st)
		h.queueToast(radioOutcome(err, toastNotSaved, savedText(slot)))
	})
}

func (h *home) radioRemove(slot int, was string) {
	remove := h.m.Radio.Remove
	if remove == nil {
		return
	}
	safego.Go("radio remove", func() {
		h.queueToast(radioOutcome(remove(slot, was), toastNotRemoved, toastRemoved))
	})
}

// savedText is the toast of a station saved at slot: past the buttons it is only reached by voice.
func savedText(slot int) string {
	if slot >= RadioSlots {
		return i18n.F("Gespeichert – Platz %d, nur per Sprache", slot+1)
	}
	return toastSaved
}

func radioOutcome(err error, failed, ok string) string {
	switch {
	case err == nil:
		return ok
	case errors.Is(err, ErrRadioChanged):
		return toastChanged
	case errors.Is(err, ErrRadioDuplicate):
		return toastIsFavorite
	}
	return failed
}

// readRadio takes the model's state as the one drawn. Draw only.
func (h *home) readRadio() {
	m, rs := h.m.Radio, h.radio
	rs.drawn = true
	rs.favs = nil
	if m.Favorites != nil {
		rs.favs = append(rs.favs, m.Favorites()...)
	}
	rs.playing, rs.card, rs.cur, rs.title = false, false, config.RadioStation{}, ""
	if m.Playing != nil {
		if st, title, ok := m.Playing(); ok {
			rs.playing, rs.card, rs.cur, rs.title = true, true, st, title
		}
	}
	if !rs.playing && m.Last != nil {
		rs.cur, rs.card = m.Last()
	}
	rs.favButton = rs.playing && !isFavorite(rs.favs, rs.cur.URL)

	rs.slots = rs.slots[:0]
	for i := range RadioSlots {
		b := radioButton{r: radioSlotRect(i)}
		if i < len(rs.favs) {
			b.st, b.used = rs.favs[i], true
			b.on = rs.playing && sameURL(b.st.URL, rs.cur.URL)
		}
		rs.slots = append(rs.slots, b)
	}
	rs.chips = rs.chips[:0]
	if m.Recent != nil {
		for _, st := range m.Recent() {
			if len(rs.chips) == RadioRecent {
				break
			}
			if isFavorite(rs.favs, st.URL) {
				continue
			}
			rs.chips = append(rs.chips, radioButton{r: radioChipRect(len(rs.chips)), st: st, used: true,
				on: rs.playing && sameURL(st.URL, rs.cur.URL)})
		}
	}
}

// drawRadio draws the view over the whole canvas.
// drawRadio draws the view and returns the running timers it showed.
func (h *home) drawRadio(cv *image.RGBA, now time.Time) []timer.Timer {
	rs := h.radio
	h.readRadio()
	Background(cv)

	tf := Face(true, 24)
	DrawText(cv, tf, TextColor, i18n.T(radioTitle), radioLeft, radioTitleBase)
	cf := Face(false, 22)
	clock := now.Format("15:04")
	clockX := radioRight - fonts.MeasureString(cf, clock).Ceil()
	DrawText(cv, cf, SubTextColor, clock, clockX, radioTitleBase)
	timers := h.timers(maxTimerPills)
	drawTimers(cv, radioTimerRects(len(timers), radioLeft+fonts.MeasureString(tf, i18n.T(radioTitle)).Ceil(), clockX), timers, now)

	h.drawRadioCard(cv)

	lf := Face(true, 16)
	DrawText(cv, lf, SubTextColor, i18n.T("FAVORITEN"), radioSlotX[0], 74)
	for _, b := range rs.slots {
		h.drawRadioSlot(cv, b)
	}
	if len(rs.chips) > 0 {
		DrawText(cv, lf, SubTextColor, i18n.T("ZULETZT GEHÖRT"), radioChipX[0], 318)
	}
	for _, b := range rs.chips {
		h.drawRadioChip(cv, b)
	}
	h.drawPageDots(cv)
	if rs.hold != nil {
		h.drawRadioHold(cv)
	}
	return timers
}

// radioTimerRects are the places of n timer pills in the head, between the title (ending at titleX)
// and the clock (starting at clockX), next to the clock: as wide as on the tile pages while that fits,
// narrower for more.
func radioTimerRects(n, titleX, clockX int) []image.Rectangle {
	if n <= 0 {
		return nil
	}
	left, right := titleX+2*radioTimerGap, clockX-radioTimerGap
	w := min(sidebarRight-homeMargin, (right-left-(n-1)*radioTimerGap)/n)
	out := make([]image.Rectangle, n)
	x := right - n*w - (n-1)*radioTimerGap
	for i := range out {
		out[i] = image.Rect(x, radioTimerTop, x+w, radioTimerTop+timerPillH)
		x += w + radioTimerGap
	}
	return out
}

func (h *home) drawRadioCard(cv *image.RGBA) {
	rs := h.radio
	FillRoundOnBackground(cv, radioCard, radioCardRadius, GlassColor)
	cx := center(radioCard).X
	inner := radioCard.Dx() - 2*24
	if !rs.card {
		FillRound(cv, radioLogoAt, radioLogoBig/5, IconCircleColor)
		Icon(cv, "radio", center(radioLogoAt), 72, TextColor)
		f := Face(false, 22)
		for i, l := range titleLines(f, i18n.T(radioHint), inner, 2) {
			drawMid(cv, f, SubTextColor, l, cx, radioNameBase+i*30)
		}
		return
	}
	h.drawLogo(cv, rs.cur, radioLogoAt)
	nf := Face(true, 26)
	drawMid(cv, nf, TextColor, Ellipsize(nf, CleanText(rs.cur.Name), inner), cx, radioNameBase)
	sf := Face(false, 20)
	song := i18n.T(radioLastText)
	if rs.playing {
		song = CleanText(rs.title)
	}
	drawMid(cv, sf, SubTextColor, Ellipsize(sf, song, inner), cx, radioSongBase)

	for _, b := range []struct {
		r    image.Rectangle
		icon string
	}{{radioMinus, "minus"}, {radioPlus, "plus"}} {
		FillRound(cv, b.r, b.r.Dx()/2, IconCircleColor)
		Icon(cv, b.icon, center(b.r), 28, TextColor)
	}
	FillRound(cv, radioPlay, radioPlay.Dx()/2, TextColor)
	icon := "play"
	if rs.playing {
		icon = "stop"
	}
	Icon(cv, icon, center(radioPlay), 40, OnTextColor)

	if rs.favButton {
		r := radioFavButton
		FillRound(cv, r, r.Dy()/2, PillColor)
		f := Face(true, 18)
		w := fonts.MeasureString(f, i18n.T(radioFavText)).Ceil()
		x := cx - (w+28)/2
		Icon(cv, "star-outline", image.Pt(x+10, center(r).Y), 22, TextColor)
		DrawText(cv, f, TextColor, i18n.T(radioFavText), x+28, baselineIn(f, r))
	}
}

func (h *home) drawRadioSlot(cv *image.RGBA, b radioButton) {
	r := b.r
	cx := center(r).X
	nf := Face(true, 18)
	if !b.used {
		FillRoundOnBackground(cv, r, radioSlotRadius, radioEmptyColor)
		Icon(cv, "plus", image.Pt(cx, r.Min.Y+radioSlotLogoY+radioSlotLogo/2), 32, SubTextColor)
		f := Face(false, 16)
		drawMid(cv, f, SubTextColor, i18n.T(radioEmptyText), cx, r.Min.Y+radioSlotName)
		return
	}
	text := TextColor
	if b.on {
		FillRoundOnBackground(cv, r, radioSlotRadius, GlassOnColor)
		text = OnTextColor
	} else {
		FillRoundOnBackground(cv, r, radioSlotRadius, GlassColor)
	}
	lr := image.Rect(cx-radioSlotLogo/2, r.Min.Y+radioSlotLogoY, cx-radioSlotLogo/2+radioSlotLogo, r.Min.Y+radioSlotLogoY+radioSlotLogo)
	h.drawLogo(cv, b.st, lr)
	drawMid(cv, nf, text, Ellipsize(nf, CleanText(b.st.Name), r.Dx()-20), cx, r.Min.Y+radioSlotName)
}

func (h *home) drawRadioChip(cv *image.RGBA, b radioButton) {
	r := b.r
	text := TextColor
	if b.on {
		FillRoundOnBackground(cv, r, r.Dy()/2, GlassOnColor)
		text = OnTextColor
	} else {
		FillRoundOnBackground(cv, r, r.Dy()/2, PillColor)
	}
	y := r.Min.Y + (r.Dy()-radioChipLogo)/2
	lr := image.Rect(r.Min.X+10, y, r.Min.X+10+radioChipLogo, y+radioChipLogo)
	h.drawLogo(cv, b.st, lr)
	f := Face(true, 18)
	x := lr.Max.X + 12
	DrawText(cv, f, text, Ellipsize(f, CleanText(b.st.Name), r.Max.X-20-x), x, baselineIn(f, r))
}

func (h *home) drawRadioHold(cv *image.RGBA) {
	hs := h.radio.hold
	sh := hs.sheet
	drawSheetBase(cv, sh, sheetRadius)
	left := sh.Min.X + 24
	sf := Face(false, 18)
	DrawText(cv, sf, SubTextColor, i18n.F("Platz %d", hs.slot+1), left, sh.Min.Y+28)
	tf := Face(true, 24)
	DrawText(cv, tf, TextColor, Ellipsize(tf, CleanText(hs.was.Name), sh.Dx()-48), left, sh.Min.Y+56)
	bf := Face(true, radioRowFont)
	for _, row := range hs.rows {
		FillRound(cv, row.r, 14, buttonColor)
		c := TextColor
		switch row.act {
		case radioRemove:
			c = radioRemoveColor
		case radioCancel:
			c = SubTextColor
		}
		drawMid(cv, bf, c, Ellipsize(bf, row.label, row.r.Dx()-24), center(row.r).X, baselineIn(bf, row.r))
	}
}

// drawLogo draws st's logo into r (square), or glass with its initials when there is none.
func (h *home) drawLogo(cv *image.RGBA, st config.RadioStation, r image.Rectangle) {
	if img := h.logo(st.Logo, r.Dx()); img != nil {
		draw.Draw(cv, r, img, image.Point{}, draw.Over)
		return
	}
	FillRound(cv, r, logoRadius(r.Dx()), IconCircleColor)
	f := Face(true, float64(max(10, r.Dx()*3/8)))
	s := initials(CleanText(st.Name))
	drawMid(cv, f, TextColor, Ellipsize(f, s, r.Dx()-4), center(r).X, baselineIn(f, r))
}

func logoRadius(size int) int { return max(4, size/5) }

// logo is the logo at url scaled to size square with rounded corners, or nil while there is none.
// Scaled copies are kept (at most 32); a logo that is not there yet is asked for again at every draw.
func (h *home) logo(url string, size int) *image.RGBA {
	url = strings.TrimSpace(url)
	if url == "" || h.m.Radio.Logo == nil {
		return nil
	}
	k := logoKey{url, size}
	if img, ok := h.logos[k]; ok {
		return img
	}
	src, ok := h.m.Radio.Logo(url)
	if !ok || src == nil || src.Bounds().Empty() {
		return nil
	}
	img := roundScaled(src, size, logoRadius(size))
	if h.logos == nil || len(h.logos) >= radioLogoKeep {
		h.logos = make(map[logoKey]*image.RGBA)
	}
	h.logos[k] = img
	return img
}

// roundScaled scales src to size square and makes its corners transparent (radius), so it is drawn
// with draw.Over.
func roundScaled(src image.Image, size, radius int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.ApproxBiLinear.Scale(out, out.Rect, src, src.Bounds(), draw.Src, nil)
	radius = min(radius, size/2)
	if radius <= 0 {
		return out
	}
	m := cornerMasks(radius)
	at := [4]image.Point{{0, 0}, {size - radius, 0}, {0, size - radius}, {size - radius, size - radius}}
	for k, p := range at {
		for y := 0; y < radius; y++ {
			for x := 0; x < radius; x++ {
				a := uint32(m[k].Pix[y*radius+x])
				i := out.PixOffset(p.X+x, p.Y+y)
				for j := 0; j < 4; j++ { // premultiplied: every channel scales with the coverage
					out.Pix[i+j] = uint8(uint32(out.Pix[i+j]) * a / 255)
				}
			}
		}
	}
	return out
}

// drawMid draws s with its middle at x.
func drawMid(cv *image.RGBA, f font.Face, c color.Color, s string, x, baseline int) {
	DrawText(cv, f, c, s, x-fonts.MeasureString(f, s).Ceil()/2, baseline)
}

// baselineIn is the baseline that centers f's line in r.
func baselineIn(f font.Face, r image.Rectangle) int {
	m := f.Metrics()
	return r.Min.Y + (r.Dy()-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
}

// initials stand for a station without a logo, as on the settings page (app.js initials): the first
// characters of the first two words, or the first two of a single word, in capitals ("SWR3" → "SW",
// "89.0 RTL" → "8R"); "?" for none. Words are split at what JavaScript counts as white space, and
// the capitals follow its toUpperCase, which also turns "ß" into "SS".
func initials(name string) string {
	words := strings.FieldsFunc(name, jsSpace)
	var rs []rune
	switch len(words) {
	case 0:
		return "?"
	case 1:
		rs = []rune(words[0])
		rs = rs[:min(2, len(rs))]
	default:
		rs = []rune{[]rune(words[0])[0], []rune(words[1])[0]}
	}
	var b strings.Builder
	for _, r := range rs {
		if s, ok := jsUpperSpecial[r]; ok {
			b.WriteString(s)
			continue
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// jsSpace is JavaScript's white space and line terminators (String.prototype.trim, \s).
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// jsUpperSpecial are the capitals of toUpperCase that are more than one character (Unicode's
// SpecialCasing, unconditional, the letters a station name may start with).
var jsUpperSpecial = map[rune]string{
	'ß': "SS", 'ŉ': "ʼN", 'ǰ': "J̌", 'ΐ': "Ϊ́", 'ΰ': "Ϋ́", 'և': "ԵՒ",
	'ﬀ': "FF", 'ﬁ': "FI", 'ﬂ': "FL", 'ﬃ': "FFI", 'ﬄ': "FFL", 'ﬅ': "ST", 'ﬆ': "ST",
}
