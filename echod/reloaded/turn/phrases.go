package turn

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// phrases are the answers spoken from the cache when Gemini cannot speak.
var phrases = map[string]string{
	"quota":        "Mein Sprachkontingent ist gerade aufgebraucht.",
	"offline":      "Ich habe gerade keine Verbindung.",
	"openhab_down": "Ich erreiche openHAB gerade nicht.",
	"error":        "Das hat leider nicht geklappt.",
	"timer":        "Dein Timer ist abgelaufen.",
}

// phrase is the text of the phrase key in the language in use.
func phrase(key string) string { return i18n.T(phrases[key]) }

// A phrase file is: magic "TRP1", uint32 sample rate, then mono int16
// samples, all little-endian.
const phraseMagic = "TRP1"

// privateDir creates dir with mode 0700 and tightens an existing one to it
// (the mode is a no-op on Windows).
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// phrasePath names the cache file of phrase key after its text too, so a
// changed text is synthesised again instead of playing the old recording.
func phrasePath(dir, key string) string {
	h := fnv.New32a()
	h.Write([]byte(phrase(key)))
	return filepath.Join(dir, fmt.Sprintf("%s-%08x.pcm", key, h.Sum32()))
}

// phraseFile matches the names phrase files have had: "<key>.pcm" (before
// the text was part of the name) and "<key>-<8 hex digits>.pcm".
var phraseFile = regexp.MustCompile(`^([a-z_]+)(-[0-9a-f]{8})?\.pcm$`)

// removeStalePhrases deletes phrase files of a known key that no current
// phrase is cached under. Any other file is left alone.
func removeStalePhrases(dir string) {
	keep := map[string]bool{}
	for k := range phrases {
		keep[filepath.Base(phrasePath(dir, k))] = true
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.pcm"))
	for _, f := range files {
		name := filepath.Base(f)
		m := phraseFile.FindStringSubmatch(name)
		if m == nil || keep[name] {
			continue
		}
		if _, known := phrases[m[1]]; !known {
			continue
		}
		if err := os.Remove(f); err != nil {
			slog.Warn("turn: cannot remove stale phrase", "file", name, "err", err)
		} else {
			slog.Info("turn: removed stale phrase", "file", name)
		}
	}
}

// savePhrase writes a phrase file atomically (temp file, fsync, rename).
func savePhrase(dir, key string, pcm []int16, rate int) error {
	if err := privateDir(dir); err != nil {
		return err
	}
	b := make([]byte, 8+2*len(pcm))
	copy(b, phraseMagic)
	binary.LittleEndian.PutUint32(b[4:], uint32(rate))
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(b[8+2*i:], uint16(s))
	}
	f, err := os.CreateTemp(dir, key+".*.tmp")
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
		werr = os.Rename(tmp, phrasePath(dir, key))
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

func loadPhrase(dir, key string) ([]int16, int, error) {
	b, err := os.ReadFile(phrasePath(dir, key))
	if err != nil {
		return nil, 0, err
	}
	if len(b) < 10 || string(b[:4]) != phraseMagic || len(b)%2 != 0 {
		return nil, 0, fmt.Errorf("turn: bad phrase file %s", key)
	}
	rate := int(binary.LittleEndian.Uint32(b[4:]))
	if rate <= 0 || rate > 192000 {
		return nil, 0, fmt.Errorf("turn: bad sample rate in phrase file %s", key)
	}
	pcm := make([]int16, (len(b)-8)/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(b[8+2*i:]))
	}
	return pcm, rate, nil
}

// PlayPhrase plays the cached phrase key (e.g. "timer") and returns its
// text; see playPhrase.
func (r *Runner) PlayPhrase(ctx context.Context, key string) string { return r.playPhrase(ctx, key) }

// playPhrase plays the cached phrase key and returns its text. A missing
// phrase is synthesised if ctx still allows it (and cached); if that fails
// nothing is played and "" is returned.
func (r *Runner) playPhrase(ctx context.Context, key string) string {
	_, ok := phrases[key]
	text := phrase(key)
	if !ok {
		slog.Error("turn: unknown phrase", "key", key)
		return ""
	}
	if r.cache != "" {
		if pcm, rate, err := loadPhrase(r.cache, key); err == nil {
			r.voice.Play(pcm, rate)
			return text
		} else {
			slog.Warn("turn: cached phrase unavailable", "key", key, "err", err)
		}
	}
	if ctx.Err() != nil || r.quotaOff(pathTTS) {
		return ""
	}
	sp, err := r.speak(ctx, text)
	if err != nil {
		slog.Warn("turn: cannot speak phrase", "key", key, "err", err)
		return ""
	}
	r.voice.Play(sp.pcm, sp.rate)
	if r.cache != "" {
		if err := savePhrase(r.cache, key, sp.pcm, sp.rate); err != nil {
			slog.Warn("turn: cannot cache phrase", "key", key, "err", err)
		}
	}
	return text
}

// warmPhrases synthesises the phrases not yet cached, one at a time with
// phraseGap between two syntheses, never a burst. It stops at the first quota
// error (or when Gemini is unreachable, or ctx ends); the next Warm goes on.
func (r *Runner) warmPhrases(ctx context.Context) {
	if r.cache == "" {
		return
	}
	if err := privateDir(r.cache); err != nil {
		slog.Warn("turn: cannot create phrase cache", "dir", r.cache, "err", err)
		return
	}
	removeStalePhrases(r.cache)
	if r.quotaOff(pathTTS) {
		return
	}
	keys := make([]string, 0, len(phrases))
	for k := range phrases {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	made := 0
	for _, k := range keys {
		if _, _, err := loadPhrase(r.cache, k); err == nil {
			continue
		}
		if made > 0 && !sleepCtx(ctx, r.phraseGap) {
			return
		}
		made++
		sp, err := r.speak(ctx, phrase(k))
		if err != nil {
			slog.Warn("turn: cannot synthesise phrase", "key", k, "err", err)
			if errors.Is(err, gemini.ErrQuota) || errors.Is(err, gemini.ErrUnavailable) || ctx.Err() != nil {
				return
			}
			continue
		}
		if err := savePhrase(r.cache, k, sp.pcm, sp.rate); err != nil {
			slog.Warn("turn: cannot cache phrase", "key", k, "err", err)
		} else {
			slog.Info("turn: phrase cached", "key", k, "ms", len(sp.pcm)*1000/sp.rate)
		}
	}
}

// sleepCtx waits d and reports false if ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
