package api

import (
	"regexp"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

func english(t *testing.T) {
	i18n.Use("en", "")
	t.Cleanup(func() { i18n.Use("de", "") })
}

func pageOf(t *testing.T, p, short string, ring bool) string {
	t.Helper()
	b, err := page(p, staticRoutes[p][0], short, ring)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPageInEnglish(t *testing.T) {
	german := pageOf(t, "/", "Show", false)
	english(t)
	for _, dev := range []struct {
		short string
		ring  bool
	}{{"Show", false}, {"Dot", true}} {
		h := pageOf(t, "/", dev.short, dev.ring)
		for _, want := range []string{`<html lang="en">`, "<title>Echo " + dev.short + " – Settings</title>", `aria-label="Help: Tiles"`, ">Save</button>",
			"Weather &amp; calendar", `placeholder="leave unchanged"`} {
			if !strings.Contains(h, want) {
				t.Errorf("%s: no %q", dev.short, want)
			}
		}
		// Nothing but texts changed: the same tags in the same order.
		tags := regexp.MustCompile(`<[a-z/][^\s>]*|\b(?:id|data-field|data-target|data-help|class)="[^"]*"`)
		if a, b := tags.FindAllString(german, -1), tags.FindAllString(h, -1); strings.Join(a, " ") != strings.Join(b, " ") {
			t.Errorf("%s: the page's elements changed", dev.short)
		}
		if m := regexp.MustCompile(`>[^<]*[äöüßÄÖÜ„][^<]*<`).FindString(h); m != "" {
			t.Errorf("%s: still German: %q", dev.short, m)
		}
		js := pageOf(t, langPath, dev.short, dev.ring)
		if !strings.HasPrefix(js, "window.LANG = {") || !strings.Contains(js, `"Speichern":"Save"`) || !strings.Contains(js, `"decimal":"."`) {
			t.Errorf("lang.js: %.100s", js)
		}
		if dev.short == "Dot" && showWord.MatchString(js+h) {
			t.Error("the Dot's page still names the Show")
		}
	}
}

func TestLangJSGerman(t *testing.T) {
	if js := pageOf(t, langPath, "Show", false); js != `window.LANG = {"decimal":",","lang":"de","texts":{}};`+"\n" {
		t.Errorf("%q", js)
	}
}

// Every help page has an English one with the same headings, so that links and "?" lead there too.
func TestHelpInEnglish(t *testing.T) {
	german := map[string]string{}
	for _, ring := range []bool{false, true} {
		for _, p := range helpPages {
			german[p] = pageOf(t, "/help/"+p+".md", "Show", ring)
		}
		english(t)
		for _, p := range helpPages {
			h := pageOf(t, "/help/"+p+".md", "Show", ring)
			if h == german[p] {
				t.Errorf("%s ring=%t: not translated, or another number of headings", p, ring)
				continue
			}
			level := regexp.MustCompile(`(?m)^#+ `)
			if a, b := level.FindAllString(german[p], -1), level.FindAllString(h, -1); strings.Join(a, "") != strings.Join(b, "") {
				t.Errorf("%s ring=%t: headings %v, %v", p, ring, a, b)
			}
			links := regexp.MustCompile(`\]\(([^)]*)\)`)
			if a, b := links.FindAllString(german[p], -1), links.FindAllString(h, -1); strings.Join(a, "") != strings.Join(b, "") {
				t.Errorf("%s ring=%t: links\n%v\n%v", p, ring, a, b)
			}
			for _, m := range regexp.MustCompile(`(?m)^#+ (.+)$`).FindAllStringSubmatch(german[p], -1) {
				if !strings.Contains(h, " {#"+helpSlug(m[1])+"}") {
					t.Errorf("%s: no anchor for %q", p, m[1])
				}
			}
			for _, bad := range []string{"http://", "https://", "ssh", "<", "docs/"} {
				if strings.Contains(strings.ToLower(h), bad) {
					t.Errorf("%s contains %q", p, bad)
				}
			}
		}
		i18n.Use("de", "")
	}
}

// A German error reaches the page in the language in use.
func TestErrorsInEnglish(t *testing.T) {
	e := newWebEnv(t)
	english(t)
	if w := e.req("GET", "/web/config", ""); !strings.Contains(w.Body.String(), "not logged in") {
		t.Errorf("%s", w.Body)
	}
}
