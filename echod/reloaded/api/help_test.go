package api

import (
	"regexp"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// helpPages are the help texts the page shows under "Hilfe".
var helpPages = []string{"bedienung", "einstellungen", "musik", "betrieb"}

func helpFiles(t *testing.T) map[string]string {
	t.Helper()
	e := newWebEnv(t)
	out := map[string]string{}
	for _, p := range helpPages {
		w := e.req("GET", "/help/"+p+".md", "")
		if w.Code != 200 {
			t.Fatalf("%s: %d", p, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "text/markdown; charset=utf-8" {
			t.Errorf("%s: content type %q", p, ct)
		}
		if w.Header().Get("Content-Security-Policy") != csp || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", p, w.Header())
		}
		out[p] = strings.ReplaceAll(w.Body.String(), "\r\n", "\n")
	}
	return out
}

// helpSlug is the anchor of a heading as app.js makes it (helpSlug there).
func helpSlug(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue").Replace(strings.ToLower(s))
	var b strings.Builder
	dash := false
	for _, c := range s {
		if 'a' <= c && c <= 'z' || '0' <= c && c <= '9' {
			b.WriteRune(c)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func helpAnchors(md string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(md, "\n") {
		if m := regexp.MustCompile(`^#{1,4} (.+)$`).FindStringSubmatch(line); m != nil {
			out[helpSlug(m[1])] = true
		}
	}
	return out
}

func TestHelpServed(t *testing.T) {
	e := newWebEnv(t)
	for _, p := range []string{"/help/", "/help/x.md", "/help/../index.html", "/help/bedienung"} {
		if w := e.req("GET", p, ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// Off with the page.
	e = newWebEnvWith(t, webConfig(false), nil)
	if w := e.req("GET", "/help/bedienung.md", ""); w.Code != 404 {
		t.Errorf("page off: %d", w.Code)
	}
}

func TestHelpTexts(t *testing.T) {
	files := helpFiles(t)
	link := regexp.MustCompile(`\]\(([^)]*)\)`)
	for p, md := range files {
		if !strings.HasPrefix(md, "# ") {
			t.Errorf("%s: no title", p)
		}
		low := strings.ToLower(md)
		// For the owner at the device and on the page: no PC tools, no shell, no addresses, no HTML.
		for _, bad := range []string{"http://", "https://", ".ps1", "ssh", "powershell", "local/config", "<", "docs/"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s contains %q", p, bad)
			}
		}
		// Links go to other help pages (and their headings) only.
		for _, m := range link.FindAllStringSubmatch(md, -1) {
			page, anchor, _ := strings.Cut(m[1], "#")
			if page == "" {
				page = p + ".md"
			}
			name := strings.TrimSuffix(page, ".md")
			target, ok := files[name]
			if !ok || !strings.HasSuffix(page, ".md") {
				t.Errorf("%s: link to %q", p, m[1])
				continue
			}
			if anchor != "" && !helpAnchors(target)[anchor] {
				t.Errorf("%s: link to %q: no such heading", p, m[1])
			}
		}
	}
	// The Notweg in the owner's words (P5-R28).
	b := files["betrieb"]
	for _, want := range []string{"Uhr und Kacheln", "5 Sekunden", "fünf- bis sechsmal innerhalb von 10 Minuten", "Ein Mal mehr schadet nicht"} {
		if !strings.Contains(b, want) {
			t.Errorf("betrieb: no %q", want)
		}
	}
}

// Every "?" of the page opens a heading of the help that exists.
func TestHelpButtonsHaveTargets(t *testing.T) {
	files := helpFiles(t)
	html := pageFiles(t)["/"]
	refs := regexp.MustCompile(`data-help="([a-z]+)#([a-z0-9-]+)"`).FindAllStringSubmatch(html, -1)
	if len(refs) < 8 {
		t.Fatalf("only %d help buttons", len(refs))
	}
	for _, m := range refs {
		md, ok := files[m[1]]
		if !ok || !helpAnchors(md)[m[2]] {
			t.Errorf("help button %s#%s has no target", m[1], m[2])
		}
	}
}

func TestHelpSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Zugänge":                 "zugaenge",
		"Radio & Musik":           "radio-musik",
		"Anzeige und Ansagen":     "anzeige-und-ansagen",
		"Wenn TECHO5 übernimmt":   "wenn-techo5-uebernimmt",
		"Strom-Anzeigen (Pillen)": "strom-anzeigen-pillen",
	} {
		if got := helpSlug(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestHelpMentionsMA(t *testing.T) {
	files := helpFiles(t)
	m := files["musik"]
	for _, want := range []string{"Music Assistant", "AirPlay", "Lied"} {
		if !strings.Contains(m, want) {
			t.Errorf("musik: no %q", want)
		}
	}
	if !strings.Contains(files["einstellungen"], "Music Assistant") || !strings.Contains(files["einstellungen"], "AirPlay") {
		t.Error("einstellungen does not explain the new sections")
	}
	if strings.Contains(strings.ToLower(files["bedienung"]+files["einstellungen"]+m), "spotify & radio") {
		t.Error("old heading")
	}
	html := pageFiles(t)["/"]
	for _, want := range []string{`id="card-ma"`, `id="card-airplay"`, `data-help="musik#`, `id="ma-test"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
}

func TestHelpMentionsCalendar(t *testing.T) {
	files := helpFiles(t)
	for _, want := range []string{"Kalender-Seite", "ganz hinten", "Als Nächstes", "läuft bis"} {
		if !strings.Contains(files["bedienung"], want) {
			t.Errorf("bedienung: no %q", want)
		}
	}
	for _, want := range []string{"TimeTree", "inoffiziell", "Passwort"} {
		if !strings.Contains(files["einstellungen"], want) {
			t.Errorf("einstellungen: no %q", want)
		}
	}
}

func TestHelpMentionsRadioView(t *testing.T) {
	files := helpFiles(t)
	for _, want := range []string{"Radio-Ansicht", "nach rechts", "Halten", "Zuletzt gehört"} {
		if !strings.Contains(files["musik"], want) {
			t.Errorf("musik: no %q", want)
		}
	}
	if !strings.Contains(files["einstellungen"], "Die ersten 6 liegen auf den Radio-Tasten des "+board.Short+".") {
		t.Error("einstellungen: no sentence on the first six favorites")
	}
}
