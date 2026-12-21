package turn

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

// keepExchange is how long the exchange of a turn that asked back is kept for
// its follow-up: the answer still playing, the settle, the follow-up window
// and the capture fit well within it.
const keepExchange = 2 * time.Minute

// maxExchanges bounds the earlier turns a chain of follow-ups carries.
const maxExchanges = 3

// exchange is what a follow-up continues: the turns that asked back, oldest
// first, each with what was heard and what was answered. The follow-up turn
// gets it, so an answer such as "das im Flur" has its question.
type exchange struct {
	turns []qa
	until time.Time
}

type qa struct{ heard, answer string }

// holdExchange keeps the exchange of a turn whose answer was a question, for
// the follow-up turn only. prior is the exchange that turn continued, if any:
// a chain of follow-ups keeps its last maxExchanges turns.
func (r *Runner) holdExchange(prior *exchange, heard, answer string) {
	var turns []qa
	if prior != nil {
		turns = append(turns, prior.turns...)
	}
	turns = append(turns, qa{heard, answer})
	if len(turns) > maxExchanges {
		turns = turns[len(turns)-maxExchanges:]
	}
	r.exMu.Lock()
	defer r.exMu.Unlock()
	r.ex = &exchange{turns: turns, until: r.now().Add(keepExchange)}
}

// takeExchange hands the held exchange to a follow-up turn and forgets it in
// any case: a turn that is no follow-up (a new wake word) drops it unused, and
// so does a follow-up after keepExchange.
func (r *Runner) takeExchange(followUp bool) *exchange {
	r.exMu.Lock()
	defer r.exMu.Unlock()
	ex := r.ex
	r.ex = nil
	if !followUp || ex == nil || r.now().After(ex.until) {
		return nil
	}
	return ex
}

// peekExchange is the held exchange (nil when none or expired), left held.
func (r *Runner) peekExchange() *exchange {
	r.exMu.Lock()
	defer r.exMu.Unlock()
	if r.ex == nil || r.now().After(r.ex.until) {
		return nil
	}
	return r.ex
}

// heardText is what was heard; the model is told when it is not known.
func (t qa) heardText() string {
	if h := clean(t.heard); h != "" {
		return h
	}
	return "(nicht erfasst)"
}

// contents are the exchange as earlier conversation turns of a request.
func (ex *exchange) contents() []gemini.Content {
	if ex == nil {
		return nil
	}
	var out []gemini.Content
	for _, t := range ex.turns {
		out = append(out,
			gemini.Content{Role: "user", Parts: []gemini.Part{{Text: t.heardText()}}},
			gemini.Content{Role: "model", Parts: []gemini.Part{{Text: clean(t.answer)}}})
	}
	return out
}

// block is the exchange as a part of a Live session's instruction ("" for
// none): a Live session is opened per turn and set up without earlier turns.
func (ex *exchange) block() string {
	if ex == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nVorheriger Austausch (die Frage jetzt antwortet darauf oder knüpft daran an):")
	for _, t := range ex.turns {
		fmt.Fprintf(&b, "\nGehört: „%s“\nDeine Antwort: „%s“", t.heardText(), clean(t.answer))
	}
	return b.String()
}

// logExchange notes that a follow-up turn carries the previous exchange.
func logExchange(ex *exchange, path string) {
	if ex == nil {
		return
	}
	last := ex.turns[len(ex.turns)-1]
	slog.Info("turn: follow-up carries the previous exchange", "path", path, "turns", len(ex.turns),
		"heard_chars", len([]rune(strings.TrimSpace(last.heard))), "answer_chars", len([]rune(strings.TrimSpace(last.answer))))
}
