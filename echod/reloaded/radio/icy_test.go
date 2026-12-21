package radio

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// metaBlock is an ICY metadata block: a length byte (in 16-byte units) and the text padded with NULs.
func metaBlock(text string) []byte {
	n := (len(text) + 15) / 16
	b := make([]byte, 1+16*n)
	b[0] = byte(n)
	copy(b[1:], text)
	return b
}

func TestICYStripsMetadata(t *testing.T) {
	audio := []byte("0123456789abcdefGHIJKLMNOPQRSTUVwxyz")
	var stream bytes.Buffer
	stream.Write(audio[:16])
	stream.Write(metaBlock("StreamTitle='Artist - Song';StreamUrl='';"))
	stream.Write(audio[16:32])
	stream.Write(metaBlock("StreamTitle='Artist - Song';"))
	stream.Write(audio[32:])

	for _, small := range []bool{false, true} {
		var titles []string
		var src io.Reader = bytes.NewReader(stream.Bytes())
		if small {
			src = iotest.OneByteReader(src)
		}
		got, err := io.ReadAll(newICYReader(src, 16, func(s string) { titles = append(titles, s) }))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, audio) {
			t.Fatalf("audio %q, want %q", got, audio)
		}
		if len(titles) != 1 || titles[0] != "Artist - Song" {
			t.Fatalf("titles %q, want one \"Artist - Song\"", titles)
		}
	}
}

func TestICYEmptyBlocksAndChange(t *testing.T) {
	var stream bytes.Buffer
	stream.WriteString("aaaa")
	stream.WriteByte(0) // empty block: nothing changed
	stream.WriteString("bbbb")
	stream.Write(metaBlock("StreamTitle='It's Me - Ünïcode';"))
	stream.WriteString("cccc")
	stream.Write(metaBlock("StreamTitle='Caf\xe9';")) // Latin-1, as many stations send it
	stream.WriteString("dd")
	var titles []string
	got, err := io.ReadAll(newICYReader(&stream, 4, func(s string) { titles = append(titles, s) }))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "aaaabbbbccccdd" {
		t.Fatalf("audio %q", got)
	}
	if strings.Join(titles, "|") != "It's Me - Ünïcode|Café" {
		t.Fatalf("titles %q", titles)
	}
}

func TestICYNoMetaint(t *testing.T) {
	r := newICYReader(strings.NewReader("plain"), 0, func(string) { t.Fatal("no titles without metaint") })
	got, _ := io.ReadAll(r)
	if string(got) != "plain" {
		t.Fatalf("got %q", got)
	}
}

func TestICYTitleSplitArtist(t *testing.T) {
	cases := []struct{ in, artist, title string }{
		{"A - B", "A", "B"},
		{"Queen - Bohemian Rhapsody - Remastered", "Queen", "Bohemian Rhapsody - Remastered"},
		{"Nachrichten", "", "Nachrichten"},
		{"AC-DC", "", "AC-DC"},
		{"  ", "", ""},
	}
	for _, c := range cases {
		a, ti := splitTitle(c.in)
		if a != c.artist || ti != c.title {
			t.Errorf("splitTitle(%q) = %q, %q; want %q, %q", c.in, a, ti, c.artist, c.title)
		}
	}
	if got, ok := streamTitle("StreamTitle='A - B';"); !ok || got != "A - B" {
		t.Errorf("streamTitle = %q, %v", got, ok)
	}
	if got, _ := streamTitle("StreamTitle='A\r\nB\x1b[2J - C\x07';"); got != "A  B[2J - C" {
		t.Errorf("control characters kept: %q", got)
	}
	if got, ok := streamTitle("StreamUrl='x';"); ok {
		t.Errorf("no StreamTitle: %q", got)
	}
}
