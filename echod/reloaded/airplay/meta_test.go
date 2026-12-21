package airplay

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// item is one metadata item as shairport-sync writes it.
func item(typ, code, data string) string {
	return fmt.Sprintf("<item><type>%s</type><code>%s</code><length>%d</length>\n<data encoding=\"base64\">\n%s</data></item>\n",
		hex.EncodeToString([]byte(typ)), hex.EncodeToString([]byte(code)), len(data), base64.StdEncoding.EncodeToString([]byte(data)))
}

// rec is a handler that writes down what it is told.
type rec struct {
	got  []string
	pics [][]byte
}

func (h *rec) add(f string, a ...any)           { h.got = append(h.got, fmt.Sprintf(f, a...)) }
func (h *rec) song(title, artist, album string) { h.add("song %s|%s|%s", title, artist, album) }
func (h *rec) picture(b []byte)                 { h.pics = append(h.pics, b); h.add("picture %d", len(b)) }
func (h *rec) begin()                           { h.add("begin") }
func (h *rec) end()                             { h.add("end") }
func (h *rec) resume()                          { h.add("resume") }
func (h *rec) flush()                           { h.add("flush") }
func (h *rec) caps(paused bool)                 { h.add("caps paused=%v", paused) }
func (h *rec) volume(data string)               { h.add("volume %s", data) }
func (h *rec) sender(name string)               { h.add("sender %s", name) }
func (h *rec) agent(ua string)                  { h.add("agent %s", ua) }

func followFile(t *testing.T, name string) *rec {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	h := &rec{}
	follow(bytes.NewReader(b), h)
	return h
}

func TestFollowTitleArtistAlbum(t *testing.T) {
	h := followFile(t, "meta-song.xml")
	want := []string{"sender Telefon", "begin", "song Testlied||", "song Testlied|Testband|", "song Testlied|Testband|Testalbum", "end"}
	if !reflect.DeepEqual(h.got, want) {
		t.Errorf("got %q\nwant %q", h.got, want)
	}
}

func TestFollowCoverBytes(t *testing.T) {
	h := followFile(t, "meta-cover.xml")
	if len(h.pics) != 2 || !bytes.HasPrefix(h.pics[0], []byte("\x89PNG\r\n\x1a\n")) || len(h.pics[0]) != 40 || len(h.pics[1]) != 0 {
		t.Fatalf("pictures %q (events %q)", h.pics, h.got)
	}
}

// A cover over 1 MiB, and an item too big to hold, are passed over; reading goes on after them.
func TestFollowOversizeSkipped(t *testing.T) {
	big := strings.Repeat("x", largestPicture+1)
	huge := strings.Repeat("y", 2*largestPicture)
	ok := strings.Repeat("z", largestPicture)
	stream := item("ssnc", "PICT", big) + item("core", "minm", "Eins") + item("core", "asar", huge) +
		item("core", "minm", "Zwei") + item("ssnc", "PICT", ok)
	h := &rec{}
	follow(strings.NewReader(stream), h)
	if len(h.pics) != 1 || len(h.pics[0]) != largestPicture {
		t.Errorf("pictures taken: %d", len(h.pics))
	}
	var songs []string
	for _, g := range h.got {
		if strings.HasPrefix(g, "song ") {
			songs = append(songs, g)
		}
	}
	if !reflect.DeepEqual(songs, []string{"song Eins||", "song Zwei||"}) {
		t.Errorf("songs %q", songs)
	}
}

// A session begins, is flushed and resumes, and ends; the song is forgotten at its end. A client
// leaving (disc) ends only the session it began.
func TestFollowSessionBeginEnd(t *testing.T) {
	h := followFile(t, "meta-session.xml")
	want := []string{"sender Telefon", "agent AirPlay/700.0", "volume -20.00,-20.00,-30.00,0.00", "begin",
		"caps paused=true", "caps paused=false", "flush", "resume", "volume -10.00,-10.00,-30.00,0.00", "end"}
	if !reflect.DeepEqual(h.got, want) {
		t.Errorf("got %q\nwant %q", h.got, want)
	}

	h = &rec{}
	follow(strings.NewReader(item("ssnc", "clip", "192.0.2.10")+item("ssnc", "pbeg", "")+item("core", "minm", "A")+
		item("ssnc", "disc", "192.0.2.11")+item("ssnc", "disc", "::ffff:192.0.2.10")+item("ssnc", "svna", "")+
		item("ssnc", "pbeg", "")+item("ssnc", "svna", "")), h)
	want = []string{"begin", "song A||", "end", "begin", "end"}
	if !reflect.DeepEqual(h.got, want) {
		t.Errorf("disc/svna: got %q\nwant %q", h.got, want)
	}
}

func TestFollowCapsPause(t *testing.T) {
	h := &rec{}
	follow(strings.NewReader(item("core", "caps", "\x02")+item("core", "caps", "\x01")+item("core", "caps", "\x07")+
		item("core", "caps", "\x01\x02")), h)
	want := []string{"caps paused=true", "caps paused=false"}
	if !reflect.DeepEqual(h.got, want) {
		t.Errorf("got %q, want %q", h.got, want)
	}
}

// Garbage, a broken item and data that is not base64 are passed over; the next good item is read.
func TestFollowGarbageContinues(t *testing.T) {
	h := followFile(t, "meta-garbage.xml")
	want := []string{"song Danach||", "end"}
	if !reflect.DeepEqual(h.got, want) {
		t.Errorf("got %q, want %q", h.got, want)
	}
}
