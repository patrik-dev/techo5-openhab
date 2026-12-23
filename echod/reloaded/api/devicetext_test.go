package api

import (
	"strings"
	"testing"
)

func TestPageNamesTheDevice(t *testing.T) {
	for path, f := range staticRoutes {
		if path == langPath {
			continue // made, not read; TestPageInEnglish
		}
		b, err := staticFiles.ReadFile(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if got := forDevice(path, b, "Show", false); string(got) != strings.ReplaceAll(string(b), "\r\n", "\n") {
			t.Errorf("%s changed on the Show", path)
		}
		dot := string(forDevice(path, b, "Dot", true))
		if showWord.MatchString(dot) {
			t.Errorf("%s still names the Show on the Dot", path)
		}
		if noScreen[path] != nil && noScreen[path].Replace(strings.ReplaceAll(string(b), "\r\n", "\n")) == strings.ReplaceAll(string(b), "\r\n", "\n") {
			t.Errorf("%s: a text replaced on the Dot is gone from the page", path)
		}
		switch path {
		case "/":
			if !strings.Contains(dot, "<title>Echo Dot") || strings.Contains(dot, "Zahnrad antippen") || strings.Count(dot, "needs-screen") < 8 {
				t.Error("the page does not fit the Dot")
			}
		case "/app.css":
			if !strings.Contains(dot, ".needs-screen { display: none") {
				t.Error("nothing hides what needs a screen")
			}
		}
	}
}
