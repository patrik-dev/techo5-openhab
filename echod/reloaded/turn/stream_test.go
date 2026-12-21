package turn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

// chunkOf is a chunk of n samples at 24 kHz, all set to mark.
func chunkOf(n int, mark int16) []int16 {
	p := make([]int16, n)
	for i := range p {
		p[i] = mark
	}
	return p
}

// The first chunk plays while the rest of the answer is still being made.
func TestAnswerPlaysFirstChunkBeforeStreamEnds(t *testing.T) {
	gate := make(chan struct{})
	b := &fakeBrain{steps: []step{{reply: text("Es ist drei Uhr.")}}}
	b.stream = func(ctx context.Context, chunk func([]int16, int) error) error {
		time.Sleep(30 * time.Millisecond)
		if err := chunk(chunkOf(4800, 1), 24000); err != nil { // 200 ms
			return err
		}
		<-gate
		if err := chunk(chunkOf(240, 2), 24000); err != nil {
			return err
		}
		return chunk(chunkOf(240, 3), 24000)
	}
	e := newEnv(t, b, house(), nil)
	e.voice.written = make(chan struct{}, 8)
	done := make(chan Record)
	go func() {
		e.r.Handle(context.Background(), wav, Meta{})
		done <- e.record(t)
	}()
	select {
	case <-e.voice.written:
	case <-time.After(2 * time.Second):
		t.Fatal("first chunk not played while the stream was open")
	}
	time.Sleep(60 * time.Millisecond) // SpeakMs must not include the time behind the gate
	close(gate)
	rec := <-done
	var marks []int16
	for _, p := range e.voice.played() {
		if p.rate != 24000 {
			t.Errorf("rate %d", p.rate)
		}
		marks = append(marks, p.pcm[0])
	}
	if !reflect.DeepEqual(marks, []int16{1, 2, 3}) {
		t.Errorf("played chunks %v, want 1 2 3 in order", marks)
	}
	if e.voice.streams != 1 || e.voice.closed != 1 {
		t.Errorf("streams %d closed %d", e.voice.streams, e.voice.closed)
	}
	if rec.Outcome != "ok" || rec.Answer != "Es ist drei Uhr." {
		t.Errorf("record %+v", rec)
	}
	if rec.SpeakMs < 20 || rec.SpeakMs >= 80 {
		t.Errorf("SpeakMs %d, want the time to the first chunk (~30)", rec.SpeakMs)
	}
}

// Short chunks are held until there is enough to play without a gap; an
// answer shorter than that plays when the stream ends.
func TestShortChunksAreHeldThenPlayed(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Ja.")}}}
	b.stream = func(ctx context.Context, chunk func([]int16, int) error) error {
		for i := range 5 { // 5 x 40 ms
			if err := chunk(chunkOf(960, int16(i+1)), 24000); err != nil {
				return err
			}
		}
		return nil
	}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	var got []int16
	for _, p := range e.voice.played() {
		got = append(got, p.pcm...)
	}
	want := append(append(append(append(chunkOf(960, 1), chunkOf(960, 2)...), chunkOf(960, 3)...), chunkOf(960, 4)...), chunkOf(960, 5)...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("played %d samples, not the chunks in order", len(got))
	}
	if p := e.voice.played(); len(p) != 2 { // 160 ms held, then 40 ms
		t.Errorf("%d writes, want 2", len(p))
	}
}

// A barge-in during the stream stops further chunks.
func TestBargeInStopsChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	afterC := make(chan error, 1) // the stream may still run when Handle has returned
	b := &fakeBrain{steps: []step{{reply: text("Eine lange Antwort.")}}}
	b.stream = func(c context.Context, chunk func([]int16, int) error) error {
		if err := chunk(chunkOf(4800, 1), 24000); err != nil {
			return err
		}
		cancel() // the wake word interrupts
		err := chunk(chunkOf(4800, 2), 24000)
		afterC <- err
		return err
	}
	e := newEnv(t, b, house(), nil)
	if e.r.Handle(ctx, wav, Meta{}) {
		t.Error("interrupted turn asks for a follow-up")
	}
	select {
	case after := <-afterC:
		if after == nil {
			t.Error("chunk after the barge-in was accepted")
		}
	case <-time.After(2 * time.Second):
		t.Error("stream never got to the chunk after the barge-in")
	}
	p := e.voice.played()
	if len(p) != 1 || p[0].pcm[0] != 1 {
		t.Errorf("played %d sounds after barge-in, want only the first chunk", len(p))
	}
	if rec := e.record(t); rec.Outcome != "interrupted" || rec.Answer != "" {
		t.Errorf("record %+v", rec)
	}
}

// Chunks the brain delivers after the turn gave up are not played.
func TestChunksAfterDeadlineAreDropped(t *testing.T) {
	late := make(chan error, 1)
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}}
	b.stream = func(ctx context.Context, chunk func([]int16, int) error) error {
		time.Sleep(400 * time.Millisecond) // ignores ctx, beyond the 300 ms budget
		err := chunk(chunkOf(4800, 9), 24000)
		late <- err
		return err
	}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if err := <-late; err == nil {
		t.Error("late chunk accepted")
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	for _, p := range e.voice.played() {
		if p.pcm[0] == 9 {
			t.Error("late chunk played")
		}
	}
}

func TestEmptyStreamIsError(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}}
	b.stream = func(context.Context, func([]int16, int) error) error { return nil }
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if rec := e.record(t); rec.Outcome != "error" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	if e.onlyPlay(t) != phraseMark["error"] {
		t.Error("error phrase not played")
	}
}

func TestQuotaPhraseText(t *testing.T) {
	if got := phrases["quota"]; got != "Mein Sprachkontingent ist gerade aufgebraucht." {
		t.Errorf("quota phrase %q", got)
	}
}

// Warm synthesises one phrase at a time and stops at the first quota error;
// the next Warm goes on where it stopped.
func TestWarmStopsAtFirstQuotaAndResumes(t *testing.T) {
	b := &fakeBrain{speakErrs: []error{nil, gemini.ErrQuota}}
	dir := t.TempDir()
	r := NewRunner(b, house(), nil, &fakeVoice{}, nil, nil, dir)
	r.phraseGap = 0
	r.Warm(context.Background())
	if n := len(b.spokenTexts()); n != 2 {
		t.Fatalf("Warm synthesised %d phrases, want 2 (one ok, one quota)", n)
	}
	cached := 0
	for k := range phrases {
		if _, _, err := loadPhrase(dir, k); err == nil {
			cached++
		}
	}
	if cached != 1 {
		t.Errorf("%d phrases cached", cached)
	}
	r.Warm(context.Background())
	if n := len(b.spokenTexts()); n != 2+len(phrases)-1 {
		t.Errorf("second Warm: %d syntheses in all", n)
	}
	for k := range phrases {
		if _, _, err := loadPhrase(dir, k); err != nil {
			t.Errorf("%s not cached after the second Warm", k)
		}
	}
}

func TestWarmPacesPhrases(t *testing.T) {
	b := &fakeBrain{}
	r := NewRunner(b, house(), nil, &fakeVoice{}, nil, nil, t.TempDir())
	r.phraseGap = 40 * time.Millisecond
	start := time.Now()
	r.Warm(context.Background())
	if d, min := time.Since(start), time.Duration(len(phrases)-1)*r.phraseGap; d < min {
		t.Errorf("Warm took %v, want at least %v between syntheses", d, min)
	}
	// A cancelled Warm stops in the pause.
	b2 := &fakeBrain{}
	r2 := NewRunner(b2, house(), nil, &fakeVoice{}, nil, nil, t.TempDir())
	r2.phraseGap = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	r2.Warm(ctx)
	if n := len(b2.spokenTexts()); n != 1 {
		t.Errorf("cancelled Warm synthesised %d", n)
	}
}

// A phrase cached under an older text is made again and the old file removed.
func TestChangedPhraseTextIsRemade(t *testing.T) {
	b := &fakeBrain{}
	dir := t.TempDir()
	old := filepath.Join(dir, "quota.pcm") // the name before the text was part of it
	if err := os.WriteFile(old, []byte("TRP1\x80\x3e\x00\x00\x01\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(b, house(), nil, &fakeVoice{}, nil, nil, dir)
	r.phraseGap = 0
	r.Warm(context.Background())
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale phrase file still there: %v", err)
	}
	if _, _, err := loadPhrase(dir, "quota"); err != nil {
		t.Errorf("quota not cached: %v", err)
	}
	spoke := false
	for _, s := range b.spokenTexts() {
		spoke = spoke || s == phrases["quota"]
	}
	if !spoke {
		t.Error("quota phrase not synthesised")
	}
}

// Only files that are phrase files of a known key are cleaned up.
func TestStalePhraseCleanupLeavesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	keep := []string{"music.pcm", "quota-old.pcm", "quota-0123456789.pcm", "Quota-01234567.pcm", "quota-01234567.pcm.bak", "notes.txt"}
	stale := []string{"quota.pcm", "timer-deadbeef.pcm", "error-00000000.pcm"}
	for _, f := range append(append([]string(nil), keep...), stale...) {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	current := filepath.Base(phrasePath(dir, "offline"))
	if err := os.WriteFile(filepath.Join(dir, current), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	removeStalePhrases(dir)
	for _, f := range append(keep, current) {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s removed: %v", f, err)
		}
	}
	for _, f := range stale {
		if _, err := os.Stat(filepath.Join(dir, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stale %s kept", f)
		}
	}
}
