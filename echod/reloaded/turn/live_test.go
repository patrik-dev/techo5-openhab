package turn

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
)

// question is a real 16 kHz WAV of 0.5 s, as the device captures it.
var question = func() []byte {
	n := 8000
	b := make([]byte, 44+2*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n))
	return b
}()

// liveEnv is an env whose runner answers over a scripted Live server.
func liveEnv(t *testing.T, b *fakeBrain, voiceItems []string, timeout time.Duration, script livetest.Script) (*env, *livetest.Server) {
	t.Helper()
	srv := livetest.New(t, script)
	e := newEnv(t, b, house(), voiceItems)
	cl := live.New("test-key", "gemini-3.8-live", "Kore")
	cl.SetEndpoint(srv.URL)
	e.r.SetLive(cl)
	e.r.timeout = timeout
	return e, srv
}

func marks(ps []play) []int16 {
	var out []int16
	for _, p := range ps {
		out = append(out, p.pcm[0])
	}
	return out
}

// answer sends a spoken answer: transcription, two audio chunks, turnComplete.
func answer(c *livetest.Conn, text string) {
	c.Say(text)
	c.Audio(4800, 7) // 200 ms
	c.Audio(480, 8)
	c.TurnComplete()
}

func TestLiveSwitchesAllowedItemAndPlaysAudio(t *testing.T) {
	var results map[string]string
	e, srv := liveEnv(t, &fakeBrain{}, []string{"Licht_Wohnzimmer"}, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.Hear("Mach das Licht im Wohnzimmer an.")
		c.ToolCall("c1", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "on"})
		c.TurnComplete() // yield
		results, _ = c.ToolResponse(2 * time.Second)
		answer(c, "Ich habe das Licht im Wohnzimmer eingeschaltet.")
	})
	if e.r.Handle(context.Background(), question, Meta{WakeScore: 0.9, ListenMs: 1500}) {
		t.Error("followUp after a statement")
	}
	if got := e.house.sent(); !reflect.DeepEqual(got, []string{"Licht_Wohnzimmer=ON"}) {
		t.Fatalf("sends %v", got)
	}
	if !strings.Contains(results["c1"], `"ok":true`) {
		t.Errorf("tool response %v", results)
	}
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{7, 8}) {
		t.Errorf("played %v, want the answer's chunks 7 8", got)
	}
	if e.voice.streams != 1 || e.voice.closed != 1 {
		t.Errorf("streams %d closed %d", e.voice.streams, e.voice.closed)
	}
	rec := e.record(t)
	if rec.Outcome != "ok" || rec.Heard != "Mach das Licht im Wohnzimmer an." ||
		rec.Answer != "Ich habe das Licht im Wohnzimmer eingeschaltet." || rec.ListenMs != 1500 {
		t.Errorf("record %+v", rec)
	}
	if len(rec.Calls) != 1 || !strings.Contains(rec.Calls[0], "send_command") {
		t.Errorf("calls %v", rec.Calls)
	}
	if len(e.brain.requests()) != 0 || len(e.brain.spokenTexts()) != 0 {
		t.Error("generateContent or TTS used in live mode")
	}
	if srv.Sessions() != 1 {
		t.Errorf("%d sessions", srv.Sessions())
	}
}

func TestLiveSetupCarriesPromptToolsAndTranscription(t *testing.T) {
	setup := make(chan map[string]any, 1)
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		ok := c.Ready()
		setup <- c.Setup
		if ok && c.AwaitQuestion() {
			answer(c, "Es ist zwei Uhr.")
		}
	})
	e.r.Handle(context.Background(), question, Meta{})
	s := <-setup
	sys, _ := s["systemInstruction"].(map[string]any)
	parts, _ := sys["parts"].([]any)
	text, _ := parts[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(text, liveRules) || !strings.Contains(text, "Licht_Wohnzimmer | Licht Wohnzimmer | Switch") {
		t.Errorf("system instruction %q", text)
	}
	if strings.Contains(text, "heard") {
		t.Errorf("live instruction mentions the heard tool: %q", text)
	}
	toolsSent, _ := s["tools"].([]any)
	decls, _ := toolsSent[0].(map[string]any)["functionDeclarations"].([]any)
	if len(decls) != len(tools)-2 { // neither heard nor calendar_search (no calendar)
		t.Errorf("%d function declarations, want %d", len(decls), len(tools)-2)
	}
	for _, d := range decls {
		if d.(map[string]any)["name"] == "heard" {
			t.Error("heard offered over Live")
		}
	}
	_, in := s["inputAudioTranscription"]
	_, out := s["outputAudioTranscription"]
	if !in || !out {
		t.Error("transcription not requested")
	}
}

func TestLiveRefusesUnlistedItemAndWrongCommand(t *testing.T) {
	var results map[string]string
	e, _ := liveEnv(t, &fakeBrain{}, []string{"Licht_Wohnzimmer"}, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.ToolCall("c1", "send_command", map[string]any{"item": "Garage_Tor", "command": "UP"})
		r1, _ := c.ToolResponse(2 * time.Second)
		c.ToolCall("c2", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "UP"})
		r2, _ := c.ToolResponse(2 * time.Second)
		results = map[string]string{"c1": r1["c1"], "c2": r2["c2"]}
		answer(c, "Das darf ich nicht.")
	})
	e.r.Handle(context.Background(), question, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	if !strings.Contains(results["c1"], "nicht freigegeben") {
		t.Errorf("unlisted item result %q", results["c1"])
	}
	if !strings.Contains(results["c2"], "passt nicht zum Typ Switch") {
		t.Errorf("wrong command result %q", results["c2"])
	}
}

// The turnComplete right after a toolCall is a yield, not the end of the answer.
func TestLiveYieldIsNotTheEnd(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.ToolCall("c1", "timer_list", nil)
		c.TurnComplete()
		if _, ok := c.ToolResponse(2 * time.Second); !ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
		answer(c, "Es laufen keine Timer.")
	})
	e.r.Handle(context.Background(), question, Meta{})
	rec := e.record(t)
	if rec.Outcome != "ok" || rec.Answer != "Es laufen keine Timer." {
		t.Errorf("record %+v", rec)
	}
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{7, 8}) {
		t.Errorf("played %v", got)
	}
}

// R29: a quota close of the Live session before anything was done turns
// only Live off; the question is answered over the tts fallback.
func TestLiveQuotaCloseFallsBackToTTS(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{steps: []step{{reply: text("Es ist zwei Uhr.")}}, repeatLast: true}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.CloseWith(1011, "RESOURCE_EXHAUSTED: You exceeded your current quota")
	})
	e.r.Handle(context.Background(), question, Meta{})
	if m := e.onlyPlay(t); m != answerMark {
		t.Errorf("played mark %d, want the tts answer", m)
	}
	if rec := e.record(t); rec.Outcome != "ok" || rec.Answer != "Es ist zwei Uhr." {
		t.Errorf("record %+v", rec)
	}
	if len(e.brain.requests()) != 1 {
		t.Errorf("%d generateContent requests, want 1", len(e.brain.requests()))
	}
	// Live stays off: the next turn opens no session and uses the fallback.
	if p := e.r.Prepare(context.Background()); p != nil {
		t.Error("Prepare opens a session while Live is off for the quota")
	}
	e.r.Handle(context.Background(), question, Meta{})
	if srv.Sessions() != 1 || len(e.brain.requests()) != 2 {
		t.Errorf("%d sessions, %d requests", srv.Sessions(), len(e.brain.requests()))
	}
}

// R29: a quota error of the tts fallback leaves Live on.
func TestTTSQuotaLeavesLiveOn(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if c.Ready() && c.AwaitQuestion() {
			answer(c, "Es ist zwei Uhr.")
		}
	})
	e.r.noteQuota(fmt.Errorf("tts: %w", gemini.ErrQuota), pathTTS)
	e.r.Handle(context.Background(), question, Meta{})
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{7, 8}) {
		t.Errorf("played %v, want the live answer", got)
	}
	if srv.Sessions() != 1 {
		t.Errorf("%d sessions", srv.Sessions())
	}
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// R29: with Live off and the fallback without quota, a live turn that cannot
// use Live answers over the fallback; with both off, only the quota phrase.
func TestBothPathsOffPlaysQuotaPhrase(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{steps: []step{{reply: text("nie")}}}, nil, 2*time.Second, func(c *livetest.Conn) {
		if c.Ready() && c.AwaitQuestion() {
			answer(c, "nie")
		}
	})
	e.r.noteQuota(gemini.ErrQuota, pathLive)
	e.r.noteQuota(gemini.ErrQuota, pathTTS)
	e.r.Handle(context.Background(), question, Meta{})
	if m := e.onlyPlay(t); m != phraseMark["quota"] {
		t.Errorf("played mark %d, want the quota phrase", m)
	}
	if srv.Sessions() != 0 || len(e.brain.requests()) != 0 {
		t.Errorf("%d sessions, %d requests while both paths are off", srv.Sessions(), len(e.brain.requests()))
	}
	if rec := e.record(t); rec.Outcome != "quota" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestLiveSetupFailureFallsBackToTTS(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Es ist zwei Uhr.")}}}
	e, _ := liveEnv(t, b, nil, 2*time.Second, func(c *livetest.Conn) {
		c.ReadSetupOnly()
		c.CloseWith(1011, "internal error")
	})
	e.r.Handle(context.Background(), question, Meta{})
	if len(b.requests()) != 1 {
		t.Fatalf("%d generateContent requests, want the fallback's 1", len(b.requests()))
	}
	if got := b.spokenTexts(); !reflect.DeepEqual(got, []string{"Es ist zwei Uhr."}) {
		t.Errorf("spoken %v", got)
	}
	if m := e.onlyPlay(t); m != answerMark {
		t.Errorf("played mark %d, want the TTS answer", m)
	}
	if rec := e.record(t); rec.Outcome != "ok" || rec.Answer != "Es ist zwei Uhr." {
		t.Errorf("record %+v", rec)
	}
}

// A session that is not set up within the turn's deadline leaves no time for
// a fallback: the offline phrase plays.
func TestLiveSetupTimeoutPastDeadlineIsOffline(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("zu spät")}}}
	e, _ := liveEnv(t, b, nil, 200*time.Millisecond, func(c *livetest.Conn) {
		c.ReadSetupOnly()
		c.Wait(time.Second)
	})
	start := time.Now()
	e.r.Handle(context.Background(), question, Meta{})
	if d := time.Since(start); d > time.Second {
		t.Errorf("turn took %v", d)
	}
	if m := e.onlyPlay(t); m != phraseMark["offline"] {
		t.Errorf("played mark %d, want the offline phrase", m)
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// A call that comes after the deadline is not executed, now or later.
func TestLiveDeadlineSpeaksOfflineAndNoLateSend(t *testing.T) {
	sentCall := make(chan struct{})
	e, _ := liveEnv(t, &fakeBrain{}, nil, 300*time.Millisecond, func(c *livetest.Conn) {
		defer close(sentCall)
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		time.Sleep(450 * time.Millisecond)
		c.ToolCall("c1", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "ON"})
		c.TurnComplete()
		answer(c, "Erledigt.")
	})
	e.r.Handle(context.Background(), question, Meta{})
	<-sentCall
	time.Sleep(100 * time.Millisecond)
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v after the deadline", got)
	}
	if m := e.onlyPlay(t); m != phraseMark["offline"] {
		t.Errorf("played mark %d, want the offline phrase", m)
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestLiveStopsAfterFourRounds(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		for i := 0; i < 3; i++ {
			c.ToolCall("g", "get_state", map[string]any{"item": "Licht_Wohnzimmer"})
			c.TurnComplete()
			if _, ok := c.ToolResponse(2 * time.Second); !ok {
				return
			}
		}
		c.ToolCall("s", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "ON"})
		c.TurnComplete()
		c.Wait(time.Second)
	})
	e.r.Handle(context.Background(), question, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("fourth round executed: %v", got)
	}
	if e.house.itemCalls != 3 {
		t.Errorf("%d get_state reads, want 3", e.house.itemCalls)
	}
	if rec := e.record(t); rec.Outcome != "error" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// The wake word during the spoken answer: no further chunk plays and the
// turn counts as interrupted. The barge-in comes inside the write of the
// first chunk and the server sends the rest only after it, so the order does
// not hang on the scheduler.
func TestLiveBargeInStopsPlayback(t *testing.T) {
	bargedIn := make(chan struct{})
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.Audio(4800, 11) // 200 ms: past the prebuffer, written at once
		select {
		case <-bargedIn:
		case <-time.After(2 * time.Second):
			return
		}
		c.Audio(4800, 12)
		c.Audio(4800, 13)
		c.TurnComplete()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	e.voice.onWrite = func() {
		once.Do(func() {
			cancel() // the wake word again
			close(bargedIn)
		})
	}
	if e.r.Handle(ctx, question, Meta{}) {
		t.Error("followUp after a barge-in")
	}
	time.Sleep(150 * time.Millisecond)
	// Marks 11-13 differ from the phrases' (phraseMark): a phrase after the
	// barge-in shows as itself.
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{11}) {
		t.Errorf("played %v after the barge-in, want only the first chunk", got)
	}
	if e.voice.closed != 1 {
		t.Errorf("stream closed %d times", e.voice.closed)
	}
	if rec := e.record(t); rec.Outcome != "interrupted" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	deadline := time.Now().Add(2 * time.Second)
	for srv.Closed() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.Closed() != 1 {
		t.Error("session not closed after the barge-in")
	}
}

func TestLiveQuestionOpensFollowUp(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		answer(c, "Welches Licht meinst du?")
	})
	if !e.r.Handle(context.Background(), question, Meta{}) {
		t.Error("no followUp after a question")
	}
	if rec := e.record(t); rec.Outcome != "asked_back" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestLivePreparedSessionIsUsed(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		answer(c, "Es ist zwei Uhr.")
	})
	p := e.r.Prepare(context.Background())
	time.Sleep(100 * time.Millisecond) // the capture
	e.r.HandlePrepared(context.Background(), question, Meta{}, p)
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	if srv.Sessions() != 1 {
		t.Errorf("%d sessions, want the prepared one only", srv.Sessions())
	}
}

func TestLivePreparedSessionClosedOnSilence(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		c.Ready()
	})
	p := e.r.Prepare(context.Background())
	time.Sleep(200 * time.Millisecond)
	p.Close()
	deadline := time.Now().Add(2 * time.Second)
	for srv.Closed() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.Closed() != 1 {
		t.Error("prepared session not closed")
	}
	if e.log.Len() != 0 || len(e.voice.played()) != 0 {
		t.Error("a dropped session wrote a record or played")
	}
}

func TestPrepareIsNilInTTSMode(t *testing.T) {
	e := newEnv(t, &fakeBrain{}, house(), nil)
	if p := e.r.Prepare(context.Background()); p != nil {
		t.Error("Prepare without Live")
	}
	var p *Pending
	p.Close() // must not panic
}

// Prepare and Close race at every point of the setup: each session that
// reached the server is closed by the client.
func TestLivePrepareCloseRaceClosesEverySession(t *testing.T) {
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		c.Ready()
	})
	e.r.Warm(context.Background())
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 60; i++ {
		p := e.r.Prepare(context.Background())
		time.Sleep(time.Duration(rng.Intn(4000)) * time.Microsecond)
		p.Close()
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && srv.Closed() < srv.Sessions() {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if srv.Sessions() == 0 || srv.Closed() != srv.Sessions() {
		t.Errorf("%d of %d sessions closed", srv.Closed(), srv.Sessions())
	}
}

// A model that never yields and calls again after every result is held to
// the round limit.
func TestLiveRoundsBoundedWithoutYields(t *testing.T) {
	var responses atomic.Int32
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		for i := 0; i < 3; i++ {
			c.ToolCall(fmt.Sprintf("g%d", i), "get_state", map[string]any{"item": "Licht_Wohnzimmer"})
			if _, ok := c.ToolResponse(2 * time.Second); !ok {
				return
			}
			responses.Add(1)
		}
		c.ToolCall("s", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "ON"})
		c.Wait(time.Second)
	})
	e.r.Handle(context.Background(), question, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("fourth round executed: %v", got)
	}
	if e.house.itemCalls != 3 || responses.Load() != 3 {
		t.Errorf("%d reads, %d responses, want 3 and 3", e.house.itemCalls, responses.Load())
	}
	if rec := e.record(t); rec.Outcome != "error" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// Many calls in one batch are bounded too.
func TestLiveCallsPerTurnBounded(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		for i := 0; i < maxLiveCalls+2; i++ {
			c.ToolCall(fmt.Sprintf("g%d", i), "get_state", map[string]any{"item": "Licht_Wohnzimmer"})
		}
		c.Wait(time.Second)
	})
	e.r.Handle(context.Background(), question, Meta{})
	if e.house.itemCalls != maxLiveCalls {
		t.Errorf("%d calls executed, want %d", e.house.itemCalls, maxLiveCalls)
	}
}

// heard is not offered over Live; a call of it anyway is refused, and Heard
// comes from the transcription.
func TestLiveHeardCallRefused(t *testing.T) {
	var res map[string]string
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.Hear("Wie spät ist es?")
		c.ToolCall("h", "heard", map[string]any{"text": "etwas anderes"})
		c.TurnComplete()
		res, _ = c.ToolResponse(2 * time.Second)
		answer(c, "Zwei Uhr.")
	})
	e.r.Handle(context.Background(), question, Meta{})
	if !strings.Contains(res["h"], "Unbekanntes Werkzeug") {
		t.Errorf("heard result %q", res["h"])
	}
	if rec := e.record(t); rec.Heard != "Wie spät ist es?" || len(rec.Calls) != 0 {
		t.Errorf("record %+v", rec)
	}
}

// clock is a settable time for the runner.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// A session set up at the wake word is used even when the minute has changed
// by the end of the question: the clock is no reason to open it again.
func TestLiveNotReopenedForANewMinute(t *testing.T) {
	setups := make(chan string, 4)
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		ok := c.Ready()
		sys := c.Setup["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
		setups <- sys
		if ok && c.AwaitQuestion() {
			answer(c, "Es ist 14:04 Uhr.")
		}
	})
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 50, 0, time.Local)}
	e.r.now = clk.now
	p := e.r.Prepare(context.Background())
	first := recvSetup(t, setups)
	clk.add(20 * time.Second) // the capture crosses the minute
	e.r.HandlePrepared(context.Background(), question, Meta{}, p)
	if !strings.Contains(first, "14:03 Uhr") {
		t.Fatalf("setup %q", first)
	}
	if srv.Sessions() != 1 {
		t.Errorf("%d sessions, want the prepared one only", srv.Sessions())
	}
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// A session set up with another item list than now is opened again.
func TestLiveReopenedForAChangedItemList(t *testing.T) {
	setups := make(chan string, 4)
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		ok := c.Ready()
		setups <- c.Setup["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
		if ok && c.AwaitQuestion() {
			answer(c, "Ja.")
		}
	})
	p := e.r.Prepare(context.Background())
	recvSetup(t, setups)
	e.house.mu.Lock()
	e.house.items = e.house.items[:2] // Flurlicht and Garagentor gone
	e.house.mu.Unlock()
	e.r.Warm(context.Background())
	e.r.HandlePrepared(context.Background(), question, Meta{}, p)
	if second := recvSetup(t, setups); strings.Contains(second, "Dimmer_Flur") {
		t.Errorf("reopened with the old list: %q", second)
	}
	if srv.Sessions() != 2 {
		t.Errorf("%d sessions", srv.Sessions())
	}
}

// ThinkMs runs from the end of speech: the session setup and the upload are
// part of it, so ThinkMs+SpeakMs is end of speech to the first audio.
func TestLiveThinkMsFromEndOfSpeech(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
		time.Sleep(150 * time.Millisecond) // a slow setup
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		answer(c, "Es ist zwei Uhr.")
	})
	t0 := time.Now()
	e.r.Handle(context.Background(), question, Meta{})
	total := time.Since(t0)
	rec := e.record(t)
	if rec.ThinkMs < 150 {
		t.Errorf("ThinkMs %d leaves out the session setup", rec.ThinkMs)
	}
	if d := time.Duration(rec.ThinkMs+rec.SpeakMs) * time.Millisecond; d > total {
		t.Errorf("ThinkMs+SpeakMs %v longer than the turn %v", d, total)
	}
}

// A question that cannot be sent gives up at the turn deadline: the offline
// phrase plays within it.
func TestLiveAskBoundedByDeadline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	old := ask
	ask = func(*live.Session, []int16) error { <-release; return nil }
	t.Cleanup(func() { ask = old })
	e, _ := liveEnv(t, &fakeBrain{}, nil, 300*time.Millisecond, func(c *livetest.Conn) {
		if c.Ready() {
			c.Wait(2 * time.Second)
		}
	})
	t0 := time.Now()
	e.r.Handle(context.Background(), question, Meta{})
	if d := time.Since(t0); d > 600*time.Millisecond {
		t.Errorf("turn took %v with a 300 ms deadline", d)
	}
	if e.onlyPlay(t) != phraseMark["offline"] {
		t.Error("offline phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

// After a quota close Live stays off until the server's retry delay has
// passed; here the fallback is out of quota too, so the quota phrase plays.
func TestLiveQuotaTurnsVoiceOffUntilRetry(t *testing.T) {
	var n atomic.Int32
	b := &fakeBrain{steps: []step{{err: fmt.Errorf("%w: retry in 3600s", gemini.ErrQuota)}}, repeatLast: true}
	e, srv := liveEnv(t, b, nil, 2*time.Second, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		if n.Add(1) == 1 {
			c.CloseWith(1011, "RESOURCE_EXHAUSTED: retry in 120s")
			return
		}
		answer(c, "Es ist zwei Uhr.")
	})
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	e.r.now = clk.now
	e.r.Handle(context.Background(), question, Meta{})
	clk.add(119 * time.Second)
	if p := e.r.Prepare(context.Background()); p != nil {
		t.Error("Prepare opens a session while voice control is off")
	}
	e.r.Handle(context.Background(), question, Meta{})
	if srv.Sessions() != 1 {
		t.Fatalf("%d sessions while off", srv.Sessions())
	}
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{phraseMark["quota"], phraseMark["quota"]}) {
		t.Errorf("played %v, want the quota phrase twice", got)
	}
	clk.add(2 * time.Second)
	e.r.Handle(context.Background(), question, Meta{})
	if srv.Sessions() != 2 {
		t.Errorf("%d sessions after the retry delay", srv.Sessions())
	}
	lines := strings.Split(strings.TrimSpace(e.log.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], `"Outcome":"quota"`) || !strings.Contains(lines[2], `"Outcome":"ok"`) {
		t.Errorf("records %q", lines)
	}
	if len(b.requests()) != 1 {
		t.Errorf("%d generateContent requests, want 1 (the fallback of the first turn)", len(b.requests()))
	}
}

// The exported hooks the announcer shares the TTS quota through act on the TTS path only.
func TestTTSQuotaHooks(t *testing.T) {
	e, _ := liveEnv(t, &fakeBrain{}, nil, time.Second, func(c *livetest.Conn) {})
	if e.r.TTSQuotaOff() {
		t.Fatal("quota off at start")
	}
	e.r.NoteTTSQuota(fmt.Errorf("tts: %w", gemini.ErrQuota))
	if !e.r.TTSQuotaOff() || !e.r.quotaOff(pathTTS) || e.r.quotaOff(pathLive) {
		t.Fatal("NoteTTSQuota must turn off the TTS path only")
	}
}
