package radio

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// icyReader passes the audio of an ICY stream through and takes out the metadata block that follows
// every metaint audio bytes, reporting each new StreamTitle.
type icyReader struct {
	r       io.Reader
	metaint int
	left    int // audio bytes before the next metadata block
	title   func(string)
	last    string
	block   [255 * 16]byte
}

// newICYReader strips ICY metadata from body (metaint audio bytes between blocks, from the
// icy-metaint header) and calls title, from the reading goroutine, whenever the StreamTitle changes.
// Without metaint the body is passed through unchanged.
func newICYReader(body io.Reader, metaint int, title func(string)) io.Reader {
	if metaint <= 0 {
		return body
	}
	return &icyReader{r: body, metaint: metaint, left: metaint, title: title}
}

func (z *icyReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if z.left == 0 {
		if err := z.readMeta(); err != nil {
			return 0, err
		}
		z.left = z.metaint
	}
	if len(p) > z.left {
		p = p[:z.left]
	}
	n, err := z.r.Read(p)
	z.left -= n
	return n, err
}

// readMeta reads one metadata block: a length byte in units of 16, then the text padded with NULs.
func (z *icyReader) readMeta() error {
	var n [1]byte
	if _, err := io.ReadFull(z.r, n[:]); err != nil {
		return err
	}
	size := int(n[0]) * 16
	if size == 0 {
		return nil
	}
	if _, err := io.ReadFull(z.r, z.block[:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	t, ok := streamTitle(string(z.block[:size]))
	if ok && t != z.last {
		z.last = t
		if z.title != nil {
			z.title(t)
		}
	}
	return nil
}

// streamTitle returns the StreamTitle of an ICY metadata text and whether it has one. Titles that
// are not UTF-8 are read as Latin-1, which many stations send.
func streamTitle(meta string) (string, bool) {
	const key = "StreamTitle='"
	i := strings.Index(meta, key)
	if i < 0 {
		return "", false
	}
	rest := meta[i+len(key):]
	// A title may hold an apostrophe; the field ends at "';" (or, cut short, at the last quote).
	if end := strings.Index(rest, "';"); end >= 0 {
		rest = rest[:end]
	} else if end := strings.LastIndex(rest, "'"); end >= 0 {
		rest = rest[:end]
	}
	rest = strings.TrimRight(rest, "\x00")
	if !utf8.ValidString(rest) {
		r := make([]rune, 0, len(rest))
		for i := 0; i < len(rest); i++ {
			r = append(r, rune(rest[i]))
		}
		rest = string(r)
	}
	return strings.TrimSpace(cleanText(rest)), true
}

// cleanText makes untrusted text (titles, station names) safe to show and log: line breaks and tabs
// become spaces, other control characters are dropped.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || r == utf8.RuneError:
			return -1
		}
		return r
	}, s)
}

// splitTitle splits "Artist - Title" at the first " - "; without one, all of it is the title.
func splitTitle(s string) (artist, title string) {
	s = strings.TrimSpace(s)
	if a, t, ok := strings.Cut(s, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(a), strings.TrimSpace(t)
	}
	return "", s
}
