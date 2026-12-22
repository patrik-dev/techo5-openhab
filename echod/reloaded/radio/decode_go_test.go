package radio

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func exited(t *testing.T, d *decoder) {
	t.Helper()
	select {
	case <-d.p.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("the decoder does not end")
	}
}

func TestGoDecoderDecodesToTheEnd(t *testing.T) {
	d := newGoDecoder(func(r *bufio.Reader) (io.Reader, error) { return r, nil })
	go func() { _, _ = io.WriteString(d.stdin, "abcd"); d.stdin.Close() }()
	b, err := io.ReadAll(d.stdout)
	if err != nil || string(b) != "abcd" {
		t.Fatalf("got %q, %v", b, err)
	}
	exited(t, d)
	if d.errs() != "" {
		t.Errorf("reason %q", d.errs())
	}
}

func TestGoDecoderSaysWhyItCannot(t *testing.T) {
	d := newGoDecoder(func(*bufio.Reader) (io.Reader, error) { return nil, errors.New("the stream is aac") })
	exited(t, d)
	if d.errs() != "the stream is aac" {
		t.Errorf("reason %q", d.errs())
	}
	if _, err := d.stdin.Write([]byte("x")); err == nil {
		t.Error("the feeder is not told that nobody reads")
	}
	if _, err := d.stdout.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("stdout ends with %v", err)
	}
}

// Stopped while it waits for input and while nobody takes its output.
func TestGoDecoderStops(t *testing.T) {
	waiting := newGoDecoder(func(r *bufio.Reader) (io.Reader, error) { return r, nil })
	waiting.stop(time.Second)
	exited(t, waiting)
	full := newGoDecoder(func(*bufio.Reader) (io.Reader, error) { return strings.NewReader("pcm"), nil })
	full.stop(time.Second)
	exited(t, full)
	if waiting.errs() != "" || full.errs() != "" {
		t.Errorf("a stop is no failure: %q %q", waiting.errs(), full.errs())
	}
}

func TestGoDecoderPanics(t *testing.T) {
	d := newGoDecoder(func(*bufio.Reader) (io.Reader, error) { panic("x") })
	exited(t, d)
	if d.errs() == "" {
		t.Error("no reason after a panic")
	}
}

func TestPlayable(t *testing.T) {
	for _, c := range []struct {
		codec        string
		hls, mp3, ok bool
	}{{"MP3", false, true, true}, {"mp3 ", false, true, true}, {"AAC+", false, true, false}, {"MP3", true, true, false}, {"", false, true, false}, {"AAC", true, false, true}} {
		if got := playable(c.codec, c.hls, c.mp3); got != c.ok {
			t.Errorf("playable(%q, %v, %v) = %v", c.codec, c.hls, c.mp3, got)
		}
	}
}
