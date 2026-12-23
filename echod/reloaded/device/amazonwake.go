package device

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// amazonModel is the choice "our own model and the unit's own Amazon engine together": the engine, taken
// from the unit's own Fire OS, hears "Alexa" beside ownModel, and either one wakes the device. On made-up
// far and noisy calls each missed other ones: together they heard 34 of 48, ours alone 23, Amazon's 28.
// For the other devices (nearest) the word is the same: ownModel.
const (
	amazonModel = "vendor_alexa"
	amazonWord  = "ALEXA"
	ownModel    = "alexa"
)

// The states of Amazon's engine, for the page.
const (
	amazonStarting = "starting"
	amazonRunning  = "running"
	amazonFailed   = "failed"
)

// amazonEngine is the part of vendorwake.Runner used here.
type amazonEngine interface {
	Feed(frame []int16)
	Ready() bool
	Heard(word string) bool
	Failed() (string, bool)
	StopWithin(d time.Duration) bool
}

// sameWord is how many frames (20 ms) after one of the two heard the word a report of the other is still
// that word: they notice it at different moments, and a second wake would start a second round.
const sameWord = 75

// amazonWake is Amazon's engine beside our own model, which always listens: without the engine (it starts,
// starts again, or was given up on) the device hears as before.
type amazonWake struct {
	eng    atomic.Pointer[amazonEngine] // nil until the engine's files are in place
	state  atomic.Pointer[string]
	active bool // the last frame went to the engine (loop goroutine only)
	gone   bool // given up on (loop goroutine only)

	// The last wake (loop goroutine only): frames since, whose it was, and whether the other one's report
	// of the same word has come.
	since  int
	by     string
	paired bool
}

func newAmazonWake() *amazonWake {
	w := &amazonWake{since: sameWord}
	w.setState(amazonStarting)
	return w
}

func (w *amazonWake) setState(s string) { w.state.Store(&s) }

// State is the engine's state for the page; "" for none.
func (w *amazonWake) State() string {
	if w == nil {
		return ""
	}
	return *w.state.Load()
}

func (w *amazonWake) start(e amazonEngine) { w.eng.Store(&e) }

// fail gives the engine up before it ran (its files could not be prepared).
func (w *amazonWake) fail(why error) {
	slog.Error("wake: Amazon's engine not available, our own model listens alone", "err", why)
	w.setState(amazonFailed)
}

// merge says whether a wake starts on this frame, on which our own model (own) or the engine (amazon) has
// or has not heard the word.
func (w *amazonWake) merge(own, amazon bool) bool {
	w.since = min(w.since+1, sameWord)
	if !own && !amazon {
		return false
	}
	by := "own"
	switch {
	case own && amazon:
		by = "both"
	case amazon:
		by = "amazon"
	}
	if w.since < sameWord && !w.paired && w.by != by {
		w.paired = true
		slog.Info("wake: the other one heard it too", "first", w.by, "ms_later", w.since*20)
		return false
	}
	w.since, w.by, w.paired = 0, by, by == "both"
	return true
}

// feed hands the frame to the engine and says whether it heard the word. active false: it does not listen.
func (w *amazonWake) feed(frame []int16) (hit, active bool) {
	p := w.eng.Load()
	if p == nil || w.gone {
		return false, false
	}
	e := *p
	if why, failed := e.Failed(); failed {
		w.gone, w.active = true, false
		w.fail(errors.New(why))
		return false, false
	}
	if !e.Ready() {
		if w.active {
			slog.Warn("wake: Amazon's engine stopped, our own model listens alone meanwhile")
			w.setState(amazonStarting)
		}
		w.active = false
		return false, false
	}
	if !w.active {
		slog.Info("wake: Amazon's engine listens")
		w.active = true
		w.setState(amazonRunning)
		e.Heard(amazonWord) // nothing from before counts
	}
	e.Feed(frame)
	return e.Heard(amazonWord), true
}

func (w *amazonWake) close(within time.Duration) {
	if w == nil {
		return
	}
	if p := w.eng.Load(); p != nil && !(*p).StopWithin(within) {
		slog.Warn("wake: Amazon's engine still stopping at the end")
	}
}

// adoptScriptFor is TECHO5's script that copies the engine out of the unit's own Fire OS, changed to put
// the copy into store instead of TECHO5's own folder: TECHO5's boot would otherwise look after a copy it
// did not make. A script without exactly one store line is refused.
func adoptScriptFor(script, store string) (string, error) {
	const line = "\nS=/store/techo5\n"
	if strings.Count(script, line) != 1 || strings.Count(script, "\nS=") != 1 {
		return "", errors.New("the adopt script has no store line as expected")
	}
	return strings.Replace(script, line, "\nS="+store+"\n", 1), nil
}

const (
	maxModelFiles = 200
	maxModelBytes = 24 << 20
	// modelSource is the file beside the engine's copy that says which downloaded model is in use.
	modelSource = "model-source"
)

// newestModel is the newest "Alexa" model Amazon had downloaded to the unit (a folder below resources), ""
// if there is none. Fire OS keeps older ones beside it.
func newestModel(resources string) string {
	dirs, _ := filepath.Glob(filepath.Join(resources, "wakeword_alexa_*_unpack"))
	var best string
	var at time.Time
	for _, d := range dirs {
		st, err := os.Stat(d)
		if err != nil {
			continue
		}
		m := filepath.Join(d, "unpacked")
		if fi, err := os.Stat(filepath.Join(m, "pryon.manifest")); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if best == "" || st.ModTime().After(at) {
			best, at = m, st.ModTime()
		}
	}
	return best
}

// useModel puts the model folder src in place of dst (both regular files only, bounded), unless the
// record says it is there already.
func useModel(src, dst, record string) (changed bool, err error) {
	if b, err := os.ReadFile(record); err == nil && string(b) == src {
		if _, err := os.Stat(filepath.Join(dst, "pryon.manifest")); err == nil {
			return false, nil
		}
	}
	tmp, old := dst+".new", dst+".old"
	if err := errors.Join(os.RemoveAll(tmp), os.RemoveAll(old)); err != nil {
		return false, err
	}
	if err := copyModel(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return false, err
	}
	if err := os.Rename(dst, old); err != nil {
		_ = os.RemoveAll(tmp)
		return false, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return false, errors.Join(err, os.Rename(old, dst))
	}
	_ = os.RemoveAll(old)
	return true, os.WriteFile(record, []byte(src), 0o644)
}

func copyModel(src, dst string) error {
	files, total := 0, int64(0)
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("model file %s is not a regular file", rel)
		}
		files++
		total += fi.Size()
		if files > maxModelFiles || total > maxModelBytes {
			return errors.New("the model is larger than expected")
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return errors.Join(out.Sync(), out.Close())
	})
}
