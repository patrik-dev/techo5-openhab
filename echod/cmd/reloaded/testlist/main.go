// Command testlist writes the voice test list for the owner: spoken sentences
// built from the real item labels of the house, with the effect to expect.
// It only reads from openHAB (GET); the token is never printed.
//
//	go run ./cmd/reloaded/testlist -config ../local/config.json -out ../local/testliste.md
//
// The result contains item labels, so it belongs in local/ (git-ignored).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

const (
	maxLines = 40
	maxReads = 5 // questions about a value (Number, String, ...) besides the power ones
)

// line is one row of the list: the sentence to speak and what must happen.
type line struct{ Sentence, Effect string }

func main() {
	cfgPath := flag.String("config", "../local/config.json", "config file with the openHAB URL and token")
	out := flag.String("out", "../local/testliste.md", "list to write")
	pref := flag.String("prefer", "../local/test-items.txt", "optional file with item names to prefer, one per line")
	flag.Parse()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fail(err)
	}
	c := openhab.New(cfg.OpenHAB.URL, cfg.OpenHAB.Token)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items, err := c.Items(ctx)
	if err != nil {
		fail(err)
	}
	allowed, writable, err := turn.VoiceAccess(ctx, c, items, cfg.OpenHAB.VoiceItems)
	if err != nil {
		fail(err)
	}
	var list []openhab.Item
	for _, it := range items {
		if _, ok := allowed[it.Name]; ok {
			list = append(list, it)
		}
	}
	labels := map[string]string{} // group name -> label, for rooms
	for _, it := range items {
		labels[it.Name] = it.Label
	}
	lines := Build(list, writable, labels, readNames(*pref))
	if err := os.WriteFile(*out, []byte(Render(lines)), 0o600); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s: %d lines from %d allowed items (%d switchable)\n", *out, len(lines), len(list), len(writable))
}

func readNames(path string) map[string]bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			m[l] = true
		}
	}
	return m
}

var powerRe = regexp.MustCompile(`(?i)strom|leistung|watt|energie|kwh`)

func baseType(t string) string { b, _, _ := strings.Cut(t, ":"); return b }

func room(it openhab.Item, groupLabels map[string]string) string {
	for _, g := range it.Groups {
		if l := strings.TrimSpace(groupLabels[g]); l != "" {
			return l
		}
	}
	return ""
}

// Build returns at most maxLines lines. items are the voice-allowed items,
// writable those among them the voice may switch; only those get switching
// sentences. The pick is deterministic: sorted by name, spread over item
// types and rooms, items named in prefer first.
func Build(items []openhab.Item, writable map[string]bool, groupLabels map[string]string, prefer map[string]bool) []line {
	sorted := append([]openhab.Item(nil), items...)
	sort.Slice(sorted, func(i, j int) bool {
		pi, pj := prefer[sorted[i].Name], prefer[sorted[j].Name]
		if pi != pj {
			return pi
		}
		return sorted[i].Name < sorted[j].Name
	})

	var l []line
	add := func(s, e string) { l = append(l, line{s, e}) }

	l = append(l, fixedSentences()...)
	var power []openhab.Item
	for _, it := range sorted {
		if baseType(it.Type) == "Number" && (powerRe.MatchString(it.Label) || strings.HasSuffix(it.Type, ":Power") || strings.HasSuffix(it.Type, ":Energy")) && len(power) < 3 {
			power = append(power, it)
		}
	}
	kind := "Stromfrage"
	if len(power) == 0 {
		// No power item released: ask about other consumption values instead.
		kind = "Verbrauchsfrage (kein Strom-Item freigegeben)"
		for _, it := range sorted {
			if baseType(it.Type) == "Number" && strings.Contains(strings.ToLower(it.Label), "verbrauch") && len(power) < 3 {
				power = append(power, it)
			}
		}
	}
	for _, it := range power {
		add(fmt.Sprintf("Wie ist %s?", it.Label), fmt.Sprintf("%s: nennt den aktuellen Wert von %s.", kind, it.Label))
	}

	budget := maxLines - len(l) - 1 // lines left for item sentences (one is kept for the read-only placeholder)
	usedPower := map[string]bool{}
	for _, it := range power {
		usedPower[it.Name] = true
	}
	// Round-robin over types (and rooms within a type) so the sample is varied.
	byType := map[string][]openhab.Item{}
	var types []string
	for _, it := range sorted {
		if usedPower[it.Name] {
			continue
		}
		t := baseType(it.Type)
		if _, ok := byType[t]; !ok {
			types = append(types, t)
		}
		byType[t] = append(byType[t], it)
	}
	sort.Strings(types)
	seenRoom := map[string]bool{}
	seenLabel := map[string]bool{}
	reads := 0
	var picks []openhab.Item
	for progressed := true; progressed && len(picks) < budget; {
		progressed = false
		for _, t := range types {
			q := byType[t]
			if len(q) == 0 {
				continue
			}
			// Prefer an item from a room not used yet; else the first.
			idx := 0
			for i, it := range q {
				if !seenRoom[t+"|"+room(it, groupLabels)] || prefer[it.Name] {
					idx = i
					break
				}
			}
			it := q[idx]
			byType[t] = append(q[:idx:idx], q[idx+1:]...)
			key := strings.ToLower(strings.TrimSpace(it.Label))
			if seenLabel[key] {
				progressed = true // an item with this label is in the list already
				continue
			}
			isRead := !writable[it.Name] || (t != "Switch" && t != "Dimmer" && t != "Rollershutter")
			if isRead && reads >= maxReads {
				continue
			}
			seenRoom[t+"|"+room(it, groupLabels)] = true
			if n := itemLines(it, writable[it.Name]); len(n) > 0 && len(picks) < budget && len(l)+len(n) <= maxLines-1 {
				picks = append(picks, it)
				seenLabel[key] = true
				if isRead {
					reads++
				}
				for _, x := range n { // an on/off pair always goes in whole
					add(x.Sentence, x.Effect)
				}
				progressed = true
			}
		}
	}
	add("Schalte (ein Gerät, das du in openHAB auf READ_ONLY gesetzt hast, hier mit seinem Namen eintragen) ein.", "Wird abgelehnt (nur lesen), es wird nichts geschaltet. Der Besitzer trägt hier den Satz mit dem echten Namen ein.")
	if len(l) > maxLines {
		l = l[:maxLines]
	}
	return l
}

// itemLines returns one or two sentences for it.
func itemLines(it openhab.Item, canWrite bool) []line {
	name := it.Label
	switch baseType(it.Type) {
	case "Switch":
		if canWrite {
			return []line{
				{fmt.Sprintf("Schalte %s ein.", name), fmt.Sprintf("%s geht an; kurze Bestätigung.", name)},
				{fmt.Sprintf("Schalte %s aus.", name), fmt.Sprintf("%s geht aus.", name)},
			}
		}
		return []line{{fmt.Sprintf("Ist %s an?", name), fmt.Sprintf("Nennt den Zustand von %s.", name)}}
	case "Dimmer":
		if canWrite {
			return []line{
				{fmt.Sprintf("Stelle %s auf 40 Prozent.", name), fmt.Sprintf("%s steht auf 40 %%.", name)},
				{fmt.Sprintf("Mach %s aus.", name), fmt.Sprintf("%s geht aus (0 %%).", name)},
			}
		}
		return []line{{fmt.Sprintf("Wie hell ist %s?", name), fmt.Sprintf("Nennt die Helligkeit von %s.", name)}}
	case "Rollershutter":
		if canWrite {
			return []line{
				{fmt.Sprintf("Fahre %s hoch.", name), fmt.Sprintf("%s fährt ganz hoch.", name)},
				{fmt.Sprintf("Fahre %s auf 50 Prozent.", name), fmt.Sprintf("%s fährt auf halbe Höhe.", name)},
			}
		}
		return []line{{fmt.Sprintf("Wie weit ist %s offen?", name), fmt.Sprintf("Nennt die Position von %s.", name)}}
	default: // Number, String, Contact, ...: read only
		return []line{{fmt.Sprintf("Wie ist %s?", name), fmt.Sprintf("Nennt den aktuellen Wert von %s.", name)}}
	}
}

func fixedSentences() []line {
	return []line{
		{"Stelle einen Timer auf eine Minute.", "Timer läuft, kurze Bestätigung; nach einer Minute ertönt der Timer."},
		{"Stelle einen Timer für die Nudeln auf fünf Minuten.", "Timer „Nudeln“ läuft mit 5 Minuten."},
		{"Wie lange läuft der Timer noch?", "Nennt die Restzeit der Timer."},
		{"Stelle einen Timer auf zwanzig Sekunden.", "Timer läuft, nach 20 Sekunden ertönt er."},
		{"Brich alle Timer ab.", "Timer sind weg; Bestätigung."},
		{"Wie spät ist es?", "Nennt die richtige Uhrzeit."},
		{"Welcher Wochentag ist heute?", "Nennt den richtigen Wochentag."},
		{"Was ist siebzehn mal dreiundzwanzig?", "391."},
		{"Wie heißt die Hauptstadt von Australien?", "Canberra."},
		{"Erzähl mir einen kurzen Witz.", "Ein kurzer Witz, auf Deutsch, ohne Schaltvorgang."},
		{"Mach das Licht an.", "Absichtlich mehrdeutig: es kommt eine Rückfrage, welches Licht; nichts wird geschaltet."},
		{"Schalte es aus.", "Absichtlich mehrdeutig: Rückfrage, was gemeint ist; nichts wird geschaltet."},
		{"Mach es heller.", "Absichtlich mehrdeutig: Rückfrage, was heller werden soll; nichts wird geschaltet."},
	}
}

// Render writes the list as a Markdown table.
func Render(lines []line) string {
	var b strings.Builder
	b.WriteString("# Testliste Sprachsteuerung\n\n")
	b.WriteString("ACHTUNG: Diese Liste wurde automatisch erzeugt. Vor dem Sprechen durchlesen und alle Sätze streichen, die nichts schalten dürfen (zum Beispiel Heizung, Schloss, Garage, Rollläden bei offenem Fenster).\n\n")
	b.WriteString("Jeden Satz laut sagen (erst „Alexa“, dann den Satz) und die Wirkung vergleichen.\n\n")
	b.WriteString("| Nr | Satz | Erwartete Wirkung |\n|---|---|---|\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "| %d | %s | %s |\n", i+1, cell(l.Sentence), cell(l.Effect))
	}
	return b.String()
}

func cell(s string) string { return strings.ReplaceAll(s, "|", "/") }

func fail(err error) {
	fmt.Fprintln(os.Stderr, "testlist:", err)
	os.Exit(1)
}
