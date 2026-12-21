package display

import (
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
)

// fakeSettings is a SettingsModel that records what the sheet asked for. SetBrightness is called on
// the drawing goroutine; SetVolume and SetNight come from goroutines and are told on calls.
type fakeSettings struct {
	mu       sync.Mutex
	bright   int
	vol      int
	night    bool
	url      string
	codes    int
	codeLife time.Duration
	now      func() time.Time
	setB     []int
	calls    chan string
	gate     chan struct{} // if set, SetVolume and SetNight say so on held, then wait for it
	held     chan string   // what is waiting for the gate
}

func newFakeSettings(now func() time.Time) *fakeSettings {
	return &fakeSettings{bright: 5, vol: 4, night: true, url: "http://192.0.2.7:8181/", codeLife: 5 * time.Minute,
		now: now, calls: make(chan string, 16)}
}

func (f *fakeSettings) model() *SettingsModel {
	return &SettingsModel{
		Brightness: func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.bright },
		SetBrightness: func(n int) {
			f.mu.Lock()
			f.bright = n
			f.setB = append(f.setB, n)
			f.mu.Unlock()
		},
		Volume: func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.vol },
		SetVolume: func(n int) {
			f.hold("volume " + itoa(n))
			f.mu.Lock()
			f.vol = n
			f.mu.Unlock()
			f.calls <- "volume " + itoa(n)
		},
		Night: func() (bool, string, string) { f.mu.Lock(); defer f.mu.Unlock(); return f.night, "23:00", "07:00" },
		SetNight: func(on bool) {
			c := "night off"
			if on {
				c = "night on"
			}
			f.hold(c)
			f.mu.Lock()
			f.night = on
			f.mu.Unlock()
			f.calls <- c
		},
		WebURL: func() string { f.mu.Lock(); defer f.mu.Unlock(); return f.url },
		LoginCode: func() (string, time.Time) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.codes++
			return "123456", f.now().Add(f.codeLife)
		},
	}
}

// hold waits for the gate, if there is one (a slow setter: the amplifier or the night state on disk),
// after it said on held that a call is in flight.
func (f *fakeSettings) hold(what string) {
	f.mu.Lock()
	g := f.gate
	f.mu.Unlock()
	if g != nil {
		f.held <- what
		<-g
	}
}

// inFlight waits until want is held at the gate.
func (f *fakeSettings) inFlight(t *testing.T, want string) {
	t.Helper()
	select {
	case c := <-f.held:
		if c != want {
			t.Fatalf("%q in flight, want %q", c, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%q not in flight", want)
	}
}

// waitIdle waits until p applies no value any more.
func waitIdle[T any](t *testing.T, p *pendingSet[T]) {
	t.Helper()
	select {
	case <-p.idled():
	case <-time.After(2 * time.Second):
		t.Fatal("the setter did not go idle")
	}
}

func (f *fakeSettings) wait(t *testing.T) string {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("no call")
		return ""
	}
}

func (f *fakeSettings) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-f.calls:
		t.Fatalf("unexpected call %q", c)
	case <-time.After(100 * time.Millisecond):
	}
}

func settingsEnv(t *testing.T) (*homeEnv, *fakeSettings) {
	t.Helper()
	var fs *fakeSettings
	e := newHomeEnv(t, switchTiles(3), func(m *HomeModel) {})
	fs = newFakeSettings(e.clk.Now)
	e.h.m.Settings = fs.model()
	e.h.Draw(e.cv, e.clk.Now())
	return e, fs
}

func (e *homeEnv) openSettings(t *testing.T) {
	t.Helper()
	e.h.Tap(image.Pt(276, 36))
	if e.h.settings == nil {
		t.Fatal("a tap on the gear did not open the settings")
	}
	e.h.Draw(e.cv, e.clk.Now())
}

func TestGearOpensSettings(t *testing.T) {
	e, fs := settingsEnv(t)
	before := image.NewRGBA(e.cv.Rect)
	copy(before.Pix, e.cv.Pix)
	// Next to the tap zone nothing opens.
	for _, p := range []image.Point{{251, 36}, {276, 61}, {300, 36}} {
		e.h.Tap(p)
		if e.h.settings != nil {
			t.Fatalf("a tap at %v opened the settings", p)
		}
	}
	for _, p := range []image.Point{{252, 12}, {299, 59}} {
		e2, _ := settingsEnv(t)
		e2.h.Tap(p)
		if e2.h.settings == nil {
			t.Fatalf("a tap at %v (in the tap zone) did not open the settings", p)
		}
	}
	// A firm press on the gear opens it too.
	e3, _ := settingsEnv(t)
	e3.h.Gesture(Gesture{Kind: GestureHold, At: image.Pt(276, 36)})
	e3.h.Gesture(Gesture{Kind: GestureRelease, At: image.Pt(276, 36)})
	if e3.h.settings == nil {
		t.Fatal("a hold on the gear did not open the settings")
	}
	e.openSettings(t)
	if string(before.Pix) == string(e.cv.Pix) {
		t.Error("settings sheet not drawn")
	}
	e.sw.none(t) // no tile switched
	fs.none(t)
	if e.h.sheet != nil {
		t.Error("a detail sheet opened")
	}
	// Swipes, holds and releases do nothing while it is open.
	for _, g := range []Gesture{{Kind: GestureSwipeLeft}, {Kind: GestureHold, At: center(homeLayout(4, 2).Tiles[0])},
		{Kind: GestureRelease}} {
		e.h.Gesture(g)
	}
	if e.h.settings == nil || e.h.sheet != nil || e.h.page != 0 {
		t.Error("a gesture acted under the settings sheet")
	}
	// The close button and a tap outside the glass close it.
	e.h.Tap(center(settingsLayout().Close))
	if e.h.settings != nil {
		t.Fatal("close button left the sheet open")
	}
	e.openSettings(t)
	e.h.Tap(image.Pt(60, 460))
	if e.h.settings != nil {
		t.Fatal("a tap outside the glass left the sheet open")
	}
	e.sw.none(t)
}

// The gear is drawn only in its tap zone (besides the clock, which is a little smaller with it), and
// no clock time comes within 4 px of the gear's ink. The clock's baseline stays.
func TestGearDrawnBesideTheClock(t *testing.T) {
	with, _ := settingsEnv(t)
	without := newHomeEnv(t, switchTiles(3), nil)
	without.h.Draw(without.cv, without.clk.Now())
	if n := changedIn(with.cv, without.cv, gearZone); n == 0 {
		t.Error("no gear drawn")
	}
	clock := image.Rect(0, 0, gearZone.Min.X, clockBaseline+30)
	all := changedIn(with.cv, without.cv, image.Rect(0, 0, canvasW, canvasH))
	if n := all - changedIn(with.cv, without.cv, gearZone) - changedIn(with.cv, without.cv, clock); n != 0 {
		t.Errorf("%d pixels changed outside the gear's tap zone and the clock", n)
	}
	ink := func(cv *image.RGBA, r image.Rectangle) (box image.Rectangle) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if cv.RGBAAt(x, y).A > 0 {
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		return box
	}
	cv := image.NewRGBA(image.Rect(0, 0, canvasW, 160))
	drawGear(cv)
	gear := ink(cv, cv.Rect)
	if !gear.In(gearZone) || gear.Empty() {
		t.Fatalf("gear ink %v outside its tap zone %v", gear, gearZone)
	}
	near := gear.Inset(-4)
	f := Face(false, clockSizeWithGear)
	for m := 0; m < 24*60; m++ {
		s := time.Date(2026, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("15:04")
		cv := image.NewRGBA(image.Rect(0, 0, canvasW, 160))
		DrawText(cv, f, TextColor, s, homeMargin, clockBaseline)
		if c := ink(cv, near); !c.Empty() {
			t.Fatalf("the clock %s comes within 4 px of the gear (%v)", s, c)
		}
	}
}

func TestNoGearWithoutModel(t *testing.T) {
	e := newHomeEnv(t, switchTiles(3), nil)
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(image.Pt(276, 36))
	if e.h.settings != nil {
		t.Fatal("settings opened without a model")
	}
	e.sw.none(t)
}

func TestSettingsLayoutInside(t *testing.T) {
	g := settingsLayout()
	if g.Rect != image.Rect(120, 30, 840, 450) || g.Close != image.Rect(768, 46, 824, 102) {
		t.Errorf("glass %v close %v", g.Rect, g.Close)
	}
	if g.QR != image.Rect(696, 320, 816, 440) {
		t.Errorf("QR %v, want (696,320)-(816,440)", g.QR)
	}
	if g.Night.Dx() != 96 || g.Night.Dy() != 56 || center(g.Night).Y != 280 {
		t.Errorf("night switch %v", g.Night)
	}
	type box struct {
		name   string
		r      image.Rectangle
		button bool // at least 56x56
	}
	boxes := []box{{"close", g.Close, true}, {"night", g.Night, true}, {"web", g.Web, false}, {"qr", g.QR, false}}
	for i, row := range g.Rows {
		want := []int{120, 200}[i]
		if center(row.Minus).Y != want || center(row.Plus).Y != want {
			t.Errorf("row %d centered on %d/%d, want %d", i, center(row.Minus).Y, center(row.Plus).Y, want)
		}
		boxes = append(boxes, box{"minus", row.Minus, true}, box{"plus", row.Plus, true})
		for k, s := range row.Segs {
			if s.Dy() < 56 {
				t.Errorf("row %d segment %d %v lower than 56 px", i, k, s)
			}
			if k > 0 && s.Min.X != row.Segs[k-1].Max.X {
				t.Errorf("row %d segments %d and %d not side by side", i, k-1, k)
			}
			boxes = append(boxes, box{"segment", s, false})
		}
	}
	for i, b := range boxes {
		if !b.r.In(g.Rect) || b.r.Empty() {
			t.Errorf("%s %v not inside the glass %v", b.name, b.r, g.Rect)
		}
		if b.button && (b.r.Dx() < 56 || b.r.Dy() < 56) {
			t.Errorf("%s %v smaller than 56 px", b.name, b.r)
		}
		for _, c := range boxes[:i] {
			if b.r.Overlaps(c.r) {
				t.Errorf("%s %v overlaps %s %v", b.name, b.r, c.name, c.r)
			}
		}
	}
	// The labels fit left of the controls.
	f := Face(false, settingsLabelSize)
	for _, s := range settingsLabels {
		if w := fonts.MeasureString(f, s).Ceil(); settingsLabelX+w > settingsCtlX-8 {
			t.Errorf("label %q reaches x %d, the controls start at %d", s, settingsLabelX+w, settingsCtlX)
		}
	}
}

// settingsTap taps p and draws.
func (e *homeEnv) settingsTap(p image.Point) {
	e.h.Tap(p)
	e.h.Draw(e.cv, e.clk.Now())
}

func TestSettingsSegments(t *testing.T) {
	e, fs := settingsEnv(t)
	e.openSettings(t)
	g := settingsLayout()
	e.settingsTap(center(g.Rows[0].Segs[6]))
	if fs.setB[len(fs.setB)-1] != 7 {
		t.Fatalf("segment 7 set brightness %v", fs.setB)
	}
	e.settingsTap(center(g.Rows[0].Minus))
	e.settingsTap(center(g.Rows[0].Plus))
	e.settingsTap(center(g.Rows[0].Plus))
	if got := fs.setB; len(got) != 4 || got[1] != 6 || got[2] != 7 || got[3] != 8 {
		t.Fatalf("brightness calls %v, want [7 6 7 8]", got)
	}
	// "+" at 10 stays 10, "−" at 1 stays 1.
	e.settingsTap(center(g.Rows[0].Segs[9]))
	n := len(fs.setB)
	e.settingsTap(center(g.Rows[0].Plus))
	if len(fs.setB) != n || fs.bright != 10 {
		t.Errorf("+ at 10: calls %v, brightness %d", fs.setB[n:], fs.bright)
	}
	e.settingsTap(center(g.Rows[0].Segs[0]))
	n = len(fs.setB)
	e.settingsTap(center(g.Rows[0].Minus))
	if len(fs.setB) != n || fs.bright != 1 {
		t.Errorf("− at 1: calls %v, brightness %d", fs.setB[n:], fs.bright)
	}
	// Volume: segment, "+", "−" down to 0.
	e.settingsTap(center(g.Rows[1].Segs[2]))
	if c := fs.wait(t); c != "volume 3" {
		t.Fatalf("volume segment 3: %q", c)
	}
	e.settingsTap(center(g.Rows[1].Plus))
	if c := fs.wait(t); c != "volume 4" {
		t.Fatalf("volume +: %q", c)
	}
	// The setter reported 4 from inside its call: until it has returned, the sheet still shows 4.
	waitIdle(t, &e.h.volSet)
	fs.mu.Lock()
	fs.vol = 0
	fs.mu.Unlock()
	e.h.Draw(e.cv, e.clk.Now())
	e.settingsTap(center(g.Rows[1].Minus))
	fs.none(t)
	if e.h.settings == nil {
		t.Fatal("the sheet closed")
	}
}

// While a volume or night change is still being applied the sheet shows (and the next tap acts on)
// the value asked for, not the model's old one, and taps faster than the setter reach it in order,
// the last one last: a "+" right after a tap on segment 3 asks for 4, not for the old volume plus one.
func TestSettingsSlowSetter(t *testing.T) {
	e, fs := settingsEnv(t)
	e.openSettings(t)
	g := settingsLayout()
	gate := make(chan struct{})
	fs.mu.Lock()
	fs.gate, fs.held = gate, make(chan string, 4)
	fs.mu.Unlock()
	e.settingsTap(center(g.Rows[1].Segs[2])) // volume 4 -> 3, held
	fs.inFlight(t, "volume 3")
	if e.h.settings.vol != 3 {
		t.Errorf("drawn volume %d while 3 is being set, want 3", e.h.settings.vol)
	}
	e.settingsTap(center(g.Rows[1].Plus))
	e.settingsTap(center(g.Rows[1].Plus))
	if e.h.settings.vol != 5 {
		t.Errorf("drawn volume %d after 3, +, +, want 5", e.h.settings.vol)
	}
	e.settingsTap(center(g.Night)) // on -> off, held
	fs.inFlight(t, "night off")
	e.settingsTap(center(g.Night)) // off -> on
	if !e.h.settings.night {
		t.Error("night drawn off after two taps on the switch")
	}
	close(gate)
	// 4 and 5 were asked for while 3 was in flight: only the last of them follows it.
	got := map[string][]string{}
	for range 4 {
		select {
		case c := <-fs.calls:
			k := strings.Fields(c)[0]
			got[k] = append(got[k], c)
		case <-time.After(2 * time.Second):
			t.Fatalf("calls %v, want two for the volume and two for the night", got)
		}
	}
	fs.none(t)
	if v := strings.Join(got["volume"], ","); v != "volume 3,volume 5" {
		t.Errorf("volume calls %s, want volume 3,volume 5", v)
	}
	if n := strings.Join(got["night"], ","); n != "night off,night on" {
		t.Errorf("night calls %s, want night off,night on", n)
	}
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.settings.vol != 5 || !e.h.settings.night {
		t.Errorf("drawn volume %d night %v once applied, want 5 and on", e.h.settings.vol, e.h.settings.night)
	}
}

func TestSettingsNightToggle(t *testing.T) {
	e, fs := settingsEnv(t)
	e.openSettings(t)
	g := settingsLayout()
	e.settingsTap(center(g.Night))
	if c := fs.wait(t); c != "night off" {
		t.Fatalf("tap on the switch (on): %q", c)
	}
	e.h.Draw(e.cv, e.clk.Now())
	e.settingsTap(center(g.Night))
	if c := fs.wait(t); c != "night on" {
		t.Fatalf("tap on the switch (off): %q", c)
	}
	if !strings.Contains(e.h.settings.drawnNight, "23:00–07:00") {
		t.Errorf("night text %q", e.h.settings.drawnNight)
	}
}

func TestSettingsClosesAfter30s(t *testing.T) {
	e, _ := settingsEnv(t)
	e.openSettings(t)
	e.clk.add(29*time.Second + 900*time.Millisecond)
	next := e.h.Draw(e.cv, e.clk.Now())
	if e.h.settings == nil {
		t.Fatal("closed before 30 s")
	}
	if next <= 0 || next > 200*time.Millisecond {
		t.Errorf("next draw in %v, want it at the 30 s mark", next)
	}
	// A touch on the glass (not on a control) starts the 30 s again.
	e.h.Tap(image.Pt(settingsRect.Min.X+10, settingsRect.Max.Y-10))
	e.clk.add(29 * time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.settings == nil {
		t.Fatal("closed 29 s after a touch")
	}
	e.clk.add(time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.settings != nil {
		t.Fatal("still open 30 s after the last touch")
	}
}

// readQR reads the QR code inside r of cv.
func readQR(t *testing.T, cv *image.RGBA, r image.Rectangle) string {
	t.Helper()
	img := cv.SubImage(r.Inset(-8))
	bmp, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(gozxing.NewLuminanceSourceFromImage(img)))
	if err != nil {
		t.Fatal(err)
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, nil)
	if err != nil {
		t.Fatalf("QR code not readable: %v", err)
	}
	return res.GetText()
}

func TestSettingsQRDecodes(t *testing.T) {
	for _, url := range []string{"http://192.0.2.7:8181/", "http://255.255.255.255:65535/"} {
		e, fs := settingsEnv(t)
		fs.url = url
		e.openSettings(t)
		if got := readQR(t, e.cv, settingsLayout().QR); got != url {
			t.Errorf("QR reads %q, want %q", got, url)
		}
	}
	// Without an address there is no QR code, and the sheet says so.
	e, fs := settingsEnv(t)
	fs.url = ""
	e.openSettings(t)
	if e.h.settings.drawnURL != noNetworkText {
		t.Errorf("address line %q, want %q", e.h.settings.drawnURL, noNetworkText)
	}
	white := 0
	q := settingsLayout().QR
	for y := q.Min.Y; y < q.Max.Y; y++ {
		for x := q.Min.X; x < q.Max.X; x++ {
			if c := e.cv.RGBAAt(x, y); c.R == 255 && c.G == 255 && c.B == 255 {
				white++
			}
		}
	}
	if white > 0 {
		t.Errorf("%d white pixels where the QR code would be", white)
	}
}

func TestSettingsCodeShownAndIssuedOnOpen(t *testing.T) {
	e, fs := settingsEnv(t)
	if fs.codes != 0 {
		t.Fatal("code issued before the sheet opened")
	}
	e.openSettings(t)
	if fs.codes != 1 {
		t.Fatalf("%d codes issued on opening", fs.codes)
	}
	if got := e.h.settings.drawnCode; got != "Code 123 456 · noch 5 min" {
		t.Errorf("code line %q", got)
	}
	// Redrawn while open does not issue another; the minutes go down.
	for _, d := range []time.Duration{25 * time.Second, 25 * time.Second} {
		e.clk.add(d)
		e.h.Tap(image.Pt(settingsRect.Min.X+10, settingsRect.Max.Y-10)) // a touch keeps it open
	}
	e.clk.add(11 * time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.settings == nil {
		t.Fatal("closed")
	}
	if fs.codes != 1 || e.h.settings.drawnCode != "Code 123 456 · noch 4 min" {
		t.Errorf("after 61 s: %d codes, line %q", fs.codes, e.h.settings.drawnCode)
	}
	e.h.Tap(center(settingsLayout().Close))
	e.openSettings(t)
	if fs.codes != 2 {
		t.Fatalf("%d codes issued after opening twice", fs.codes)
	}
	// The next draw comes when the minutes shown change (here before the sheet closes).
	fs.codeLife = 80 * time.Second
	e.h.Tap(center(settingsLayout().Close))
	e.openSettings(t)
	if next := e.h.Draw(e.cv, e.clk.Now()); next != 20*time.Second {
		t.Errorf("next draw in %v, want 20 s (2 min → 1 min)", next)
	}
	// An expired code says so.
	fs.codeLife = -time.Second
	e.h.Tap(center(settingsLayout().Close))
	e.openSettings(t)
	if got := e.h.settings.drawnCode; got != codeExpiredText {
		t.Errorf("expired code line %q", got)
	}
}
