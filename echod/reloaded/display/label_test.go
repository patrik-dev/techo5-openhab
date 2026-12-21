package display

import (
	"fmt"
	"image"

	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

// tileTextW is the width of a tile's text at 4 columns (149 px less the padding on both sides).
const tileTextW = 121

func TestWrapLabel(t *testing.T) {
	f := NewFace(true, 20)
	w := func(s string) int { return fonts.MeasureString(f, s).Ceil() }
	for _, c := range []struct {
		name  string
		s     string
		width int
		want  []string
	}{
		{"fits in one line", "Kachel 1", tileTextW, []string{"Kachel 1"}},
		{"two words over two lines", "Dimmer Flur", w("Dimmer Flur") - 1, []string{"Dimmer", "Flur"}},
		{"compound at its parts", "Baumhauslicht", tileTextW, []string{"Baumhaus-", "licht"}},
		{"Außentemperatur", "Außentemperatur", tileTextW, []string{"Außen-", "temperatur"}},
		{"Raumtemperatur", "Raumtemperatur", tileTextW, []string{"Raum-", "temperatur"}},
		{"Wärmepumpe", "Wärmepumpe", w("Wärmepumpe") - 1, []string{"Wärme-", "pumpe"}},
		{"compound part even when the rest is cut", "Wärmepumpe aktuelle Leistung", tileTextW, []string{"Wärme-", "pumpe akt…"}},
		{"Trinkwasser", "Trinkwasser", w("Trinkwasser") - 1, []string{"Trink-", "wasser"}},
		{"Musikzimmerfenster", "Musikzimmerfenster", w("Musikzimmer-"), []string{"Musikzimmer-", "fenster"}},
		{"syllable where the parts do not fit", "Musikzimmerfenster", tileTextW, []string{"Musikzim-", "merfenster"}},
		{"no fewer than 3 letters split off", "Mmmmmmmm", w("Mmmmmmm-"), []string{"Mmmmm-", "mmm"}},
		{"after an existing hyphen", "Wohnzimmer-Rollladen", w("Wohnzimmer-Rollladen") - 1, []string{"Wohnzimmer-", "Rollladen"}},
		{"after a hyphen rather than cut the rest", "Bad Wohnzimmer-Rollladen", w("Bad Wohnzimmer-"), []string{"Bad Wohnzimmer-", "Rollladen"}},
		{"empty", "", tileTextW, nil},
		{"only spaces", "   ", tileTextW, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := wrapLabel(f, c.s, c.width, 2)
			if !slices.Equal(got, c.want) {
				t.Errorf("wrapLabel(%q, %d) = %q, want %q", c.s, c.width, got, c.want)
			}
		})
	}
}

// A third word that would need a third line ends the second with "…".
func TestWrapLabelEllipsis(t *testing.T) {
	f := NewFace(true, 20)
	got := wrapLabel(f, "Steckdose Terrasse Carport", tileTextW, 2)
	if len(got) != 2 || got[0] != "Steckdose" || !strings.HasPrefix(got[1], "Terrasse ") || !strings.HasSuffix(got[1], ellipsisRune) {
		t.Fatalf("got %q, want [Steckdose, Terrasse …]", got)
	}
	for _, l := range got {
		if fonts.MeasureString(f, l).Ceil() > tileTextW {
			t.Errorf("line %q wider than %d", l, tileTextW)
		}
	}
}

// One line is Ellipsize; every line fits, whatever comes in.
func TestWrapLabelBounds(t *testing.T) {
	f := NewFace(true, 20)
	if got := wrapLabel(f, "Baumhauslicht", tileTextW, 1); !slices.Equal(got, []string{Ellipsize(f, "Baumhauslicht", tileTextW)}) {
		t.Errorf("one line: %q", got)
	}
	for _, s := range []string{strings.Repeat("W", 500), strings.Repeat("a-", 200), "Ä😀 x", "WWWWW WWWWW WWWWW"} {
		for _, width := range []int{1, 20, 60, tileTextW} {
			got := wrapLabel(f, s, width, 2)
			if len(got) > 2 {
				t.Errorf("%q at %d: %d lines", s[:min(len(s), 10)], width, len(got))
			}
			for _, l := range got {
				if fonts.MeasureString(f, l).Ceil() > width || !utf8.ValidString(l) {
					t.Errorf("%q at %d: line %q does not fit", s[:min(len(s), 10)], width, l)
				}
			}
		}
	}
}

// A name on two lines keeps clear of the icon circle and a shutter's buttons, in 2 rows and in 3
// (where a plain tile's name goes under the circle and its state beside it).
func TestHomeTwoLineNameClearOfIcon(t *testing.T) {
	for _, rows := range []int{2, 3} {
		t.Run(fmt.Sprintf("4x%d", rows), func(t *testing.T) {
			draw := func(label string) *image.RGBA {
				tiles := []panel.Tile{
					{Item: "A", Label: label, Icon: "lightbulb", Kind: panel.KindSwitch},
					{Item: "B", Label: label, Icon: "window-shutter", Kind: panel.KindRollershutter},
					{Item: "C", Label: label, Icon: "lightbulb", Kind: panel.KindDimmer},
				}
				e := newHomeEnv(t, tiles, func(m *HomeModel) { m.Rows = rows })
				e.store.Set("A", "OFF")
				e.store.Set("B", "40")
				e.store.Set("C", "60")
				e.h.Draw(e.cv, e.clk.Now())
				return e.cv
			}
			none, named := draw(""), draw("Schlafzimmer Licht")
			g := homeLayout(4, rows)
			for i, r := range g.Tiles[:3] {
				cr := image.Rect(r.Min.X+tilePad, r.Min.Y+tilePad, r.Min.X+tilePad+iconCircle, r.Min.Y+tilePad+iconCircle)
				keepOut := []image.Rectangle{cr}
				if i == 1 {
					zs := g.zones(r)
					keepOut = append(keepOut, image.Rect(zs[0].Min.X, zs[0].Min.Y, zs[2].Max.X, zs[2].Max.Y))
				}
				top, bottom := r.Max.Y, r.Min.Y
				for y := r.Min.Y; y < r.Max.Y; y++ {
					for x := r.Min.X; x < r.Max.X; x++ {
						if named.RGBAAt(x, y) == none.RGBAAt(x, y) {
							continue
						}
						top, bottom = min(top, y), max(bottom, y)
						for _, k := range keepOut {
							if image.Pt(x, y).In(k) {
								t.Fatalf("tile %d: the name draws at (%d,%d), inside %v", i, x, y, k)
							}
						}
					}
				}
				twoLines := bottom-top > nameSize+nameSize/2 // more than one line's letters high
				if want := !(i == 1 && rows == 3); twoLines != want {
					t.Errorf("tile %d: name ink %d px high (y %d-%d), want two lines %v", i, bottom-top, top, bottom, want)
				}
			}
		})
	}
}

// In three rows every tile but a rollershutter puts its state beside the icon, whatever its name;
// in two rows the state is under the name.
func TestHomeThreeRowsStateBesideIcon(t *testing.T) {
	kinds := []panel.Kind{panel.KindDimmer, panel.KindNumber, panel.KindString} // states that do not switch the tile's colour
	states := [2][]string{{"10", "7.7", "abc"}, {"90", "13.6", "xyz"}}
	for _, rows := range []int{2, 3} {
		for _, label := range []string{"Vorlauf", "Wärmepumpe aktuelle Leistung"} {
			draw := func(set []string) *image.RGBA {
				var tiles []panel.Tile
				for i, k := range kinds {
					tiles = append(tiles, panel.Tile{Item: fmt.Sprintf("K%d", i), Label: label, Icon: "lightbulb", Kind: k})
				}
				e := newHomeEnv(t, tiles, func(m *HomeModel) { m.Rows = rows })
				for i, s := range set {
					e.store.Set(fmt.Sprintf("K%d", i), s)
				}
				e.h.Draw(e.cv, e.clk.Now())
				return e.cv
			}
			a, b := draw(states[0]), draw(states[1])
			for i, r := range homeLayout(4, rows).Tiles[:len(kinds)] {
				cr := image.Rect(r.Min.X+tilePad, r.Min.Y+tilePad, r.Min.X+tilePad+iconCircle, r.Min.Y+tilePad+iconCircle)
				beside, below := 0, 0
				for y := r.Min.Y; y < r.Max.Y; y++ {
					for x := r.Min.X; x < r.Max.X; x++ {
						if a.RGBAAt(x, y) == b.RGBAAt(x, y) || image.Pt(x, y).In(cr) {
							continue // the circle changes with on and off
						}
						if y < cr.Max.Y && x >= cr.Max.X {
							beside++
						} else if y >= cr.Max.Y {
							below++
						}
					}
				}
				if wantBeside := rows == 3; (beside > 0 && below == 0) != wantBeside || (below > 0 && beside == 0) == wantBeside {
					t.Errorf("4x%d %q tile %d (%s): state pixels beside the icon %d, below it %d", rows, label, i, kinds[i], beside, below)
				}
			}
		}
	}
}
