package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

// ---- fakes ----

type step struct {
	reply gemini.Reply
	err   error
	block bool // ignore ctx and wait for release
}

type fakeBrain struct {
	mu         sync.Mutex
	steps      []step
	repeatLast bool
	reqs       []gemini.Request
	speakErr   error
	speakErrs  []error // per Speak/SpeakStream call, before speakErr
	spoken     []string
	release    chan struct{}
	// stream, if set, replaces SpeakStream's one-chunk answer.
	stream func(ctx context.Context, chunk func([]int16, int) error) error
}

func (b *fakeBrain) Generate(ctx context.Context, r gemini.Request) (gemini.Reply, error) {
	b.mu.Lock()
	cp := r
	cp.Contents = append([]gemini.Content(nil), r.Contents...)
	b.reqs = append(b.reqs, cp)
	i := len(b.reqs) - 1
	if i >= len(b.steps) && b.repeatLast && len(b.steps) > 0 {
		i = len(b.steps) - 1
	}
	var s step
	ok := i < len(b.steps)
	if ok {
		s = b.steps[i]
	}
	b.mu.Unlock()
	if !ok {
		return gemini.Reply{}, gemini.ErrEmpty
	}
	if s.block {
		<-b.release
	}
	return s.reply, s.err
}

func (b *fakeBrain) Speak(ctx context.Context, text string) ([]int16, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.nextSpeakErr(text); err != nil {
		return nil, 0, err
	}
	return []int16{42}, 24000, nil
}

// nextSpeakErr records a synthesis of text and returns its error. Caller holds mu.
func (b *fakeBrain) nextSpeakErr(text string) error {
	b.spoken = append(b.spoken, text)
	if i := len(b.spoken) - 1; i < len(b.speakErrs) {
		return b.speakErrs[i]
	}
	return b.speakErr
}

func (b *fakeBrain) SpeakStream(ctx context.Context, text string, chunk func([]int16, int) error) error {
	b.mu.Lock()
	err := b.nextSpeakErr(text)
	stream := b.stream
	b.mu.Unlock()
	if err != nil {
		return err
	}
	if stream != nil {
		return stream(ctx, chunk)
	}
	return chunk([]int16{42}, 24000)
}

func (b *fakeBrain) spokenTexts() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.spoken...)
}

func (b *fakeBrain) requests() []gemini.Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]gemini.Request(nil), b.reqs...)
}

type fakeHouse struct {
	mu        sync.Mutex
	items     []openhab.Item
	itemsErr  error
	sendErr   error
	sends     []string
	itemCalls int
	listCalls int

	perms       map[string]string // voiceSystem permission per item
	permsErr    error
	implicit    string // implicitItemPermission; "" = not set
	implicitErr error
	permCalls   int
}

func (h *fakeHouse) VoicePermissions(ctx context.Context) (map[string]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.permCalls++
	if h.permsErr != nil {
		return nil, h.permsErr
	}
	out := map[string]string{}
	for k, v := range h.perms {
		out[k] = v
	}
	return out, nil
}

func (h *fakeHouse) ImplicitPermission(ctx context.Context) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.implicit, h.implicitErr
}

// setPerms replaces the house's voice permissions (and their error).
func (h *fakeHouse) setPerms(perms map[string]string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.perms, h.permsErr = perms, err
}

func (h *fakeHouse) Items(ctx context.Context) ([]openhab.Item, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listCalls++
	if h.itemsErr != nil {
		return nil, h.itemsErr
	}
	return append([]openhab.Item(nil), h.items...), nil
}

func (h *fakeHouse) Send(ctx context.Context, name, command string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sendErr != nil {
		return h.sendErr
	}
	h.sends = append(h.sends, name+"="+command)
	return nil
}

func (h *fakeHouse) Item(ctx context.Context, name string) (openhab.Item, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.itemCalls++
	for _, it := range h.items {
		if it.Name == name {
			return it, nil
		}
	}
	return openhab.Item{}, openhab.ErrNoItem
}

func (h *fakeHouse) sent() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.sends...)
}

type play struct {
	pcm  []int16
	rate int
}

type fakeVoice struct {
	mu      sync.Mutex
	plays   []play // Play calls and stream writes, in order
	streams int
	closed  int
	written chan struct{} // if set, gets a signal per stream write
	onWrite func()        // if set, runs in each stream write, before it returns
}

func (v *fakeVoice) Play(pcm []int16, rate int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.plays = append(v.plays, play{pcm, rate})
}

func (v *fakeVoice) Stream() VoiceStream {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.streams++
	return fakeStream{v}
}

type fakeStream struct{ v *fakeVoice }

func (s fakeStream) Write(pcm []int16, rate int) {
	s.v.Play(pcm, rate)
	if s.v.onWrite != nil {
		s.v.onWrite()
	}
	if s.v.written != nil {
		s.v.written <- struct{}{}
	}
}

func (s fakeStream) Close() {
	s.v.mu.Lock()
	defer s.v.mu.Unlock()
	s.v.closed++
}

func (v *fakeVoice) played() []play {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]play(nil), v.plays...)
}

type stillClock struct{}

func (stillClock) Now() time.Time { return time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local) }
func (stillClock) AfterFunc(d time.Duration, f func()) func() bool {
	return func() bool { return true }
}

// ---- helpers ----

// Each cached phrase gets a distinct one-sample PCM so tests see which played.
var phraseMark = map[string]int16{"quota": 1, "offline": 2, "openhab_down": 3, "error": 4}

const answerMark = 42

func house() *fakeHouse {
	return &fakeHouse{items: []openhab.Item{
		{Name: "gDemoRaum", Label: "Wohnzimmer", Type: "Group"},
		{Name: "Licht_Wohnzimmer", Label: "Licht Wohnzimmer", Type: "Switch", State: "OFF", Groups: []string{"gDemoRaum"}},
		{Name: "Dimmer_Flur", Label: "Flurlicht", Type: "Dimmer", State: "0"},
		{Name: "Garage_Tor", Label: "Garagentor", Type: "Rollershutter", State: "0"},
		{Name: "Unlabelled_Thing", Label: "", Type: "Switch"},
	}}
}

type env struct {
	r     *Runner
	brain *fakeBrain
	house *fakeHouse
	voice *fakeVoice
	log   *bytes.Buffer
	cache string
}

func newEnv(t *testing.T, b *fakeBrain, h *fakeHouse, voiceItems []string) *env {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "phrases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for k, m := range phraseMark {
		if err := savePhrase(dir, k, []int16{m}, 16000); err != nil {
			t.Fatal(err)
		}
	}
	if b.release == nil {
		b.release = make(chan struct{})
	}
	v := &fakeVoice{}
	var buf bytes.Buffer
	r := NewRunner(b, h, timer.New(stillClock{}, nil), v, &buf, voiceItems, dir)
	r.timeout = 300 * time.Millisecond
	r.now = stillClock{}.Now
	t.Cleanup(func() { close(b.release) })
	return &env{r: r, brain: b, house: h, voice: v, log: &buf, cache: dir}
}

func (e *env) record(t *testing.T) Record {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(e.log.String()), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("want exactly one record line, got %q", e.log.String())
	}
	var rec Record
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// onlyPlay asserts that exactly one sound was played and returns its marker sample.
func (e *env) onlyPlay(t *testing.T) int16 {
	t.Helper()
	p := e.voice.played()
	if len(p) != 1 || len(p[0].pcm) != 1 {
		t.Fatalf("want exactly one one-sample play, got %v", p)
	}
	return p[0].pcm[0]
}

var callSeq int

func fc(name string, args map[string]any) gemini.Call {
	callSeq++
	return gemini.Call{ID: fmt.Sprintf("c%d", callSeq), Name: name, Args: args}
}

func calls(cs ...gemini.Call) gemini.Reply {
	r := gemini.Reply{Calls: cs, Raw: gemini.Content{Role: "model"}}
	for i := range cs {
		c := cs[i]
		raw, _ := json.Marshal(map[string]any{
			"functionCall":     map[string]any{"id": c.ID, "name": c.Name, "args": c.Args},
			"thoughtSignature": "sig-" + c.ID,
		})
		r.Raw.Parts = append(r.Raw.Parts, gemini.Part{Call: &c, Raw: raw})
	}
	return r
}

func text(s string) gemini.Reply {
	return gemini.Reply{Text: s, Raw: gemini.Content{Role: "model", Parts: []gemini.Part{{Text: s}}}}
}

func heard(s string) gemini.Call { return fc("heard", map[string]any{"text": s}) }

func send(item, cmd string) gemini.Call {
	return fc("send_command", map[string]any{"item": item, "command": cmd})
}

// results returns the function results sent back in request i (its last content).
func results(t *testing.T, reqs []gemini.Request, i int) []gemini.Result {
	t.Helper()
	if i >= len(reqs) {
		t.Fatalf("only %d requests", len(reqs))
	}
	cs := reqs[i].Contents
	last := cs[len(cs)-1]
	if last.Role != "user" {
		t.Fatalf("last content role %q, want user", last.Role)
	}
	var out []gemini.Result
	for _, p := range last.Parts {
		if p.Result != nil {
			out = append(out, *p.Result)
		}
	}
	return out
}

func respText(r gemini.Result) string {
	b, _ := json.Marshal(r.Response)
	return string(b)
}

var wav = []byte("RIFF....WAVEfake")

// ---- tests from the brief ----

func TestSwitchesAllowedItem(t *testing.T) {
	h := heard("Mach das Licht im Wohnzimmer an")
	s := send("Licht_Wohnzimmer", "ON")
	b := &fakeBrain{steps: []step{
		{reply: calls(h, s)},
		{reply: text("Ich habe das Licht im Wohnzimmer eingeschaltet.")},
	}}
	e := newEnv(t, b, house(), []string{"Licht_Wohnzimmer"})
	follow := e.r.Handle(context.Background(), wav, Meta{WakeScore: 0.93, ListenMs: 1800})
	if follow {
		t.Error("followUp true for a statement")
	}
	if got := e.house.sent(); len(got) != 1 || got[0] != "Licht_Wohnzimmer=ON" {
		t.Fatalf("sends = %v", got)
	}
	if e.onlyPlay(t) != answerMark {
		t.Error("answer not played")
	}
	rec := e.record(t)
	if rec.Outcome != "ok" || rec.Heard != "Mach das Licht im Wohnzimmer an" {
		t.Errorf("record = %+v", rec)
	}
	if rec.Answer != "Ich habe das Licht im Wohnzimmer eingeschaltet." || rec.WakeScore != 0.93 || rec.ListenMs != 1800 {
		t.Errorf("record = %+v", rec)
	}
	if len(rec.Calls) != 1 || !strings.Contains(rec.Calls[0], "send_command") || !strings.Contains(rec.Calls[0], "Licht_Wohnzimmer") {
		t.Errorf("calls = %v", rec.Calls)
	}
	reqs := b.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	// First request: audio in, tools offered.
	if p := reqs[0].Contents[0].Parts; len(p) != 1 || !bytes.Equal(p[0].Audio, wav) {
		t.Errorf("first request parts = %+v", p)
	}
	if len(reqs[0].Tools) != 16 {
		t.Errorf("%d tools", len(reqs[0].Tools))
	}
	// Second request: the model turn appended unchanged, then results with matching IDs.
	model := reqs[1].Contents[1]
	if model.Role != "model" || len(model.Parts) != 2 || string(model.Parts[1].Raw) != string(calls(s).Raw.Parts[0].Raw) {
		t.Errorf("model turn not passed back verbatim: %+v", model)
	}
	res := results(t, reqs, 1)
	if len(res) != 2 || res[0].ID != h.ID || res[0].Name != "heard" || res[1].ID != s.ID || res[1].Name != "send_command" {
		t.Fatalf("results = %+v", res)
	}
	if res[1].Response["ok"] != true {
		t.Errorf("send result = %v", res[1].Response)
	}
}

func TestRefusesUnlistedItem(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(heard("Mach das Garagentor auf"), send("Garage_Tor", "UP"))},
		{reply: text("Das Garagentor darf ich nicht steuern.")},
	}}
	e := newEnv(t, b, house(), []string{"Licht_Wohnzimmer"})
	e.r.Handle(context.Background(), wav, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	res := results(t, b.requests(), 1)
	if len(res) != 2 || !strings.Contains(respText(res[1]), "nicht freigegeben") {
		t.Fatalf("results = %+v", res)
	}
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestRefusesWrongCommandForType(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "UP"))},
		{reply: text("Das geht so nicht.")},
	}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	res := results(t, b.requests(), 1)
	if len(res) != 1 || res[0].Response["error"] == nil || res[0].Response["ok"] == true {
		t.Fatalf("results = %+v", res)
	}
}

func TestAskBackOpensFollowUp(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(heard("Mach das Licht an"))},
		{reply: text("Welches Licht meinst du?")},
	}}
	e := newEnv(t, b, house(), nil)
	if !e.r.Handle(context.Background(), wav, Meta{}) {
		t.Error("followUp false after a question")
	}
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	if e.onlyPlay(t) != answerMark {
		t.Error("question not played")
	}
	if rec := e.record(t); rec.Outcome != "asked_back" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestQuotaAfterActionPlaysCachedPhrase(t *testing.T) {
	b := &fakeBrain{
		steps: []step{
			{reply: calls(send("Licht_Wohnzimmer", "ON"))},
			{reply: text("Das Licht ist an.")},
		},
		speakErr: fmt.Errorf("tts: %w", gemini.ErrQuota),
	}
	e := newEnv(t, b, house(), nil)
	if e.r.Handle(context.Background(), wav, Meta{}) {
		t.Error("followUp after quota")
	}
	if got := e.house.sent(); len(got) != 1 {
		t.Fatalf("sends = %v", got)
	}
	if e.onlyPlay(t) != phraseMark["quota"] {
		t.Error("quota phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "quota" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestQuotaBeforeAnythingPlaysCachedPhrase(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: fmt.Errorf("x: %w", gemini.ErrQuota)}}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if got := e.house.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	if e.onlyPlay(t) != phraseMark["quota"] {
		t.Error("quota phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "quota" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestOfflineWithinTimeout(t *testing.T) {
	// The production deadline is 10 s; the test shortens it to keep the suite fast.
	if r := NewRunner(&fakeBrain{}, house(), nil, &fakeVoice{}, nil, nil, ""); r.timeout != 10*time.Second {
		t.Fatalf("default timeout %v, want 10s", r.timeout)
	}
	// Generate ignores its context entirely: the runner must still give up on time.
	b := &fakeBrain{steps: []step{{block: true}}}
	e := newEnv(t, b, house(), nil)
	start := time.Now()
	e.r.Handle(context.Background(), wav, Meta{})
	took := time.Since(start)
	if took < e.r.timeout || took > e.r.timeout+700*time.Millisecond {
		t.Errorf("Handle took %v with timeout %v", took, e.r.timeout)
	}
	if e.onlyPlay(t) != phraseMark["offline"] {
		t.Error("offline phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestOpenHABDownIsSpoken(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{err: fmt.Errorf("%w: finishReason=STOP", gemini.ErrEmpty)},
	}}
	h := house()
	h.sendErr = fmt.Errorf("%w: status 503", openhab.ErrUnreachable)
	e := newEnv(t, b, h, nil)
	e.r.Handle(context.Background(), wav, Meta{})
	res := results(t, b.requests(), 1)
	if len(res) != 1 || res[0].Response["error"] == nil {
		t.Fatalf("results = %+v", res)
	}
	if e.onlyPlay(t) != phraseMark["openhab_down"] {
		t.Error("openhab_down phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "openhab_down" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestStopsAfterFourRounds(t *testing.T) {
	b := &fakeBrain{
		steps:      []step{{reply: calls(fc("get_state", map[string]any{"item": "Licht_Wohnzimmer"}))}},
		repeatLast: true,
	}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if n := len(b.requests()); n != 4 {
		t.Errorf("%d model rounds, want 4", n)
	}
	// The fourth round's calls are not executed: nothing could be reported on them.
	if e.house.itemCalls != 3 {
		t.Errorf("%d get_state executions, want 3", e.house.itemCalls)
	}
	if e.onlyPlay(t) != phraseMark["error"] {
		t.Error("error phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "error" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestTimerTools(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(fc("timer_start", map[string]any{"name": "Nudeln", "seconds": float64(480)}))},
		{reply: calls(fc("timer_list", nil))},
		{reply: text("Der Timer Nudeln läuft acht Minuten.")},
	}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	list := e.r.timers.List()
	if len(list) != 1 || list[0].Name != "Nudeln" || !list[0].Ends.Equal(stillClock{}.Now().Add(480*time.Second)) {
		t.Fatalf("timers = %+v", list)
	}
	res := results(t, b.requests(), 2)
	if len(res) != 1 || !strings.Contains(respText(res[0]), "Nudeln") {
		t.Errorf("timer_list result = %+v", res)
	}
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestPromptListsOnlyVoiceItems(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}}
	e := newEnv(t, b, house(), []string{"Licht_Wohnzimmer"})
	e.r.Handle(context.Background(), wav, Meta{})
	sys := b.requests()[0].System
	for _, want := range []string{
		"Antworte immer auf Deutsch, kurz, in ein bis zwei Sätzen, ohne Aufzählungen und ohne Markdown.",
		"Rufe zuerst heard mit dem wörtlich Gehörten auf.",
		"Schalte nur Items aus der Liste. Ist nicht eindeutig, welches gemeint ist, oder hast du etwas nicht sicher verstanden, schalte nichts und frage kurz nach.",
		"Sage nach dem Schalten, was du tatsächlich geschaltet hast.",
		"Licht_Wohnzimmer | Licht Wohnzimmer | Switch | Wohnzimmer",
		"19.12.2026",
		"14:03",
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, sys)
		}
	}
	for _, not := range []string{"Garage_Tor", "Dimmer_Flur", "Unlabelled_Thing"} {
		if strings.Contains(sys, not) {
			t.Errorf("system prompt lists %s", not)
		}
	}
}

// ---- additional tests ----

func TestEmptyVoiceItemsMeansAllLabelled(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	sys := b.requests()[0].System
	for _, want := range []string{"Licht_Wohnzimmer |", "Dimmer_Flur |", "Garage_Tor |"} {
		if !strings.Contains(sys, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	for _, not := range []string{"Unlabelled_Thing", "gDemoRaum |"} {
		if strings.Contains(sys, not) {
			t.Errorf("prompt lists %q", not)
		}
	}
	allowed, _ := e.r.lookup("Unlabelled_Thing")
	if allowed {
		t.Error("unlabelled item allowed")
	}
	if ok, _ := e.r.lookup("gDemoRaum"); ok {
		t.Error("group allowed with empty voice item list")
	}
}

func TestItemsLoadedOnceInWarm(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Eins.")}, {reply: text("Zwei.")}}}
	e := newEnv(t, b, house(), nil)
	e.r.Warm(context.Background())
	e.r.Handle(context.Background(), wav, Meta{})
	e.log.Reset()
	e.r.Handle(context.Background(), wav, Meta{})
	if e.house.listCalls != 1 {
		t.Errorf("Items called %d times, want 1", e.house.listCalls)
	}
}

func TestItemsLoadedLazilyAfterFailedWarm(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Geht nicht.")},
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Licht ist an.")},
	}}
	h := house()
	h.itemsErr = openhab.ErrUnreachable
	e := newEnv(t, b, h, nil)
	e.r.Warm(context.Background())
	e.r.Handle(context.Background(), wav, Meta{})
	if got := h.sent(); len(got) != 0 {
		t.Fatalf("sent without item list: %v", got)
	}
	if rec := e.record(t); rec.Outcome != "openhab_down" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	h.mu.Lock()
	h.itemsErr = nil
	h.mu.Unlock()
	e.log.Reset()
	e.r.Handle(context.Background(), wav, Meta{})
	if got := h.sent(); len(got) != 1 {
		t.Fatalf("sends after recovery = %v", got)
	}
}

func TestOpenHABDownBeatsOkAnswer(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Ich erreiche openHAB nicht.")},
	}}
	h := house()
	h.sendErr = openhab.ErrUnreachable
	e := newEnv(t, b, h, nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if e.onlyPlay(t) != answerMark {
		t.Error("model answer not played")
	}
	if rec := e.record(t); rec.Outcome != "openhab_down" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestQuestionAfterActionIsOk(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Das Licht ist an. Soll ich auch den Flur einschalten?")},
	}}
	e := newEnv(t, b, house(), nil)
	if !e.r.Handle(context.Background(), wav, Meta{}) {
		t.Error("followUp false")
	}
	if rec := e.record(t); rec.Outcome != "ok" {
		t.Errorf("outcome %q, want ok (a command was sent)", rec.Outcome)
	}
}

func TestEmptyAnswerIsError(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: gemini.ErrEmpty}}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if e.onlyPlay(t) != phraseMark["error"] {
		t.Error("error phrase not played")
	}
	if rec := e.record(t); rec.Outcome != "error" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestUnavailableIsOffline(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: fmt.Errorf("%w: refused", gemini.ErrUnavailable)}}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if e.onlyPlay(t) != phraseMark["offline"] {
		t.Error("offline phrase not played")
	}
}

func TestCancelledTurnIsSilent(t *testing.T) {
	b := &fakeBrain{steps: []step{{block: true}}}
	e := newEnv(t, b, house(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	e.r.Handle(ctx, wav, Meta{})
	if p := e.voice.played(); len(p) != 0 {
		t.Errorf("played %v after cancel", p)
	}
	if rec := e.record(t); rec.Outcome != "interrupted" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestMissingPhraseFallsBackToSpeak(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: gemini.ErrUnavailable}}}
	e := newEnv(t, b, house(), nil)
	os.Remove(phrasePath(e.cache, "offline"))
	e.r.Handle(context.Background(), wav, Meta{})
	if e.onlyPlay(t) != answerMark {
		t.Error("spoken fallback not played")
	}
	if len(b.spoken) != 1 || b.spoken[0] != phrases["offline"] {
		t.Errorf("spoken = %v", b.spoken)
	}
	// The fallback refills the cache.
	if _, _, err := loadPhrase(e.cache, "offline"); err != nil {
		t.Errorf("phrase not cached: %v", err)
	}
}

func TestMissingPhraseAndSpeakFailsPlaysNothing(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: gemini.ErrQuota}}, speakErr: gemini.ErrQuota}
	e := newEnv(t, b, house(), nil)
	os.Remove(phrasePath(e.cache, "quota"))
	e.r.Handle(context.Background(), wav, Meta{})
	if p := e.voice.played(); len(p) != 0 {
		t.Errorf("played %v", p)
	}
	if rec := e.record(t); rec.Outcome != "quota" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestWarmCreatesMissingPhrases(t *testing.T) {
	b := &fakeBrain{}
	dir := filepath.Join(t.TempDir(), "a", "phrases")
	r := NewRunner(b, house(), nil, &fakeVoice{}, nil, nil, dir)
	r.phraseGap = 0
	r.Warm(context.Background())
	for k := range phrases {
		pcm, rate, err := loadPhrase(dir, k)
		if err != nil || rate != 24000 || len(pcm) != 1 || pcm[0] != answerMark {
			t.Errorf("%s: %v %d %v", k, pcm, rate, err)
		}
	}
	if len(b.spoken) != len(phrases) {
		t.Errorf("spoke %d phrases", len(b.spoken))
	}
	// A second Warm finds everything cached.
	r.Warm(context.Background())
	if len(b.spoken) != len(phrases) {
		t.Errorf("Warm re-synthesised cached phrases")
	}
}

func TestWarmStopsOnQuota(t *testing.T) {
	b := &fakeBrain{speakErr: gemini.ErrQuota}
	r := NewRunner(b, house(), nil, &fakeVoice{}, nil, nil, t.TempDir())
	r.phraseGap = 0
	r.Warm(context.Background())
	if len(b.spoken) != 1 {
		t.Errorf("Speak called %d times after quota", len(b.spoken))
	}
}

func TestRecordIsOneJSONLinePerTurn(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Eins.")}, {reply: text("Zwei.")}}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	e.r.Handle(context.Background(), wav, Meta{})
	lines := strings.Split(strings.TrimSpace(e.log.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"At", "WakeScore", "Heard", "Calls", "Answer", "Outcome", "ListenMs", "ThinkMs", "SpeakMs"} {
			if _, ok := m[k]; !ok {
				t.Errorf("record lacks %s: %s", k, l)
			}
		}
	}
}

func TestSpeakTimeoutIsOffline(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("Hallo.")}}, speakErr: context.DeadlineExceeded}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
	if e.onlyPlay(t) != phraseMark["offline"] {
		t.Error("offline phrase not played")
	}
}

// slowSendHouse's Send honours its context but would otherwise only finish
// long after the turn deadline.
type slowSendHouse struct {
	*fakeHouse
	ctxs      chan context.Context
	aborted   chan struct{}
	completed atomic.Bool
}

func (h *slowSendHouse) Send(ctx context.Context, name, command string) error {
	h.ctxs <- ctx
	select {
	case <-ctx.Done():
		close(h.aborted)
		return ctx.Err()
	case <-time.After(2 * time.Second):
		h.completed.Store(true)
		return h.fakeHouse.Send(context.Background(), name, command)
	}
}

func TestSendAbortedAtDeadline(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Das Licht ist an.")},
	}}
	h := &slowSendHouse{fakeHouse: house(), ctxs: make(chan context.Context, 1), aborted: make(chan struct{})}
	e := newEnv(t, b, house(), nil)
	e.r.house = h
	e.r.Handle(context.Background(), wav, Meta{})
	var sendCtx context.Context
	select {
	case sendCtx = <-h.ctxs:
	default:
		t.Fatal("Send was never called")
	}
	if sendCtx.Err() == nil {
		t.Fatal("Send's context still live after Handle returned")
	}
	select {
	case <-h.aborted:
	case <-time.After(time.Second):
		t.Fatal("Send did not abort")
	}
	if h.completed.Load() || len(h.sent()) != 0 {
		t.Errorf("Send completed after the deadline: %v", h.sent())
	}
	if rec := e.record(t); rec.Outcome != "offline" {
		t.Errorf("outcome %q", rec.Outcome)
	}
}

func TestPhraseDirIsTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not enforced on Windows")
	}
	dir := filepath.Join(t.TempDir(), "phrases")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := savePhrase(dir, "error", []int16{1}, 16000); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v, want 0700", fi.Mode().Perm())
	}
}

// R28: after a quota error voice control stays off until the retry delay has
// passed: no Gemini call, the cached quota phrase. Timers keep working.
func TestQuotaTurnsVoiceOffUntilRetry(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{err: fmt.Errorf("%w: GenerateRequestsPerDay limit 10, retry in 90s: ...", gemini.ErrQuota)},
		{reply: text("Es ist zwei Uhr.")},
	}}
	e := newEnv(t, b, house(), nil)
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	e.r.now = clk.now
	e.r.Handle(context.Background(), wav, Meta{})
	clk.add(89 * time.Second)
	e.r.Handle(context.Background(), wav, Meta{})
	if n := len(b.requests()); n != 1 {
		t.Fatalf("%d Gemini requests while off, want 1", n)
	}
	if n := len(b.spokenTexts()); n != 0 {
		t.Errorf("%d syntheses while off", n)
	}
	if got := marks(e.voice.played()); !reflect.DeepEqual(got, []int16{phraseMark["quota"], phraseMark["quota"]}) {
		t.Errorf("played %v", got)
	}
	clk.add(2 * time.Second)
	e.r.Handle(context.Background(), wav, Meta{})
	if n := len(b.requests()); n != 2 {
		t.Errorf("%d Gemini requests after the delay, want 2", n)
	}
}

func TestQuotaWithoutRetryDelayWaitsTenMinutes(t *testing.T) {
	b := &fakeBrain{steps: []step{{err: gemini.ErrQuota}, {reply: text("Ja.")}}}
	e := newEnv(t, b, house(), nil)
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	e.r.now = clk.now
	e.r.Handle(context.Background(), wav, Meta{})
	clk.add(quotaWait - time.Second)
	e.r.Handle(context.Background(), wav, Meta{})
	if n := len(b.requests()); n != 1 {
		t.Fatalf("%d requests inside the window", n)
	}
	clk.add(2 * time.Second)
	e.r.Handle(context.Background(), wav, Meta{})
	if n := len(b.requests()); n != 2 {
		t.Errorf("%d requests after the window", n)
	}
	if quotaWait != 10*time.Minute {
		t.Errorf("quotaWait %v", quotaWait)
	}
}

// R29: a retry delay is capped at 24 hours.
func TestQuotaRetryCappedAt24h(t *testing.T) {
	e := newEnv(t, &fakeBrain{}, house(), nil)
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	e.r.now = clk.now
	e.r.noteQuota(fmt.Errorf("%w: retry in 400000s", gemini.ErrQuota), pathTTS)
	clk.add(24*time.Hour - time.Second)
	if !e.r.quotaOff(pathTTS) {
		t.Error("back before 24 h")
	}
	clk.add(2 * time.Second)
	if e.r.quotaOff(pathTTS) {
		t.Error("still off after 24 h")
	}
	if maxQuotaWait != 24*time.Hour {
		t.Errorf("maxQuotaWait %v", maxQuotaWait)
	}
}

// CanSwitch follows the same rule as a voice command: READ_WRITE and readable permissions, among
// the voice items; unknown when items or permissions cannot be read.
func TestCanSwitchFollowsVoiceSystem(t *testing.T) {
	ctx := context.Background()
	newR := func(h *fakeHouse, voiceItems []string) *Runner {
		return NewRunner(&fakeBrain{}, h, timer.New(stillClock{}, nil), &fakeVoice{}, nil, voiceItems, t.TempDir())
	}
	check := func(r *Runner, name string, wantOK, wantKnown bool) {
		t.Helper()
		if ok, known := r.CanSwitch(ctx, name); ok != wantOK || known != wantKnown {
			t.Errorf("CanSwitch(%s) = %v, %v; want %v, %v", name, ok, known, wantOK, wantKnown)
		}
	}
	h := house()
	h.perms = map[string]string{"Licht_Wohnzimmer": "READ_WRITE", "Dimmer_Flur": "READ_ONLY", "Garage_Tor": "NO_ACCESS"}
	r := newR(h, nil)
	check(r, "Licht_Wohnzimmer", true, true)
	check(r, "Dimmer_Flur", false, true)
	check(r, "Garage_Tor", false, true)
	check(r, "Kein_Item", false, true)

	// Permissions unreadable: unknown.
	h2 := house()
	h2.perms = map[string]string{"Licht_Wohnzimmer": "READ_WRITE"}
	h2.permsErr = errors.New("unreadable")
	check(newR(h2, nil), "Licht_Wohnzimmer", false, false)

	// Not among voice_items.
	h3 := house()
	h3.perms = map[string]string{"Licht_Wohnzimmer": "READ_WRITE", "Dimmer_Flur": "READ_WRITE"}
	r3 := newR(h3, []string{"Dimmer_Flur"})
	check(r3, "Licht_Wohnzimmer", false, true)
	check(r3, "Dimmer_Flur", true, true)

	// openHAB unreachable before any load: unknown.
	h4 := house()
	h4.itemsErr = openhab.ErrUnreachable
	check(newR(h4, nil), "Licht_Wohnzimmer", false, false)
}

// CanSend also refuses a command voice would refuse for the item's type (P4-R12).
func TestCanSendChecksCommand(t *testing.T) {
	ctx := context.Background()
	h := house()
	h.items = append(h.items,
		openhab.Item{Name: "Text_Info", Label: "Info", Type: "String", State: "x"},
		openhab.Item{Name: "Datum", Label: "Datum", Type: "DateTime"})
	h.perms = map[string]string{"Licht_Wohnzimmer": "READ_WRITE", "Text_Info": "READ_WRITE", "Datum": "READ_WRITE",
		"Garage_Tor": "READ_WRITE", "Dimmer_Flur": "READ_ONLY"}
	r := NewRunner(&fakeBrain{}, h, timer.New(stillClock{}, nil), &fakeVoice{}, nil, nil, t.TempDir())
	for _, c := range []struct {
		name, cmd       string
		wantOK, wantKnw bool
		wantCmd         string // the command as it would be sent
	}{
		{"Licht_Wohnzimmer", "ON", true, true, "ON"},
		{"Licht_Wohnzimmer", " off ", true, true, "OFF"},
		{"Dimmer_Flur", "50", false, true, ""},
		{"Licht_Wohnzimmer", "UP", false, true, ""},
		{"Text_Info", "ON", false, true, ""},
		{"Datum", "OFF", false, true, ""},
		{"Garage_Tor", "stop", true, true, "STOP"},
		{"Garage_Tor", "ON", false, true, ""},
		{"Dimmer_Flur", "ON", false, true, ""},
		{"Kein_Item", "ON", false, true, ""},
	} {
		if cmd, ok, known := r.CanSend(ctx, c.name, c.cmd); ok != c.wantOK || known != c.wantKnw || cmd != c.wantCmd {
			t.Errorf("CanSend(%s, %q) = %q, %v, %v; want %q, %v, %v", c.name, c.cmd, cmd, ok, known, c.wantCmd, c.wantOK, c.wantKnw)
		}
	}
	if got := h.sent(); len(got) != 0 {
		t.Errorf("CanSend sent %v", got)
	}
	h2 := house()
	h2.permsErr = errors.New("unreadable")
	r2 := NewRunner(&fakeBrain{}, h2, timer.New(stillClock{}, nil), &fakeVoice{}, nil, nil, t.TempDir())
	if cmd, ok, known := r2.CanSend(ctx, "Licht_Wohnzimmer", "ON"); ok || known || cmd != "" {
		t.Errorf("permissions unreadable: CanSend = %v, %v; want false, unknown", ok, known)
	}
}

// The observer gets each written record once, after the turn; a silence is not shown.
func TestObserverGetsRecord(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(heard("Wie spät ist es?"))},
		{reply: text("Es ist 14:03 Uhr.")},
	}}
	e := newEnv(t, b, house(), nil)
	var got []Record
	e.r.SetObserver(func(r Record) { got = append(got, r) })
	e.r.Handle(context.Background(), wav, Meta{Round: 7})
	if len(got) != 1 || got[0].Heard != "Wie spät ist es?" || got[0].Answer != "Es ist 14:03 Uhr." || got[0].Outcome != "ok" || got[0].Round != 7 {
		t.Fatalf("observed %+v", got)
	}
	if strings.Contains(e.log.String(), "Round") {
		t.Fatalf("round logged: %s", e.log.String())
	}
	e.r.LogSilence(Meta{})
	if len(got) != 1 {
		t.Fatalf("silence observed: %+v", got[1:])
	}
}

// An interrupted turn is not shown either.
func TestObserverSkipsInterrupted(t *testing.T) {
	b := &fakeBrain{steps: []step{{block: true}}}
	e := newEnv(t, b, house(), nil)
	called := false
	e.r.SetObserver(func(Record) { called = true })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	e.r.Handle(ctx, wav, Meta{})
	if rec := e.record(t); rec.Outcome != "interrupted" || called {
		t.Fatalf("outcome %q, observed %v", rec.Outcome, called)
	}
}

// Without a Gemini key a turn asks nobody: the answer is the not-set-up sentence, shown (there is
// no speech without Gemini), and Warm synthesises nothing.
func TestNotConfiguredAnswersSetupSentence(t *testing.T) {
	b := &fakeBrain{steps: []step{{reply: text("darf nicht kommen")}}}
	e := newEnv(t, b, house(), nil)
	e.r.SetNotConfigured()
	var seen []Record
	e.r.SetObserver(func(r Record) { seen = append(seen, r) })
	if e.r.Handle(context.Background(), wav, Meta{}) {
		t.Error("followUp")
	}
	if len(b.requests()) != 0 || len(b.spokenTexts()) != 0 {
		t.Errorf("Gemini asked: %d requests, spoken %v", len(b.requests()), b.spokenTexts())
	}
	if got := e.house.sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
	if p := e.voice.played(); len(p) != 0 {
		t.Errorf("played %v", p)
	}
	rec := e.record(t)
	if rec.Outcome != "not_configured" || rec.Answer != NotConfiguredSentence {
		t.Errorf("record %+v", rec)
	}
	if NotConfiguredSentence != "Ich bin noch nicht eingerichtet. Öffne die Einstellungsseite." {
		t.Errorf("sentence %q", NotConfiguredSentence)
	}
	if len(seen) != 1 || seen[0].Answer != NotConfiguredSentence {
		t.Errorf("observer saw %+v", seen)
	}
	e.r.Warm(context.Background())
	if len(b.spokenTexts()) != 0 {
		t.Errorf("Warm synthesised %v", b.spokenTexts())
	}
}
