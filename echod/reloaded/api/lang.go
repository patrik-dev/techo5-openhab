package api

import (
	"encoding/json"
	"html"
	"path"
	"regexp"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// The page in the language in use. index.html is written in German and translated here, text by text;
// app.js translates its own texts with those of lang.js. The help pages exist whole in each language.

const (
	langPath = "/lang.js"
	helpDir  = "web/help/"
	helpPath = "/help/"
)

// HelpPages are the German help pages of this device by name, for the translation.
func HelpPages() map[string]string {
	out := map[string]string{}
	for p, f := range staticRoutes {
		if strings.HasPrefix(p, helpPath) {
			if b, err := staticFiles.ReadFile(f[0]); err == nil {
				out[helpName(p)] = forRing(p, string(b), board.HasRing)
			}
		}
	}
	return out
}

func helpName(p string) string { return strings.TrimSuffix(path.Base(p), ".md") }

// page is what the server answers for the static path p, made of file: for the device called short, with
// or without a screen, in the language in use.
func page(p, file, short string, ring bool) ([]byte, error) {
	lang := i18n.Current().Code
	if p == langPath {
		return named(langJS(lang), short), nil
	}
	b, err := staticFiles.ReadFile(file)
	if err != nil {
		return nil, err
	}
	s := forRing(p, string(b), ring)
	if lang != i18n.German {
		switch {
		case p == "/":
			s = strings.Replace(translateHTML(s), `<html lang="de">`, `<html lang="`+lang+`">`, 1)
		case strings.HasPrefix(p, helpPath):
			s = translatedHelp(p, s, ring)
		}
	}
	return named(s, short), nil
}

func langJS(lang string) string {
	b, _ := json.Marshal(map[string]any{"lang": lang, "decimal": i18n.Decimal(), "texts": i18n.Texts()})
	return "window.LANG = " + string(b) + ";\n"
}

var (
	// htmlText is a text between two tags, htmlAttr an attribute people see or hear.
	htmlText = regexp.MustCompile(`>([^<>]+)<`)
	htmlAttr = regexp.MustCompile(`\b(placeholder|aria-label|title)="([^"]+)"`)
	spaces   = regexp.MustCompile(`\s+`)
)

const helpLabel = "Hilfe: " // before a card's title in aria-label

// htmlKey is the text of an HTML snippet as it is looked up.
func htmlKey(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(s), " "))
}

func translateHTML(s string) string {
	tr := func(raw string) string {
		k := htmlKey(raw)
		if rest, ok := strings.CutPrefix(k, helpLabel); ok {
			return html.EscapeString(i18n.T("Hilfe") + ": " + i18n.T(rest))
		}
		v := i18n.T(k)
		if k == "" || v == k {
			return raw
		}
		lead, trail := "", ""
		if raw[0] == ' ' || raw[0] == '\n' {
			lead = " "
		}
		if c := raw[len(raw)-1]; c == ' ' || c == '\n' {
			trail = " "
		}
		return lead + html.EscapeString(v) + trail
	}
	s = htmlAttr.ReplaceAllStringFunc(s, func(m string) string {
		p := htmlAttr.FindStringSubmatch(m)
		return p[1] + `="` + tr(p[2]) + `"`
	})
	return htmlText.ReplaceAllStringFunc(s, func(m string) string { return ">" + tr(m[1:len(m)-1]) + "<" })
}

var helpHeading = regexp.MustCompile(`(?m)^#{1,4} .+$`)

// translatedHelp is the help page p in the language in use, else in English. Each heading carries the
// anchor of the German one, which the links and the "?" of the page name.
func translatedHelp(p, german string, ring bool) string {
	s, ok := i18n.Help(helpName(p))
	if !ok {
		b, err := staticFiles.ReadFile(helpDir + "en/" + path.Base(p))
		if err != nil {
			return german
		}
		s = strings.ReplaceAll(string(b), "\r\n", "\n")
		if r := noScreenEN[p]; r != nil && ring {
			s = r.Replace(s)
		}
	}
	anchors := helpHeading.FindAllString(german, -1)
	if len(helpHeading.FindAllString(s, -1)) != len(anchors) {
		return german // the links would lead astray
	}
	n := 0
	return helpHeading.ReplaceAllStringFunc(s, func(h string) string {
		a := slug(strings.TrimLeft(anchors[n], "# "))
		n++
		return h + " {#" + a + "}"
	})
}

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// slug is the anchor of a German heading, as app.js makes it (helpSlug there).
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, c := range umlauts.Replace(strings.ToLower(s)) {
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
