package api

import (
	"regexp"
	"strings"
)

// The page and its help are written for the Show. On another device they name that device, and on one
// without a screen what needs a screen is hidden (class needs-screen).

var showWord = regexp.MustCompile(`\bShow\b`)

const loginHint = "Den Code zeigt der Echo Show: im Bedienfeld oben das Zahnrad antippen, unter „Webseite“ steht „Code 123 456“. Ein Code gilt 5 Minuten und nur einmal."

// noScreen replaces texts by page on a device without a screen, before the device's name goes in.
var noScreen = map[string]*strings.Replacer{
	"/": strings.NewReplacer(loginHint,
		"Einen neuen Code erzeugt der Punkt oben auf dem Echo Show: lange drücken, bis der Ring kurz aufleuchtet. Auslesen lässt er sich über SSH aus /run/techo-reloaded/login-code. Ein Code gilt 5 Minuten und nur einmal."),
	"/help/bedienung.md": strings.NewReplacer("mit der Stimme, am Bildschirm und über das Zahnrad.\n",
		"mit der Stimme und den Tasten.\n\n## Ohne Bildschirm\n\n"+
			"Der Echo Show hat keinen Bildschirm. Alles auf dieser Seite, was Bedienfeld, Kacheln, Zahnrad oder Anzeige\n"+
			"beschreibt, gilt für ihn nicht. Stattdessen:\n\n"+
			"- **Der Ring** pulsiert blau beim Zuhören und kreist blau beim Nachdenken. Orange heißt: ein Timer klingelt\n"+
			"  oder der Gemini-Zugang fehlt noch.\n"+
			"- **Punkt kurz drücken:** zuhören ohne Weckwort, einen klingelnden Timer beenden oder die Antwort abbrechen.\n"+
			"- **Punkt lange drücken:** neuer Anmeldecode für diese Seite.\n"+
			"- **Radio:** Es spielen nur MP3-Sender.\n"),
}

// forDevice is the static file b of the page at path as the device called short shows it.
func forDevice(path string, b []byte, short string, ring bool) []byte {
	if short == "Show" && !ring {
		return b
	}
	s := string(b)
	if ring {
		// Line ends as in the replacements, whatever the checkout has.
		s = strings.ReplaceAll(s, "\r\n", "\n")
		if r := noScreen[path]; r != nil {
			s = r.Replace(s)
		}
		if path == "/app.css" {
			s += "\n.needs-screen { display: none !important; }\n"
		}
	}
	return []byte(showWord.ReplaceAllString(s, short))
}
