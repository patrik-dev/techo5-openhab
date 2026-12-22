package turn

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
)

// askBack is a tts turn that asks back, then one that answers.
func askBackBrain() *fakeBrain {
	return &fakeBrain{steps: []step{
		{reply: calls(heard("Mach das Licht an"))},
		{reply: text("Welches Licht meinst du?")},
		{reply: calls(heard("Das im Flur"))},
		{reply: text("Das Flurlicht ist aus.")},
	}}
}

// texts are the text parts of a content.
func texts(c gemini.Content) string {
	var b strings.Builder
	for _, p := range c.Parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func TestFollowUpCarriesPreviousExchangeTTS(t *testing.T) {
	b := askBackBrain()
	e := newEnv(t, b, house(), nil)
	if !e.r.Handle(context.Background(), wav, Meta{}) {
		t.Fatal("no follow-up after a question")
	}
	e.r.Handle(context.Background(), wav, Meta{FollowUp: true})
	reqs := b.requests()
	if len(reqs) != 4 {
		t.Fatalf("%d requests", len(reqs))
	}
	c := reqs[2].Contents
	if len(c) != 3 || c[0].Role != "user" || texts(c[0]) != "Mach das Licht an" ||
		c[1].Role != "model" || texts(c[1]) != "Welches Licht meinst du?" ||
		c[2].Role != "user" || c[2].Parts[0].Audio == nil {
		t.Errorf("follow-up contents %+v", c)
	}
	// The first turn had no earlier turns.
	if c := reqs[0].Contents; len(c) != 1 || c[0].Parts[0].Audio == nil {
		t.Errorf("first turn contents %+v", c)
	}
}

func TestTurnWithoutFollowUpHasNoPreviousExchange(t *testing.T) {
	b := askBackBrain()
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	e.r.Handle(context.Background(), wav, Meta{}) // a new wake word, no follow-up
	if c := b.requests()[2].Contents; len(c) != 1 {
		t.Errorf("a turn after a new wake word got %d contents, want the question only", len(c))
	}
}

func TestFollowUpExchangeExpiresAndIsUsedOnce(t *testing.T) {
	b := askBackBrain()
	b.steps = append(b.steps, step{reply: text("Gut.")})
	e := newEnv(t, b, house(), nil)
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	e.r.now = clk.now
	e.r.Handle(context.Background(), wav, Meta{})
	clk.add(keepExchange + time.Second)
	e.r.Handle(context.Background(), wav, Meta{FollowUp: true})
	if c := b.requests()[2].Contents; len(c) != 1 {
		t.Errorf("expired exchange used: %d contents", len(c))
	}
	// The second turn did not ask back: nothing is held for a further follow-up.
	e.r.Handle(context.Background(), wav, Meta{FollowUp: true})
	if c := b.requests()[4].Contents; len(c) != 1 {
		t.Errorf("exchange used twice: %d contents", len(c))
	}
}

func TestFollowUpChainKeepsEarlierTurns(t *testing.T) {
	b := &fakeBrain{steps: []step{
		{reply: calls(heard("Mach das Licht an"))},
		{reply: text("Welches Licht meinst du?")},
		{reply: calls(heard("Im Flur"))},
		{reply: text("Oben oder unten?")},
		{reply: text("Gut.")},
	}}
	e := newEnv(t, b, house(), nil)
	e.r.Handle(context.Background(), wav, Meta{})
	e.r.Handle(context.Background(), wav, Meta{FollowUp: true})
	e.r.Handle(context.Background(), wav, Meta{FollowUp: true})
	c := b.requests()[4].Contents
	if len(c) != 5 || texts(c[0]) != "Mach das Licht an" || texts(c[3]) != "Oben oder unten?" {
		t.Errorf("third turn contents %+v", c)
	}
}

// recvSetup is the next session's instruction, failing after a second.
func recvSetup(t *testing.T, setups <-chan string) string {
	t.Helper()
	select {
	case s := <-setups:
		return s
	case <-time.After(time.Second):
		t.Fatal("no further session set up")
		return ""
	}
}

// liveSetups is a Live script that hands over each session's instruction and
// answers with the next of replies (heard as what the transcription says).
func liveSetups(setups chan<- string, replies ...[2]string) livetest.Script {
	var n atomic.Int32
	return func(c *livetest.Conn) {
		ok := c.Ready()
		sys := c.Setup["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
		setups <- sys
		if !ok || !c.AwaitQuestion() {
			return
		}
		r := replies[min(int(n.Add(1))-1, len(replies)-1)]
		c.Hear(r[0])
		answer(c, r[1])
	}
}

func TestFollowUpCarriesPreviousExchangeLive(t *testing.T) {
	setups := make(chan string, 8)
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, liveSetups(setups,
		[2]string{"Mach das Licht an.", "Welches Licht meinst du?"},
		[2]string{"Das im Flur.", "Das Flurlicht ist aus."}))
	if !e.r.HandlePrepared(context.Background(), question, Meta{}, e.r.Prepare(context.Background())) {
		t.Fatal("no follow-up after a question")
	}
	first := recvSetup(t, setups)
	p := e.r.PrepareFollowUp(context.Background())
	e.r.HandlePrepared(context.Background(), question, Meta{FollowUp: true}, p)
	second := recvSetup(t, setups)
	if strings.Contains(first, "Vorheriger Austausch") {
		t.Errorf("first session carries an exchange: %q", first)
	}
	if !strings.Contains(second, "Vorheriger Austausch") || !strings.Contains(second, "Gehört: „Mach das Licht an.“") ||
		!strings.Contains(second, "Deine Antwort: „Welches Licht meinst du?“") || !strings.HasPrefix(second, liveRules) {
		t.Errorf("follow-up session instruction %q", second)
	}
	if srv.Sessions() != 2 {
		t.Errorf("%d sessions, want the prepared follow-up session used", srv.Sessions())
	}
	// A turn after a new wake word does not carry it.
	e.r.Handle(context.Background(), question, Meta{})
	if third := recvSetup(t, setups); strings.Contains(third, "Vorheriger Austausch") {
		t.Errorf("turn after a new wake word carries an exchange: %q", third)
	}
}

// A follow-up whose session was prepared without the exchange (or for an
// older one) is opened again with it.
func TestLiveFollowUpReopensWithoutExchange(t *testing.T) {
	setups := make(chan string, 8)
	e, srv := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, liveSetups(setups,
		[2]string{"Mach das Licht an.", "Welches Licht meinst du?"},
		[2]string{"Das im Flur.", "Gut."}))
	e.r.Handle(context.Background(), question, Meta{})
	recvSetup(t, setups)
	e.r.HandlePrepared(context.Background(), question, Meta{FollowUp: true}, e.r.Prepare(context.Background()))
	// The dropped session and the reopened one are served at the same time: either may report first.
	const heard = "Gehört: „Mach das Licht an.“"
	one, two := recvSetup(t, setups), recvSetup(t, setups)
	if strings.Contains(one, heard) == strings.Contains(two, heard) {
		t.Errorf("want one of the two sessions to carry the exchange, got %q and %q", one, two)
	}
	if srv.Sessions() != 3 {
		t.Errorf("%d sessions", srv.Sessions())
	}
}
