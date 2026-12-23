package display

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fonts"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display/hyph"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// minSplit is the fewest letters a word split with a hyphen leaves on either line, where the word
// is long enough for that.
const minSplit = 3

// wrapLabel breaks s into at most maxLines lines no wider than width pixels in face: at a space,
// else after a hyphen in s, else at a German hyphenation point (hyph.German; where the parts of a
// compound meet before between syllables), else inside a word too wide for a line on its own (the
// part that fits, with "-", but no fewer than 3 letters on either line where avoidable). A break
// that lets the rest fit on the last line goes before one that does not. What still does not fit
// ends the last line with "…" (Ellipsize). One line is Ellipsize(face, s, width); "" or only spaces
// is no line at all.
func wrapLabel(face font.Face, s string, width int, maxLines int) []string {
	fits := func(t string) bool { return fonts.MeasureString(face, t).Ceil() <= width }
	rest := strings.Join(strings.Fields(s), " ")
	var lines []string
	for rest != "" && len(lines) < maxLines {
		if fits(rest) {
			return append(lines, rest)
		}
		line, next, ok := "", "", false
		if len(lines) < maxLines-1 {
			line, next, ok = breakLine(rest, fits, len(lines) == maxLines-2)
		}
		if !ok {
			if e := Ellipsize(face, rest, width); e != "" {
				lines = append(lines, e)
			}
			return lines
		}
		lines, rest = append(lines, line), next
	}
	return lines
}

// breakLine is the first line of rest (which does not fit as a whole) and what follows it; ok is
// false when not even one letter and a hyphen fit. With beforeLast the line after it is the last,
// and a break whose rest fits there wins.
func breakLine(rest string, fits func(string) bool, beforeLast bool) (line, next string, ok bool) {
	restOK := func(next string) bool { return !beforeLast || fits(next) }
	space, hyphen := -1, -1 // the end of the longest line that fits ending before a space / with a hyphen
	_, lastN := utf8.DecodeLastRuneInString(rest)
	over := len(rest) - lastN // where the first rune that does not fit starts (rest does not fit)
	for i, r := range rest {
		if i == 0 {
			continue
		}
		if !fits(rest[:i]) {
			_, n := utf8.DecodeLastRuneInString(rest[:i])
			over = i - n
			break
		}
		switch r {
		case ' ':
			space = i
		case '-':
			if rest[i+1:] != "" && rest[i+1] != ' ' && rest[i-1] != ' ' && fits(rest[:i+1]) {
				hyphen = i + 1
			}
		}
	}
	// The word the line runs out in: its hyphenation points that fit, in the order hyphenPoints gives,
	// the first whose rest fits wins.
	hy := hyphenPoints(rest, over, fits)
	if space > 0 && restOK(rest[space+1:]) {
		return rest[:space], rest[space+1:], true
	}
	if hyphen > space && restOK(rest[hyphen:]) {
		return rest[:hyphen], rest[hyphen:], true
	}
	for _, p := range hy {
		if restOK(rest[p.end:]) {
			return rest[:p.end] + "-", rest[p.end:], true
		}
	}
	switch {
	case space > 0:
		return rest[:space], rest[space+1:], true
	case hyphen > 0:
		return rest[:hyphen], rest[hyphen:], true
	case len(hy) > 0: // nothing leaves a rest that fits: still the best point ("Wärme-", not "Wärmepum-")
		return rest[:hy[0].end] + "-", rest[hy[0].end:], true
	}
	return splitWord(rest, fits)
}

// hyphenAt is a hyphenation point that fits: the line ends at byte end of the text, then "-".
type hyphenAt struct {
	end    int
	weight uint8
}

// hyphenPoints are the hyphenation points of the run of letters in rest around byte at whose line
// (with "-") fits: the strong ones first, earliest first, then the others, latest first.
func hyphenPoints(rest string, at int, fits func(string) bool) []hyphenAt {
	isLetter := func(r rune) bool { return unicode.IsLetter(r) }
	r, _ := utf8.DecodeRuneInString(rest[at:])
	if !isLetter(r) {
		return nil
	}
	start := at
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(rest[:start])
		if !isLetter(r) {
			break
		}
		start -= n
	}
	end := at
	for end < len(rest) {
		r, n := utf8.DecodeRuneInString(rest[end:])
		if !isLetter(r) {
			break
		}
		end += n
	}
	word := rest[start:end]
	var out []hyphenAt
	if i18n.Current().Code != i18n.German {
		return out // names in another language do not break like German ones
	}
	for _, p := range hyph.German().Points(word) {
		b := start + byteOffset(word, p.At)
		if fits(rest[:b] + "-") {
			out = append(out, hyphenAt{b, p.Weight})
		}
	}
	// A strong point (3 or more) mostly sits where the parts of a compound meet, the first of them
	// mostly at the first part ("Warm-wasser", not "Warmwas-ser" though both weigh 3 or more).
	strong := func(h hyphenAt) bool { return h.weight >= 3 }
	sort.SliceStable(out, func(i, j int) bool {
		if strong(out[i]) != strong(out[j]) {
			return strong(out[i])
		}
		if strong(out[i]) {
			return out[i].end < out[j].end
		}
		return out[i].end > out[j].end
	})
	return out
}

// byteOffset is where the rune at index n of s starts.
func byteOffset(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// splitWord cuts the first word of rest, too wide for a line, with a hyphen.
func splitWord(rest string, fits func(string) bool) (line, next string, ok bool) {
	word := rest
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		word = rest[:i]
	}
	runes := []rune(word)
	n := 0 // the most letters that fit with a hyphen
	for n+1 < len(runes) && fits(string(runes[:n+1])+"-") {
		n++
	}
	if n == 0 {
		return "", "", false
	}
	if len(runes)-minSplit >= minSplit {
		n = min(n, len(runes)-minSplit)
	}
	line = string(runes[:n])
	if !strings.HasSuffix(line, "-") {
		line += "-"
	}
	return line, string(runes[n:]) + rest[len(word):], true
}
