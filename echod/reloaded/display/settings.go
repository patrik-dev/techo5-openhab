package display

import (
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"

	"rsc.io/qr"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// SettingsModel is what the settings sheet shows and changes (device.settingsCtl). Brightness is
// 1-10, the volume 0-10. SetBrightness is called on the drawing goroutine and must not block;
// SetVolume and SetNight are called from a goroutine of their own. WebURL is the configuration
// page's address ("" without a network); LoginCode issues a new login code, valid until until. With
// WebURL nil the page is off: the sheet shows neither address nor code.
type SettingsModel struct {
	Brightness    func() int
	SetBrightness func(n int)
	Volume        func() int
	SetVolume     func(n int)
	Night         func() (on bool, from, to string)
	SetNight      func(on bool)
	WebURL        func() string
	LoginCode     func() (code string, until time.Time)
}

// The settings sheet: the gear at the top of the sidebar opens it over the panel. Like the detail
// sheet it is a state of the control panel, not a scene of its own.
const (
	settingsIdleAfter = 30 * time.Second // without a touch the sheet closes
	gearSize          = 32
	settingsTitleBase = 80
	settingsLabelX    = 152
	settingsLabelSize = 24
	settingsCtlX      = 296 // where the controls (and the address) start
	settingsSegW      = 32  // a level segment's tap area across
	settingsTextMaxX  = 680 // the address and code end here, left of the QR code
	addressBase       = 362
	codeBase          = 414
	codeTextSize      = 28
	qrQuiet           = 4 // modules of white around the QR code
	levelMax          = 10

	noNetworkText   = "Kein Netzwerk"
	webOffText      = "Webseite ist ausgeschaltet"
	codeExpiredText = "Code abgelaufen"
)

var (
	gearCenter    = image.Pt(276, 36)
	gearZone      = image.Rect(252, 12, 300, 60)
	settingsRect  = image.Rect(120, 30, 840, 450)
	settingsClose = image.Rect(768, 46, 824, 102)

	switchOnColor = OnIconColor
	knobColor     = color.NRGBA{R: 255, G: 255, B: 255, A: 255}

	// settingsLabels are the rows' names, top to bottom.
	settingsLabels = [4]string{"Helligkeit", "Lautstärke", "Nachtmodus", "Webseite"}
)

// levelRow is a row of "−", ten segments and "+".
type levelRow struct {
	Minus, Plus image.Rectangle
	Segs        [levelMax]image.Rectangle // segment k sets level k+1
}

// settingsGeom is where the sheet's parts go.
type settingsGeom struct {
	Rect, Close image.Rectangle
	Rows        [2]levelRow     // brightness (centered on y 120), volume (y 200)
	Night       image.Rectangle // the switch, centered on y 280
	Web         image.Rectangle // the address and the code
	QR          image.Rectangle // white, with the code and its quiet zone inside
}

// settingsLayout: glass (120,30)-(840,450), close (768,46) 56x56; labels at x 152; "−" 56x56 at
// x 296, ten segments 32 across from x 360, "+" at x 688; the night switch 96x56 at x 296; the
// address and code x 296-680 on y 330-430; the QR code 120x120 at (696,320).
func settingsLayout() settingsGeom {
	g := settingsGeom{
		Rect:  settingsRect,
		Close: settingsClose,
		Night: image.Rect(settingsCtlX, 280-28, settingsCtlX+96, 280+28),
		Web:   image.Rect(settingsCtlX, 336, settingsTextMaxX, 424),
		QR:    image.Rect(696, 320, 816, 440),
	}
	for i, cy := range []int{120, 200} {
		r := &g.Rows[i]
		r.Minus = image.Rect(settingsCtlX, cy-28, settingsCtlX+56, cy+28)
		x := r.Minus.Max.X + 8
		for k := range r.Segs {
			r.Segs[k] = image.Rect(x, cy-28, x+settingsSegW, cy+28)
			x += settingsSegW
		}
		r.Plus = image.Rect(x+8, cy-28, x+8+56, cy+28)
	}
	return g
}

// settingsState is the open sheet: the login code issued when it opened, and what was drawn last
// (a tap acts on the values the person saw).
type settingsState struct {
	code  string
	until time.Time

	bright, vol int
	night       bool
	drawnNight  string
	drawnURL    string
	drawnCode   string
}

// openSettings opens the sheet and issues a login code for it.
func (h *home) openSettings() {
	h.sheet = nil
	s := &settingsState{}
	if h.m.Settings.WebURL != nil && h.m.Settings.LoginCode != nil {
		s.code, s.until = h.m.Settings.LoginCode()
	}
	h.settings = s
	h.readSettings()
	h.poke()
}

// readSettings takes the model's values as the ones shown.
func (h *home) readSettings() {
	m, s := h.m.Settings, h.settings
	s.bright = clampLevel(m.Brightness(), 1)
	s.vol = clampLevel(h.volSet.shown(m.Volume()), 0)
	on, from, to := m.Night()
	s.night, s.drawnNight = h.nightSet.shown(on), CleanText(from)+"–"+CleanText(to)
}

// pendingSet hands a value the sheet asked for to a slow setter (SetVolume, SetNight) on a goroutine
// of its own, one call at a time and the last value asked for last: taps faster than the setter are
// not applied out of order, and until the setter has caught up the sheet shows (and the next tap acts
// on) the value asked for, not the model's old one. The zero value is ready.
type pendingSet[T any] struct {
	mu   sync.Mutex
	busy bool          // a goroutine is applying values
	want T             // the last value asked for
	next bool          // want is not handed to the setter yet
	idle chan struct{} // closed when busy goes false again
}

// set asks for v: apply gets it on the goroutine named name, and done is called once that goroutine
// has applied every value asked for (once per drain, not once per value).
func (p *pendingSet[T]) set(name string, v T, apply func(T), done func()) {
	p.mu.Lock()
	p.want, p.next = v, true
	if p.busy {
		p.mu.Unlock()
		return
	}
	p.busy, p.idle = true, make(chan struct{})
	p.mu.Unlock()
	safego.Go(name, func() {
		ended := false
		defer func() {
			if !ended { // apply panicked: a value asked for meanwhile is dropped, the next set starts afresh
				p.mu.Lock()
				p.busy, p.next = false, false
				close(p.idle)
				p.mu.Unlock()
			}
			done()
		}()
		for {
			p.mu.Lock()
			if !p.next {
				p.busy = false // with the check, so that a set right now starts a new goroutine
				close(p.idle)
				p.mu.Unlock()
				ended = true
				return
			}
			v := p.want
			p.next = false
			p.mu.Unlock()
			apply(v)
		}
	})
}

// idled is closed once no value is being applied (at once if none is).
func (p *pendingSet[T]) idled() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.busy {
		c := make(chan struct{})
		close(c)
		return c
	}
	return p.idle
}

// shown is the value to show: the one asked for while it is being applied, else model. A change made
// elsewhere (the hardware buttons, the web page) shows only once the setter has returned.
func (p *pendingSet[T]) shown(model T) T {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy {
		return p.want
	}
	return model
}

func clampLevel(n, lowest int) int { return min(max(n, lowest), levelMax) }

func (h *home) closeSettings() {
	h.settings = nil
	h.poke()
}

// settingsTap handles a tap while the sheet is open: close and a tap outside the glass close it, the
// controls change their value (from the one drawn), the rest of the glass does nothing.
func (h *home) settingsTap(p image.Point) {
	g, m, s := settingsLayout(), h.m.Settings, h.settings
	switch {
	case p.In(g.Close), !p.In(g.Rect):
		h.closeSettings()
		return
	case p.In(g.Night):
		s.night = !s.night
		h.nightSet.set("settings night", s.night, m.SetNight, h.poke)
		return
	}
	if n, ok := levelTap(g.Rows[0], p, s.bright, 1); ok {
		if n != s.bright {
			s.bright = n
			m.SetBrightness(n)
			h.poke()
		}
		return
	}
	if n, ok := levelTap(g.Rows[1], p, s.vol, 0); ok && n != s.vol {
		s.vol = n
		h.volSet.set("settings volume", n, m.SetVolume, h.poke)
	}
}

// levelTap is the level a tap at p on row asks for, from the level cur drawn: a segment its own,
// "−" and "+" one less or more (not below lowest or above 10); ok is false off the row.
func levelTap(row levelRow, p image.Point, cur, lowest int) (n int, ok bool) {
	switch {
	case p.In(row.Minus):
		return clampLevel(cur-1, lowest), true
	case p.In(row.Plus):
		return clampLevel(cur+1, lowest), true
	}
	for k, r := range row.Segs {
		if p.In(r) {
			return clampLevel(k+1, lowest), true
		}
	}
	return cur, false
}

// drawGear draws the gear that opens the sheet.
func drawGear(cv *image.RGBA) {
	Icon(cv, "cog-outline", gearCenter, gearSize, TextColor)
}

// drawSettings draws the sheet over the panel.
func (h *home) drawSettings(cv *image.RGBA, now time.Time) {
	g, m, s := settingsLayout(), h.m.Settings, h.settings
	h.readSettings()
	drawSheetBase(cv, g.Rect, sheetRadius)
	FillRound(cv, g.Close, g.Close.Dx()/2, IconCircleColor)
	Icon(cv, "close", center(g.Close), closeIconSize, TextColor)
	tf := Face(true, sheetTitleSize)
	DrawText(cv, tf, TextColor, i18n.T("Einstellungen"), settingsLabelX, settingsTitleBase)

	lf := Face(false, settingsLabelSize)
	label := func(i, cy int) {
		DrawText(cv, lf, TextColor, Ellipsize(lf, i18n.T(settingsLabels[i]), settingsCtlX-8-settingsLabelX), settingsLabelX,
			cy+lf.Metrics().Ascent.Ceil()/2-2)
	}
	for i, row := range g.Rows {
		label(i, center(row.Minus).Y)
		level := s.bright
		if i == 1 {
			level = s.vol
		}
		drawLevelRow(cv, row, level)
	}

	label(2, center(g.Night).Y)
	drawSwitch(cv, g.Night, s.night)
	DrawText(cv, lf, SubTextColor, s.drawnNight, g.Night.Max.X+16, center(g.Night).Y+lf.Metrics().Ascent.Ceil()/2-2)

	DrawText(cv, lf, TextColor, Ellipsize(lf, i18n.T(settingsLabels[3]), settingsCtlX-8-settingsLabelX), settingsLabelX, addressBase)
	s.drawnURL, s.drawnCode = i18n.T(webOffText), ""
	if m.WebURL == nil {
		DrawText(cv, lf, SubTextColor, Ellipsize(lf, s.drawnURL, g.Web.Dx()), g.Web.Min.X, addressBase)
		return
	}
	url := m.WebURL()
	s.drawnURL = i18n.T(noNetworkText)
	if url != "" {
		s.drawnURL = Ellipsize(lf, CleanText(url), g.Web.Dx())
		drawQR(cv, g.QR, url)
	}
	DrawText(cv, lf, TextColor, s.drawnURL, g.Web.Min.X, addressBase)
	if s.code != "" {
		cf := Face(true, codeTextSize)
		s.drawnCode = Ellipsize(cf, codeText(s.code, s.until, now), g.Web.Dx())
		DrawText(cv, cf, TextColor, s.drawnCode, g.Web.Min.X, codeBase)
	}
}

// drawLevelRow draws "−", the ten segments (lit up to level) and "+".
func drawLevelRow(cv *image.RGBA, row levelRow, level int) {
	for _, b := range []struct {
		r    image.Rectangle
		icon string
	}{{row.Minus, "minus"}, {row.Plus, "plus"}} {
		FillRound(cv, b.r, b.r.Dx()/2, IconCircleColor)
		Icon(cv, b.icon, center(b.r), 28, TextColor)
	}
	for k, r := range row.Segs {
		c := segOffColor
		if k < level {
			c = TextColor
		}
		bar := image.Rect(r.Min.X+4, center(r).Y-8, r.Max.X-4, center(r).Y+8)
		FillRound(cv, bar, 6, c)
	}
}

// drawSwitch draws an on/off switch: yellow with the knob right when on, glass with it left when off.
func drawSwitch(cv *image.RGBA, r image.Rectangle, on bool) {
	bg, kx := buttonColor, r.Min.X+r.Dy()/2
	if on {
		bg, kx = switchOnColor, r.Max.X-r.Dy()/2
	}
	FillRound(cv, r, r.Dy()/2, bg)
	const knob = 44
	k := image.Rect(kx-knob/2, center(r).Y-knob/2, kx+knob/2, center(r).Y+knob/2)
	FillRound(cv, k, knob/2, knobColor)
}

// codeText is "Code 123 456 · noch 4 min" (the minutes left rounded up), or that it expired.
func codeText(code string, until, now time.Time) string {
	rem := until.Sub(now)
	if rem <= 0 {
		return i18n.T(codeExpiredText)
	}
	if len(code) == 6 {
		code = code[:3] + " " + code[3:]
	}
	return i18n.F("Code %s · noch %d min", code, int((rem+time.Minute-1)/time.Minute))
}

// settingsNext is how long until the open sheet must be drawn again by itself: when it closes, or
// when the code's minutes shown change.
func (h *home) settingsNext(now time.Time) time.Duration {
	next := h.lastTouch.Add(settingsIdleAfter).Sub(now)
	if s := h.settings; s.code != "" {
		if rem := s.until.Sub(now); rem > 0 {
			mins := (rem + time.Minute - 1) / time.Minute
			if d := rem - (mins-1)*time.Minute; d < next {
				next = d
			}
		}
	}
	return next
}

// drawQR draws text as a QR code on white inside box, as large as whole pixels per module allow
// with a quiet zone of 4 modules, centered. Nothing is drawn if it does not fit at 2 px a module.
func drawQR(cv *image.RGBA, box image.Rectangle, text string) {
	var c *qr.Code
	for _, level := range []qr.Level{qr.M, qr.L} {
		if code, err := qr.Encode(text, level); err == nil && min(box.Dx(), box.Dy())/(code.Size+2*qrQuiet) >= 2 {
			c = code
			break
		}
	}
	if c == nil {
		return
	}
	px := min(box.Dx(), box.Dy()) / (c.Size + 2*qrQuiet)
	draw.Draw(cv, box, image.NewUniform(color.White), image.Point{}, draw.Src)
	side := c.Size * px
	at := box.Min.Add(image.Pt((box.Dx()-side)/2, (box.Dy()-side)/2))
	black := image.NewUniform(color.Black)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				m := image.Rect(at.X+x*px, at.Y+y*px, at.X+(x+1)*px, at.Y+(y+1)*px)
				draw.Draw(cv, m, black, image.Point{}, draw.Src)
			}
		}
	}
}
