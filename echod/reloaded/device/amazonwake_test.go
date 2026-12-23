package device

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeAmazon struct {
	ready, heard bool
	failed       string
	fed          int
}

func (f *fakeAmazon) Feed([]int16)                  { f.fed++ }
func (f *fakeAmazon) Ready() bool                   { return f.ready }
func (f *fakeAmazon) Heard(string) bool             { h := f.heard; f.heard = false; return h }
func (f *fakeAmazon) Failed() (string, bool)        { return f.failed, f.failed != "" }
func (f *fakeAmazon) StopWithin(time.Duration) bool { return true }

func TestAmazonWakeNeverDeaf(t *testing.T) {
	w := newAmazonWake()
	frame := make([]int16, 320)
	want := func(step string, hit, active bool, state string) {
		t.Helper()
		h, a := w.feed(frame)
		if h != hit || a != active || w.State() != state {
			t.Fatalf("%s: hit %v active %v state %s, want %v %v %s", step, h, a, w.State(), hit, active, state)
		}
	}
	want("no files yet", false, false, amazonStarting)
	e := &fakeAmazon{heard: true}
	w.start(e)
	want("starting", false, false, amazonStarting)
	e.ready = true
	want("ready, an old report", false, true, amazonRunning)
	e.heard = true
	want("heard", true, true, amazonRunning)
	want("heard once", false, true, amazonRunning)
	e.ready = false
	want("stopped", false, false, amazonStarting)
	e.ready = true
	want("back", false, true, amazonRunning)
	e.failed = "crashed"
	want("given up", false, false, amazonFailed)
	want("stays given up", false, false, amazonFailed)
	if e.fed != 4 {
		t.Fatalf("fed %d frames, want 4", e.fed)
	}

	w = newAmazonWake()
	w.fail(errors.New("no Fire OS"))
	want("no files", false, false, amazonFailed)
	if (*amazonWake)(nil).State() != "" {
		t.Fatal("no engine has a state")
	}
}

func TestAmazonWakeMerge(t *testing.T) {
	w := newAmazonWake()
	step := func(name string, quiet int, own, amazon, want bool) {
		t.Helper()
		for range quiet {
			if w.merge(false, false) {
				t.Fatalf("%s: a wake out of nothing", name)
			}
		}
		if got := w.merge(own, amazon); got != want {
			t.Fatalf("%s: %v, want %v", name, got, want)
		}
	}
	step("first word, Amazon's", 0, false, true, true)
	step("ours, a little later: the same word", 20, true, false, false)
	step("ours again: said again", 20, true, false, true)
	step("Amazon's of that one", 5, false, true, false)
	step("later, ours alone", 200, true, false, true)
	step("too late for the same word", sameWord, false, true, true)
	step("both at once", 200, true, true, true)
	step("said again, Amazon's", 30, false, true, true)
}

func TestAdoptScriptFor(t *testing.T) {
	got, err := adoptScriptFor("#!/bin/sh\nS=/store/techo5\nLOCK=x\n", "/data/x")
	if err != nil || got != "#!/bin/sh\nS=/data/x\nLOCK=x\n" {
		t.Fatalf("%q %v", got, err)
	}
	for _, s := range []string{"", "#!/bin/sh\nS=/other\n", "\nS=/store/techo5\nS=/store/techo5\n", "\nS=/store/techo5\n\nS=/b\n"} {
		if _, err := adoptScriptFor(s, "/data/x"); err == nil {
			t.Fatalf("%q accepted", s)
		}
	}
}

func TestNewestModel(t *testing.T) {
	res, dst := t.TempDir(), filepath.Join(t.TempDir(), "ALEXA")
	mk := func(name, manifest string, age time.Duration) string {
		d := filepath.Join(res, name, "unpacked", "encoder")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if manifest != "" {
			_ = os.WriteFile(filepath.Join(res, name, "unpacked", "pryon.manifest"), []byte(manifest), 0o644)
			_ = os.WriteFile(filepath.Join(d, "model"), []byte("m"), 0o644)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(res, name), at, at); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(res, name, "unpacked")
	}
	if got := newestModel(res); got != "" {
		t.Fatalf("none: %q", got)
	}
	mk("wakeword_alexa_a_unpack", "old", 48*time.Hour)
	want := mk("wakeword_alexa_b_unpack", "new", time.Hour)
	mk("wakeword_alexa_c_unpack", "", time.Minute) // no manifest
	mk("AED_AED_d_unpack", "other", 0)
	got := newestModel(res)
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dst, "factory"), []byte("f"), 0o644)
	record := filepath.Join(filepath.Dir(dst), modelSource)
	for i, changed := range []bool{true, false} {
		if c, err := useModel(got, dst, record); err != nil || c != changed {
			t.Fatalf("round %d: %v %v", i, c, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "encoder", "model")); string(b) != "m" {
		t.Fatal("model not copied")
	}
	if _, err := os.Stat(filepath.Join(dst, "factory")); err == nil {
		t.Fatal("the old model is still there")
	}
	// A model that cannot be copied leaves the one in use.
	if _, err := useModel(filepath.Join(res, "missing"), dst, record); err == nil {
		t.Fatal("no error for a missing model")
	}
	if _, err := os.Stat(filepath.Join(dst, "pryon.manifest")); err != nil {
		t.Fatal("the model in use is gone")
	}
}
