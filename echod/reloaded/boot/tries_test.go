package boot

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHealthyBootClearsTECHO5sCount(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(t.TempDir(), "tries")
	put(t, path, "3\n")
	r.o.tries = &triesStore{path: path, healthy: "0 healthy"}
	wait := logged(t, "Start gesund")
	r.run(t)
	r.child(t)
	r.clk.waitFor(t, healthyAfter)
	r.clk.Advance(healthyAfter - time.Second)
	time.Sleep(20 * time.Millisecond)
	if got := readLine(path); got != "3" {
		t.Fatalf("count = %q before %v, want 3", got, healthyAfter)
	}
	r.clk.Advance(time.Second)
	wait()
	if got := readLine(path); got != "0 healthy" {
		t.Fatalf("count = %q after %v, want 0 healthy", got, healthyAfter)
	}
}

func TestCrashedBootKeepsTECHO5sCount(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(t.TempDir(), "tries")
	put(t, path, "3\n")
	r.o.tries = &triesStore{path: path, healthy: "0 healthy"}
	r.run(t)
	for i := 0; i < crashLimit; i++ {
		r.child(t).exit(1)
		if i < crashLimit-1 {
			r.clk.step(t, crashDelay)
		}
	}
	r.waitEnd(t)
	if got := readLine(path); got != "3" {
		t.Errorf("count = %q after crashes only, want 3", got)
	}
}

func TestTriesBlock(t *testing.T) {
	const block = 14
	image := func(count string) []byte {
		b := bytes.Repeat([]byte{0xAA}, 20*triesBlockSize)
		copy(b[block*triesBlockSize:], count)
		return b
	}
	path := filepath.Join(t.TempDir(), "misc")
	s := triesStore{path, block, "TECHO5-TRIES 0 healthy"}

	before := image("TECHO5-TRIES 4\n")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.clear(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	lo, hi := block*triesBlockSize, (block+1)*triesBlockSize
	if len(got) != len(before) || !bytes.Equal(got[:lo], before[:lo]) || !bytes.Equal(got[hi:], before[hi:]) {
		t.Error("bytes outside the block changed")
	}
	if want := "TECHO5-TRIES 0 healthy\n"; strings.TrimRight(string(got[lo:hi]), "\x00") != want {
		t.Errorf("block = %q, want %q and zeros", got[lo:lo+40], want)
	}

	other := image("something else")
	if err := os.WriteFile(path, other, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.clear(); err == nil {
		t.Error("a block without the count was accepted")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, other) {
		t.Error("a block without the count was overwritten")
	}
}

func TestTriesMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tries")
	for _, s := range []triesStore{{path, 0, "0 healthy"}, {path, 14, "x"}} {
		if err := s.clear(); err == nil {
			t.Errorf("%+v: no error for a missing count", s)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Error("a count was made up")
		}
	}
	if err := (triesStore{}).clear(); err != nil {
		t.Errorf("a board without a count: %v", err)
	}
}
