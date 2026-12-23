package turn

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

const rules = rulesHead + heardRule + rulesTail

// liveRules are the rules over a Live session: the same, but the session's
// input transcription says what was heard, so there is no heard tool.
const liveRules = rulesHead + rulesTail

const (
	rulesHead = `Du bist die Sprachsteuerung eines Smart Homes mit openHAB.
Antworte immer auf Deutsch, kurz, in ein bis zwei Sätzen, ohne Aufzählungen und ohne Markdown.
`
	heardRule = "Rufe zuerst heard mit dem wörtlich Gehörten auf.\n"
	rulesTail = `Schalte nur Items aus der Liste. Ist nicht eindeutig, welches gemeint ist, oder hast du etwas nicht sicher verstanden, schalte nichts und frage kurz nach.
Items mit Zugriff „nur lesen“ darfst du abfragen, aber nicht schalten; sage dann, dass sie per Sprache nicht geschaltet werden dürfen.
Sage nach dem Schalten, was du tatsächlich geschaltet hast.
Für Timer nutze timer_start, timer_cancel und timer_list.
Für Musik nutze radio_play, song_play, music_pause, music_resume, music_next, music_stop, music_now und volume_set; dafür brauchst du keine Items.
Für ein Lied oder einen Künstler, auch „auf Spotify“, nutze song_play; für einen Radiosender radio_play.
Wird ein anderer Lautsprecher oder eine Gruppe genannt („auf dem Dot“, „auf Gruppe Küche“, „überall“), gib ihn bei radio_play, song_play oder music_stop als target an.
Kommen Kandidaten zurück, spiele keinen davon auf Verdacht, sondern frage kurz, welcher gemeint ist. Sage nur, was laut Ergebnis tatsächlich läuft.
Sagt jemand nur „Stopp“, „Abbrechen“, „Schon gut“, „Vergiss es“, „Nein danke“ oder Ähnliches, vor allem auf eine Rückfrage von dir, rufe end_conversation auf und sage nichts dazu. Hast du nicht gerade etwas gefragt und läuft Musik, beendet „Stopp“ die Musik (music_stop).
Lauter oder leiser heißt volume_set mit delta +1 oder -1.
Für das Wetter nutze weather; nenne nur Werte aus dem Ergebnis. Es kennt nur das Wetter zu Hause für heute und die nächsten sechs Tage: fragt jemand nach einem anderen Ort, sage, dass du nur das Wetter zu Hause kennst, statt zu raten.`
)

var (
	weekdays = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	months   = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
)

// system returns the system instruction for a turn at time now.
func (r *Runner) system(now time.Time) string { return r.systemFor(now, r.calendarOn()) }

// systemFor is system with the calendar's availability read once by the caller (cal), so the
// prompt line and the tools offered agree.
func (r *Runner) systemFor(now time.Time, cal bool) string {
	return r.body(rules, cal) + clockLine(now)
}

// liveSystem is the instruction a Live session is set up with at time now,
// with the exchange ex a follow-up continues (nil: none).
func (r *Runner) liveSystem(now time.Time, ex *exchange) string {
	return r.liveBase(ex) + clockLine(now)
}

// liveBase is liveSystem without the clock: a session prepared at the wake
// word is used as long as it is still the same, even when the minute has
// changed since (the clock then lags by at most the question).
func (r *Runner) liveBase(ex *exchange) string { return r.liveBaseFor(ex, r.calendarOn()) }

// liveBaseFor is liveBase with the calendar's availability read once by the caller (cal).
func (r *Runner) liveBaseFor(ex *exchange, cal bool) string {
	return r.body(liveRules, cal) + ex.block()
}

// body is the rules (with the calendar line when cal, the calendar is available) and the item list.
func (r *Runner) body(rules string, cal bool) string {
	r.itemsMu.Lock()
	lines, loaded, permsOK := r.lines, r.allowed != nil, r.permsOK
	r.itemsMu.Unlock()

	var b strings.Builder
	b.WriteString(inLanguage(rules))
	if cal {
		b.WriteString("\n" + calendarRule)
	}
	if r.notices != nil {
		b.WriteString("\n" + noticeRule)
	}
	b.WriteString("\n\nItems (Name | Label | Typ | Räume | Zugriff):\n")
	if loaded && !permsOK {
		b.WriteString("(Die Sprachfreigaben aus openHAB sind gerade nicht lesbar; schalte nichts.)\n")
	}
	switch {
	case !loaded:
		b.WriteString("(Die Item-Liste ist gerade nicht verfügbar; schalte nichts.)\n")
	case lines == "":
		b.WriteString("(keine)\n")
	default:
		b.WriteString(lines)
	}
	return b.String()
}

// inLanguage is the rules with the language in use to answer in. All the model reads stays German.
func inLanguage(rules string) string {
	l := i18n.Current()
	if l.Code == i18n.German {
		return rules
	}
	return strings.Replace(rules, "Antworte immer auf Deutsch,", "Antworte immer auf "+l.German+
		" (die Texte hier und die Ergebnisse der Werkzeuge sind deutsch: übersetze, was du daraus sagst; Namen bleiben),", 1)
}

// clockLine tells the model the date and time now.
func clockLine(now time.Time) string {
	return fmt.Sprintf("\nJetzt ist %s, der %d. %s %d (%s), %s Uhr.",
		weekdays[now.Weekday()], now.Day(), months[now.Month()-1], now.Year(),
		now.Format("02.01.2006"), now.Format("15:04"))
}

func baseType(typ string) string {
	base, _, _ := strings.Cut(typ, ":")
	return base
}

// listable reports whether it may be listed at all: it has a label and is
// not a Group.
func listable(it openhab.Item) bool {
	return strings.TrimSpace(it.Label) != "" && baseType(it.Type) != "Group"
}

// buildItems selects the allowed items and renders their prompt lines. An
// item is allowed when it is listable, its voice permission (perms) is
// READ_ONLY or READ_WRITE, and, if voiceItems is not empty, it is one of
// them. writable holds the allowed items with READ_WRITE. missing lists
// configured voice items that openHAB does not have.
func buildItems(items []openhab.Item, voiceItems []string, perms map[string]openhab.Permission) (allowed map[string]openhab.Item, writable map[string]bool, lines string, missing []string) {
	groupLabels := map[string]string{}
	byName := map[string]openhab.Item{}
	for _, it := range items {
		byName[it.Name] = it
		if baseType(it.Type) == "Group" {
			groupLabels[it.Name] = it.Label
		}
	}
	candidates := items
	if len(voiceItems) > 0 {
		candidates = nil
		for _, name := range voiceItems {
			if it, ok := byName[name]; ok {
				candidates = append(candidates, it)
			} else {
				missing = append(missing, name)
			}
		}
	}
	allowed, writable = map[string]openhab.Item{}, map[string]bool{}
	for _, it := range candidates {
		p := perms[it.Name]
		if !listable(it) || p < openhab.ReadOnly {
			continue
		}
		allowed[it.Name] = it
		if p >= openhab.ReadWrite {
			writable[it.Name] = true
		}
	}
	names := make([]string, 0, len(allowed))
	for n := range allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		it := allowed[n]
		rooms := make([]string, 0, len(it.Groups))
		for _, g := range it.Groups {
			l := strings.TrimSpace(groupLabels[g])
			if l == "" {
				l = g
			}
			rooms = append(rooms, clean(l))
		}
		access := "nur lesen"
		if writable[n] {
			access = "schalten"
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s | %s\n", clean(it.Name), clean(it.Label), clean(it.Type), strings.Join(rooms, ", "), access)
	}
	return allowed, writable, b.String(), missing
}

// clean keeps a value on its line and out of the column separators.
func clean(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\n", " ", "\r", " ", "|", "/").Replace(s))
}
