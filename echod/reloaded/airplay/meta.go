package airplay

// Herkunft: TECHO5 internal/feature/streaming/airplay.go (followAirPlayMetadata, itemBudget, readErr,
// cutField, usesData, fourCC; dacp.go clientAddr; Stand fefb1019). Without DACP (the sender's token,
// id and port: reloaded does not control a sender) and Home Assistant; the session's course goes to a
// handler instead of media and the remote.

import (
	"bufio"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/netip"
	"strings"
	"unicode/utf8"
)

// handler is told what the metadata says, in order, from the one goroutine reading it.
type handler interface {
	song(title, artist, album string) // a field of the song changed (minm, asar, asal)
	picture(b []byte)                 // the cover (ssnc/PICT); empty: the song has none
	begin()                           // a session starts to play (pbeg)
	end()                             // the session is over (pend; disc from its client; svna with one open)
	resume()                          // playing on after a flush (prsm)
	flush()                           // the queue was flushed: a skip, a seek, a pause (pfls)
	caps(paused bool)                 // the sender says it plays or paused (core/caps 1 or 2)
	volume(data string)               // the sender's slider moved (pvol), as it came
	sender(name string)               // the sender names itself for the session it sets up (snam)
	agent(ua string)                  // the sender's user agent (snua)
}

// largestPicture is the most a cover may hold (P6-R9); a bigger one is passed over.
const largestPicture = 1 << 20

// largestItem is the most the decoder may read for one item: a largest picture in base64, with room for
// line breaks and the markup. An item past it is given up on part way, so it is never held whole.
const largestItem = largestPicture * 3 / 2

// metaItem is one of shairport-sync's items: type and code, four characters each written as hex, and
// data in base64.
type metaItem struct {
	Type string `xml:"type"`
	Code string `xml:"code"`
	Data string `xml:"data"`
}

var errItemTooBig = errors.New("metadata item too big")

// itemBudget is the decoder's reader, allowing it left more bytes before it fails. A ByteReader, so
// the decoder reads no further ahead than it must: a new decoder picks up where an old one gave up.
type itemBudget struct {
	br   *bufio.Reader
	left int64
}

func (b *itemBudget) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errItemTooBig
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.br.Read(p)
	b.left -= int64(n)
	return n, err
}

func (b *itemBudget) ReadByte() (byte, error) {
	if b.left <= 0 {
		return 0, errItemTooBig
	}
	c, err := b.br.ReadByte()
	if err == nil {
		b.left--
	}
	return c, err
}

// readErr keeps the error its reader last gave, so the decoder's own complaints can be told from the
// pipe failing, and counts what was read.
type readErr struct {
	r   io.Reader
	n   int64
	err error
}

func (e *readErr) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	e.n += int64(n)
	if err != nil {
		e.err = err
	}
	return n, err
}

// follow reads items from r until it fails, telling h what they say. Anything the decoder cannot take
// (garbage, a broken item, one too big) is passed over and reading goes on after it; only r failing, or
// the decoder getting nowhere a hundred times in a row, ends it.
func follow(r io.Reader, h handler) {
	src := &readErr{r: r}
	br := bufio.NewReaderSize(src, 64<<10)
	budget := &itemBudget{br: br}
	newDecoder := func() *xml.Decoder {
		d := xml.NewDecoder(budget)
		d.Strict = false
		return d
	}
	dec := newDecoder()
	var title, artist, album string
	var from, next netip.Addr // the open session's client (clip), and the one being set up
	open := false
	stuck, at := 0, int64(-1)
	ended := func() {
		open = false
		title, artist, album = "", "", ""
		h.end()
	}
	for {
		var it metaItem
		budget.left = largestItem
		if err := dec.Decode(&it); err != nil {
			taken := src.n - int64(br.Buffered())
			if taken == at {
				stuck++
			} else {
				stuck, at = 0, taken
			}
			if src.err != nil || stuck > 100 {
				return
			}
			dec = newDecoder()
			continue
		}
		typ, code := fourCC(it.Type), fourCC(it.Code)
		if typ == "ssnc" && code == "PICT" {
			// An empty cover is the sender's word for a song without one. One past the limit, or
			// that will not decode, is passed over.
			if b64 := strings.TrimSpace(it.Data); base64.StdEncoding.DecodedLen(len(b64)) <= largestPicture+2 {
				if b, err := base64.StdEncoding.DecodeString(b64); err == nil && len(b) <= largestPicture {
					h.picture(b)
				}
			}
			continue
		}
		d, err := base64.StdEncoding.DecodeString(strings.TrimSpace(it.Data))
		if err != nil && (typ == "core" || (typ == "ssnc" && usesData(code))) {
			// What the decoder gave before the error is not what was sent.
			continue
		}
		data := string(cutField(d))
		switch typ {
		case "core":
			switch code {
			case "minm":
				title = data
				h.song(title, artist, album)
			case "asar":
				artist = data
				h.song(title, artist, album)
			case "asal":
				album = data
				h.song(title, artist, album)
			case "caps":
				if len(d) == 1 && (d[0] == 1 || d[0] == 2) {
					h.caps(d[0] == 2)
				}
			}
		case "ssnc":
			switch code {
			case "pbeg":
				open, from, next = true, next, netip.Addr{}
				h.begin()
			case "pend":
				ended()
			case "disc":
				// A client leaving ends only the session it began (AirPlay 2 can send it after the
				// next session started).
				if a := clientAddr(data); open && a.IsValid() && a == from {
					ended()
				}
			case "svna":
				// shairport-sync starting afresh: a session it had open ended without its pend.
				next = netip.Addr{}
				if open {
					ended()
				}
			case "clip":
				next = clientAddr(data)
			case "prsm":
				h.resume()
			case "pfls":
				h.flush()
			case "pvol":
				h.volume(data)
			case "snam":
				h.sender(data)
			case "snua":
				h.agent(data)
			}
		}
	}
}

// cutField is a field far longer than any name cut to 1024 bytes, back to the start of the character
// the cut would split; anything shorter is left as it came.
func cutField(d []byte) []byte {
	const most = 1024
	if len(d) <= most {
		return d
	}
	cut := most
	for cut > most-utf8.UTFMax && !utf8.RuneStart(d[cut]) {
		cut--
	}
	return d[:cut]
}

// usesData is whether the session item code is used for what its data says; the others say all they
// do by coming.
func usesData(code string) bool {
	switch code {
	case "clip", "disc", "pvol", "snam", "snua":
		return true
	}
	return false
}

// fourCC is a four-character code written as eight hex digits.
func fourCC(h string) string {
	b, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil || len(b) != 4 {
		return ""
	}
	return string(b)
}

// clientAddr is a client's address as shairport-sync gives it, without zone and IPv4-mapped form.
func clientAddr(addr string) netip.Addr {
	a, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap().WithZone("")
}
