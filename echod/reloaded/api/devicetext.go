package api

import (
	"regexp"
	"strings"
)

// The page and its help are written for the Show. On another device they name that device, and on one
// without a screen what needs a screen is hidden (class needs-screen).

var showWord = regexp.MustCompile(`\bShow\b`)

const loginHint = "Den Code zeigt der Echo Show: im Bedienfeld oben das Zahnrad antippen, unter „Webseite“ steht „Code 123 456“. Ein Code gilt 5 Minuten und nur einmal."

const noScreenLogin = "Einen neuen Code erzeugt der Punkt oben auf dem Echo Show: lange drücken, bis der Ring kurz aufleuchtet. Auslesen lässt er sich über SSH aus /run/techo-reloaded/login-code. Ein Code gilt 5 Minuten und nur einmal."

// noScreen replaces texts by page on a device without a screen, before the device's name goes in.
var noScreen = map[string]*strings.Replacer{
	"/": strings.NewReplacer(loginHint, noScreenLogin),
	"/help/bedienung.md": strings.NewReplacer("mit der Stimme, am Bildschirm und über das Zahnrad.\n",
		"mit der Stimme und den Tasten.\n\n## Ohne Bildschirm\n\n"+
			"Der Echo Show hat keinen Bildschirm. Alles auf dieser Seite, was Bedienfeld, Kacheln, Zahnrad oder Anzeige\n"+
			"beschreibt, gilt für ihn nicht. Stattdessen:\n\n"+
			"- **Der Ring** pulsiert blau beim Zuhören und kreist blau beim Nachdenken. Pulsiert er orange,\n"+
			"  gibt es eine Benachrichtigung, ein Timer klingelt, oder der Gemini-Zugang fehlt noch.\n"+
			"- **Punkt kurz drücken:** eine Benachrichtigung vorlesen; gibt es keine: zuhören ohne Weckwort, einen klingelnden Timer beenden oder die Antwort abbrechen.\n"+
			"- **Punkt lange drücken:** neuer Anmeldecode für diese Seite.\n"+
			"- **Radio:** Es spielen nur MP3-Sender.\n"),
}

// forDevice is the static file b of the page at path as the device called short shows it, in German.
func forDevice(path string, b []byte, short string, ring bool) []byte {
	return named(forRing(path, string(b), ring), short)
}

// named puts the device's name in.
func named(s, short string) []byte { return []byte(showWord.ReplaceAllString(s, short)) }

// forRing is the German file s of the page at path for a device with or without a screen.
func forRing(path, s string, ring bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n") // as in the replacements, whatever the checkout has
	if !ring {
		return s
	}
	if r := noScreen[path]; r != nil {
		s = r.Replace(s)
	}
	if path == "/app.css" {
		s += "\n.needs-screen { display: none !important; }\n"
	}
	return s
}

// noScreenEN is noScreen for the English help; the headings are the same in number and order.
var noScreenEN = map[string]*strings.Replacer{
	"/help/bedienung.md": strings.NewReplacer("by voice, on the screen and with the gear.\n",
		"by voice and with the buttons.\n\n## Without a screen\n\n"+
			"The Echo Show has no screen. Everything on this page about the control panel, tiles, gear or display\n"+
			"does not apply to it. Instead:\n\n"+
			"- **The ring** pulses blue while listening and circles blue while thinking. When it pulses orange,\n"+
			"  there is a notification, a timer is ringing, or the Gemini key is still missing.\n"+
			"- **Press the dot briefly:** hear a notification; if there is none: listen without the wake word, end a\n"+
			"  ringing timer or stop the answer.\n"+
			"- **Hold the dot:** new login code for this page.\n"+
			"- **Radio:** only MP3 stations play.\n"),
}
