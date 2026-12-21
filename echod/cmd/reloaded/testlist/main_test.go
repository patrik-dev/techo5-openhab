package main

import (
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func sample() ([]openhab.Item, map[string]bool) {
	var items []openhab.Item
	w := map[string]bool{}
	for i := 0; i < 30; i++ {
		items = append(items,
			openhab.Item{Name: "S" + string(rune('a'+i)), Label: "Schalter " + string(rune('A'+i)), Type: "Switch", Groups: []string{"R1"}},
			openhab.Item{Name: "D" + string(rune('a'+i)), Label: "Dimmer " + string(rune('A'+i)), Type: "Dimmer"},
			openhab.Item{Name: "R" + string(rune('a'+i)), Label: "Rollo " + string(rune('A'+i)), Type: "Rollershutter"})
	}
	items = append(items,
		openhab.Item{Name: "Ro", Label: "Nur Lesen", Type: "Switch"},
		openhab.Item{Name: "P", Label: "Stromverbrauch Haus", Type: "Number:Power"})
	for _, it := range items {
		if it.Name != "Ro" && it.Name != "P" {
			w[it.Name] = true
		}
	}
	return items, w
}

func TestBuildLimitsAndDeterminism(t *testing.T) {
	items, w := sample()
	a := Build(items, w, map[string]string{"R1": "Wohnzimmer"}, nil)
	b := Build(items, w, map[string]string{"R1": "Wohnzimmer"}, nil)
	if len(a) > maxLines || len(a) < 30 {
		t.Fatalf("got %d lines", len(a))
	}
	if Render(a) != Render(b) {
		t.Error("not deterministic")
	}
	out := Render(a)
	for _, want := range []string{"Timer", "Stromverbrauch Haus", "READ_ONLY", "Rückfrage", "Rollo", "Dimmer"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestBuildNoSwitchingForReadOnly(t *testing.T) {
	items, w := sample()
	out := Render(Build(items, w, nil, map[string]bool{"Ro": true}))
	if strings.Contains(out, "Schalte Nur Lesen") {
		t.Error("switching sentence for non-writable item")
	}
	if !strings.Contains(out, "Ist Nur Lesen an?") {
		t.Error("preferred read-only item not asked about")
	}
}

func TestBuildKeepsPairsTogether(t *testing.T) {
	items, w := sample()
	for n := 0; n < 6; n++ { // different item counts shift where the limit falls
		lines := Build(items[n:], w, nil, nil)
		on, off := 0, 0
		for _, l := range lines {
			switch {
			case strings.HasPrefix(l.Sentence, "Schalte Schalter") && strings.HasSuffix(l.Sentence, " ein."):
				on++
			case strings.HasPrefix(l.Sentence, "Schalte Schalter") && strings.HasSuffix(l.Sentence, " aus."):
				off++
			}
		}
		if on != off || len(lines) > maxLines {
			t.Errorf("n=%d: on=%d off=%d lines=%d", n, on, off, len(lines))
		}
	}
}

func TestVerbrauchFallbackLabelled(t *testing.T) {
	items := []openhab.Item{{Name: "G", Label: "Verbrauch Demo", Type: "Number"}}
	out := Render(Build(items, nil, nil, nil))
	if !strings.Contains(out, "Verbrauchsfrage") || strings.Contains(out, "Stromfrage") {
		t.Error("gas question not labelled as Verbrauchsfrage")
	}
}
