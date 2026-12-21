// Package hyph hyphenates words by Frank Liang's method with TeX hyphenation patterns (\patterns
// and \hyphenation of a hyph-utf8 file). German returns the German patterns (reformed spelling,
// hyph-de-1996), embedded.
package hyph

import (
	"strings"
	"unicode"
)

// Hyphenator finds where words may be hyphenated.
type Hyphenator struct {
	pats        map[string][]uint8 // letters of a pattern -> its values, one more than letters
	maxLen      int                // the most runes of a pattern
	exc         map[string][]int   // exceptions: the lower case word -> its points
	left, right int                // the fewest letters before the first and after the last point
}

// Parse reads the \patterns{...} and \hyphenation{...} of a TeX pattern file (UTF-8, "%" comments).
// left and right are the fewest letters to keep before the first and after the last hyphen.
func Parse(tex string, left, right int) *Hyphenator {
	h := &Hyphenator{pats: map[string][]uint8{}, exc: map[string][]int{}, left: left, right: right}
	var b strings.Builder
	for _, line := range strings.Split(tex, "\n") {
		if i := strings.IndexByte(line, '%'); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	src := b.String()
	for _, f := range strings.Fields(block(src, `\patterns`)) {
		h.addPattern(f)
	}
	for _, f := range strings.Fields(block(src, `\hyphenation`)) {
		h.addException(f)
	}
	return h
}

// block is what stands between the braces after cmd, "" without cmd.
func block(src, cmd string) string {
	i := strings.Index(src, cmd+"{")
	if i < 0 {
		return ""
	}
	src = src[i+len(cmd)+1:]
	if j := strings.IndexByte(src, '}'); j >= 0 {
		return src[:j]
	}
	return src
}

func (h *Hyphenator) addPattern(p string) {
	var letters []rune
	vals := []uint8{0}
	for _, r := range p {
		if r >= '0' && r <= '9' {
			vals[len(vals)-1] = uint8(r - '0')
			continue
		}
		letters = append(letters, r)
		vals = append(vals, 0)
	}
	if len(letters) == 0 {
		return
	}
	h.pats[string(letters)] = vals
	h.maxLen = max(h.maxLen, len(letters))
}

func (h *Hyphenator) addException(w string) {
	var letters []rune
	var pts []int
	for _, r := range w {
		if r == '-' {
			pts = append(pts, len(letters))
			continue
		}
		letters = append(letters, r)
	}
	h.exc[strings.ToLower(string(letters))] = pts
}

// Point is a place where a word may be hyphenated: before the rune at At. Weight is the
// pattern's odd value there (1, 3, 5, ...); in the German patterns a compound's parts mostly meet at
// 3 or more, syllables at 1. An exception's points weigh 1.
type Point struct {
	At     int
	Weight uint8
}

// Points are the places in word (counted in runes) where it may be hyphenated, in order. A word
// with anything but letters gets none.
func (h *Hyphenator) Points(word string) []Point {
	w := []rune(strings.ToLower(word))
	n := len(w)
	if n < h.left+h.right {
		return nil
	}
	for _, r := range w {
		if !unicode.IsLetter(r) {
			return nil
		}
	}
	if at, ok := h.exc[string(w)]; ok {
		var pts []Point
		for _, a := range at {
			pts = append(pts, Point{a, 1})
		}
		return h.keep(pts, n)
	}
	dotted := make([]rune, 0, n+2)
	dotted = append(append(append(dotted, '.'), w...), '.')
	vals := make([]uint8, len(dotted)+1)
	for i := range dotted {
		for j := i + 1; j <= len(dotted) && j-i <= h.maxLen; j++ {
			p, ok := h.pats[string(dotted[i:j])]
			if !ok {
				continue
			}
			for k, v := range p {
				vals[i+k] = max(vals[i+k], v)
			}
		}
	}
	var pts []Point
	for i := 1; i < n; i++ {
		if v := vals[i+1]; v%2 == 1 { // vals[i+1] sits between dotted[i] and dotted[i+1], that is before w[i]
			pts = append(pts, Point{i, v})
		}
	}
	return h.keep(pts, n)
}

// keep drops the points too near either end of a word of n runes.
func (h *Hyphenator) keep(pts []Point, n int) []Point {
	var out []Point
	for _, p := range pts {
		if p.At >= h.left && p.At <= n-h.right {
			out = append(out, p)
		}
	}
	return out
}

// Hyphenate is word with "-" at every point (for tests and diagnostics).
func (h *Hyphenator) Hyphenate(word string) string {
	r := []rune(word)
	var b strings.Builder
	last := 0
	for _, p := range h.Points(word) {
		b.WriteString(string(r[last:p.At]))
		b.WriteByte('-')
		last = p.At
	}
	b.WriteString(string(r[last:]))
	return b.String()
}
