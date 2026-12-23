package display

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display/hyph"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

const (
	toastFor        = 2500 * time.Millisecond // how long a toast stays
	pageBackAfter   = 60 * time.Second        // without a touch, back to page 1
	disconnectAfter = 30 * time.Second        // "openHAB getrennt" once the stream is down longer
	commandTimeout  = 10 * time.Second        // a tap's command gives up after this

	emptyText      = "Keine Kacheln eingerichtet"
	loadingText    = "Kacheln werden geladen …"
	triggeredText  = "Ausgelöst"
	pendingText    = "…"
	disconnectText = "openHAB getrennt"
)

var (
	onSubTextColor = color.NRGBA{R: 0x11, G: 0x11, B: 0x11, A: 166} // a state on a bright tile
	toastColor     = color.NRGBA{R: 0x15, G: 0x17, B: 0x1c, A: 235}
	dotColor       = color.NRGBA{R: 255, G: 255, B: 255, A: 90}
)

// shutterCmds are a rollershutter's zone commands, left to right, and their icons.
var (
	shutterCmds  = [3]string{"UP", "STOP", "DOWN"}
	shutterIcons = [3]string{"chevron-up", "stop", "chevron-down"}
)

// HomeModel is what the control panel shows and switches. Timers, Music and OpenPlayer may be nil
// (no timer pills, no music pill, a tap on the music pill opens nothing); Weather and Cmd may be
// nil (no weather line; taps switch nothing). MusicChanged, if set, signals that what Music returns
// changed (the panel is its only reader). Columns and Rows of 0 mean 4x2. Loading says the tiles
// are still being resolved and come later through Home.SetTiles (until then the tile area reads
// "Kacheln werden geladen …" instead of "Keine Kacheln eingerichtet"). Settings, if set, puts a gear
// beside the clock that opens the settings sheet; nil means no gear. Radio, if set, gives the panel a
// radio view, opened by a swipe to the right on the first page (or Home.OpenRadio); nil means none.
// Calendar, if set, gives the panel a calendar page behind the last tile page, opened by a swipe to
// the left there while Calendar.Available says so; nil means none.
type HomeModel struct {
	Tiles      []panel.Tile
	Loading    bool
	Store      *panel.Store
	Cmd        *panel.Commander
	Weather    *panel.WeatherSource
	Power      []config.PowerItem
	Timers     func() []timer.Timer
	Music      func() (t music.Track, playing bool)
	OpenPlayer func()
	// MusicChanged may be nil (the music pill then follows at the next redraw).
	MusicChanged <-chan struct{}
	Columns      int
	Rows         int
	Settings     *SettingsModel
	Radio        *RadioModel
	Calendar     *CalendarModel
	// Notice is the message of the house ("" for none), shown as an orange pill that OpenNotice opens;
	// NoticeChanged signals a change. nil: none.
	Notice        func() string
	OpenNotice    func()
	NoticeChanged <-chan struct{}
}

// Home is the control panel scene (NewHome). SetTiles swaps its tiles in, from any goroutine: they
// are taken over at the next draw (a tap goes to the tiles that were drawn), on page 1. OpenRadio
// opens the radio view at the next draw, from any goroutine (nothing without HomeModel.Radio).
type Home interface {
	Scene
	SetTiles(tiles []panel.Tile)
	OpenRadio()
}

type home struct {
	m       HomeModel
	geom    homeGeom
	now     func() time.Time // the time of taps and gestures
	ready   chan struct{}
	stopped chan struct{} // closed when the signal merger ended

	tilesMu   sync.Mutex
	nextTiles []panel.Tile // SetTiles' tiles, taken over by the next Draw
	hasNext   bool

	radioAsked atomic.Bool // OpenRadio was called; the next Draw opens the view
	pending    atomic.Bool // poked since the last Draw that drew the panel as it is (not a slide's frame)

	toastMu   sync.Mutex
	nextToast string // a toast from a radio command, taken over by the next Draw

	// Only from Display.Run (Draw, Tap, Gesture).
	page       int
	lastTouch  time.Time
	toast      string
	toastUntil time.Time
	musicShown bool   // the music pill was drawn, so a tap there opens the player
	musicIcon  string // the icon and text the music pill was drawn with
	musicLabel string
	noticeOn   bool                  // the message's pill was drawn
	sheet      *sheetState           // the open detail sheet, nil when closed
	settings   *settingsState        // the open settings sheet, nil when closed
	labels     map[labelKey][]string // tile names as wrapLabel broke them, emptied with the tiles
	radio      *radioState           // the open radio view, nil when closed
	cal        *calState             // the open calendar page, nil when closed
	logos      map[logoKey]*image.RGBA
	animOK     bool      // Animate's last word: the canvas holds the last picture, on a lit screen
	shown      shownPage // what the last picture showed
	slide      slide     // the page slide, running or not

	// The settings sheet's volume and night changes on their way to the model (kept past the sheet:
	// one reopened at once still shows what was asked).
	volSet   pendingSet[int]
	nightSet pendingSet[bool]
}

// labelKey is a tile name broken into at most lines lines of width pixels (in the name's face).
type labelKey struct {
	s     string
	width int
	lines int
}

// maxLabels bounds the wrapped names kept (at most 40 tiles, each wrapped one to three ways).
const maxLabels = 256

// wrapped is wrapLabel(Face(true, nameSize), s, width, lines), worked out once per name and width.
// Draw only.
func (h *home) wrapped(s string, width, lines int) []string {
	k := labelKey{s, width, lines}
	if l, ok := h.labels[k]; ok {
		return l
	}
	if h.labels == nil || len(h.labels) >= maxLabels {
		h.labels = make(map[labelKey][]string)
	}
	l := wrapLabel(Face(true, nameSize), s, width, lines)
	h.labels[k] = l
	return l
}

// NewHome is the control panel, the idle picture: clock, date, timers, music, weather and power on
// the left, the tiles in pages on the right. A tap switches a tile (in a goroutine, through
// m.Cmd), a sideways swipe turns the page, and after 60 s without a touch it is back on page 1. It
// is drawn again when a state, the weather or a command's outcome changes (Notifier), every second
// while a timer runs and else at the full minute.
//
// The panel is the only reader of m.Store's, m.Cmd's and m.Weather's change signals (each has a
// buffer of one): make one NewHome per Store. A goroutine merges those signals until ctx ends.
func NewHome(ctx context.Context, m HomeModel) Home {
	if m.Columns == 0 {
		m.Columns = 4
	}
	if m.Rows == 0 {
		m.Rows = 2
	}
	if m.Store == nil {
		m.Store = panel.NewStore(nil)
	}
	h := &home{m: m, geom: homeLayout(m.Columns, m.Rows), now: time.Now,
		ready: make(chan struct{}, 1), stopped: make(chan struct{}), slide: slide{last: -1}}
	var cmd, weather, radio, cal <-chan struct{}
	if m.Cmd != nil {
		cmd = m.Cmd.Changed()
	}
	if m.Weather != nil {
		weather = m.Weather.Changed()
	}
	if m.Radio != nil {
		radio = m.Radio.Changed
	}
	if m.Calendar != nil {
		cal = m.Calendar.Changed
	}
	safego.Go("panel forward", func() { h.forward(ctx, m.Store.Changed(), cmd, weather, m.MusicChanged, m.NoticeChanged, radio, cal) })
	safego.Go("panel hyphenation", func() { hyph.German() }) // parsed off the drawing goroutine, before the first names
	return h
}

// forward turns every signal from the store, the commander, the weather, the music, the radio and the
// calendar into one on ready, until ctx ends.
func (h *home) forward(ctx context.Context, store, cmd, weather, music, notice, radio, cal <-chan struct{}) {
	defer close(h.stopped)
	for {
		select {
		case <-ctx.Done():
			return
		case <-store:
		case <-cmd:
		case <-weather:
		case <-music:
		case <-notice:
		case <-radio:
		case <-cal:
		}
		h.poke()
	}
}

// SetTiles implements Home.
func (h *home) SetTiles(tiles []panel.Tile) {
	h.tilesMu.Lock()
	h.nextTiles, h.hasNext = append([]panel.Tile(nil), tiles...), true
	h.tilesMu.Unlock()
	h.poke()
}

// takeTiles takes over tiles given by SetTiles and reports whether there were any. Draw only. An open
// radio view, its hold sheet and its time stay as they are (P8-PF4), and so does an open calendar page
// (P9-R12): the tiles come again every 30 s while openHAB is down.
func (h *home) takeTiles() bool {
	h.tilesMu.Lock()
	defer h.tilesMu.Unlock()
	if !h.hasNext {
		return false
	}
	h.m.Tiles, h.m.Loading, h.hasNext, h.nextTiles = h.nextTiles, false, false, nil
	h.page, h.sheet, h.labels = 0, nil, nil
	return true
}

func (h *home) poke() {
	h.pending.Store(true)
	notify(h.ready)
}

func (*home) Priority() Priority { return Idle }

// Ready implements Notifier.
func (h *home) Ready() <-chan struct{} { return h.ready }

func (h *home) perPage() int { return len(h.geom.Tiles) }

func (h *home) pages() int { return max(1, (len(h.m.Tiles)+h.perPage()-1)/h.perPage()) }

// Tap switches the tile under p (a shutter by its ▲■▼ zones; the rest of a shutter tile opens its
// detail sheet), opens the player from the music pill or the settings from the gear. It never
// closes the panel.
func (h *home) Tap(p image.Point) bool {
	h.lastTouch = h.now()
	h.endSlide(true) // at the page it slides to, which the tap is hit-tested on
	if h.radio != nil {
		h.radioTap(p)
		return false
	}
	if h.cal != nil {
		return false // taps do nothing on the calendar page
	}
	if h.settings != nil {
		h.settingsTap(p)
		return false
	}
	if h.sheet != nil {
		h.sheetTap(p)
		return false
	}
	if h.m.Settings != nil && p.In(gearZone) {
		h.openSettings()
		return false
	}
	if h.noticeOn && p.In(h.geom.Timers[0]) {
		h.m.OpenNotice()
		return false
	}
	if p.In(h.geom.Music) {
		if h.musicShown && h.m.OpenPlayer != nil {
			h.m.OpenPlayer()
		}
		return false
	}
	for i, r := range h.geom.Tiles {
		if !p.In(r) {
			continue
		}
		n := h.page*h.perPage() + i
		if n >= len(h.m.Tiles) {
			return false
		}
		t := h.m.Tiles[n]
		if t.ReadOnly {
			return false // a Group: shown with a lock, nothing to send
		}
		cmd := ""
		if t.Kind == panel.KindRollershutter {
			for k, z := range h.geom.zones(r) {
				if p.In(z) {
					cmd = shutterCmds[k]
				}
			}
			if cmd == "" { // the rest of a shutter tile opens its sheet (P4-R3)
				h.openSheetAt(p)
				return false
			}
		}
		if t.Kind == panel.KindDimmer { // a dimmer's brightness is on its sheet (P6-R-dimmer)
			h.openSheetAt(p)
			return false
		}
		if h.m.Cmd == nil {
			return false
		}
		if t.Kind != panel.KindRollershutter {
			raw, _ := h.m.Store.Get(t.Item)
			cmd, _ = panel.TapCommand(t, raw)
		}
		if cmd != "" {
			safego.Go("panel tap", func() { h.send(t, cmd) })
		}
		return false
	}
	return false
}

// send runs a tap's command off the drawing goroutine; its outcome comes back through the
// commander's signal and toast.
func (h *home) send(t panel.Tile, cmd string) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	h.m.Cmd.Do(ctx, t, cmd)
}

// Gesture turns the page on a sideways swipe (not past the first or last), and opens the detail
// sheet of the tile a finger is held on. A swipe to the right on the first page opens the radio view
// (with a radio model), one to the left closes it. A swipe to the left on the last page opens the
// calendar page (while there is one), one to the right there closes it. While a sheet (detail, settings or the radio's)
// is open only taps count (they touch it, so it stays); swipes, holds and the release of the hold
// that opened it do nothing.
func (h *home) Gesture(g Gesture) bool {
	h.lastTouch = h.now()
	h.endSlide(true) // a new swipe slides on from the page this one slides to
	if h.radio != nil {
		h.radioGesture(g)
		return false
	}
	if h.cal != nil {
		h.calGesture(g)
		return false
	}
	if h.sheet != nil || h.settings != nil {
		return false
	}
	switch g.Kind {
	case GestureHold:
		if h.m.Settings != nil && g.At.In(gearZone) {
			h.openSettings() // a firm press on the gear counts as a tap
			return false
		}
		h.openSheetAt(g.At)
	case GestureSwipeLeft:
		if h.page < h.pages()-1 {
			h.page++
			h.poke()
		} else if h.calAvailable() {
			h.openCal()
		}
	case GestureSwipeRight:
		if h.page > 0 {
			h.page--
			h.poke()
		} else if h.m.Radio != nil {
			h.openRadio()
		}
	}
	return false
}

// disconnected reports whether the event stream has been down for more than 30 s at now.
func (h *home) disconnected(now time.Time) bool {
	ok, since := h.m.Store.Connected()
	return !ok && !since.IsZero() && now.Sub(since) > disconnectAfter
}

// Draw draws the panel. When the page changed since the last picture (a swipe, the return to page 1)
// and Animate allowed it, the new page slides in over a few draws (slide.go).
func (h *home) Draw(cv *image.RGBA, now time.Time) time.Duration {
	if h.slide.running {
		// Something changed while sliding (a state, the weather): the slide's last frame is the
		// panel drawn anew rather than the page as drawn when it began.
		over := !now.Before(h.slide.start.Add(slideFor))
		if h.animOK && !(over && h.pending.Load()) {
			return h.slideFrame(cv, now)
		}
		h.endSlide(!over)
	}
	h.pending.Store(false)
	now = now.In(time.Local)
	taken := h.takeTiles()
	if h.radioAsked.Swap(false) {
		h.lastTouch = h.now()
		h.openRadio()
	}
	if h.m.Cmd != nil {
		if t, ok := h.m.Cmd.TakeToast(); ok {
			h.toast, h.toastUntil = i18n.T(t), now.Add(toastFor)
		}
	}
	h.toastMu.Lock()
	if h.nextToast != "" {
		h.toast, h.toastUntil, h.nextToast = h.nextToast, now.Add(toastFor), ""
	}
	h.toastMu.Unlock()
	if h.toast != "" && !now.Before(h.toastUntil) {
		h.toast = ""
	}
	if h.page != 0 && now.Sub(h.lastTouch) >= pageBackAfter {
		h.page = 0
	}
	h.page = min(h.page, h.pages()-1)
	if h.sheet != nil && now.Sub(h.lastTouch) >= sheetIdleAfter {
		h.sheet = nil
	}
	if h.settings != nil && now.Sub(h.lastTouch) >= settingsIdleAfter {
		h.settings = nil
	}
	if h.radio != nil {
		if now.Sub(h.lastTouch) >= pageBackAfter {
			h.closeRadio()
		} else if h.radio.hold != nil && now.Sub(h.lastTouch) >= sheetIdleAfter {
			h.radio.hold = nil
		}
	}
	if h.cal != nil && (now.Sub(h.lastTouch) >= pageBackAfter || !h.calAvailable()) {
		h.cal = nil // page 1 after a while (above); where it was when the page went away
	}
	from, to := h.shown, h.shownNow()
	h.shown = to
	if h.animOK && !taken && from.slidesTo(to) {
		return h.startSlide(cv, now, from, to)
	}
	h.slide.last = -1
	return h.paint(cv, now)
}

// paint draws the panel as it is now (Draw has brought it up to date) and says when it wants to be
// drawn again.
func (h *home) paint(cv *image.RGBA, now time.Time) time.Duration {
	if h.radio != nil || h.cal != nil {
		var timers []timer.Timer
		if h.radio != nil {
			timers = h.drawRadio(cv, now)
		} else {
			timers = h.drawCalendar(cv, now)
		}
		if h.toast != "" {
			h.drawToast(cv, radioToast)
		}
		return h.next(now, timers)
	}

	Background(cv)
	h.drawTiles(cv, now) // first: the tile surfaces are laid on the bare background (FillRoundOnBackground)
	timers := h.drawSidebar(cv, now)
	h.drawPageDots(cv) // under a sheet, dimmed with the page
	box := h.geom.Toast
	if h.m.Settings != nil {
		drawGear(cv)
	}
	if h.sheet != nil {
		h.drawSheet(cv, now)
		box = sheetToast
	}
	if h.settings != nil {
		// A toast would cover the address and code; it waits out its time unseen.
		h.drawSettings(cv, now)
	} else if h.toast != "" {
		h.drawToast(cv, box)
	}
	return h.next(now, timers)
}

// next is how long until the panel must be drawn again by itself.
func (h *home) next(now time.Time, timers []timer.Timer) time.Duration {
	next := now.Truncate(time.Minute).Add(time.Minute).Sub(now)
	soon := func(d time.Duration) {
		if d > 0 && d < next {
			next = d
		}
	}
	for _, t := range timers {
		rem := t.Ends.Sub(now)
		if rem <= 0 {
			soon(time.Second)
			continue
		}
		if f := rem % time.Second; f > 0 {
			soon(f) // the shown second changes then
		} else {
			soon(time.Second)
		}
	}
	if h.toast != "" {
		soon(h.toastUntil.Sub(now))
	}
	if h.page != 0 || h.radio != nil || h.cal != nil {
		soon(h.lastTouch.Add(pageBackAfter).Sub(now))
	}
	if h.cal != nil && !h.cal.until.IsZero() {
		soon(h.cal.until.Sub(now))
	}
	if h.radio != nil && h.radio.hold != nil {
		soon(h.lastTouch.Add(sheetIdleAfter).Sub(now))
	}
	if h.sheet != nil {
		soon(h.lastTouch.Add(sheetIdleAfter).Sub(now))
	}
	if h.settings != nil {
		soon(h.settingsNext(now))
	}
	if ok, since := h.m.Store.Connected(); !ok && !since.IsZero() && !h.disconnected(now) {
		soon(since.Add(disconnectAfter).Sub(now) + time.Millisecond)
	}
	return next
}

// drawSidebar draws the left column and returns the timers it showed.
func (h *home) drawSidebar(cv *image.RGBA, now time.Time) []timer.Timer {
	g := h.geom
	width := g.Sidebar.Dx()
	x := g.Sidebar.Min.X
	size := float64(clockSize)
	if h.m.Settings != nil {
		size = clockSizeWithGear // the widest times would reach into the gear
	}
	DrawText(cv, Face(false, size), TextColor, now.Format("15:04"), x, clockBaseline)
	df := Face(true, 24)
	DrawText(cv, df, SubTextColor, Ellipsize(df, longDate(now), width), x, dateBaseline)

	pf := Face(true, 18)
	slots := g.Timers
	h.noticeOn = false
	if h.m.Notice != nil {
		if s := CleanText(h.m.Notice()); s != "" {
			h.noticeOn = true
			pillIn(cv, slots[0], "bell-ring-outline", s, pf, NoticeColor, OnTextColor)
			slots = slots[1:]
		}
	}
	timers := h.timers(len(slots))
	drawTimers(cv, slots, timers, now)

	h.musicShown = false
	if h.m.Music != nil {
		if tr, _ := h.m.Music(); tr.Source != "" {
			h.musicIcon, h.musicLabel = sourceIcon(tr.Source), musicText(tr)
			Pill(cv, g.Music, h.musicIcon, h.musicLabel, pf)
			h.musicShown = true
		}
	}

	if h.m.Weather != nil {
		if w := h.m.Weather.Now(); w.OK {
			wf := Face(false, 26)
			Icon(cv, w.Icon, image.Pt(x+14, weatherBase-9), 28, TextColor)
			DrawText(cv, wf, TextColor, fitWeather(wf, w, width-36), x+36, weatherBase)
		}
	}

	if h.disconnected(now) {
		Pill(cv, g.Power, "lan-disconnect", i18n.T(disconnectText), pf)
	} else {
		h.drawPower(cv, Face(true, 16))
	}
	return timers
}

// timers are the running timers to show, at most n.
func (h *home) timers(n int) []timer.Timer {
	if h.m.Timers == nil {
		return nil
	}
	timers := h.m.Timers()
	if len(timers) > n {
		timers = timers[:n]
	}
	return timers
}

// drawTimers draws timers as pills into rects (one each). The tile pages and the radio view show
// running timers the same way.
func drawTimers(cv *image.RGBA, rects []image.Rectangle, timers []timer.Timer, now time.Time) {
	pf := Face(true, 18)
	for i, t := range timers[:min(len(timers), len(rects))] {
		Pill(cv, rects[i], "timer-outline", timerText(t, now), pf)
	}
}

// drawPower draws the power pills side by side, each as wide as its value. When they do not fit
// they lose their icons, and if that is not enough they are narrowed alike (the value cut with "…").
func (h *home) drawPower(cv *image.RGBA, f font.Face) {
	n := len(h.m.Power)
	if n == 0 {
		return
	}
	const gap, padL, iconW, iconGap, padR = 4, 10, 18, 4, 10
	area := h.geom.Power
	texts := make([]string, n)
	textW := make([]int, n)
	for i, p := range h.m.Power {
		raw, _ := h.m.Store.Get(p.Item)
		texts[i] = panel.FormatPower(raw)
		textW[i] = fonts.MeasureString(f, texts[i]).Ceil()
	}
	lay := func(icon int) (widths []int, total int) {
		total = gap * (n - 1)
		for _, w := range textW {
			widths = append(widths, padL+icon+w+padR)
			total += widths[len(widths)-1]
		}
		return widths, total
	}
	icon := iconW + iconGap
	widths, total := lay(icon)
	if total > area.Dx() {
		icon = 0
		if widths, total = lay(0); total > area.Dx() {
			for i := range widths {
				widths[i] = (area.Dx() - gap*(n-1)) / n
			}
		}
	}
	m := f.Metrics()
	baseline := area.Min.Y + (area.Dy()-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
	x := area.Min.X
	for i, p := range h.m.Power {
		r := image.Rect(x, area.Min.Y, x+widths[i], area.Max.Y)
		FillRound(cv, r, r.Dy()/2, PillColor)
		if icon > 0 {
			Icon(cv, p.Icon, image.Pt(r.Min.X+padL+iconW/2, r.Min.Y+r.Dy()/2), iconW, TextColor)
		}
		tx := r.Min.X + padL + icon
		DrawText(cv, f, TextColor, Ellipsize(f, texts[i], r.Max.X-padR-tx), tx, baseline)
		x = r.Max.X + gap
	}
}

// drawTiles draws the page shown, or the note that there are no tiles (yet).
func (h *home) drawTiles(cv *image.RGBA, now time.Time) {
	g := h.geom
	if len(h.m.Tiles) == 0 {
		f := Face(false, 24)
		s := i18n.T(emptyText)
		if h.m.Loading {
			s = i18n.T(loadingText)
		}
		w := fonts.MeasureString(f, s).Ceil()
		c := image.Pt((g.Area.Min.X+g.Area.Max.X)/2, (g.Area.Min.Y+g.Area.Max.Y)/2)
		DrawText(cv, f, SubTextColor, s, c.X-w/2, c.Y+f.Metrics().Ascent.Ceil()/2)
		return
	}
	for i, r := range g.Tiles {
		n := h.page*h.perPage() + i
		if n >= len(h.m.Tiles) {
			break
		}
		h.drawTile(cv, r, h.m.Tiles[n], now)
	}
}

// drawPageDots draws a dot for each page, the one shown filled: the radio view first (it opens with a
// swipe to the right on page 1), then the tile pages, then the calendar page (behind the last).
// Nothing for a single page.
func (h *home) drawPageDots(cv *image.RGBA) {
	n, cur := h.dots()
	for i, d := range pageDots(n) {
		c := dotColor
		if i == cur {
			c = TextColor
		}
		FillRound(cv, d, dotSize/2, c)
	}
}

// dots are how many page dots there are and which one is filled.
func (h *home) dots() (n, cur int) {
	n, cur = h.pages(), h.page
	if h.m.Radio != nil {
		n, cur = n+1, cur+1
		if h.radio != nil {
			cur = 0
		}
	}
	if h.calAvailable() {
		n++
		if h.cal != nil {
			cur = n - 1
		}
	}
	return n, cur
}

// drawTile draws one tile inside r and nowhere else.
func (h *home) drawTile(cv *image.RGBA, r image.Rectangle, t panel.Tile, now time.Time) {
	raw, _ := h.m.Store.Get(t.Item)
	triggered := h.m.Cmd != nil && t.Kind == panel.KindScene && h.m.Cmd.Triggered(t.Item, now)
	on := t.On(raw) || triggered

	name, sub := TextColor, SubTextColor
	circle, glyph := IconCircleColor, TextColor
	if on {
		FillRoundOnBackground(cv, r, tileRadius, GlassOnColor)
		name, sub = OnTextColor, onSubTextColor
		circle, glyph = OnIconColor, OnTextColor
	} else {
		FillRoundOnBackground(cv, r, tileRadius, GlassColor)
	}
	cr := image.Rect(r.Min.X+tilePad, r.Min.Y+tilePad, r.Min.X+tilePad+iconCircle, r.Min.Y+tilePad+iconCircle)
	FillRound(cv, cr, iconCircle/2, circle)
	Icon(cv, t.IconFor(raw), center(cr), tileIconSize, glyph)

	locked := t.ReadOnly
	if locked {
		Icon(cv, "lock-outline", image.Pt(r.Max.X-tilePad-10, r.Min.Y+tilePad+10), 20, sub)
	} else if h.m.Cmd != nil {
		if ok, known := h.m.Cmd.Allowed(t.Item, now); known && !ok {
			locked = true
			Icon(cv, "lock-outline", image.Pt(r.Max.X-tilePad-10, r.Min.Y+tilePad+10), 20, sub)
		}
	}

	var state string
	switch {
	case h.m.Store.Pending(t.Item, now):
		state = pendingText
	case triggered:
		state = i18n.T(triggeredText)
	case t.Kind == panel.KindScene:
		state = ""
	default:
		state = CleanText(panel.Format(t.Kind, raw))
	}
	label := CleanText(t.Label)

	bottom := r.Max.Y - tilePad
	if t.Kind == panel.KindRollershutter {
		zs := h.geom.zones(r)
		for k, z := range zs {
			Icon(cv, shutterIcons[k], center(z), 28, glyph)
		}
		bottom = zs[0].Min.Y - 6
	}
	nf, sf := Face(true, nameSize), Face(false, stateSize)
	nm, sm := nf.Metrics(), sf.Metrics()
	textW := r.Dx() - 2*tilePad
	x := r.Min.X + tilePad
	// Stacked (as tall as the tile allows): the state at the bottom, the name's lines above it, all
	// clear of the circle.
	stateBase := bottom - sm.Descent.Ceil()
	stackBase := stateBase - sm.Height.Ceil() // the name's last line
	stackFit := 0
	for stackFit < nameLines && stackBase-stackFit*nameStep-nm.Ascent.Ceil() >= cr.Max.Y+4 {
		stackFit++
	}
	// Low (tiles in three rows): the name in the strip under the icon, the state beside the icon.
	// The strip is narrower than the font's ascent, which leaves room above capitals; the letters
	// themselves (about three quarters of the size) clear the circle.
	lowBase := bottom + 3 - nm.Descent.Ceil()
	lowFit := 0
	for lowFit < nameLines && lowBase-lowFit*nameStep-nameSize*3/4 >= cr.Max.Y {
		lowFit++
	}
	// The layout goes by the tile's size, not its name, so all tiles of a page look alike: stacked
	// where two lines fit above the state (or the low strip holds less), else low.
	if stackFit < nameLines && lowFit >= stackFit {
		drawLines(cv, nf, name, h.wrapped(label, textW, lowFit), x, lowBase)
		sx := cr.Max.X + 8
		right := r.Max.X - tilePad
		if locked {
			right -= 24
		}
		DrawText(cv, sf, sub, Ellipsize(sf, state, right-sx), sx, cr.Min.Y+(cr.Dy()+sm.Ascent.Ceil()-sm.Descent.Ceil())/2)
		return
	}
	lines := h.wrapped(label, textW, stackFit)
	drawLines(cv, nf, name, lines, x, stackBase)
	DrawText(cv, sf, sub, Ellipsize(sf, state, textW), x, stateBase)
}

// drawLines draws a tile name's lines, the last with its baseline at last, the others nameStep apart
// above it.
func drawLines(cv *image.RGBA, f font.Face, c color.Color, lines []string, x, last int) {
	src := image.NewUniform(c) // one for all lines: a second line costs no allocation
	for i, l := range lines {
		fonts.DrawString(cv, src, f, fixed.P(x, last-(len(lines)-1-i)*nameStep), l)
	}
}

// drawToast draws the toast as a dark pill at the bottom middle of box (the tile area, or the open
// sheet).
func (h *home) drawToast(cv *image.RGBA, box image.Rectangle) {
	f := Face(true, 20)
	s := Ellipsize(f, h.toast, box.Dx()-48)
	w := fonts.MeasureString(f, s).Ceil() + 48
	cx := (box.Min.X + box.Max.X) / 2
	r := image.Rect(cx-w/2, box.Min.Y, cx-w/2+w, box.Max.Y)
	FillRound(cv, r, r.Dy()/2, toastColor)
	m := f.Metrics()
	baseline := r.Min.Y + (r.Dy()-(m.Ascent+m.Descent).Ceil())/2 + m.Ascent.Ceil()
	DrawText(cv, f, TextColor, s, r.Min.X+24, baseline)
}

func center(r image.Rectangle) image.Point { return r.Min.Add(r.Max).Div(2) }

// timerText is "Name 4:59" (or "Name 1:02:03"), the time left rounded up to the second.
func timerText(t timer.Timer, now time.Time) string {
	secs := 0
	if rem := t.Ends.Sub(now); rem > 0 {
		secs = int((rem + time.Second - 1) / time.Second)
	}
	h, m, s := secs/3600, secs/60%60, secs%60
	left := fmt.Sprintf("%d:%02d", m, s)
	if h > 0 {
		left = fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return CleanText(t.Name) + " " + left
}

// musicText is what the music pill says: the title, else the station, else the player's source line
// ("Radio", "Music Assistant", "AirPlay · <sender>").
func musicText(tr music.Track) string {
	for _, s := range []string{tr.Title, tr.Station} {
		if c := CleanText(s); c != "" {
			return c
		}
	}
	return sourceText(tr)
}

// degrees is a temperature rounded to whole degrees with a real minus: "−4°".
func degrees(v float64) string {
	n := int(math.Round(v))
	if n < 0 {
		return "−" + strconv.Itoa(-n) + "°"
	}
	return strconv.Itoa(n) + "°"
}

// fitWeather is weatherText, or the shorter "24° · 26° / 14°" where that is too wide.
func fitWeather(f font.Face, w panel.Weather, width int) string {
	s := weatherText(w)
	if w.HaveHighLow && Ellipsize(f, s, width) != s {
		s = degrees(w.Temp) + " · " + degrees(w.High) + " / " + degrees(w.Low)
	}
	return Ellipsize(f, s, width)
}

// weatherText is "4° · max 6° min 1°", without max and min when they are not known.
func weatherText(w panel.Weather) string {
	s := degrees(w.Temp)
	if w.HaveHighLow {
		s += " · " + i18n.F("max %s min %s", degrees(w.High), degrees(w.Low))
	}
	return s
}
