package display

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanText(t *testing.T) {
	if got := CleanText("A\u202Eb\nc\x00d"); got != "Ab cd" {
		t.Fatalf("got %q", got)
	}
	long := CleanText(strings.Repeat("x", 500))
	if n := utf8.RuneCountInString(long); n != 300 || !strings.HasSuffix(long, "…") {
		t.Fatalf("long: %d runes, %q…", n, long[len(long)-8:])
	}
	if got := CleanText(strings.Repeat("y", 300)); got != strings.Repeat("y", 300) {
		t.Fatal("300 runes cut")
	}
	cases := map[string]string{
		"  Küche \t\r\n Licht  ":                       "Küche Licht",
		"Herd 🔥 an":                                    "Herd 🔥 an",
		"👨‍👩‍👧":                                        "👨‍👩‍👧", // ZWJ stays
		"\u200B\u200E\u200F\u061C\uFEFFx\u2066y\u2069": "xy",
		"a\u202Ab\u202Bc\u202Cd\u202De\u2067f\u2068g":  "abcdefg",
		"\x07\x1b[31mrot":                              "[31mrot",
		"":                                             "",
		"\n\t":                                         "",
	}
	for in, want := range cases {
		if got := CleanText(in); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
}
