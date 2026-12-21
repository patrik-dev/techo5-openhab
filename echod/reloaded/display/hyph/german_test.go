package hyph

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// German breaks the panel's long names between the parts of a compound with a strong point (weight
// 3 or more), and never within 2 letters of an end.
func TestGermanCompounds(t *testing.T) {
	h := German()
	for word, must := range map[string][]string{
		"Außentemperatur":    {"Außen", "temperatur"},
		"Musikzimmerfenster": {"Musikzimmer", "fenster"}, // Musik-zimmer weighs only 1
		"Wärmepumpe":         {"Wärme", "pumpe"},
		"Baumhauslicht":      {"Baumhaus", "licht"}, // Baum-haus weighs only 1
		"Raumtemperatur":     {"Raum", "temperatur"},
		"Trinkwasser":        {"Trink", "wasser"},
	} {
		pts := h.Points(word)
		at := 0
		for _, part := range must[:len(must)-1] {
			at += utf8.RuneCountInString(part)
			i := slices.IndexFunc(pts, func(p Point) bool { return p.At == at })
			if i < 0 || pts[i].Weight < 3 {
				t.Errorf("%s: no strong point after %q (got %s, %v)", word, part, h.Hyphenate(word), pts)
			}
		}
		for _, p := range pts {
			if p.At < 2 || p.At > utf8.RuneCountInString(word)-2 {
				t.Errorf("%s: point %d within 2 letters of an end", word, p)
			}
		}
		t.Logf("%s", h.Hyphenate(word))
	}
}

func TestGermanNoPoints(t *testing.T) {
	h := German()
	for _, w := range []string{"", "a", "Bad", "Licht", "x1y2z3abc", "Vor-lauf"} {
		if pts := h.Points(w); len(pts) != 0 && (len(w) < 4 || strings.ContainsAny(w, "0123456789-")) {
			t.Errorf("%q: points %v", w, pts)
		}
	}
}
