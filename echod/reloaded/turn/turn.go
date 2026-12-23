// Package turn runs one voice turn: the recorded question goes to Gemini with
// a small set of tools, the tool calls are checked and executed here, and the
// answer is spoken. Safety rules (allow-list, command/type check, deadline)
// are enforced in code and never left to the model.
package turn

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

const (
	defaultTimeout = 10 * time.Second // Voice.Timeout: budget for thinking
	maxRounds      = 4                // model <-> tool round trips per turn

	// prebuffer is how much of a streamed answer is held before it starts
	// to play, so a chunk that comes a little late does not cut a gap into
	// the speech. The TTS delivers it within a few tens of milliseconds.
	prebuffer = 150 * time.Millisecond

	// defaultPhraseGap is Warm's pause between two phrase syntheses. The
	// free tier allows the TTS model 3 requests a minute; at two a minute
	// Warm leaves room for a turn that is spoken meanwhile.
	defaultPhraseGap = 30 * time.Second
)

// Brain is the language model (gemini.Client). SpeakStream hands the speech
// to chunk as it is made and stops when chunk returns an error; Speak returns
// it whole.
type Brain interface {
	Generate(ctx context.Context, r gemini.Request) (gemini.Reply, error)
	Speak(ctx context.Context, text string) ([]int16, int, error)
	SpeakStream(ctx context.Context, text string, chunk func(pcm []int16, rate int) error) error
}

// House is the smart home (openhab.Client). Every method must abort when its
// ctx is done; in particular Send must not deliver a command after that, as
// the runner gives up on a call at the turn deadline and reports it to the
// model as not (or not surely) switched. VoicePermissions and
// ImplicitPermission read openHAB's voiceSystem item permissions, which
// decide what may be read or switched by voice.
type House interface {
	Items(ctx context.Context) ([]openhab.Item, error)
	Send(ctx context.Context, name, command string) error
	Item(ctx context.Context, name string) (openhab.Item, error)
	VoicePermissions(ctx context.Context) (map[string]string, error)
	ImplicitPermission(ctx context.Context) (string, error)
}

// Voice plays mono 16-bit PCM. Stream starts a reply that arrives in pieces.
type Voice interface {
	Play(pcm []int16, rate int)
	Stream() VoiceStream
}

// VoiceStream is one reply played while it is still being made. Each Write
// queues its audio right behind the previous one, so consecutive writes play
// in order and without a gap as long as they come in time. Close ends the
// reply; what is queued still plays.
type VoiceStream interface {
	Write(pcm []int16, rate int)
	Close()
}

// Record is one JSON line in turns.jsonl. ThinkMs runs from the end of speech
// (the end of the capture) to the end of thinking (over Live: the first audio
// or call of the answer, so it includes setting the session up and sending
// the question). SpeakMs is the time from the end of thinking to the first
// audio of the answer handed to the speaker (or, when nothing was played, to
// the failure), so ThinkMs+SpeakMs is end of speech to answer start. Outcome
// "interrupted" is a turn the device gave up (a new wake word, a barge-in).
type Record struct {
	At                         time.Time
	WakeScore                  float64
	Heard                      string
	Calls                      []string
	Answer                     string
	Outcome                    string // "ok" | "asked_back" | "quota" | "offline" | "openhab_down" | "silence" | "interrupted" | "dismissed" | "not_configured" | "error"
	ListenMs, ThinkMs, SpeakMs int
	// Round is Meta.Round, for the observer only (not logged).
	Round uint64 `json:"-"`
}

// Meta is measured by the device and copied into the Record. FollowUp is a
// turn heard in the follow-up window without wake word: it gets the previous
// exchange. Round is the device's number of the voice round the turn belongs to; it is handed to
// the observer in the Record, so a turn that ends after a newer round began can be told apart.
type Meta struct {
	WakeScore float64
	ListenMs  int
	FollowUp  bool
	Round     uint64
}

// Runner handles voice turns. Handle is meant to be called for one turn at a
// time; Warm may run concurrently with it.
type Runner struct {
	brain      Brain
	live       Live // nil: voice mode "tts"
	house      House
	timers     *timer.Timers
	music      Music    // nil: no music tools
	weather    Weather  // nil: the weather tool says no location is set
	calendar   Calendar // nil: calendar_search is not offered
	notices    Notices  // nil: none
	voice      Voice
	voiceItems []string
	cache      string
	timeout    time.Duration
	phraseGap  time.Duration
	now        func() time.Time
	// unset: no Gemini key (SetNotConfigured); every turn answers NotConfiguredSentence.
	unset bool

	logMu sync.Mutex
	log   io.Writer

	obsMu    sync.Mutex
	observer func(Record) // SetObserver; called without obsMu held

	quotaMu    sync.Mutex
	quotaUntil [2]time.Time // per quotaPath: the path is off until then (quota exhausted)

	loading        chan struct{}      // one-slot semaphore: one item load at a time
	implicitWarned bool               // guarded by loading
	implicitRead   bool               // guarded by loading: implicitLast was read
	implicitLast   openhab.Permission // guarded by loading: implicitItemPermission last read

	act activity // turns being handled (Busy, WaitIdle)

	exMu sync.Mutex
	ex   *exchange // the last turn asked back: kept for its follow-up (see takeExchange)

	itemsMu    sync.Mutex
	allowed    map[string]openhab.Item       // readable items; nil until the item list was loaded
	writable   map[string]bool               // allowed items that may be switched
	lines      string                        // prompt lines for the allowed items
	perms      map[string]openhab.Permission // last permissions read from openHAB
	permsOK    bool                          // the last load could read the permissions
	permsRetry time.Time                     // a turn reads unreadable permissions again from then
}

// NewRunner returns a runner. The items allowed are those with a label that
// are not a Group and whose openHAB voice permission is not NO_ACCESS; a
// non-empty voiceItems narrows them further. cache is the directory of the cached phrases.
func NewRunner(b Brain, h House, t *timer.Timers, v Voice, log io.Writer, voiceItems []string, cache string) *Runner {
	return &Runner{
		brain: b, house: h, timers: t, voice: v, log: log,
		voiceItems: append([]string(nil), voiceItems...),
		cache:      cache,
		timeout:    defaultTimeout,
		phraseGap:  defaultPhraseGap,
		now:        time.Now,
		loading:    make(chan struct{}, 1),
	}
}

// turnState collects what happened during one turn.
type turnState struct {
	heard       string
	calls       []string
	acted       bool // a command was sent, a timer started/cancelled or music changed
	openhabDown bool // openHAB was unreachable or refused us
	followUp    bool // the turn answers a question of the device
	dismissals  int  // calls that need no answer: end_conversation, or music_stop that worked or had nothing to stop
}

// dismissed reports that the user only wanted the conversation or the music to end: it does, without
// an answer.
func (st *turnState) dismissed() bool { return st.dismissals > 0 && st.dismissals == len(st.calls) }

// failure kinds of a turn; "" means an answer is ready.
const (
	failQuota     = "quota"
	failOffline   = "offline"
	failError     = "error"
	failCancelled = "cancelled" // caller gave up (e.g. barge-in): stay silent
)

// Handle runs one turn for the recorded question wav and reports whether the
// answer was a question, so the device should listen again without wake word.
func (r *Runner) Handle(ctx context.Context, wav []byte, m Meta) (followUp bool) {
	return r.HandlePrepared(ctx, wav, m, nil)
}

// HandlePrepared is Handle with the Live session p prepared at the wake word
// (nil: one is opened now in live mode). It takes p over in any case.
func (r *Runner) HandlePrepared(ctx context.Context, wav []byte, m Meta, p *Pending) (followUp bool) {
	r.act.begin()
	defer r.act.end()
	rec := Record{At: r.now(), WakeScore: m.WakeScore, ListenMs: m.ListenMs, Round: m.Round}
	if r.unset {
		// No Gemini: nobody to ask and no voice to speak with. The sentence goes to the screen
		// (the observer shows the answer); nothing is played.
		p.Close()
		rec.Outcome = "not_configured"
		rec.Answer = i18n.T(NotConfiguredSentence)
		r.writeRecord(rec)
		return false
	}
	st := turnState{followUp: m.FollowUp}
	prior := r.takeExchange(m.FollowUp)

	liveOn := r.live != nil && !r.quotaOff(pathLive)
	if !liveOn && r.quotaOff(pathTTS) {
		// Until a quota is back no Gemini call is made: only the phrase.
		p.Close()
		rec.Outcome = failQuota
		rec.Answer = r.playPhrase(ctx, failQuota)
		r.writeRecord(rec)
		return false
	}

	start := time.Now()
	tctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	var answer, fail string
	spoken := false // the answer was played by the live session
	if liveOn {
		res, used := r.liveTurn(ctx, tctx, wav, p, &st, start, prior)
		if used {
			spoken = true
			answer, fail = res.answer, res.fail
			rec.ThinkMs, rec.SpeakMs = res.thinkMs, res.speakMs
			if res.heard != "" {
				st.heard = res.heard
			}
		} else {
			slog.Warn("turn: live session unusable, answering over generateContent", "left_ms", remaining(tctx).Milliseconds())
		}
	} else {
		p.Close()
	}
	switch {
	case !spoken && r.quotaOff(pathTTS):
		// Live could not answer and the fallback is out of quota.
		fail = failQuota
	case !spoken:
		answer, fail = r.think(ctx, tctx, wav, &st, prior)
		rec.ThinkMs = int(time.Since(start).Milliseconds())
		if fail == "" && !st.dismissed() {
			sctx, scancel := context.WithTimeout(ctx, r.timeout)
			t0 := time.Now()
			first, err := r.speakAnswer(ctx, sctx, answer, t0)
			scancel()
			rec.SpeakMs = int(time.Since(t0).Milliseconds())
			if first >= 0 {
				rec.SpeakMs = int(first.Milliseconds())
			}
			if err != nil {
				slog.Warn("turn: speak answer failed", "err", err)
				fail = r.failure(ctx, err, pathTTS)
			}
		}
	}
	if fail == "" && !st.dismissed() {
		rec.Answer = answer
		followUp = strings.HasSuffix(strings.TrimSpace(answer), "?")
	}
	if followUp {
		r.holdExchange(prior, st.heard, answer)
	}

	switch {
	case fail == failCancelled:
		rec.Outcome = "interrupted"
	case fail == "":
		switch {
		case st.openhabDown:
			rec.Outcome = "openhab_down"
		case st.dismissed():
			rec.Outcome = "dismissed"
		case followUp && !st.acted:
			rec.Outcome = "asked_back"
		default:
			rec.Outcome = "ok"
		}
	default:
		rec.Outcome = fail
		if fail == failError && st.openhabDown {
			rec.Outcome = "openhab_down"
		}
		rec.Answer = r.playPhrase(tctx, rec.Outcome)
	}
	rec.Heard = st.heard
	rec.Calls = st.calls
	r.writeRecord(rec)
	return followUp
}

// remaining is the time left until ctx's deadline (0 when done).
func remaining(ctx context.Context) time.Duration {
	d, ok := ctx.Deadline()
	if !ok {
		return time.Hour
	}
	return max(time.Until(d), 0)
}

type speech struct {
	pcm  []int16
	rate int
}

// speak synthesises text, giving up when ctx is done.
func (r *Runner) speak(ctx context.Context, text string) (speech, error) {
	return await(ctx, func(c context.Context) (speech, error) {
		p, rate, err := r.brain.Speak(c, text)
		if err == nil && (len(p) == 0 || rate <= 0) {
			err = errors.New("turn: speech synthesis returned no audio")
		}
		return speech{p, rate}, err
	})
}

// errStreamOver refuses chunks that come after the turn stopped listening.
var errStreamOver = errors.New("turn: speech stream already over")

// errCallPanic is await's error when the call it runs panicked (logged by safego).
var errCallPanic = errors.New("turn: call panicked")

// speakAnswer speaks text while it is synthesised (see answerPlayer). ctx
// is the caller's (a barge-in cancels it and stops further chunks), sctx
// bounds the synthesis. first is the time from t0 to the first audio handed
// to the speaker, -1 if none was.
func (r *Runner) speakAnswer(ctx, sctx context.Context, text string, t0 time.Time) (first time.Duration, err error) {
	p := r.newPlayer(ctx, t0)
	_, err = await(sctx, func(c context.Context) (struct{}, error) {
		return struct{}{}, r.brain.SpeakStream(c, text, p.chunk)
	})
	return p.finish(err)
}

// answerPlayer plays an answer that arrives in chunks: the first chunks are
// held until prebuffer of audio is there (or the answer ends), after that
// every chunk goes to the speaker as it arrives. Once ctx is done (a
// barge-in) no further chunk is played.
type answerPlayer struct {
	r   *Runner
	ctx context.Context
	t0  time.Time

	mu       sync.Mutex
	over     bool
	stream   VoiceStream
	held     []int16
	heldRate int
	first    time.Duration
}

func (r *Runner) newPlayer(ctx context.Context, t0 time.Time) *answerPlayer {
	return &answerPlayer{r: r, ctx: ctx, t0: t0, first: -1}
}

func (p *answerPlayer) write(pcm []int16, rate int) {
	if p.stream == nil {
		p.stream = p.r.voice.Stream()
		p.first = time.Since(p.t0)
	}
	p.stream.Write(pcm, rate)
}

func (p *answerPlayer) flush() {
	if len(p.held) > 0 {
		p.write(p.held, p.heldRate)
		p.held, p.heldRate = nil, 0
	}
}

// chunk takes one piece of the answer.
func (p *answerPlayer) chunk(pcm []int16, rate int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.over:
		return errStreamOver
	case p.ctx.Err() != nil:
		return p.ctx.Err()
	case rate <= 0:
		return errors.New("turn: speech chunk without a sample rate")
	case len(pcm) == 0:
		return nil
	}
	if p.stream != nil {
		p.write(pcm, rate)
		return nil
	}
	if p.heldRate != 0 && rate != p.heldRate {
		p.flush()
		p.write(pcm, rate)
		return nil
	}
	p.held, p.heldRate = append(p.held, pcm...), rate
	if time.Duration(len(p.held))*time.Second >= prebuffer*time.Duration(rate) {
		p.flush()
	}
	return nil
}

// finish ends the answer. err is how the answer's source ended: on nil the
// held rest plays, otherwise it is dropped. first is the time from t0 to the
// first audio handed to the speaker, -1 if none was.
func (p *answerPlayer) finish(err error) (first time.Duration, _ error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	if err == nil && p.ctx.Err() != nil {
		err = p.ctx.Err() // barge-in after the last chunk: the held rest stays unplayed
	}
	if err == nil {
		p.flush()
		if p.stream == nil {
			err = errors.New("turn: speech synthesis returned no audio")
		}
	}
	if p.stream != nil {
		p.stream.Close()
	}
	return p.first, err
}

// think runs the model <-> tool rounds and returns the answer text or a failure.
// prior is the exchange a follow-up continues (nil: none); it goes first, as
// the earlier turns of the conversation.
func (r *Runner) think(ctx, tctx context.Context, wav []byte, st *turnState, prior *exchange) (string, string) {
	if err := r.ensureItemsWithin(tctx, r.timeout/2); err != nil {
		slog.Warn("turn: item list unavailable", "err", err)
	}
	logExchange(prior, "tts")
	cal := r.calendarOn() // once: the prompt line and the tools agree
	req := gemini.Request{
		System:   r.systemFor(r.now(), cal),
		Tools:    r.toolsFor(false, cal),
		Contents: append(prior.contents(), gemini.Content{Role: "user", Parts: []gemini.Part{{Audio: wav}}}),
	}
	for round := 1; ; round++ {
		if tctx.Err() != nil {
			return "", classify(ctx, tctx.Err())
		}
		reply, err := await(tctx, func(c context.Context) (gemini.Reply, error) { return r.brain.Generate(c, req) })
		if err != nil {
			slog.Warn("turn: generate failed", "round", round, "err", err)
			return "", r.failure(ctx, err, pathTTS)
		}
		if len(reply.Calls) == 0 {
			if strings.TrimSpace(reply.Text) == "" {
				return "", failError
			}
			return reply.Text, ""
		}
		if round == maxRounds {
			// Calls we could no longer report back on are not executed.
			slog.Warn("turn: still calling tools after max rounds", "rounds", maxRounds)
			return "", failError
		}
		req.Contents = append(req.Contents, reply.Raw)
		parts := make([]gemini.Part, 0, len(reply.Calls))
		for _, c := range reply.Calls {
			parts = append(parts, gemini.Part{Result: &gemini.Result{ID: c.ID, Name: c.Name, Response: r.exec(tctx, c, st)}})
		}
		if st.dismissed() {
			return "", ""
		}
		req.Contents = append(req.Contents, gemini.Content{Role: "user", Parts: parts})
	}
}

// quotaWait is how long a path stays off after a quota error that does not
// say when to retry; maxQuotaWait caps a delay it does name.
const (
	quotaWait    = 10 * time.Minute
	maxQuotaWait = 24 * time.Hour
)

// quotaPath is a way of answering with its own quota: Live sessions, or the
// tts fallback (generateContent plus text to speech, also used for phrases).
type quotaPath int

const (
	pathTTS quotaPath = iota
	pathLive
)

var pathNames = [...]string{pathTTS: "tts", pathLive: "live"}

// retryIn reads the retry delay the gemini packages put into a quota error
// ("retry in 61080s"; Google sends seconds, maybe with a fraction).
var retryIn = regexp.MustCompile(`retry in ([0-9]+(\.[0-9]+)?s)`)

// failure classifies err like classify and, for a quota error, turns the
// path it came from off until the quota is back.
func (r *Runner) failure(ctx context.Context, err error, p quotaPath) string {
	f := classify(ctx, err)
	if f == failQuota {
		r.noteQuota(err, p)
	}
	return f
}

// noteQuota turns path p off for the retry delay err names (at most
// maxQuotaWait), or quotaWait when it names none.
func (r *Runner) noteQuota(err error, p quotaPath) {
	wait := quotaWait
	if m := retryIn.FindStringSubmatch(err.Error()); m != nil {
		if d, perr := time.ParseDuration(m[1]); perr == nil && d > 0 {
			wait = min(d, maxQuotaWait)
		}
	}
	until := r.now().Add(wait)
	r.quotaMu.Lock()
	defer r.quotaMu.Unlock()
	if !until.After(r.quotaUntil[p]) {
		return
	}
	r.quotaUntil[p] = until
	slog.Warn("turn: gemini quota exhausted, path off", "path", pathNames[p], "until", until.Format(time.RFC3339), "err", err)
}

// quotaOff reports whether path p is off for the quota.
func (r *Runner) quotaOff(p quotaPath) bool {
	r.quotaMu.Lock()
	defer r.quotaMu.Unlock()
	return r.now().Before(r.quotaUntil[p])
}

// TTSQuotaOff reports whether speech synthesis is off for the quota (announce.Quota).
func (r *Runner) TTSQuotaOff() bool { return r.quotaOff(pathTTS) }

// NoteTTSQuota turns speech synthesis off for the retry delay err names (announce.Quota).
func (r *Runner) NoteTTSQuota(err error) { r.noteQuota(err, pathTTS) }

// classify maps an error of a model call to a failure kind. ctx is the
// caller's context (not the turn deadline).
func classify(ctx context.Context, err error) string {
	switch {
	case ctx.Err() != nil:
		return failCancelled
	case errors.Is(err, gemini.ErrQuota):
		return failQuota
	case errors.Is(err, gemini.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return failOffline
	default:
		return failError
	}
}

// await runs f and returns its result, or ctx's error as soon as ctx is done
// even if f ignores its context. A result that is ready in time wins. f gets
// its own child context, cancelled when await returns, so a dependency that
// honours its context stops (and sends nothing) once await has given up.
func await[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	type res struct {
		v   T
		err error
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan res, 1)
	safego.Go("turn call", func() {
		r := res{err: errCallPanic} // if f panics: await answers instead of waiting for ctx
		defer func() { ch <- r }()
		r.v, r.err = f(cctx)
	})
	select {
	case x := <-ch:
		return x.v, x.err
	case <-ctx.Done():
		select {
		case x := <-ch:
			return x.v, x.err
		default:
		}
		var zero T
		return zero, ctx.Err()
	}
}

// SetTimeout sets the budget for thinking and, separately, for speaking the
// answer (Voice.Timeout). A non-positive d keeps the current value. Call it
// before the first turn.
func (r *Runner) SetTimeout(d time.Duration) {
	if d > 0 {
		r.timeout = d
	}
}

// LogSilence records a turn that was dropped because nothing was said after
// the wake word. Nothing is played and the model is not asked.
func (r *Runner) LogSilence(m Meta) {
	r.writeRecord(Record{At: r.now(), WakeScore: m.WakeScore, ListenMs: m.ListenMs, Outcome: "silence"})
}

// NotConfiguredSentence is every turn's answer while the Show has no Gemini key.
const NotConfiguredSentence = "Ich bin noch nicht eingerichtet. Öffne die Einstellungsseite."

// SetNotConfigured makes every turn answer NotConfiguredSentence without asking Gemini (the Show has
// no key yet); Warm then synthesises no phrases. Call it before the first turn.
func (r *Runner) SetNotConfigured() { r.unset = true }

// Warm (re)loads the item list and creates missing cached phrases while the
// speech quota lasts. Each call reloads the list from openHAB, so calling it
// periodically picks up changed items; a failed reload keeps the old list.
// openHAB not set up is no warning (nothing was asked); without a Gemini key
// no phrase is made.
func (r *Runner) Warm(ctx context.Context) {
	if err := r.loadItems(ctx, true); err != nil && !errors.Is(err, openhab.ErrNotConfigured) {
		slog.Warn("turn: warm: item list unavailable", "err", err)
	}
	if r.unset {
		return
	}
	r.warmPhrases(ctx)
}

// ItemCount is the number of items the model may use, 0 before the list
// was loaded.
func (r *Runner) ItemCount() int {
	r.itemsMu.Lock()
	defer r.itemsMu.Unlock()
	return len(r.allowed)
}

// ensureItemsWithin loads the item list if needed, using at most d of ctx.
func (r *Runner) ensureItemsWithin(ctx context.Context, d time.Duration) error {
	if !r.needsLoad() {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return r.ensureItems(c)
}

func (r *Runner) itemsLoaded() bool {
	r.itemsMu.Lock()
	defer r.itemsMu.Unlock()
	return r.allowed != nil
}

// needsLoad reports whether a turn should load the item list: it was never
// loaded, or the voice permissions were unreadable and permsRetry has passed.
func (r *Runner) needsLoad() bool {
	r.itemsMu.Lock()
	defer r.itemsMu.Unlock()
	return r.allowed == nil || (!r.permsOK && !r.now().Before(r.permsRetry))
}

// ensureItems loads the item list once; after a failure the next call retries
// (unreadable permissions: after permsRetry).
func (r *Runner) ensureItems(ctx context.Context) error { return r.loadItems(ctx, false) }

// loadItems loads the item list and the voice permissions if needLoad says
// so or force is set. If the list cannot be loaded the previous one (if any)
// stays in use; if only the permissions cannot be read, the new list is used
// with nothing writable (see readPermissions).
func (r *Runner) loadItems(ctx context.Context, force bool) error {
	if !force && !r.needsLoad() {
		return nil
	}
	select {
	case r.loading <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-r.loading }()
	if !force && !r.needsLoad() {
		return nil
	}
	items, err := await(ctx, r.house.Items)
	if err != nil {
		return err
	}
	perms, ok := r.readPermissions(ctx, items)
	allowed, writable, lines, missing := buildItems(items, r.voiceItems, perms)
	if len(missing) > 0 {
		slog.Warn("turn: voice items not found in openHAB", "items", missing)
	}
	logPermissionCounts(items, perms, len(allowed), ok)
	r.itemsMu.Lock()
	r.allowed, r.writable, r.lines, r.permsOK = allowed, writable, lines, ok
	if ok {
		r.perms = perms
	} else {
		r.permsRetry = r.now().Add(permsRetry)
	}
	r.itemsMu.Unlock()
	return nil
}

// canWrite reports whether the allowed item name may be switched, and
// whether the voice permissions could be read at the last load.
func (r *Runner) canWrite(name string) (ok, permsOK bool) {
	r.itemsMu.Lock()
	defer r.itemsMu.Unlock()
	return r.writable[name], r.permsOK
}

// CanSwitch reports whether the control panel may switch the item name, by the same rule as a
// voice command: it loads the item list if needed (ensureItems); ok is true only for an item among
// the voice items whose voice permission is READ_WRITE. known is false when that cannot be said
// now: the item list cannot be loaded or the voice permissions could not be read.
func (r *Runner) CanSwitch(ctx context.Context, name string) (ok, known bool) {
	if err := r.ensureItems(ctx); err != nil {
		return false, false
	}
	w, permsOK := r.canWrite(name)
	if !permsOK {
		return false, false
	}
	return w, true
}

// CanSend reports whether the control panel may send cmd to the item name: everything a voice
// command must pass (CanSwitch, and the command fits the item's type, checkCommand). When ok, norm
// is the command as it is to be sent (checkCommand's, e.g. trimmed and upper case); known is false
// as for CanSwitch.
func (r *Runner) CanSend(ctx context.Context, name, cmd string) (norm string, ok, known bool) {
	if ok, known = r.CanSwitch(ctx, name); !ok || !known {
		return "", ok, known
	}
	allowed, it := r.lookup(name)
	if !allowed {
		return "", false, true
	}
	c, _ := checkCommand(it.Type, cmd)
	return c, c != "", true
}

// lookup reports whether name is an allowed item and returns it. The second
// result is false as well when the item list is not loaded.
func (r *Runner) lookup(name string) (bool, openhab.Item) {
	r.itemsMu.Lock()
	defer r.itemsMu.Unlock()
	it, ok := r.allowed[name]
	return ok, it
}
