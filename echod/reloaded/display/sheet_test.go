package display

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

var (
	dimTile  = panel.Tile{Item: "D", Label: "Stehlampe", Icon: "lightbulb", Kind: panel.KindDimmer}
	rollTile = panel.Tile{Item: "R", Label: "Rollladen", Icon: "window-shutter", Kind: panel.KindRollershutter}
	spTile   = panel.Tile{Item: "S", Label: "Heizung", Icon: "thermostat", Kind: panel.KindSetpoint}
	swTile   = panel.Tile{Item: "W", Label: "Licht", Icon: "lightbulb", Kind: panel.KindSwitch}
	sceneT   = panel.Tile{Item: "C", Label: "Kino", Icon: "palette", Kind: panel.KindScene}
	numTile  = panel.Tile{Item: "N", Label: "Temperatur", Icon: "gauge", Kind: panel.KindNumber}
)

func sheetEnv(t testing.TB, tiles ...panel.Tile) *homeEnv {
	t.Helper()
	e := newHomeEnv(t, tiles, nil)
	e.h.Draw(e.cv, e.clk.Now())
	return e
}

// hold holds the finger on tile n of page 1 and lets go.
func (e *homeEnv) hold(n int) {
	at := center(homeLayout(4, 2).Tiles[n])
	e.h.Gesture(Gesture{Kind: GestureHold, At: at})
	e.h.Gesture(Gesture{Kind: GestureRelease, At: at})
	e.h.Draw(e.cv, e.clk.Now())
}

func (e *homeEnv) button(t *testing.T, label string) image.Point {
	t.Helper()
	for _, b := range e.h.sheetButtons() {
		if b.Label == label {
			return center(b.r)
		}
	}
	t.Fatalf("no button %q on the sheet", label)
	return image.Point{}
}

func TestHoldOpensSheet(t *testing.T) {
	e := sheetEnv(t, dimTile, swTile)
	before := image.NewRGBA(e.cv.Rect)
	copy(before.Pix, e.cv.Pix)
	e.hold(1)
	if e.h.sheet == nil || e.h.sheet.tile.Item != "W" {
		t.Fatalf("sheet %+v after a hold on the second tile", e.h.sheet)
	}
	e.sw.none(t) // opening sends nothing
	if string(before.Pix) == string(e.cv.Pix) {
		t.Error("sheet not drawn")
	}
	// A hold on the sidebar or between tiles opens nothing.
	e2 := sheetEnv(t, dimTile)
	e2.h.Gesture(Gesture{Kind: GestureHold, At: image.Pt(100, 100)})
	g := homeLayout(4, 2)
	e2.h.Gesture(Gesture{Kind: GestureHold, At: image.Pt(g.Tiles[0].Max.X+6, center(g.Tiles[0]).Y)})
	e2.h.Gesture(Gesture{Kind: GestureHold, At: center(g.Tiles[3])}) // an empty slot
	if e2.h.sheet != nil {
		t.Error("sheet opened without a tile under the finger")
	}
	// A display tile opens a sheet too (the value, large), with no buttons.
	e3 := sheetEnv(t, numTile)
	e3.hold(0)
	if e3.h.sheet == nil || len(e3.h.sheetButtons()) != 0 {
		t.Errorf("display tile sheet %+v", e3.h.sheet)
	}
}

func TestHoldReleaseSwipeLeaveOpenSheetAlone(t *testing.T) {
	e := sheetEnv(t, append(switchTiles(10), dimTile)...)
	e.hold(0)
	if e.h.sheet == nil {
		t.Fatal("not open")
	}
	at := center(homeLayout(4, 2).Tiles[0])
	for _, g := range []Gesture{{Kind: GestureHold, At: at}, {Kind: GestureRelease, At: at},
		{Kind: GestureSwipeLeft}, {Kind: GestureSwipeRight}} {
		if e.h.Gesture(g) {
			t.Errorf("%s closed the scene", g.Kind)
		}
	}
	if e.h.sheet == nil || e.h.page != 0 {
		t.Errorf("sheet %v page %d after hold, release and swipes", e.h.sheet != nil, e.h.page)
	}
	e.sw.none(t)
}

func TestSheetClosesAfter20s(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.hold(0)
	e.clk.add(19*time.Second + 900*time.Millisecond)
	next := e.h.Draw(e.cv, e.clk.Now())
	if e.h.sheet == nil {
		t.Fatal("closed before 20 s")
	}
	if next <= 0 || next > 200*time.Millisecond {
		t.Errorf("next draw in %v, want it at the 20 s mark", next)
	}
	// A touch inside the sheet (not on a button) starts the 20 s again.
	e.h.Tap(image.Pt(sheetRect.Min.X+10, sheetRect.Min.Y+10))
	e.clk.add(19 * time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.sheet == nil {
		t.Fatal("closed 19 s after a touch")
	}
	e.clk.add(time.Second)
	e.h.Draw(e.cv, e.clk.Now())
	if e.h.sheet != nil {
		t.Fatal("still open 20 s after the last touch")
	}
	e.sw.none(t)
}

func TestTapOutsideClosesSheet(t *testing.T) {
	g := homeLayout(4, 2)
	outside := center(g.Tiles[3]) // a tile that lies beyond the sheet
	if outside.In(sheetRect) {
		t.Fatalf("test point %v is inside the sheet", outside)
	}
	for _, p := range []image.Point{outside, {X: 20, Y: 20}, {X: 480, Y: 470}, {X: 480, Y: 20}} {
		e := sheetEnv(t, dimTile, swTile, swTile, swTile)
		e.hold(0)
		if e.h.Tap(p) {
			t.Error("tap closed the idle scene")
		}
		if e.h.sheet != nil {
			t.Errorf("tap at %v left the sheet open", p)
		}
		e.sw.none(t)
	}
	// A tap inside the glass but not on a button keeps it open.
	e := sheetEnv(t, dimTile)
	e.hold(0)
	e.h.Tap(image.Pt(sheetRect.Max.X-5, sheetRect.Max.Y-5))
	e.h.Tap(image.Pt(480, 130))
	if e.h.sheet == nil {
		t.Error("tap on the glass closed the sheet")
	}
	e.sw.none(t)
}

func TestCloseButtonClosesSheet(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.hold(0)
	e.h.Tap(center(sheetClose))
	if e.h.sheet != nil {
		t.Error("close button left the sheet open")
	}
	e.sw.none(t)
	// The tap that closed it is not also a tap on the tile below (7,60 is on tile 0's area of a closed panel).
	e.h.Draw(e.cv, e.clk.Now())
}

func TestSheetButtonSendsThroughCommander(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.store.Set("D", "50")
	e.hold(0)
	e.h.Tap(e.button(t, "+10"))
	if got := e.sw.wait(t); got != "D=60" {
		t.Fatalf("sent %s, want D=60", got)
	}
	e.clk.add(time.Second)
	e.h.Tap(e.button(t, "25 %"))
	if got := e.sw.wait(t); got != "D=25" {
		t.Fatalf("sent %s, want D=25", got)
	}
	if e.h.sheet == nil {
		t.Error("a button closed the sheet")
	}
	// The same button within 700 ms is debounced by the commander.
	e.h.Tap(e.button(t, "25 %"))
	e.sw.none(t)
}

func TestSheetButtonUsesCommander(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.sw.allow = false
	e.store.Set("D", "50")
	e.hold(0)
	e.h.Tap(e.button(t, "+10"))
	deadline := time.Now().Add(2 * time.Second)
	for e.h.toast == "" && time.Now().Before(deadline) {
		e.h.Draw(e.cv, e.clk.Now())
		time.Sleep(5 * time.Millisecond)
	}
	if e.h.toast != panel.ToastNotAllowed {
		t.Fatalf("toast %q, want %q", e.h.toast, panel.ToastNotAllowed)
	}
	if e.h.sheet == nil {
		t.Error("the refusal closed the sheet")
	}
	e.sw.none(t)
	if len(e.sw.sends) != 0 {
		t.Errorf("sent %v", e.sw.sends)
	}
}

func TestSheetButtonsInsideSheet(t *testing.T) {
	e := sheetEnv(t, dimTile, rollTile, spTile, swTile, sceneT, numTile)
	for n, tl := range []panel.Tile{dimTile, rollTile, spTile, swTile, sceneT} {
		e.store.Set(tl.Item, "21.5 °C")
		e.hold(n)
		if e.h.sheet == nil {
			t.Fatalf("%s: no sheet", tl.Kind)
		}
		if len(e.h.sheetButtons()) == 0 {
			t.Fatalf("%s: no buttons", tl.Kind)
		}
		bs := e.h.sheetButtons()
		for i, b := range bs {
			if !b.r.In(sheetRect) {
				t.Errorf("%s: button %q %v outside %v", tl.Kind, b.Label, b.r, sheetRect)
			}
			if b.r.Dy() < 56 || b.r.Dx() < 56 {
				t.Errorf("%s: button %q is %v, want at least 56 px", tl.Kind, b.Label, b.r.Size())
			}
			if b.r.Overlaps(sheetClose) || b.r.Overlaps(sheetToast) {
				t.Errorf("%s: button %q %v overlaps the close button or the notice", tl.Kind, b.Label, b.r)
			}
			for _, q := range bs[:i] {
				if b.r.Overlaps(q.r) {
					t.Errorf("%s: buttons %q and %q overlap", tl.Kind, b.Label, q.Label)
				}
			}
		}
		e.h.Tap(image.Pt(5, 5))
	}
	if sheetRect != image.Rect(160, 40, 800, 440) || sheetClose != image.Rect(728, 56, 784, 112) {
		t.Errorf("sheet %v close %v", sheetRect, sheetClose)
	}
	if !sheetClose.In(sheetRect) || !sheetToast.In(sheetRect) {
		t.Error("close button or notice outside the sheet")
	}
}

// A button the sheet did not show (its row changed since it was drawn) is not asked for.
func TestSheetTapAfterLayoutChangeDoesNothing(t *testing.T) {
	e := sheetEnv(t, spTile)
	e.store.Set("S", "21 °C")
	e.hold(0)
	p := e.button(t, "+0,5")
	e.store.Set("S", "NULL") // the value is gone, so are the buttons
	e.h.Tap(p)
	e.sw.none(t)
}

func TestSheetDrawsWeirdTexts(t *testing.T) {
	long := make([]rune, 500)
	for i := range long {
		long[i] = 'W'
	}
	tl := panel.Tile{Item: "D", Label: string(long), Icon: "lightbulb", Kind: panel.KindDimmer}
	e := sheetEnv(t, tl)
	e.store.Set("D", string(long))
	e.hold(0)
	e.h.Draw(e.cv, e.clk.Now())
}

// BenchmarkHomeDrawSheet draws a full page with a dimmer's detail sheet open over it.
func BenchmarkHomeDrawSheet(b *testing.B) {
	e := sheetEnv(b, dimTile, swTile, rollTile, numTile, spTile, sceneT)
	e.store.Set("D", "40")
	e.hold(0)
	if e.h.sheet == nil {
		b.Fatal("no sheet")
	}
	now := e.clk.Now()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.h.Draw(e.cv, now)
	}
}

// drawSheetBase gives the same bytes as shading the whole canvas, then laying the opaque ground and
// the glass at the sheet's rectangle, for the detail sheet and the settings sheet.
func TestDrawSheetBaseMatchesLayers(t *testing.T) {
	for _, r := range []image.Rectangle{sheetRect, settingsLayout().Rect} {
		under := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		for i := range under.Pix {
			under.Pix[i] = uint8(i*31 + i/1000)
		}
		for i := 3; i < len(under.Pix); i += 4 {
			under.Pix[i] = 255
		}
		want := image.NewRGBA(under.Rect)
		copy(want.Pix, under.Pix)
		FillRound(want, want.Bounds(), 0, sheetShade)
		FillRound(want, r, sheetRadius, sheetGround)
		Glass(want, r, sheetRadius)
		got := image.NewRGBA(under.Rect)
		copy(got.Pix, under.Pix)
		drawSheetBase(got, r, sheetRadius)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("sheet at %v: differs from the three layers", r)
		}
	}
}

// A tap on a dimmer tile opens its sheet and sends nothing (it no longer toggles: the sheet has the
// brightness).
func TestTapOnDimmerOpensSheet(t *testing.T) {
	for _, raw := range []string{"40", "0", "OFF", ""} {
		e := sheetEnv(t, dimTile, swTile)
		if raw != "" {
			e.store.Set("D", raw)
		}
		e.h.Tap(center(homeLayout(4, 2).Tiles[0]))
		e.sw.none(t)
		if e.h.sheet == nil || e.h.sheet.tile.Item != "D" {
			t.Fatalf("state %q: sheet %+v after a tap on the dimmer", raw, e.h.sheet)
		}
	}
	// A switch still toggles.
	e := sheetEnv(t, dimTile, swTile)
	e.h.Tap(center(homeLayout(4, 2).Tiles[1]))
	if got := e.sw.wait(t); got != "W=ON" {
		t.Fatalf("switch tap sent %s, want W=ON", got)
	}
	if e.h.sheet != nil {
		t.Error("a switch tap opened a sheet")
	}
}

// An restores the brightness the dimmer had before it went off, Aus sends OFF; the sheet shows the
// level and follows it while open.
func TestSheetAusAnRestoresLastLevel(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.store.Set("D", "40")
	e.h.Tap(center(homeLayout(4, 2).Tiles[0]))
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(e.button(t, "Aus"))
	if got := e.sw.wait(t); got != "D=OFF" {
		t.Fatalf("Aus sent %s, want D=OFF", got)
	}
	e.store.Set("D", "0") // openHAB answers
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(time.Second)
	e.h.Tap(e.button(t, "An"))
	if got := e.sw.wait(t); got != "D=40" {
		t.Fatalf("An sent %s, want D=40", got)
	}
	// The memory outlives the sheet.
	e.h.Tap(center(sheetClose))
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(center(homeLayout(4, 2).Tiles[0]))
	e.h.Draw(e.cv, e.clk.Now())
	e.clk.add(time.Second)
	e.h.Tap(e.button(t, "An"))
	if got := e.sw.wait(t); got != "D=40" {
		t.Fatalf("An after reopening sent %s, want D=40", got)
	}
	// The level shown follows the state while the sheet is open.
	before := append([]byte(nil), e.cv.Pix...)
	e.store.Set("D", "85")
	e.h.Draw(e.cv, e.clk.Now())
	if string(before) == string(e.cv.Pix) {
		t.Error("sheet did not redraw for the new level")
	}
}

// Without a remembered brightness An sends ON; a locked dimmer sends nothing and says so.
func TestSheetAnWithoutMemoryAndLocked(t *testing.T) {
	e := sheetEnv(t, dimTile)
	e.store.Set("D", "OFF")
	e.h.Tap(center(homeLayout(4, 2).Tiles[0]))
	e.h.Draw(e.cv, e.clk.Now())
	e.h.Tap(e.button(t, "An"))
	if got := e.sw.wait(t); got != "D=ON" {
		t.Fatalf("An sent %s, want D=ON", got)
	}
	l := sheetEnv(t, dimTile)
	l.sw.allow = false
	l.h.Tap(center(homeLayout(4, 2).Tiles[0]))
	l.h.Draw(l.cv, l.clk.Now())
	l.h.Tap(l.button(t, "An"))
	deadline := time.Now().Add(2 * time.Second)
	for l.h.toast == "" && time.Now().Before(deadline) {
		l.h.Draw(l.cv, l.clk.Now())
		time.Sleep(5 * time.Millisecond)
	}
	if l.h.toast != panel.ToastNotAllowed {
		t.Fatalf("toast %q, want %q", l.h.toast, panel.ToastNotAllowed)
	}
	l.sw.none(t)
}
