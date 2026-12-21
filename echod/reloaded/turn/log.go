package turn

import (
	"encoding/json"
	"log/slog"
)

// SetObserver makes f see every record written from now on, after it is written, except a
// silence and an interrupted turn (nothing to show). f is called on the turn's goroutine without
// any of the runner's locks held; it must return quickly. nil removes it.
func (r *Runner) SetObserver(f func(Record)) {
	r.obsMu.Lock()
	r.observer = f
	r.obsMu.Unlock()
}

// writeRecord appends rec as one JSON line and then tells the observer. Records hold only what
// was heard, called and answered, never credentials.
func (r *Runner) writeRecord(rec Record) {
	r.appendRecord(rec)
	if rec.Outcome == "silence" || rec.Outcome == "interrupted" {
		return
	}
	r.obsMu.Lock()
	f := r.observer
	r.obsMu.Unlock()
	if f != nil {
		f(rec)
	}
}

func (r *Runner) appendRecord(rec Record) {
	if r.log == nil {
		return
	}
	b, err := json.Marshal(rec)
	if err != nil {
		slog.Warn("turn: cannot encode record", "err", err)
		return
	}
	b = append(b, '\n')
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if _, err := r.log.Write(b); err != nil {
		slog.Warn("turn: cannot write record", "err", err)
	}
}
