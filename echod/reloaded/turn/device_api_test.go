package turn

import (
	"context"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func TestSetTimeoutBoundsTheTurn(t *testing.T) {
	b := &fakeBrain{steps: []step{{block: true}}}
	e := newEnv(t, b, house(), nil)
	e.r.SetTimeout(50 * time.Millisecond)
	start := time.Now()
	e.r.Handle(context.Background(), wav, Meta{})
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Errorf("turn took %v with a 50ms timeout", d)
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestSetTimeoutIgnoresNonPositive(t *testing.T) {
	r := NewRunner(&fakeBrain{}, house(), nil, &fakeVoice{}, nil, nil, "")
	r.SetTimeout(0)
	if r.timeout != defaultTimeout {
		t.Errorf("timeout %v after SetTimeout(0)", r.timeout)
	}
}

func TestLogSilenceWritesSilenceRecord(t *testing.T) {
	e := newEnv(t, &fakeBrain{}, house(), nil)
	e.r.LogSilence(Meta{WakeScore: 0.97, ListenMs: 8000})
	rec := e.record(t)
	if rec.Outcome != "silence" || rec.ListenMs != 8000 || rec.WakeScore != 0.97 {
		t.Errorf("record %+v", rec)
	}
	if rec.At.IsZero() {
		t.Error("record has no time")
	}
	if len(e.voice.played()) != 0 {
		t.Error("silence played something")
	}
	if len(e.brain.requests()) != 0 {
		t.Error("silence asked the model")
	}
}

func TestPlayPhraseTimer(t *testing.T) {
	e := newEnv(t, &fakeBrain{}, house(), nil)
	if err := savePhrase(e.cache, "timer", []int16{7}, 16000); err != nil {
		t.Fatal(err)
	}
	if got := e.r.PlayPhrase(context.Background(), "timer"); got != "Dein Timer ist abgelaufen." {
		t.Errorf("text %q", got)
	}
	if m := e.onlyPlay(t); m != 7 {
		t.Errorf("played mark %d", m)
	}
}

func TestWarmRefreshesItemList(t *testing.T) {
	h := house()
	e := newEnv(t, &fakeBrain{}, h, nil)
	e.r.Warm(context.Background())
	if ok, _ := e.r.lookup("Neu_Licht"); ok {
		t.Fatal("unknown item allowed")
	}
	h.mu.Lock()
	h.items = append(h.items, openhab.Item{Name: "Neu_Licht", Label: "Neues Licht", Type: "Switch"})
	h.mu.Unlock()
	e.r.Warm(context.Background())
	if ok, _ := e.r.lookup("Neu_Licht"); !ok {
		t.Error("second Warm did not refresh the item list")
	}
	if h.listCalls != 2 {
		t.Errorf("Items called %d times, want 2", h.listCalls)
	}
}

func TestFailedRefreshKeepsOldItemList(t *testing.T) {
	h := house()
	e := newEnv(t, &fakeBrain{}, h, nil)
	e.r.Warm(context.Background())
	h.mu.Lock()
	h.itemsErr = openhab.ErrUnreachable
	h.mu.Unlock()
	e.r.Warm(context.Background())
	if ok, _ := e.r.lookup("Licht_Wohnzimmer"); !ok {
		t.Error("failed refresh dropped the item list")
	}
	if n := e.r.ItemCount(); n == 0 {
		t.Error("ItemCount 0 after failed refresh")
	}
}

// cancelOnSpeak cancels the turn's context while speech is synthesised, as a
// barge-in does, and still returns audio.
type cancelOnSpeak struct {
	*fakeBrain
	cancel context.CancelFunc
}

func (b cancelOnSpeak) SpeakStream(ctx context.Context, text string, chunk func([]int16, int) error) error {
	b.cancel()
	return b.fakeBrain.SpeakStream(ctx, text, chunk)
}

func TestSpeechAfterBargeInIsNotPlayed(t *testing.T) {
	fb := &fakeBrain{steps: []step{{reply: text("Es ist drei Uhr.")}}}
	e := newEnv(t, fb, house(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.r.brain = cancelOnSpeak{fb, cancel}
	if e.r.Handle(ctx, wav, Meta{}) {
		t.Error("cancelled turn asks for a follow-up")
	}
	if p := e.voice.played(); len(p) != 0 {
		t.Errorf("played %d sounds after the turn was cancelled", len(p))
	}
	if rec := e.record(t); rec.Answer != "" {
		t.Errorf("record answer %q for a cancelled turn", rec.Answer)
	}
}
