package camera

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"log/slog"
	"math"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// ErrUnknownCamera is an Open of a name not in the configuration.
var ErrUnknownCamera = errors.New("camera: unknown camera")

// ErrNoScreen is an Open on a viewer that has no screen to show on (the display failed to open).
var ErrNoScreen = errors.New("camera: no screen")

// Seams for the tests.
var (
	openStream   = OpenStream
	takeSnapshot = Snapshot
)

// Timings of a view. Variables for the tests.
var (
	liveCheck     = 4 * time.Second        // by then the live stream must have shown minLiveFrames
	minLiveFrames = 5                      //
	stallAfter    = 3 * time.Second        // a live stream with no frame this long is given up
	pollEvery     = 500 * time.Millisecond // snapshots while there is no live stream
	giveUpAfter   = defaultGiveUp
	watchEvery    = 100 * time.Millisecond // how often a view checks the above
	redrawEvery   = 200 * time.Millisecond // how often a view without live frames is drawn
	bannerFor     = 10 * time.Second
	defaultView   = 60 * time.Second
)

// defaultGiveUp: nothing current to show this long brings the banner (it must come within 3 s).
const defaultGiveUp = 2500 * time.Millisecond

// unreachable is the banner when neither the live stream nor a snapshot comes.
const unreachable = "Kamera nicht erreichbar"

// Canvas size (landscape).
const canvasW, canvasH = 960, 480

// labels are the screen names of configured camera keys.
var labels = map[string]string{"haustuer": "Haustür"}

// label is camera name's screen name (a key from the configuration, cleaned to be drawn).
func label(name string) string {
	if l, ok := labels[name]; ok {
		return i18n.T(l)
	}
	return display.CleanText(name)
}

// Viewer shows one camera at a time on the screen.
type Viewer struct {
	cams map[string]config.Camera
	show func(display.Scene) func()

	ops sync.Mutex // serialises Open and Close

	mu          sync.Mutex
	cur         *view
	closeBanner func()
}

// NewViewer makes a viewer for cams; show puts a scene on the screen and returns its close. A nil
// show (no screen) makes every Open fail with ErrNoScreen.
func NewViewer(cams map[string]config.Camera, show func(display.Scene) func()) *Viewer {
	return &Viewer{cams: cams, show: show}
}

// Open shows camera name for d (0 or less: its view_seconds). Opening the camera already shown only
// extends its time; opening another one replaces it.
func (v *Viewer) Open(name string, d time.Duration) error {
	if v.show == nil {
		return ErrNoScreen // nothing to show on: start no decoder, poll no snapshots
	}
	cam, ok := v.cams[name]
	if !ok {
		return ErrUnknownCamera
	}
	if d <= 0 {
		d = cam.ViewSeconds.Duration
	}
	if d <= 0 {
		d = defaultView
	}
	v.ops.Lock()
	defer v.ops.Unlock()

	v.mu.Lock()
	old := v.cur
	if old != nil && old.name == name && old.extend(time.Now().Add(d)) {
		v.mu.Unlock()
		slog.Info("camera: view extended", "camera", name, "seconds", d.Seconds())
		return nil
	}
	// No longer current: from here on the old view cannot put up its banner (banner checks cur), so
	// none can be left under the new view.
	v.cur = nil
	b := v.closeBanner
	v.closeBanner = nil
	v.mu.Unlock()
	if b != nil {
		b()
	}
	if old != nil {
		old.stop()
	}
	w := newView(v, name, cam, time.Now().Add(d))
	v.mu.Lock()
	v.cur = w
	v.mu.Unlock()
	slog.Info("camera: view opened", "camera", name, "seconds", d.Seconds())
	w.start()
	return nil
}

// Close closes the view and its banner, if any, and waits until the decoder has ended. It may be
// called any number of times.
func (v *Viewer) Close() {
	v.ops.Lock()
	defer v.ops.Unlock()
	v.mu.Lock()
	w, b := v.cur, v.closeBanner
	v.cur, v.closeBanner = nil, nil
	v.mu.Unlock()
	if w != nil {
		w.stop()
	}
	if b != nil {
		b()
	}
}

// Showing reports whether a camera view is open (from Open until it is tapped away, runs out or is
// closed).
func (v *Viewer) Showing() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cur != nil
}

// forget drops w as the current view once it has ended.
func (v *Viewer) forget(w *view) {
	v.mu.Lock()
	if v.cur == w {
		v.cur = nil
	}
	v.mu.Unlock()
}

// banner shows "Kamera nicht erreichbar" for w, unless w is no longer the current view (replaced or
// closed meanwhile). w has already been marked ending, so an Open now starts a new view.
func (v *Viewer) banner(w *view) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cur != w {
		return
	}
	if v.closeBanner != nil {
		v.closeBanner()
	}
	v.closeBanner = v.show(display.NewBanner(i18n.T(unreachable), time.Now().Add(bannerFor)))
}

// readyStream is a Stream that signals new frames (and ends by closing the channel).
type readyStream interface {
	Ready() <-chan struct{}
}

// view is one camera on the screen; it is the display scene too.
type view struct {
	v     *Viewer
	name  string
	label string
	cam   config.Camera

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	ready  chan struct{} // display.Notifier: buffer of 1, sent to without blocking

	fallback     chan struct{} // closed when the live stream is given up
	fallbackOnce sync.Once

	mu         sync.Mutex
	deadline   time.Time
	ending     bool
	closeScene func()
	picture    *image.RGBA // the last snapshot, fitted to the canvas; nil before the first
	stream     Stream      // the live stream, nil before it opened and after it was given up
	frames     int         // live frames handed to the screen
	lastFrame  time.Time
	lastGood   time.Time // last snapshot or frame
	snapFailed bool      // the last snapshot failed
	gaveUp     bool      // the live stream was given up: a stream opened later is closed at once
	opened     time.Time // for the log: when the view was opened,
	firstFrame time.Time // its first live frame shown
	firstSnap  time.Time // and its first snapshot

	// Draw only (the display's goroutine).
	big, small font.Face
}

func newView(v *Viewer, name string, cam config.Camera, deadline time.Time) *view {
	ctx, cancel := context.WithCancel(context.Background())
	return &view{
		v:        v,
		name:     name,
		label:    label(name),
		cam:      cam,
		ctx:      ctx,
		cancel:   cancel,
		done:     make(chan struct{}),
		ready:    make(chan struct{}, 1),
		fallback: make(chan struct{}),
		deadline: deadline,
		lastGood: time.Now(),
		opened:   time.Now(),
	}
}

// start shows the scene and starts the view's work.
func (w *view) start() {
	closeScene := w.v.show(w)
	w.mu.Lock()
	w.closeScene = closeScene
	w.mu.Unlock()
	safego.Go("camera view", w.run)
}

// extend moves the deadline; false when the view is already ending.
func (w *view) extend(deadline time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ending {
		return false
	}
	if deadline.After(w.deadline) {
		w.deadline = deadline
	}
	return true
}

// end makes the view end soon, without waiting.
func (w *view) end() {
	w.mu.Lock()
	w.ending = true
	w.mu.Unlock()
	w.cancel()
}

// stop ends the view and waits until all of it, the decoder included, has ended.
func (w *view) stop() {
	w.end()
	<-w.done
}

func (w *view) poke() {
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

func (w *view) run() {
	defer close(w.done)
	var wg sync.WaitGroup
	defer func() {
		w.cancel()
		w.mu.Lock()
		w.ending = true
		st := w.stream
		w.stream = nil
		cs := w.closeScene
		w.closeScene = nil
		w.mu.Unlock()
		if cs != nil {
			cs() // off the screen first, so nothing reads frames any more
		}
		if st != nil {
			_ = st.Close()
		}
		wg.Wait()
		w.v.forget(w)
		slog.Info("camera: view closed", w.stats()...)
	}()

	wg.Add(2)
	safego.Go("camera snapshots", func() { defer wg.Done(); w.snapshots() })
	safego.Go("camera live", func() { defer wg.Done(); w.live() })

	start := time.Now()
	checked := false
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		w.mu.Lock()
		if !now.Before(w.deadline) {
			w.ending = true
			w.mu.Unlock()
			return
		}
		live, gaveUp, havePicture := w.stream != nil, w.gaveUp, w.picture != nil
		frames, lastFrame, lastGood := w.frames, w.lastFrame, w.lastGood
		// Nothing current to show: no frame and no snapshot for giveUpAfter, while there is no
		// picture at all or the live stream has been given up. A snapshot that hangs counts as
		// failing; a snapshot shown while the live stream is still starting does not.
		unreachableNow := !w.ending && now.Sub(lastGood) >= giveUpAfter && (!havePicture || gaveUp)
		if unreachableNow {
			w.ending = true // before the banner: an Open from now on starts a new view
		}
		w.mu.Unlock()
		if unreachableNow {
			slog.Warn("camera: unreachable, banner shown", "camera", w.name)
			w.v.banner(w)
			return
		}

		switch {
		case gaveUp:
		case !checked && now.Sub(start) >= liveCheck:
			checked = true
			if frames < minLiveFrames {
				w.goFallback(&wg, "too few live frames", "frames", frames)
			}
		case checked && live && now.Sub(lastFrame) >= stallAfter:
			w.goFallback(&wg, "live stream stalled")
		}
	}
}

// goFallback gives up the live stream in the background (closing the decoder may take a moment).
func (w *view) goFallback(wg *sync.WaitGroup, why string, args ...any) {
	wg.Add(1)
	safego.Go("camera fallback", func() {
		defer wg.Done()
		w.toFallback(why, args...)
	})
}

// toFallback gives up the live stream for snapshots every pollEvery. Once only.
func (w *view) toFallback(why string, args ...any) {
	w.fallbackOnce.Do(func() {
		w.mu.Lock()
		ending := w.ending
		st := w.stream
		w.stream = nil
		w.gaveUp = true
		// Snapshots were not polled while live was tried: they get a full giveUpAfter from now.
		w.lastGood = time.Now()
		w.mu.Unlock()
		if !ending {
			slog.Warn("camera: live picture given up, snapshots instead", append([]any{"camera", w.name, "why", why}, args...)...)
		}
		if st != nil {
			_ = st.Close()
		}
		close(w.fallback)
		if !ending {
			w.reshow()
		}
	})
}

// reshow puts the scene up again, so the display draws it afresh rather than keeping the last
// live frame on the panel.
func (w *view) reshow() {
	closeNew := w.v.show(w)
	w.mu.Lock()
	if w.ending {
		w.mu.Unlock()
		closeNew()
		return
	}
	closeOld := w.closeScene
	w.closeScene = closeNew
	w.mu.Unlock()
	if closeOld != nil {
		closeOld()
	}
}

// live opens the live stream and forwards its frame signals until it ends.
func (w *view) live() {
	st, err := openStream(w.ctx, w.cam)
	if err != nil {
		if w.ctx.Err() == nil {
			slog.Warn("camera: live stream failed", "camera", w.name, "err", redact(w.cam, err.Error()))
		}
		w.toFallback("no live stream")
		return
	}
	w.mu.Lock()
	if w.ending || w.gaveUp {
		w.mu.Unlock()
		_ = st.Close()
		return
	}
	w.stream = st
	w.lastFrame = time.Now()
	w.mu.Unlock()
	rs, ok := st.(readyStream)
	if !ok {
		return // polled through Draw's interval; the checks in run still apply
	}
	for range rs.Ready() {
		w.poke()
	}
	w.toFallback("live stream ended")
}

// snapshots fetches the first snapshot at once, and then, once the live stream is given up, one
// every pollEvery.
func (w *view) snapshots() {
	first := true
	for {
		img, err := takeSnapshot(w.ctx, w.cam)
		if w.ctx.Err() != nil {
			return
		}
		w.setSnapshot(img, err)
		if first {
			first = false
			select {
			case <-w.fallback:
			case <-w.ctx.Done():
				return
			}
			continue
		}
		t := time.NewTimer(pollEvery)
		select {
		case <-t.C:
		case <-w.ctx.Done():
			t.Stop()
			return
		}
	}
}

func (w *view) setSnapshot(img image.Image, err error) {
	if err != nil {
		w.mu.Lock()
		was := w.snapFailed
		w.snapFailed = true
		w.mu.Unlock()
		if !was {
			slog.Warn("camera: snapshot failed", "camera", w.name, "err", redact(w.cam, err.Error()))
		}
		return
	}
	pic := fit(img)
	w.mu.Lock()
	if w.firstSnap.IsZero() {
		w.firstSnap = time.Now()
	}
	w.picture = pic
	w.snapFailed = false
	w.lastGood = time.Now()
	w.mu.Unlock()
	w.poke()
}

// fit scales img into the canvas keeping its aspect, centered on black.
func fit(img image.Image) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	sb := img.Bounds()
	if sb.Dx() <= 0 || sb.Dy() <= 0 {
		return dst
	}
	w, h := canvasW, sb.Dy()*canvasW/sb.Dx()
	if h > canvasH {
		w, h = sb.Dx()*canvasH/sb.Dy(), canvasH
	}
	r := image.Rect((canvasW-w)/2, (canvasH-h)/2, (canvasW-w)/2+w, (canvasH-h)/2+h)
	xdraw.ApproxBiLinear.Scale(dst, r, img, sb, xdraw.Src, nil)
	return dst
}

// Scene.

func (w *view) Priority() display.Priority { return display.Camera }

// Tap closes the view; the decoder is stopped in the background.
func (w *view) Tap(image.Point) bool {
	w.end()
	return true
}

// stats are the log fields of a closed view: live frames shown, time to the first frame and to the
// first snapshot (-1: none), and live frames per second from the first frame to the last.
func (w *view) stats() []any {
	w.mu.Lock()
	defer w.mu.Unlock()
	since := func(t time.Time) int64 {
		if t.IsZero() {
			return -1
		}
		return t.Sub(w.opened).Milliseconds()
	}
	fps := 0.0
	if d := w.lastFrame.Sub(w.firstFrame).Seconds(); w.frames > 1 && !w.firstFrame.IsZero() && d > 0 {
		fps = math.Round(float64(w.frames-1)/d*10) / 10
	}
	return []any{"camera", w.name, "frames", w.frames, "first_frame_ms", since(w.firstFrame),
		"first_snapshot_ms", since(w.firstSnap), "fps", fps}
}

// Ready implements display.Notifier: a new live frame waits.
func (w *view) Ready() <-chan struct{} { return w.ready }

// Frame implements display.FrameScene: the newest live frame not yet returned.
func (w *view) Frame() ([]byte, bool) {
	w.mu.Lock()
	st := w.stream
	w.mu.Unlock()
	if st == nil {
		return nil, false
	}
	select {
	case f, ok := <-st.Frames():
		if !ok {
			return nil, false
		}
		now := time.Now()
		w.mu.Lock()
		w.frames++
		w.lastFrame, w.lastGood = now, now
		first := w.firstFrame.IsZero()
		if first {
			w.firstFrame = now
		}
		w.mu.Unlock()
		if first {
			slog.Info("camera: first live frame", "camera", w.name, "ms", now.Sub(w.opened).Milliseconds())
		}
		return f, true
	default:
		return nil, false
	}
}

// The placeholder before the first picture, and the name pill.
const (
	placeIconSize = 96
	placeIconY    = 190 // center of the icon
	placeTextSize = 36
	placeTextBase = 310
	placeText     = "Verbinde mit Kamera …"
	pillSize      = 26 // text size of the name pill
	pillH         = 48
	pillAt        = 16 // the pill's distance from the top left corner
)

// Draw paints the last snapshot with the camera's name in a pill, or, before the first, the
// placeholder: the glass background, the doorbell icon and "Verbinde mit Kamera …". Without live
// frames it asks to be drawn again soon, for the next snapshot.
func (w *view) Draw(cv *image.RGBA, now time.Time) time.Duration {
	w.mu.Lock()
	pic, liveFrames := w.picture, w.stream != nil && w.frames > 0
	w.mu.Unlock()
	if w.big == nil {
		// Faces of the view's own (NewFace), not the display's shared Face: Draw runs on Display.Run
		// here, but tests also draw a view by hand while a display runs, and a face is not safe on
		// two goroutines at once.
		w.big, w.small = display.NewFace(false, placeTextSize), display.NewFace(true, pillSize)
	}
	if pic != nil && pic.Bounds() == cv.Bounds() {
		copy(cv.Pix, pic.Pix)
	} else {
		display.Background(cv)
		b := cv.Bounds()
		cx := b.Min.X + b.Dx()/2
		display.Icon(cv, "doorbell-video", image.Pt(cx, b.Min.Y+placeIconY), placeIconSize, display.TextColor)
		tw := fonts.MeasureString(w.big, i18n.T(placeText)).Ceil()
		display.DrawText(cv, w.big, display.TextColor, i18n.T(placeText), cx-tw/2, b.Min.Y+placeTextBase)
	}
	w.drawLabel(cv)
	if liveFrames {
		return 0 // frames come through Ready
	}
	return redrawEvery
}

// drawLabel puts the camera's name in a pill in the top left corner.
func (w *view) drawLabel(cv *image.RGBA) {
	tw := fonts.MeasureString(w.small, w.label).Ceil()
	width := min(tw+pillH, cv.Bounds().Dx()/2)
	at := cv.Bounds().Min.Add(image.Pt(pillAt, pillAt))
	display.Pill(cv, image.Rectangle{Min: at, Max: at.Add(image.Pt(width, pillH))}, "", w.label, w.small)
}
