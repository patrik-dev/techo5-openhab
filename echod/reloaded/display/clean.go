package display

import (
	"strings"
	"unicode"
)

// cleanMax is the most runes CleanText keeps (the last one then the ellipsis).
const cleanMax = 300

// CleanText makes a text from outside (station, title, artist, item label or state, announcement,
// what was heard) safe to draw: tabs and line breaks become spaces; other control characters and the
// invisible direction and width marks (U+061C, U+200B, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069,
// U+FEFF) are removed, so nothing can turn the order of the characters around; runs of spaces become
// one, the ends are trimmed; and more than 300 runes are cut to 299 and "…". Emoji and the joiner
// that builds them (U+200D) stay.
func CleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false // a space is owed before the next character
	n := 0
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case unicode.Is(unicode.Cc, r), invisible(r):
			continue
		}
		if space {
			b.WriteByte(' ')
			n++
			space = false
		}
		b.WriteRune(r)
		n++
	}
	out := b.String()
	if n <= cleanMax {
		return out
	}
	i, kept := 0, 0
	for j := range out {
		if kept == cleanMax-1 {
			i = j
			break
		}
		kept++
	}
	return strings.TrimRight(out[:i], " ") + "…"
}

// invisible is a direction or width mark CleanText removes.
func invisible(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200B, r == 0x200E, r == 0x200F, r == 0xFEFF:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
