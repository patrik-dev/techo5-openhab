package announce

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cache bounds: the oldest files (by last use) are removed beyond either limit.
const (
	cacheMaxFiles = 200
	cacheMaxBytes = 50 << 20
)

// cacheMagic starts every file; the layout matches turn's phrase files: "TRP1", uint32 sample
// rate, then mono int16 samples, all little-endian.
const cacheMagic = "TRP1"

var cacheFile = regexp.MustCompile(`^[0-9a-f]{64}\.pcm$`)

// Cache keeps spoken announcements on disk, one file per text and voice, named by the SHA-256 of
// the normalised text and the voice id. Safe for concurrent use.
type Cache struct {
	dir string

	mu       sync.Mutex
	voice    string
	maxFiles int
	maxBytes int64
}

// OpenCache creates dir (mode 0700, tightened if it exists) and removes temp files a crash left.
func OpenCache(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	tmps, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	for _, f := range tmps {
		_ = os.Remove(f)
	}
	return &Cache{dir: dir, maxFiles: cacheMaxFiles, maxBytes: cacheMaxBytes}, nil
}

// SetVoice names the TTS voice (and model, if it matters) the audio is made with, so a change of
// voice makes new audio instead of reusing the old.
func (c *Cache) SetVoice(id string) {
	c.mu.Lock()
	c.voice = id
	c.mu.Unlock()
}

// normalize trims text and folds every run of white space into one space.
func normalize(text string) string { return strings.Join(strings.Fields(text), " ") }

func (c *Cache) path(text string) string {
	c.mu.Lock()
	voice := c.voice
	c.mu.Unlock()
	sum := sha256.Sum256([]byte(normalize(text) + "\x00" + voice))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:])+".pcm")
}

// Get returns the cached audio of text; a missing or damaged file is a miss, and a damaged one is
// removed so it is made anew (Warm skips texts that have a file). A hit counts as use, so it is kept
// longest when the cache is trimmed.
func (c *Cache) Get(text string) ([]int16, int, bool) {
	p := c.path(text)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, 0, false
	}
	if len(b) < 10 || string(b[:4]) != cacheMagic || len(b)%2 != 0 {
		slog.Warn("announce: bad cache file, removed", "file", filepath.Base(p))
		_ = os.Remove(p)
		return nil, 0, false
	}
	rate := int(binary.LittleEndian.Uint32(b[4:]))
	if rate <= 0 || rate > 192000 {
		slog.Warn("announce: bad sample rate in cache file, removed", "file", filepath.Base(p))
		_ = os.Remove(p)
		return nil, 0, false
	}
	pcm := make([]int16, (len(b)-8)/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(b[8+2*i:]))
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
	return pcm, rate, true
}

// has reports whether text has a cache file, without reading it.
func (c *Cache) has(text string) bool {
	_, err := os.Stat(c.path(text))
	return err == nil
}

// Put stores the audio of text atomically (temp file, fsync, rename; mode 0600) and then trims the
// cache to its bounds.
func (c *Cache) Put(text string, pcm []int16, rate int) error {
	if normalize(text) == "" {
		return errors.New("announce: empty text not cached")
	}
	if len(pcm) == 0 || rate <= 0 || rate > 192000 {
		return fmt.Errorf("announce: bad audio for the cache (%d samples, rate %d)", len(pcm), rate)
	}
	b := make([]byte, 8+2*len(pcm))
	copy(b, cacheMagic)
	binary.LittleEndian.PutUint32(b[4:], uint32(rate))
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(b[8+2*i:], uint16(s))
	}
	f, err := os.CreateTemp(c.dir, "put.*.tmp") // CreateTemp makes it 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, c.path(text))
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	c.trim()
	return nil
}

// trim removes the least recently used files until at most maxFiles files and maxBytes bytes are
// left. Only files named like cache files are counted or removed.
func (c *Cache) trim() {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		if !cacheFile.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{e.Name(), fi.Size(), fi.ModTime()})
		total += fi.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for len(files) > 0 && (len(files) > c.maxFiles || total > c.maxBytes) {
		f := files[0]
		files = files[1:]
		if err := os.Remove(filepath.Join(c.dir, f.name)); err != nil {
			slog.Warn("announce: cannot trim cache", "file", f.name, "err", err)
			continue
		}
		total -= f.size
	}
}
