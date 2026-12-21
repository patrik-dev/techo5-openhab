package announce

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestCacheRoundTripAndNormalisation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "announce")
	c, err := OpenCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := c.Get("Hallo Welt"); ok {
		t.Fatal("empty cache returned a hit")
	}
	pcm := []int16{1, -2, 3, 32767, -32768}
	if err := c.Put("  Hallo   Welt ", pcm, 24000); err != nil {
		t.Fatal(err)
	}
	got, rate, ok := c.Get("Hallo Welt")
	if !ok || rate != 24000 || !slices.Equal(got, pcm) {
		t.Fatalf("Get = %v %d %v", got, rate, ok)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
			t.Errorf("dir mode %v", fi.Mode().Perm())
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.pcm"))
		if fi, _ := os.Stat(files[0]); fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", fi.Mode().Perm())
		}
	}
}

func TestCacheVoiceChangeMisses(t *testing.T) {
	c, _ := OpenCache(t.TempDir())
	c.SetVoice("Kore")
	_ = c.Put("Essen ist fertig", []int16{1, 2}, 24000)
	c.SetVoice("Puck")
	if _, _, ok := c.Get("Essen ist fertig"); ok {
		t.Fatal("audio of another voice reused")
	}
	c.SetVoice("Kore")
	if _, _, ok := c.Get("Essen ist fertig"); !ok {
		t.Fatal("audio of the same voice not found")
	}
}

func TestCacheRejectsBadInput(t *testing.T) {
	c, _ := OpenCache(t.TempDir())
	if err := c.Put("x", nil, 24000); err == nil {
		t.Error("empty audio accepted")
	}
	if err := c.Put("x", []int16{1}, 0); err == nil {
		t.Error("rate 0 accepted")
	}
	if err := c.Put("   ", []int16{1}, 24000); err == nil {
		t.Error("empty text accepted")
	}
}

func TestCacheCorruptFileMisses(t *testing.T) {
	dir := t.TempDir()
	c, _ := OpenCache(dir)
	_ = c.Put("kaputt", []int16{1, 2, 3}, 24000)
	files, _ := filepath.Glob(filepath.Join(dir, "*.pcm"))
	if err := os.WriteFile(files[0], []byte("XXXX1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := c.Get("kaputt"); ok {
		t.Fatal("corrupt file returned as hit")
	}
	// The damaged entry is gone, so Warm makes it anew instead of skipping it for good.
	if c.has("kaputt") {
		t.Fatal("corrupt file kept: Warm would never make it again")
	}
}

func TestCacheEvictsOldest(t *testing.T) {
	dir := t.TempDir()
	c, _ := OpenCache(dir)
	c.maxFiles = 3
	old := time.Now().Add(-time.Hour)
	for i, s := range []string{"eins", "zwei", "drei"} {
		if err := c.Put(s, []int16{1}, 24000); err != nil {
			t.Fatal(err)
		}
		// Spread the times apart so the order does not depend on the clock's resolution.
		_ = os.Chtimes(c.path(s), old.Add(time.Duration(i)*time.Minute), old.Add(time.Duration(i)*time.Minute))
	}
	// A hit makes "eins" the newest, so "zwei" is the oldest now.
	if _, _, ok := c.Get("eins"); !ok {
		t.Fatal("eins missing")
	}
	if err := c.Put("vier", []int16{1}, 24000); err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]bool{"eins": true, "zwei": false, "drei": true, "vier": true} {
		if _, _, ok := c.Get(s); ok != want {
			t.Errorf("%s cached=%v, want %v", s, ok, want)
		}
	}
}

func TestCacheEvictsBySize(t *testing.T) {
	c, _ := OpenCache(t.TempDir())
	c.maxBytes = 3 * (8 + 2*100)
	for _, s := range []string{"a", "b", "c", "d"} {
		_ = c.Put(s, make([]int16, 100), 24000)
		time.Sleep(10 * time.Millisecond)
	}
	n := 0
	for _, s := range []string{"a", "b", "c", "d"} {
		if _, _, ok := c.Get(s); ok {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d files kept, want 3", n)
	}
}

func TestOpenCacheRemovesLeftoverTemp(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "x.123.tmp")
	_ = os.WriteFile(tmp, []byte("x"), 0o600)
	if _, err := OpenCache(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("leftover temp file kept")
	}
}
