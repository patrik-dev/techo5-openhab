package api

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// pageFiles are the page's three files as the server answers them.
func pageFiles(t *testing.T) map[string]string {
	t.Helper()
	e := newWebEnv(t)
	out := map[string]string{}
	for _, p := range []string{"/", "/app.js", "/app.css"} {
		w := e.req("GET", p, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d", p, w.Code)
		}
		// A checkout with CRLF line endings (core.autocrlf) serves CRLF; the tests search with "\n".
		out[p] = strings.ReplaceAll(w.Body.String(), "\r\n", "\n")
	}
	return out
}

func TestStaticNoExternalURLs(t *testing.T) {
	for p, b := range pageFiles(t) {
		low := strings.ToLower(b)
		for _, bad := range []string{"http://", "https://", "url(//", `src="//`, "src='//", `href="//`, "@import"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s contains %q", p, bad)
			}
		}
	}
}

var (
	scriptTag  = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	styleAttr  = regexp.MustCompile(`(?i)\sstyle\s*=`)
	eventAttr  = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	styleTag   = regexp.MustCompile(`(?i)<style\b`)
	jsURL      = regexp.MustCompile(`(?i)javascript:`)
	setAttrBad = regexp.MustCompile(`setAttribute\(\s*['"](style|on[a-z]+|href|src)['"]`)
)

func TestStaticNoInlineScriptOrStyle(t *testing.T) {
	f := pageFiles(t)
	html := f["/"]
	tags := scriptTag.FindAllStringSubmatch(html, -1)
	if len(tags) == 0 {
		t.Fatal("index.html loads no script")
	}
	if strings.Count(strings.ToLower(html), "<script") != len(tags) {
		t.Error("a <script> tag is not closed")
	}
	for _, m := range tags {
		if !strings.Contains(m[1], "src=") || strings.TrimSpace(m[2]) != "" {
			t.Errorf("inline script: %q", m[0])
		}
	}
	for name, re := range map[string]*regexp.Regexp{"style=": styleAttr, "on…=": eventAttr, "<style>": styleTag, "javascript:": jsURL} {
		if re.MatchString(html) {
			t.Errorf("index.html has %s", name)
		}
	}
	// The script makes its elements without inline styles or handlers, and sets no addresses.
	js := f["/app.js"]
	if setAttrBad.MatchString(js) {
		t.Errorf("app.js sets an inline style, handler or address: %q", setAttrBad.FindString(js))
	}
	if strings.Contains(js, ".style.") || strings.Contains(js, ".style=") || jsURL.MatchString(js) {
		t.Error("app.js changes inline styles or uses javascript:")
	}
}

func TestStaticNoInnerHTML(t *testing.T) {
	js := pageFiles(t)["/app.js"]
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.write", "setTimeout('", `setTimeout("`} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js contains %q", bad)
		}
	}
}

func TestIndexServedWithCSP(t *testing.T) {
	e := newWebEnv(t)
	w := e.req("GET", "/", "")
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") != csp {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	b := w.Body.String()
	for _, want := range []string{`lang="de"`, `<script src="app.js"`, `href="app.css"`, "Einstellungen"} {
		if !strings.Contains(b, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	// The icon font is served from the device itself.
	f := e.req("GET", "/mdi.ttf", "")
	if f.Code != 200 || f.Header().Get("Content-Type") != "font/ttf" || f.Body.Len() != len(mdi.Font) {
		t.Fatalf("mdi.ttf: %d %v %d", f.Code, f.Header().Get("Content-Type"), f.Body.Len())
	}
	if f.Header().Get("Content-Security-Policy") != csp {
		t.Error("mdi.ttf without CSP")
	}
}

func TestIconsListValid(t *testing.T) {
	e := newWebEnv(t)
	if w := e.req("GET", "/web/icons", ""); w.Code != 401 {
		t.Fatalf("icons without session: %d", w.Code)
	}
	l := e.login()
	w := e.authed(l, "GET", "/web/icons", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var list []struct {
		Name string `json:"name"`
		Code int    `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 || len(list) > 60 {
		t.Fatalf("%d icons, want 1..60", len(list))
	}
	seen := map[string]bool{}
	for _, ic := range list {
		r, ok := mdi.Rune(ic.Name)
		if !ok || int(r) != ic.Code {
			t.Errorf("icon %q: rune %U ok=%v, answered %U", ic.Name, r, ok, rune(ic.Code))
		}
		if seen[ic.Name] {
			t.Errorf("icon %q twice", ic.Name)
		}
		seen[ic.Name] = true
	}
	// The panel's own defaults are offered, so a tile can be set back to what it shows anyway.
	for _, n := range []string{"lightbulb", "power", "window-shutter", "thermostat", "gauge", "palette", "window-closed-variant", "solar-power-variant", "transmission-tower", "home-lightning-bolt-outline"} {
		if !seen[n] {
			t.Errorf("icon %q missing", n)
		}
	}
}

// Nothing the page serves, help included, names Spotify any more.
func TestStaticNoSpotify(t *testing.T) {
	n := 0
	err := fs.WalkDir(staticFiles, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		b, err := staticFiles.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(string(b)), "spotify") {
			t.Errorf("%s still names Spotify", p)
		}
		return nil
	})
	if err != nil || n < 5 {
		t.Fatalf("walked %d files: %v", n, err)
	}
}

// TestRadioSettingsParts: the radio favorites are found by name through the Show (never in Radio-Browser
// directly), logos come through the Show, and entry by hand is folded away.
func TestRadioSettingsParts(t *testing.T) {
	f := pageFiles(t)
	html, js := f["/"], f["/app.js"]
	for _, want := range []string{`id="radio-search"`, `id="radio-results"`, `id="radio"`, `<details id="radio-manual"`,
		`id="radio-manual-name"`, `id="radio-manual-url"`, `id="radio-manual-add"`, "Die ersten 6 liegen auf den Radio-Tasten des " + board.Short + "."} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	search := regexp.MustCompile(`<input[^>]*id="radio-search"[^>]*>`).FindString(html)
	for _, want := range []string{`type="search"`, `autocomplete="off"`, `placeholder="Sender suchen, z. B. SWR3"`} {
		if !strings.Contains(search, want) {
			t.Errorf("#radio-search lacks %s: %q", want, search)
		}
	}
	if strings.Contains(html, "radio-add") {
		t.Error("index.html still has radio-add")
	}
	for _, want := range []string{"/web/radio/search", "/web/radio/logo?u=", "encodeURIComponent"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if strings.Contains(js, "radio-browser.info") {
		t.Error("app.js talks to radio-browser.info itself")
	}
}

// TestStaticTimeTreeSection: the TimeTree section has its switch, e-mail, write-only password and
// status line, and says the link is unofficial.
func TestStaticTimeTreeSection(t *testing.T) {
	f := pageFiles(t)
	html, js := f["/"], f["/app.js"]
	for _, want := range []string{`data-field="timetree.enabled"`, `data-field="timetree.email"`, `data-secret="timetree.password"`, `id="timetree-status"`, "inoffiziell", "Inoffizielle Anbindung"} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	email := regexp.MustCompile(`<input[^>]*data-field="timetree.email"[^>]*>`).FindString(html)
	for _, want := range []string{`type="email"`, `autocomplete="off"`} {
		if !strings.Contains(email, want) {
			t.Errorf("timetree.email lacks %s: %q", want, email)
		}
	}
	pw := regexp.MustCompile(`<input[^>]*data-secret="timetree.password"[^>]*>`).FindString(html)
	for _, want := range []string{`type="password"`, `autocomplete="new-password"`} {
		if !strings.Contains(pw, want) {
			t.Errorf("timetree.password lacks %s: %q", want, pw)
		}
	}
	if !strings.Contains(js, "function renderTimeTree(") {
		t.Error("app.js lacks renderTimeTree")
	}
	// Before the first sync (not connected, no error) the line does not claim a connection.
	start := strings.Index(js, "function renderTimeTree(")
	if start < 0 {
		t.Fatal("app.js: the start of renderTimeTree was not found")
	}
	body := js[start:]
	end := strings.Index(body, "\n  }\n")
	if end < 0 {
		t.Fatal(`app.js: the end of renderTimeTree (a line "  }" after its start) was not found`)
	}
	body = body[:end]
	wait, conn := strings.Index(body, "wartet auf ersten Abgleich"), strings.Index(body, "'verbunden, {0}")
	if !strings.Contains(body, "!st.connected") || wait < 0 || conn < 0 || wait > conn {
		t.Errorf("renderTimeTree says connected before the first sync:\n%s", body)
	}
}

// The music's level while the Show listens is a volume from 0 to 10 ("Musik beim Zuhören"), not a
// lowering in dB.
func TestStaticDuckVolume(t *testing.T) {
	html := pageFiles(t)["/"]
	input := regexp.MustCompile(`<input[^>]*data-field="music\.duck_volume"[^>]*>`).FindString(html)
	if input == "" {
		t.Fatal("index.html has no music.duck_volume input")
	}
	for _, want := range []string{`data-kind="int"`, `type="range"`, `min="0"`, `max="10"`, `step="1"`} {
		if !strings.Contains(input, want) {
			t.Errorf("music.duck_volume input lacks %s: %q", want, input)
		}
	}
	for _, want := range []string{"Musik beim Zuhören", `<output data-for="music.duck_volume">`, "0 schaltet sie so lange stumm."} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	if strings.Contains(html, "duck_db") || strings.Contains(html, "Absenkung") {
		t.Error("index.html still has the old lowering in dB")
	}
}

// The sidebar and the page have the same sections in the same order, and only the ones it links to.
func TestPageSections(t *testing.T) {
	html := pageFiles(t)["/"]
	ids := func(re string) []string {
		var out []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(html, -1) {
			out = append(out, m[1])
		}
		return out
	}
	nav, cards := ids(`data-target="(card-[a-z-]+)"`), ids(`<details class="card[^"]*" id="(card-[a-z-]+)"`)
	if len(cards) < 15 || strings.Join(nav, " ") != strings.Join(cards, " ") {
		t.Errorf("sidebar %v, page %v", nav, cards)
	}
	if g, h := ids(`nav-group[^"]*">([^<]+)<`), ids(`<h2 class="group[^"]*">([^<]+)<`); len(g) == 0 || strings.Join(g, "|") != strings.Join(h, "|") {
		t.Errorf("groups in the sidebar %q, on the page %q", g, h)
	}
	js := pageFiles(t)["/app.js"]
	for _, m := range regexp.MustCompile(`'(card-[a-z-]+)'`).FindAllStringSubmatch(js, -1) {
		if !strings.Contains(html, `id="`+m[1]+`"`) {
			t.Errorf("app.js goes to %s, which the page lacks", m[1])
		}
	}
	for _, id := range []string{"wake-cutoff-own", "wake-cutoff-own-field", "wake-cutoff-own-out", "wake-cutoff-range"} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("no #%s", id)
		}
	}
}
