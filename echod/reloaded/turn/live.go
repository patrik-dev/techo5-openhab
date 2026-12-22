package turn

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// liveOpenWithin is how long a turn waits, from the end of the question, for
// its Live session to be set up before it answers over generateContent.
const liveOpenWithin = 3 * time.Second

const (
	// callGrace is how long the results of a batch of calls are held for a
	// further call of the same batch when the model sends no yield.
	callGrace = 30 * time.Millisecond
	// maxLiveCalls bounds the calls executed in one turn, however they are
	// batched.
	maxLiveCalls = 8
)

// Live opens Gemini Live sessions (live.Client).
type Live interface {
	Open(ctx context.Context, system string, tools []gemini.Tool) (*live.Session, error)
}

// SetLive makes the runner answer over Live sessions (voice mode "live"); nil
// keeps generateContent plus text to speech. Call it before the first turn.
func (r *Runner) SetLive(l Live) { r.live = l }

// Pending is a Live session being opened ahead of the question, so its setup
// overlaps the capture. All fields below mu are guarded by it; done is closed
// under mu once sess, err and system are set.
type Pending struct {
	cancel context.CancelFunc

	mu      sync.Mutex
	done    chan struct{}
	sess    *live.Session
	err     error
	base    string // the instruction the session was set up with, without the clock (liveBase)
	dropped bool
	taken   bool
}

var (
	errOpenSlow  = errors.New("turn: live session not set up in time")
	errNoSession = errors.New("turn: no live session (voice control off)")
	errOpenPanic = errors.New("turn: opening the live session panicked")
)

// Prepare starts opening the Live session of the next turn, with the system
// instruction and tools of now. It returns nil in voice mode "tts" and while
// Live is off for the quota. Pass the result to HandlePrepared, or
// Close it when no question follows.
func (r *Runner) Prepare(ctx context.Context) *Pending { return r.prepare(ctx, nil) }

// PrepareFollowUp is Prepare for a follow-up turn (Meta.FollowUp): its
// session is set up with the exchange it continues.
func (r *Runner) PrepareFollowUp(ctx context.Context) *Pending {
	return r.prepare(ctx, r.peekExchange())
}

func (r *Runner) prepare(ctx context.Context, ex *exchange) *Pending {
	if r.live == nil || r.quotaOff(pathLive) {
		return nil
	}
	pctx, cancel := context.WithCancel(ctx)
	p := &Pending{cancel: cancel, done: make(chan struct{})}
	safego.Go("live open", func() {
		var sess *live.Session
		err, base := errOpenPanic, "" // if opening panics: the turn learns it, not waits
		defer func() {
			p.mu.Lock()
			p.sess, p.err, p.base = sess, err, base
			drop := p.dropped
			close(p.done)
			p.mu.Unlock()
			if drop && sess != nil {
				sess.Close()
			}
		}()
		if err := r.ensureItemsWithin(pctx, r.timeout/2); err != nil {
			slog.Warn("turn: item list unavailable", "err", err)
		}
		cal := r.calendarOn() // once: the prompt line and the tools agree
		base = r.liveBaseFor(ex, cal)
		sess, err = r.live.Open(pctx, base+clockLine(r.now()), r.toolsFor(true, cal))
	})
	return p
}

// Close drops a prepared session that will not be used. It does not wait for
// the session to be set up; one that is set up later is closed then.
func (p *Pending) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.taken || p.dropped {
		p.mu.Unlock()
		return
	}
	p.dropped = true
	var sess *live.Session
	select {
	case <-p.done:
		sess = p.sess // set up already: nobody else will close it
	default: // still opening: the opener sees dropped and closes it
	}
	p.mu.Unlock()
	p.cancel()
	if sess != nil {
		sess.Close()
	}
}

// take waits up to within (and while ctx lasts) for the session and hands it
// over with the instruction it was set up with (without the clock); on
// failure p is closed.
func (p *Pending) take(ctx context.Context, within time.Duration) (*live.Session, string, error) {
	if p == nil {
		return nil, "", errNoSession
	}
	t := time.NewTimer(within)
	defer t.Stop()
	select {
	case <-p.done:
	case <-ctx.Done():
		p.Close()
		return nil, "", ctx.Err()
	case <-t.C:
		p.Close()
		return nil, "", errOpenSlow
	}
	p.mu.Lock()
	if p.dropped {
		p.mu.Unlock()
		return nil, "", errOpenSlow
	}
	p.taken = true
	sess, base, err := p.sess, p.base, p.err
	p.mu.Unlock()
	p.cancel() // the open is over; the session does not depend on its context
	return sess, base, err
}

// ask sends the question over a session (a test replaces it).
var ask = func(s *live.Session, pcm []int16) error { return s.Ask(pcm) }

// liveResult is what a turn over a Live session came to.
type liveResult struct {
	answer, heard, fail string
	thinkMs, speakMs    int
}

// liveTurn answers the question over the Live session p (opened now when p is
// nil); prior is the exchange a follow-up continues (nil: none), which the
// session must have been set up with. used is false when the session could
// not be used and nothing was done
// or played yet: the caller then answers over generateContent within tctx.
//
// The same safety core as over generateContent: the same tools (but heard)
// and rules (but the heard line), every call goes through exec with the turn deadline tctx (the
// allow-list, the command check and the deadline check before Send), at most
// maxRounds-1 batches and maxLiveCalls calls are executed, and no call is
// executed once tctx is over. A batch ends when its results are sent: on the
// model's yield, or callGrace after its last call when there is no yield.
func (r *Runner) liveTurn(ctx, tctx context.Context, wav []byte, p *Pending, st *turnState, start time.Time, prior *exchange) (res liveResult, used bool) {
	pcm, err := live.PCM(wav)
	if err != nil {
		slog.Warn("turn: question is no 16 kHz WAV for live", "err", err)
		p.Close()
		return res, false
	}
	if p == nil {
		p = r.prepare(ctx, prior)
	}
	within := func() time.Duration { return max(liveOpenWithin-time.Since(start), 0) }
	sess, base, err := p.take(tctx, within())
	if err == nil && base != r.liveBase(prior) {
		// Set up with another item list (or exchange) than this turn has: the
		// instruction is fixed at setup, so the session is opened again. The
		// clock alone does not count: it lags by at most the question.
		slog.Info("turn: live session set up with an older prompt, opening again")
		sess.Close()
		sess, _, err = r.prepare(ctx, prior).take(tctx, within())
	}
	openMs := time.Since(start).Milliseconds()
	if err != nil {
		slog.Warn("turn: live session not set up", "err", err, "wait_ms", openMs)
		if ctx.Err() != nil {
			return liveResult{fail: failCancelled}, true
		}
		if errors.Is(err, gemini.ErrQuota) {
			r.noteQuota(err, pathLive) // Live off; the fallback may still answer
		}
		return res, false
	}
	defer sess.Close()
	logExchange(prior, "live")
	// Bounded by the turn deadline: a stalled upload gives up in time for the
	// offline phrase (the deferred Close then ends the write).
	// ask is read here: the upload may outlive the turn, and must not read the variable later.
	send := ask
	if _, err := await(tctx, func(context.Context) (struct{}, error) { return struct{}{}, send(sess, pcm) }); err != nil {
		slog.Warn("turn: live question not sent", "err", err)
		if ctx.Err() != nil {
			return liveResult{fail: failCancelled}, true
		}
		if errors.Is(err, gemini.ErrQuota) {
			r.noteQuota(err, pathLive) // Live off; the fallback may still answer
		}
		return res, false
	}
	sent := time.Now()

	type result struct {
		id, name string
		out      map[string]any
	}
	var (
		answer   strings.Builder
		heard    string
		player   *answerPlayer
		thinkEnd time.Time
		round    int  // batches of calls; a batch ends when its results are sent
		inRound  bool // calls of the current batch are held
		executed int  // calls executed this turn
		held     []result
		flushT   = time.NewTimer(time.Hour)
		flushC   <-chan time.Time
		sctx     context.Context
		stopSpk  = func() {}
	)
	flushT.Stop()
	defer flushT.Stop()
	defer func() { stopSpk() }()

	// flush sends the held results and ends the batch.
	flush := func() error {
		flushT.Stop()
		flushC = nil
		inRound = false
		for _, h := range held {
			if err := sess.Result(h.id, h.name, h.out); err != nil {
				held = nil
				return err
			}
		}
		held = nil
		return nil
	}

	end := func(fail string) (liveResult, bool) {
		var perr error
		if fail != "" {
			perr = errors.New(fail)
		}
		first := time.Duration(-1)
		if player != nil {
			first, perr = player.finish(perr)
		}
		if fail == "" && perr != nil {
			fail = classify(ctx, perr)
		}
		if thinkEnd.IsZero() {
			thinkEnd = time.Now()
		}
		res := liveResult{fail: fail, heard: heard, answer: strings.TrimSpace(answer.String())}
		res.thinkMs = int(thinkEnd.Sub(start).Milliseconds()) // from the end of speech, like the tts path
		res.speakMs = int(time.Since(thinkEnd).Milliseconds())
		if first >= 0 {
			res.speakMs = int(first.Milliseconds())
		}
		attrs := []any{"open_wait_ms", openMs, "send_ms", sent.Sub(start).Milliseconds() - openMs,
			"think_ms", res.thinkMs, "speak_ms", res.speakMs, "rounds", round, "calls", executed, "fail", fail}
		if first >= 0 {
			attrs = append(attrs, "end_of_speech_to_audio_ms", thinkEnd.Add(first).Sub(start).Milliseconds())
		}
		slog.Info("turn: live", attrs...)
		return res, true
	}
	sendHeld := func() (liveResult, bool, bool) {
		if len(held) == 0 {
			inRound = false
			return liveResult{}, false, false
		}
		if st.dismissed() { // nothing more to say; the whole batch is known by now
			res, used := end("")
			return res, used, true
		}
		if err := flush(); err != nil {
			slog.Warn("turn: live tool result not sent", "err", err)
			res, used := end(r.failure(ctx, err, pathLive))
			return res, used, true
		}
		return liveResult{}, false, false
	}

	events := sess.Events()
	for {
		var thinkOver, speakOver <-chan struct{}
		if player == nil {
			thinkOver = tctx.Done()
		} else {
			speakOver = sctx.Done()
		}
		var e live.Event
		select {
		case <-ctx.Done():
			return end(failCancelled)
		case <-thinkOver:
			return end(classify(ctx, tctx.Err()))
		case <-speakOver:
			// sctx is a child of ctx: a barge-in ends it as well, and when
			// both are over by the time the select runs, it may pick this
			// case. classify tells the barge-in from the spoken answer's
			// time running out.
			return end(classify(ctx, sctx.Err()))
		case <-flushC:
			// No yield came: the batch is over once no further call follows.
			if res, used, stop := sendHeld(); stop {
				return res, used
			}
			continue
		case ev, ok := <-events:
			if !ok {
				ev = live.Event{Kind: live.Failed, Err: errors.New("live: session ended")}
			}
			e = ev
		}
		switch e.Kind {
		case live.Heard:
			heard = strings.TrimSpace(e.Text)
		case live.Saying:
			answer.WriteString(e.Text)
		case live.Audio:
			if thinkEnd.IsZero() {
				thinkEnd = time.Now()
			}
			if player == nil {
				player = r.newPlayer(ctx, thinkEnd)
				c, cancel := context.WithTimeout(ctx, r.timeout) // bounds the spoken answer
				sctx, stopSpk = c, cancel
			}
			if err := player.chunk(e.PCM, e.Rate); err != nil {
				return end(classify(ctx, err))
			}
		case live.Call:
			if thinkEnd.IsZero() {
				thinkEnd = time.Now()
			}
			if !inRound {
				round++
				inRound = true
			}
			if tctx.Err() != nil {
				slog.Warn("turn: live call after the deadline not executed", "name", e.Call.Name)
				return end(classify(ctx, tctx.Err()))
			}
			if round >= maxRounds || executed >= maxLiveCalls {
				// Calls we could no longer report back on are not executed.
				slog.Warn("turn: still calling tools after the limit", "rounds", round, "calls", executed)
				return end(failError)
			}
			var out map[string]any
			if e.Call.Name == "heard" {
				out = errResult("Unbekanntes Werkzeug %q.", e.Call.Name) // not offered over Live
			} else {
				out = r.exec(tctx, e.Call, st)
				executed++
			}
			if ctx.Err() != nil {
				return end(failCancelled)
			}
			held = append(held, result{e.Call.ID, e.Call.Name, out})
			flushT.Reset(callGrace)
			flushC = flushT.C
		case live.Yield:
			if res, used, stop := sendHeld(); stop {
				return res, used
			}
		case live.Done, live.Interrupt:
			if player == nil {
				slog.Warn("turn: live answer without audio", "kind", e.Kind)
				return end(failError)
			}
			return end("")
		case live.Failed:
			slog.Warn("turn: live session failed", "err", e.Err)
			if ctx.Err() != nil {
				return end(failCancelled)
			}
			if errors.Is(e.Err, gemini.ErrQuota) {
				r.noteQuota(e.Err, pathLive) // Live off; the fallback may still answer
			}
			if player == nil && len(st.calls) == 0 && !st.acted && tctx.Err() == nil {
				// Nothing switched, nothing said: the classic path may still answer.
				return res, false
			}
			return end(classify(ctx, e.Err))
		}
	}
}
