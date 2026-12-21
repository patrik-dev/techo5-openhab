package display

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// MusicControl is the music playback the player view drives (device.musicCtl).
type MusicControl interface {
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	Next(ctx context.Context) error
	Stop(ctx context.Context) error
	// Volume sets the level (0-10) or changes it by delta, clamped; with neither it only reads it.
	// It returns the level now.
	Volume(level, delta *int) int
	Now() (music.Track, bool)
}

const (
	playerStatusFor = 4 * time.Second // how long the yellow status line stays
	playerCmdLimit  = 10 * time.Second
	volumeSegments  = music.MaxLevel
)

var (
	statusColor  = OnIconColor                                // #ffcc00
	dimGlass     = color.NRGBA{R: 255, G: 255, B: 255, A: 20} // a button that does nothing here
	dimIconColor = color.NRGBA{R: 255, G: 255, B: 255, A: 90} // its icon
	segOffColor  = color.NRGBA{R: 255, G: 255, B: 255, A: 46} // a volume segment above the level
)

// playerGeom is where the player's parts go (canvas 960x480).
type playerGeom struct {
	Dismiss   image.Rectangle // lays the player down
	Cover     image.Rectangle
	Text      image.Rectangle // source, title, artist, status: x 328-928
	Stop      image.Rectangle
	PlayPause image.Rectangle
	Next      image.Rectangle
	Minus     image.Rectangle
	Plus      image.Rectangle
	Segments  [volumeSegments]image.Rectangle // tap areas; segment n sets level n+1
	Value     image.Rectangle                 // the level as a number
}

// Baselines of the text column.
const (
	sourceBase = 112
	titleBase  = 160 // first line; the second 46 lower
	titleStep  = 46
	artistBase = 246
	statusBase = 274
)

func circleAt(cx, cy, d int) image.Rectangle {
	return image.Rect(cx-d/2, cy-d/2, cx-d/2+d, cy-d/2+d)
}

// playerLayout: dismiss (16,16) 56x56; cover (48,96) 240x240; text x 328-928; the buttons centered
// on y 330 at x 508, 628, 748 (72, 96, 72 across); volume centered on y 420: "−" at x 328, ten
// segments 42 wide from x 392, the value, "+" ending at x 928.
func playerLayout() playerGeom {
	g := playerGeom{
		Dismiss:   image.Rect(16, 16, 72, 72),
		Cover:     image.Rect(48, 96, 48+coverSize, 96+coverSize),
		Text:      image.Rect(328, 96, 928, 280),
		Stop:      circleAt(508, 330, 72),
		PlayPause: circleAt(628, 330, 96),
		Next:      circleAt(748, 330, 72),
		Minus:     image.Rect(328, 392, 384, 448),
		Value:     image.Rect(812, 392, 872, 448),
		Plus:      image.Rect(872, 392, 928, 448),
	}
	for i := range g.Segments {
		x := 392 + i*42
		g.Segments[i] = image.Rect(x, 392, x+42, 448)
	}
	return g
}

type playerView struct {
	mc       MusicControl
	covers   *Covers
	dismiss  func()
	onRadio  func()
	sentence func(error) string
	geom     playerGeom
	now      func() time.Time
	ready    chan struct{}

	mu          sync.Mutex // guards the status, set by command goroutines
	status      string
	statusUntil time.Time

	// Only from Display.Run (Draw, Tap): what was drawn last, which taps act on.
	drawn        bool
	drawnTrack   music.Track
	drawnPlaying bool
	drawnTitle   []string
	drawnSource  string
	drawnArtist  string
	drawnStatus  string
}

// NewPlayerView is the music player (priority Player): the cover (or the source's icon on glass),
// source, title and artist, stop, play/pause and next, and the volume as ten segments between "−"
// and "+". Commands run in a goroutine; one the source did not confirm yet shows what was asked for
// (music.Requested), a failed one sentence(err), for 4 s in yellow. Next is pale and does nothing for
// radio and for a sender on AirPlay other than Music Assistant.
// The chevron at the top left calls onDismiss and closes the view. A swipe to the right calls onRadio
// (the radio view) and closes the view too; with onRadio nil it does nothing.
//
// It is drawn again when changed or covers signal (Notifier); changed must be closed when the view
// is no longer used, which ends its signal merger. covers may be nil (no covers).
func NewPlayerView(mc MusicControl, changed <-chan struct{}, covers *Covers, onDismiss func(),
	sentence func(error) string, onRadio func()) Scene {
	p := &playerView{mc: mc, covers: covers, dismiss: onDismiss, onRadio: onRadio, sentence: sentence, geom: playerLayout(),
		now: time.Now, ready: make(chan struct{}, 1)}
	var coverReady <-chan struct{}
	if covers != nil {
		coverReady = covers.Ready()
	}
	safego.Go("player forward", func() { p.forward(changed, coverReady) })
	return p
}

// forward turns signals from changed and the covers into one on ready, until changed is closed.
func (p *playerView) forward(changed, covers <-chan struct{}) {
	for {
		select {
		case _, ok := <-changed:
			if !ok {
				return
			}
		case <-covers:
		}
		p.poke()
	}
}

func (p *playerView) poke() {
	notify(p.ready)
}

func (*playerView) Priority() Priority { return Player }

// Ready implements Notifier.
func (p *playerView) Ready() <-chan struct{} { return p.ready }

// Tap acts on what was drawn last: play/pause by the state shown, next only where the source has one.
func (p *playerView) Tap(at image.Point) bool {
	if !p.drawn {
		return false
	}
	g := p.geom
	switch {
	case at.In(g.Dismiss):
		if p.dismiss != nil {
			p.dismiss()
		}
		return true
	case at.In(g.PlayPause):
		if p.drawnPlaying {
			p.run("pause", p.mc.Pause)
		} else {
			p.run("resume", p.mc.Resume)
		}
	case at.In(g.Stop):
		p.run("stop", p.mc.Stop)
	case at.In(g.Next):
		if nextActive(p.drawnTrack) {
			p.run("next", p.mc.Next)
		}
	case at.In(g.Minus):
		p.volume(nil, -1)
	case at.In(g.Plus):
		p.volume(nil, 1)
	default:
		for i, r := range g.Segments {
			if at.In(r) {
				n := i + 1
				p.volume(&n, 0)
			}
		}
	}
	return false
}

// Gesture implements Gesturer: a swipe to the right opens the radio view (true closes the player, as
// the chevron does), a hold counts as a tap (as for a scene without gestures).
func (p *playerView) Gesture(g Gesture) bool {
	switch g.Kind {
	case GestureSwipeRight:
		if p.onRadio != nil {
			p.onRadio()
			return true
		}
	case GestureHold:
		return p.Tap(g.At)
	}
	return false
}

// run sends a command off the drawing goroutine and shows how it went wrong, if it did.
func (p *playerView) run(action string, f func(context.Context) error) {
	safego.Go("player command", func() {
		ctx, cancel := context.WithTimeout(context.Background(), playerCmdLimit)
		defer cancel()
		err := f(ctx)
		if err == nil {
			return
		}
		text := music.Requested(action)
		if !errors.Is(err, music.ErrPending) {
			text = p.sentence(err)
		}
		p.mu.Lock()
		p.status, p.statusUntil = text, p.now().Add(playerStatusFor)
		p.mu.Unlock()
		p.poke()
	})
}

func (p *playerView) volume(level *int, delta int) {
	safego.Go("player volume", func() {
		if level != nil {
			p.mc.Volume(level, nil)
		} else {
			p.mc.Volume(nil, &delta)
		}
		p.poke()
	})
}

func (p *playerView) Draw(cv *image.RGBA, now time.Time) time.Duration {
	g := p.geom
	tr, playing := p.mc.Now()
	level := p.mc.Volume(nil, nil)
	p.drawn, p.drawnTrack, p.drawnPlaying = true, tr, playing

	Background(cv)
	FillRound(cv, g.Dismiss, g.Dismiss.Dx()/2, IconCircleColor)
	Icon(cv, "chevron-down", center(g.Dismiss), 36, TextColor)
	p.drawCover(cv, tr)
	p.drawTexts(cv, tr)

	p.mu.Lock()
	status, until := p.status, p.statusUntil
	p.mu.Unlock()
	if status != "" && !now.Before(until) {
		status = ""
	}
	p.drawnStatus = ""
	if status != "" {
		f := Face(false, 22)
		p.drawnStatus = Ellipsize(f, status, g.Text.Dx())
		DrawText(cv, f, statusColor, p.drawnStatus, g.Text.Min.X, statusBase)
	}

	p.drawButtons(cv, tr, playing)
	p.drawVolume(cv, level)
	if status != "" {
		return until.Sub(now)
	}
	return 0
}

func (p *playerView) drawCover(cv *image.RGBA, tr music.Track) {
	r := p.geom.Cover
	if tr.Cover != "" && p.covers != nil {
		if img, ok := p.covers.Get(tr.Cover); ok {
			draw.Draw(cv, r, img, img.Bounds().Min, draw.Over)
			return
		}
	}
	Glass(cv, r, coverRadius)
	Icon(cv, sourceIcon(tr.Source), center(r), 120, TextColor)
}

// airplayKind is the music source of the AirPlay receiver (airplay.Kind; display does not import it).
const airplayKind = "airplay"

// airplayIcon is AirPlay's icon on the player and the music pill.
const airplayIcon = "cast-audio"

// sourceIcon is the source's icon: AirPlay's or the radio's.
func sourceIcon(source string) string {
	if source == airplayKind {
		return airplayIcon
	}
	return "radio"
}

// sourceText is "Radio · SWR3" or "Radio"; for AirPlay "Music Assistant" when it sends, else
// "AirPlay · <sender>" or "AirPlay".
func sourceText(tr music.Track) string {
	if tr.Source == airplayKind {
		switch s := CleanText(tr.Sender); {
		case tr.FromMA:
			return "Music Assistant"
		case s != "":
			return "AirPlay · " + s
		}
		return "AirPlay"
	}
	if s := CleanText(tr.Station); s != "" {
		return "Radio · " + s
	}
	return "Radio"
}

// nextActive says whether Next does something for tr: not for the radio, and not for a sender on
// AirPlay other than Music Assistant (only the sender skips; P6-R5).
func nextActive(tr music.Track) bool {
	return tr.Source != "radio" && (tr.Source != airplayKind || tr.FromMA)
}

func (p *playerView) drawTexts(cv *image.RGBA, tr music.Track) {
	g := p.geom
	w := g.Text.Dx()
	x := g.Text.Min.X
	sf := Face(false, 22)
	p.drawnSource = Ellipsize(sf, sourceText(tr), w)
	DrawText(cv, sf, SubTextColor, p.drawnSource, x, sourceBase)

	tf := Face(true, 40)
	p.drawnTitle = titleLines(tf, CleanText(tr.Title), w, 2)
	for i, l := range p.drawnTitle {
		DrawText(cv, tf, TextColor, l, x, titleBase+i*titleStep)
	}

	af := Face(false, 28)
	p.drawnArtist = Ellipsize(af, CleanText(tr.Artist), w)
	DrawText(cv, af, SubTextColor, p.drawnArtist, x, artistBase)
}

// titleLines wraps s into at most maxRows lines no wider than width. Text that does not fit ends
// in "…" on the last line; a word wider than a line is cut with "…" too.
func titleLines(f font.Face, s string, width, maxRows int) []string {
	lines := WrapText(f, s, width)
	if len(lines) > maxRows {
		// The rest does not fit on the last line (wrapping moved it on), so Ellipsize cuts it.
		rest := strings.Join(lines[maxRows-1:], " ")
		lines = append(lines[:maxRows-1:maxRows-1], Ellipsize(f, rest, width))
	}
	for i, l := range lines {
		lines[i] = Ellipsize(f, l, width)
	}
	return lines
}

func (p *playerView) drawButtons(cv *image.RGBA, tr music.Track, playing bool) {
	g := p.geom
	FillRound(cv, g.Stop, g.Stop.Dx()/2, IconCircleColor)
	Icon(cv, "stop", center(g.Stop), 36, TextColor)

	FillRound(cv, g.PlayPause, g.PlayPause.Dx()/2, TextColor)
	icon := "play"
	if playing {
		icon = "pause"
	}
	Icon(cv, icon, center(g.PlayPause), 52, OnTextColor)

	circle, glyph := IconCircleColor, TextColor
	if !nextActive(tr) {
		circle, glyph = dimGlass, dimIconColor
	}
	FillRound(cv, g.Next, g.Next.Dx()/2, circle)
	Icon(cv, "skip-next", center(g.Next), 36, glyph)
}

func (p *playerView) drawVolume(cv *image.RGBA, level int) {
	g := p.geom
	for _, b := range []struct {
		r    image.Rectangle
		icon string
	}{{g.Minus, "minus"}, {g.Plus, "plus"}} {
		FillRound(cv, b.r, b.r.Dx()/2, IconCircleColor)
		Icon(cv, b.icon, center(b.r), 28, TextColor)
	}
	for i, r := range g.Segments {
		c := segOffColor
		if i < level {
			c = TextColor
		}
		bar := image.Rect(r.Min.X+4, center(r).Y-8, r.Max.X-4, center(r).Y+8)
		FillRound(cv, bar, 6, c)
	}
	f := Face(true, 24)
	s := strconv.Itoa(level)
	w := fonts.MeasureString(f, s).Ceil()
	c := center(g.Value)
	DrawText(cv, f, TextColor, s, c.X-w/2, c.Y+f.Metrics().Ascent.Ceil()/2-2)
}
