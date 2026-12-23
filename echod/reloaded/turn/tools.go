package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

func strParam(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func object(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

// itemDesc makes the model pass an item's name exactly as listed: code
// accepts only exact names, so a paraphrase is refused, never guessed at.
const itemDesc = "Der exakte Item-Name aus der ersten Spalte der Item-Liste, Zeichen für Zeichen " +
	"mit Groß- und Kleinschreibung und Unterstrichen (z. B. Licht_Wohnzimmer); nie das Label, nie übersetzt oder umformuliert."

// targetDesc describes the speaker of a music tool.
const targetDesc = "Anderer Lautsprecher oder Gruppe, wie gesagt, z. B. Dot, Show oder Überall; leer, wenn keiner genannt ist: dann dieses Gerät."

// tools are the functions offered to the model (Runner.offered leaves calendar_search out while
// the calendar is not available).
var tools = []gemini.Tool{
	{
		Name:        "heard",
		Description: "Meldet wörtlich, was du gehört hast. Nur fürs Protokoll; immer zuerst aufrufen.",
		Parameters:  object([]string{"text"}, map[string]any{"text": strParam("Das Gehörte, wörtlich.")}),
	},
	{
		Name:        "get_state",
		Description: "Liest den aktuellen Zustand eines Items aus der Liste.",
		Parameters:  object([]string{"item"}, map[string]any{"item": strParam(itemDesc)}),
	},
	{
		Name: "send_command",
		Description: "Schaltet ein Item aus der Liste. Erlaubte Befehle je Typ: Switch ON oder OFF; " +
			"Dimmer und Color ON, OFF oder eine ganze Zahl 0 bis 100; Rollershutter UP, DOWN, STOP oder 0 bis 100; Number eine Zahl.",
		Parameters: object([]string{"item", "command"}, map[string]any{
			"item": strParam(itemDesc),
			"command": strParam("Genau ein Befehl, sonst nichts: ON, OFF, UP, DOWN oder STOP in Großbuchstaben, " +
				"oder eine Zahl ohne Einheit und ohne Prozentzeichen wie 50 oder 21.5."),
		}),
	},
	{
		Name:        "timer_start",
		Description: "Startet einen benannten Timer auf dem Gerät (1 Sekunde bis 24 Stunden).",
		Parameters: object([]string{"name", "seconds"}, map[string]any{
			"name":    strParam("Name des Timers, z. B. Nudeln; leer für einen allgemeinen Timer."),
			"seconds": map[string]any{"type": "integer", "description": "Dauer in Sekunden."},
		}),
	},
	{
		Name:        "timer_cancel",
		Description: "Bricht einen laufenden Timer ab.",
		Parameters:  object([]string{"name"}, map[string]any{"name": strParam("Name des Timers.")}),
	},
	{
		Name:        "timer_list",
		Description: "Listet die laufenden Timer mit Restzeit.",
	},
	{
		Name: "radio_play",
		Description: "Spielt einen Internet-Radiosender auf dem Gerät (Favoriten zuerst, sonst Radio-Browser). " +
			"Passen mehrere Sender, wird nichts gespielt und es kommen Kandidaten zurück: dann nachfragen.",
		Parameters: object([]string{"name"}, map[string]any{
			"name":   strParam("Name des Senders, wie gesagt, z. B. SWR3."),
			"target": strParam(targetDesc),
		}),
	},
	{
		Name: "song_play",
		Description: "Sucht ein Lied und/oder einen Künstler in Music Assistant (Spotify) und spielt es auf dem Gerät. " +
			"Auch wenn „auf Spotify“ gesagt wird. Mindestens track oder artist angeben. " +
			"Passen mehrere Treffer, wird nichts gespielt und es kommen Kandidaten zurück: dann nachfragen.",
		Parameters: object(nil, map[string]any{
			"track":  strParam("Titel des Lieds; leer, wenn nur ein Künstler gewünscht ist."),
			"artist": strParam("Künstler oder Band; leer, wenn nicht genannt."),
			"target": strParam(targetDesc),
		}),
	},
	{Name: "music_pause", Description: "Pausiert die laufende Musik (Radio oder AirPlay)."},
	{Name: "music_resume", Description: "Setzt pausierte Musik fort (fortsetzen; weiter, wenn die Musik pausiert ist)."},
	{Name: "music_next", Description: "Springt zum nächsten Titel (nächstes Lied), wo die Quelle das kann. Beim Radio nicht möglich."},
	{Name: "music_stop", Description: "Beendet die Musik (Radio oder AirPlay).",
		Parameters: object(nil, map[string]any{"target": strParam(targetDesc)})},
	{
		Name: "volume_set",
		Description: "Stellt die Lautstärke des Geräts (0 bis 10) für Musik und Antworten. Genau eins angeben: " +
			"level für einen genannten Wert, delta für lauter (+1) oder leiser (-1); nie auf 10 ohne ausdrücklich genannten Wert.",
		Parameters: object(nil, map[string]any{
			"level": map[string]any{"type": "integer", "description": "Neue Lautstärke 0 bis 10."},
			"delta": map[string]any{"type": "integer", "description": "Änderung -3 bis 3; lauter/leiser ist +1/-1."},
		}),
	},
	{Name: "music_now", Description: "Sagt, was gerade läuft (Sender oder Titel), und ob etwas läuft."},
	{
		Name: "weather",
		Description: "Liefert das Wetter zu Hause, am Standort des Geräts, für heute oder einen der nächsten sechs Tage: " +
			"Wetterlage, Höchst- und Tiefstwert in °C, Regenwahrscheinlichkeit, für heute auch die Temperatur jetzt und im Lauf des Tages. " +
			"Andere Orte kennt es nicht.",
		Parameters: object(nil, map[string]any{
			"day": map[string]any{"type": "integer", "description": "Wie viele Tage ab heute: 0 = heute (Vorgabe), 1 = morgen, bis 6. Für einen Wochentag rechne ihn anhand des Datums im Prompt in diese Zahl um."},
		}),
	},
	{Name: "end_conversation", Description: "Beendet das Gespräch sofort und ohne Antwort, wenn jemand nichts mehr möchte (Stopp, Abbrechen, Schon gut, Vergiss es)."},
	calendarTool, // offered only while the calendar is available (Runner.offered)
}

// liveTools are the tools offered over a Live session: all but heard.
var liveTools = func() []gemini.Tool {
	var out []gemini.Tool
	for _, t := range tools {
		if t.Name != "heard" {
			out = append(out, t)
		}
	}
	return out
}()

func okResult(kv ...any) map[string]any {
	m := map[string]any{"ok": true}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func errResult(format string, a ...any) map[string]any {
	return map[string]any{"error": fmt.Sprintf(format, a...)}
}

// exec runs one tool call and returns its function result. ctx carries the
// turn deadline. Every call except heard is noted in st.calls.
func (r *Runner) exec(ctx context.Context, c gemini.Call, st *turnState) map[string]any {
	if c.Name == "heard" {
		st.heard = strings.TrimSpace(argString(c.Args, "text"))
		return okResult()
	}
	res := r.run(ctx, c, st)
	args, _ := json.Marshal(c.Args)
	status := "ok"
	if e, ok := res["error"]; ok {
		status = fmt.Sprint(e)
	}
	st.calls = append(st.calls, fmt.Sprintf("%s %s -> %s", c.Name, args, status))
	return res
}

func (r *Runner) run(ctx context.Context, c gemini.Call, st *turnState) map[string]any {
	switch c.Name {
	case "get_state":
		return r.getState(ctx, argString(c.Args, "item"), st)
	case "send_command":
		return r.sendCommand(ctx, argString(c.Args, "item"), argString(c.Args, "command"), st)
	case "timer_start":
		return r.timerStart(argString(c.Args, "name"), c.Args["seconds"], st)
	case "timer_cancel":
		return r.timerCancel(argString(c.Args, "name"), st)
	case "timer_list":
		return r.timerList()
	case "radio_play":
		return r.radioPlay(ctx, argString(c.Args, "name"), argString(c.Args, "target"), st)
	case "song_play":
		return r.songPlay(ctx, argString(c.Args, "track"), argString(c.Args, "artist"), argString(c.Args, "target"), st)
	case "music_stop":
		if target := strings.TrimSpace(argString(c.Args, "target")); target != "" {
			return r.musicStopOn(ctx, target, st)
		}
		return r.musicControl(ctx, c.Name, st)
	case "music_pause", "music_resume", "music_next":
		return r.musicControl(ctx, c.Name, st)
	case "end_conversation":
		if r.music != nil && !st.followUp {
			// "Stopp" out of the blue means the music, whichever tool the model picks.
			if _, playing := r.music.Now(); playing {
				return r.musicControl(ctx, "music_stop", st)
			}
		}
		st.dismissals++
		return okResult("result", "Das Gespräch ist beendet. Sage nichts mehr.")
	case "volume_set":
		return r.volumeSet(c.Args, st)
	case "music_now":
		return r.musicNowTool()
	case "weather":
		return r.weatherTool(c.Args["day"])
	case noticeReadName, noticeClearName:
		if r.notices != nil {
			return r.noticeTool(ctx, c.Name, st)
		}
	case calendarToolName:
		if r.calendarOn() { // not offered otherwise: unknown, as any other tool not offered
			return r.calendarTool(c.Args)
		}
	}
	return errResult("Unbekanntes Werkzeug %q.", c.Name)
}

// allowedItem resolves name against the allow-list.
func (r *Runner) allowedItem(name string, st *turnState) (openhab.Item, map[string]any) {
	if !r.itemsLoaded() {
		st.openhabDown = true
		return openhab.Item{}, errResult("Die Item-Liste ist nicht verfügbar, openHAB ist gerade nicht erreichbar. Es wurde nichts geschaltet.")
	}
	ok, it := r.lookup(name)
	if !ok {
		return openhab.Item{}, errResult("Das Item %q ist nicht freigegeben. Es wurde nichts geschaltet.", name)
	}
	return it, nil
}

func (r *Runner) getState(ctx context.Context, name string, st *turnState) map[string]any {
	it, refused := r.allowedItem(name, st)
	if refused != nil {
		return refused
	}
	if ctx.Err() != nil {
		return errResult("Die Zeit ist abgelaufen.")
	}
	cur, err := await(ctx, func(c context.Context) (openhab.Item, error) { return r.house.Item(c, name) })
	if err != nil {
		return houseError(ctx, err, st, false)
	}
	return okResult("item", it.Name, "label", it.Label, "state", cur.State)
}

func (r *Runner) sendCommand(ctx context.Context, name, command string, st *turnState) map[string]any {
	it, refused := r.allowedItem(name, st)
	if refused != nil {
		return refused
	}
	if ok, permsOK := r.canWrite(name); !ok {
		if !permsOK {
			return errResult("Die Sprachfreigaben aus openHAB sind gerade nicht lesbar. Es wurde nichts geschaltet.")
		}
		return errResult("Das Item %q ist per Sprache nur zum Lesen freigegeben. Es wurde nichts geschaltet.", name)
	}
	cmd, reason := checkCommand(it.Type, command)
	if cmd == "" {
		return errResult("%s Es wurde nichts geschaltet.", reason)
	}
	if ctx.Err() != nil {
		return errResult("Die Zeit für diesen Befehl ist abgelaufen. Es wurde nichts geschaltet.")
	}
	_, err := await(ctx, func(c context.Context) (struct{}, error) { return struct{}{}, r.house.Send(c, name, cmd) })
	if err != nil {
		return houseError(ctx, err, st, true)
	}
	st.acted = true
	return okResult("item", it.Name, "label", it.Label, "command", cmd)
}

// houseError turns an openHAB failure into a function result.
func houseError(ctx context.Context, err error, st *turnState, sending bool) map[string]any {
	suffix := ""
	if sending {
		suffix = " Es wurde nichts geschaltet."
	}
	switch {
	case errors.Is(err, openhab.ErrUnreachable):
		st.openhabDown = true
		return errResult("openHAB ist gerade nicht erreichbar.%s", suffix)
	case errors.Is(err, openhab.ErrUnauthorized):
		st.openhabDown = true
		return errResult("openHAB hat den Zugriff verweigert.%s", suffix)
	case errors.Is(err, openhab.ErrNoItem):
		return errResult("Dieses Item gibt es in openHAB nicht.%s", suffix)
	case ctx.Err() != nil && sending:
		return errResult("Zeitüberschreitung; ob geschaltet wurde, ist unklar.")
	case ctx.Err() != nil:
		return errResult("Zeitüberschreitung.")
	}
	if sending {
		return errResult("Das Schalten ist fehlgeschlagen.")
	}
	return errResult("Der Zustand konnte nicht gelesen werden.")
}

var (
	percentRE = regexp.MustCompile(`^[0-9]{1,3}$`)
	decimalRE = regexp.MustCompile(`^-?[0-9]{1,9}(\.[0-9]{1,6})?$`)
)

// checkCommand validates command for an item of type typ (a dimension suffix
// such as Number:Power is ignored). It returns the normalised command, or ""
// and a German reason.
func checkCommand(typ, command string) (string, string) {
	base, _, _ := strings.Cut(typ, ":")
	c := strings.ToUpper(strings.TrimSpace(command))
	oneOf := func(words ...string) bool {
		for _, w := range words {
			if c == w {
				return true
			}
		}
		return false
	}
	percent := func() (string, bool) {
		if !percentRE.MatchString(c) {
			return "", false
		}
		n, err := strconv.Atoi(c)
		if err != nil || n > 100 {
			return "", false
		}
		return strconv.Itoa(n), true
	}
	switch base {
	case "Switch":
		if oneOf("ON", "OFF") {
			return c, ""
		}
		return "", fmt.Sprintf("Befehl %q passt nicht zum Typ Switch; erlaubt sind ON oder OFF.", command)
	case "Dimmer", "Color":
		if oneOf("ON", "OFF") {
			return c, ""
		}
		if p, ok := percent(); ok {
			return p, ""
		}
		return "", fmt.Sprintf("Befehl %q passt nicht zum Typ %s; erlaubt sind ON, OFF oder eine ganze Zahl von 0 bis 100.", command, base)
	case "Rollershutter":
		if oneOf("UP", "DOWN", "STOP") {
			return c, ""
		}
		if p, ok := percent(); ok {
			return p, ""
		}
		return "", fmt.Sprintf("Befehl %q passt nicht zum Typ Rollershutter; erlaubt sind UP, DOWN, STOP oder eine ganze Zahl von 0 bis 100.", command)
	case "Number":
		if decimalRE.MatchString(c) {
			return c, ""
		}
		return "", fmt.Sprintf("Befehl %q passt nicht zum Typ Number; erlaubt ist eine Zahl wie 21.5.", command)
	}
	return "", fmt.Sprintf("Items vom Typ %q können per Sprache nicht geschaltet werden.", typ)
}

func (r *Runner) timerStart(name string, seconds any, st *turnState) map[string]any {
	if r.timers == nil {
		return errResult("Timer sind nicht verfügbar.")
	}
	s, ok := argNumber(seconds)
	if !ok || s < 1 || s > 24*3600 {
		return errResult("Die Dauer muss zwischen 1 Sekunde und 24 Stunden liegen.")
	}
	tm, err := r.timers.Start(name, time.Duration(math.Round(s))*time.Second)
	switch {
	case errors.Is(err, timer.ErrExists):
		return errResult("Ein Timer namens %q läuft schon.", name)
	case errors.Is(err, timer.ErrDuration):
		return errResult("Die Dauer muss zwischen 1 Sekunde und 24 Stunden liegen.")
	case err != nil:
		return errResult("Der Timer konnte nicht gestartet werden.")
	}
	st.acted = true
	return okResult("name", tm.Name, "seconds", int(math.Round(s)), "ends", tm.Ends.Format("15:04:05"))
}

func (r *Runner) timerCancel(name string, st *turnState) map[string]any {
	if r.timers == nil {
		return errResult("Timer sind nicht verfügbar.")
	}
	if err := r.timers.Cancel(name); err != nil {
		return errResult("Es läuft kein Timer namens %q.", name)
	}
	st.acted = true
	return okResult("name", name)
}

func (r *Runner) timerList() map[string]any {
	if r.timers == nil {
		return errResult("Timer sind nicht verfügbar.")
	}
	now := r.now()
	list := []any{}
	for _, t := range r.timers.List() {
		left := int(math.Ceil(t.Ends.Sub(now).Seconds()))
		if left < 0 {
			left = 0
		}
		list = append(list, map[string]any{"name": t.Name, "remaining_seconds": left})
	}
	return okResult("timers", list)
}

// argString reads a string argument; numbers are formatted without exponent.
func argString(args map[string]any, key string) string {
	switch v := args[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	}
	return ""
}

func argNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case string:
		if !decimalRE.MatchString(strings.TrimSpace(x)) {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}
