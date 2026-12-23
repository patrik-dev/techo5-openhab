// Package announce speaks announcements that come from outside (the HTTP API, the doorbell): one at
// a time from a short queue, with a chime first, a banner on the screen, speech from a cache or
// Gemini TTS, and only a banner during the quiet time (the night schedule, SetQuiet) or while a
// voice round will not end.
package announce

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

const (
	maxQueue     = 8                // announcements waiting at most
	idleWait     = 30 * time.Second // longest wait for a voice round to end
	warmGap      = time.Minute      // at least this between two syntheses in Warm
	speakTimeout = time.Minute      // one synthesis, start to end
)

var (
	// ErrBusy is returned by Enqueue when maxQueue announcements are already waiting.
	ErrBusy = errors.New("announce: too many announcements waiting")
	// ErrEmpty is returned by Enqueue for a text with nothing but white space.
	ErrEmpty = errors.New("announce: empty text")
)

// TTS turns text into speech, handing the audio over in pieces as it arrives (gemini.Client).
type TTS interface {
	SpeakStream(ctx context.Context, text string, chunk func([]int16, int) error) error
}

// Request is one announcement. Volume 0 takes the configured volume. Banner shows the text on the
// screen as well. Doorbell marks a ring at the door: it chimes in the quiet time too if configured.
type Request struct {
	Text     string
	Volume   int /* 0 = Konfiguration */
	Banner   bool
	Doorbell bool
	// Asked: someone wants to hear it now, so the quiet time does not count.
	Asked bool
	// Done, if set, is called at the end: spoken is false when only the banner was shown.
	Done func(spoken bool)
}

// Player plays an announcement's audio. Volume is 0-10.
type Player interface {
	PlayVoice(ctx context.Context, pcm []int16, rate int, volume int) error
	Chime(ctx context.Context, volume int) error
}

// VoiceStreamer is optional for a Player: speech that is not cached yet is then played while it is
// still being made, instead of after the whole of it arrived.
type VoiceStreamer interface {
	StreamVoice(ctx context.Context, volume int) VoiceStream
}

// VoiceStream is one piece of speech played while it arrives. Each Write queues its audio right
// behind the previous one; Close ends it, and what is queued still plays before Close returns.
type VoiceStream interface {
	Write(pcm []int16, rate int)
	Close()
}

// Gate tells when no voice round is running.
type Gate interface {
	// WaitIdle returns nil once no voice round runs, or ctx's error.
	WaitIdle(ctx context.Context) error
}

// Floor is optional for a Gate: Acquire waits like WaitIdle and, in the same step, keeps new voice
// rounds from starting until release is called. The Announcer holds the floor from the chime to the
// end of the speech, so a wake word cannot start a round that would talk over the announcement.
type Floor interface {
	Acquire(ctx context.Context) (release func(), err error)
}

// Busier is optional for a Gate: Busy reports whether a voice round or an announcement runs now.
// Warm stops (the next Warm goes on) rather than synthesise while it does.
type Busier interface {
	Busy() bool
}

// Quota is the shared state of the free Gemini TTS quota (turn.Runner): the voice runner and the
// announcer must not each find out for themselves that it is used up.
type Quota interface {
	// TTSQuotaOff reports whether speech synthesis is known to be off until the quota is back.
	TTSQuotaOff() bool
	// NoteTTSQuota records a quota error from a synthesis, turning synthesis off until the reset.
	NoteTTSQuota(err error)
}

// Announcer queues announcements and plays them one at a time (Run).
type Announcer struct {
	cfg   config.Announce
	tts   TTS
	cache *Cache
	p     Player
	gate  Gate
	show  func(display.Scene) func()
	clock func() time.Time
	quiet func(time.Time) bool // nil: no quiet time
	queue chan Request
	quota Quota // nil: no shared quota state

	idleWait, warmGap time.Duration // the constants, shortened in tests
	done              func(Request) // test hook: called after each announcement
}

// New returns an Announcer. tts, cache, gate and show may be nil (no synthesis, no cache, no
// waiting, no banner). It has no quiet time until SetQuiet; cfg's quiet_from/quiet_to are not used
// (the night schedule took them over).
func New(cfg config.Announce, tts TTS, cache *Cache, p Player, gate Gate, show func(display.Scene) func(), clock func() time.Time) *Announcer {
	if clock == nil {
		clock = time.Now
	}
	return &Announcer{
		cfg: cfg, tts: tts, cache: cache, p: p, gate: gate, show: show, clock: clock,
		queue: make(chan Request, maxQueue), idleWait: idleWait, warmGap: warmGap,
	}
}

// SetQuota shares the TTS quota state with q. While it says synthesis is off, a text that is not
// cached is not sent to Gemini (chime and banner only) and Warm does nothing; a quota error seen
// here is passed to q. Call before Run.
func (a *Announcer) SetQuota(q Quota) { a.quota = q }

// SetQuiet makes quiet the quiet time: while it reports true, announcements show only their banner
// (a doorbell with RingInQuiet also chimes). It is the night schedule's Active, asked anew for every
// announcement. Call before Run.
func (a *Announcer) SetQuiet(quiet func(time.Time) bool) { a.quiet = quiet }

func (a *Announcer) quotaOff() bool { return a.quota != nil && a.quota.TTSQuotaOff() }

// noteQuota passes a quota error of a synthesis on to the shared state.
func (a *Announcer) noteQuota(err error) {
	if a.quota != nil && errors.Is(err, gemini.ErrQuota) {
		a.quota.NoteTTSQuota(err)
	}
}

// Enqueue adds an announcement to the queue. The text is trimmed and its white space folded; an
// empty text is ErrEmpty, a volume outside 0-10 an error, a full queue ErrBusy. Safe for
// concurrent use.
func (a *Announcer) Enqueue(r Request) error {
	r.Text = normalize(r.Text)
	if r.Text == "" {
		return ErrEmpty
	}
	if r.Volume < 0 || r.Volume > 10 {
		return fmt.Errorf("announce: volume must be 0-10, got %d", r.Volume)
	}
	select {
	case a.queue <- r:
		return nil
	default:
		return ErrBusy
	}
}

// Run plays queued announcements, one at a time, until ctx ends; then it returns nil. A failing
// announcement is logged and the next one goes on.
func (a *Announcer) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-a.queue:
			spoken := a.play(ctx, r)
			if r.Done != nil {
				r.Done(spoken)
			}
			if a.done != nil {
				a.done(r)
			}
		}
	}
}

// play runs one announcement: banner (if asked for) at once; in the quiet time banner only, except a
// doorbell with RingInQuiet, which chimes; otherwise, once no voice round runs (at most idleWait,
// else banner only), the speech is fetched (cache) or made (TTS), and only when it is there the
// floor is taken for chime and playback (P2-R8). Whenever the text is not spoken, the banner is
// shown, asked for or not, so the announcement is not lost.
func (a *Announcer) play(ctx context.Context, r Request) (spoken bool) {
	shown := false
	banner := func() {
		if shown || a.show == nil {
			return
		}
		shown = true
		a.show(display.NewBanner(r.Text, a.clock().Add(a.cfg.BannerSeconds.Duration)))
	}
	if r.Banner {
		banner()
	}
	quiet := !r.Asked && a.quiet != nil && a.quiet(a.clock())
	ring := r.Doorbell && a.cfg.RingInQuiet
	if quiet && !ring {
		slog.Info("announce: quiet time (night), banner only", "chars", len(r.Text))
		banner()
		return false
	}
	if !quiet && !a.canSpeak(r.Text) {
		banner() // nothing to say (quota, no synthesis): the text shows now, not after the wait
	}
	if !a.waitIdle(ctx) {
		if ctx.Err() == nil {
			slog.Warn("announce: voice round still running, banner only", "waited", a.idleWait)
		}
		banner()
		return false
	}
	vol := r.Volume
	if vol == 0 {
		vol = a.cfg.Volume
	}
	sp := &speech{a: a, ctx: ctx, vol: vol}
	defer sp.release()
	if quiet {
		slog.Info("announce: doorbell in the quiet time (night), chime only")
		_ = sp.start()
		banner()
		return false
	}
	if err := a.speak(sp, r.Text); err != nil {
		if !errors.Is(err, errNoFloor) && sp.held == nil {
			_ = sp.start() // no speech: the chime still tells someone to look at the screen
		}
		slog.Warn("announce: no speech", "reason", reason(err), "err", err)
		banner()
		return false
	}
	return ctx.Err() == nil
}

// canSpeak reports whether text can be spoken: it is cached, or synthesis is there and not off for
// the quota.
func (a *Announcer) canSpeak(text string) bool {
	if a.cache != nil && a.cache.has(text) {
		return true
	}
	return a.tts != nil && !a.quotaOff()
}

// waitIdle waits until no voice round runs, at most idleWait, without holding anything; false if it
// did not end in time.
func (a *Announcer) waitIdle(ctx context.Context) bool {
	if a.gate == nil {
		return ctx.Err() == nil
	}
	wctx, cancel := context.WithTimeout(ctx, a.idleWait)
	defer cancel()
	return a.gate.WaitIdle(wctx) == nil
}

// errNoFloor: a voice round (or the speaker) did not become free within idleWait.
var errNoFloor = errors.New("announce: voice round still running")

// speech is one announcement's turn at the speaker: start takes the floor (with a Floor gate;
// otherwise it waits for idle once more) and plays the chime; release gives the floor back.
type speech struct {
	a    *Announcer
	ctx  context.Context
	vol  int
	held func() // set once started
}

func (s *speech) start() error {
	if s.held != nil {
		return nil
	}
	a := s.a
	rel := func() {}
	if a.gate != nil {
		wctx, cancel := context.WithTimeout(s.ctx, a.idleWait)
		defer cancel()
		if f, ok := a.gate.(Floor); ok {
			r, err := f.Acquire(wctx)
			if err != nil {
				return errNoFloor
			}
			rel = r
		} else if a.gate.WaitIdle(wctx) != nil {
			return errNoFloor
		}
	}
	s.held = rel
	if err := a.p.Chime(s.ctx, s.vol); err != nil {
		slog.Warn("announce: chime failed", "err", err)
	}
	return nil
}

func (s *speech) release() {
	if s.held != nil {
		s.held()
	}
}

// reason names why speech failed, for the log.
func reason(err error) string {
	switch {
	case errors.Is(err, gemini.ErrQuota):
		return "quota"
	case errors.Is(err, gemini.ErrUnavailable):
		return "unavailable"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, errNoTTS):
		return "no tts"
	case errors.Is(err, errNoFloor):
		return "voice round"
	}
	return "error"
}

var errNoTTS = errors.New("announce: no speech synthesis configured")

// speak plays text from the cache, or else synthesises it; sp.start (floor and chime) runs only
// once the speech is there: a cache hit, the first streamed piece, or the whole synthesis. With a
// VoiceStreamer the speech plays while it arrives; otherwise once all of it is there. Only a
// synthesis that completed is cached, before it is played: a playback that fails does not lose it.
func (a *Announcer) speak(sp *speech, text string) error {
	ctx, vol := sp.ctx, sp.vol
	if a.cache != nil {
		if pcm, rate, ok := a.cache.Get(text); ok {
			if err := sp.start(); err != nil {
				return err
			}
			return a.p.PlayVoice(ctx, pcm, rate, vol)
		}
	}
	if a.tts == nil {
		return errNoTTS
	}
	if a.quotaOff() {
		return fmt.Errorf("announce: speech quota used up until its reset: %w", gemini.ErrQuota)
	}
	streamer, _ := a.p.(VoiceStreamer)
	var stream VoiceStream
	pcm, rate, err := a.synthesize(ctx, text, func(p []int16, r int) error {
		if streamer == nil {
			return nil
		}
		if stream == nil {
			if err := sp.start(); err != nil {
				return err
			}
			stream = streamer.StreamVoice(ctx, vol)
		}
		stream.Write(p, r)
		return nil
	})
	if stream != nil {
		stream.Close()
	}
	if err != nil {
		a.noteQuota(err)
		return err
	}
	if a.cache != nil {
		if perr := a.cache.Put(text, pcm, rate); perr != nil {
			slog.Warn("announce: cannot cache speech", "err", perr)
		}
	}
	if stream != nil {
		return nil
	}
	if err := sp.start(); err != nil {
		return err
	}
	return a.p.PlayVoice(ctx, pcm, rate, vol)
}

// Warm synthesises the configured Phrases that are not cached yet, at most one per warmGap so the
// free quota is spared. It stops early when the quota is used up, Gemini is unreachable or ctx
// ends; the next Warm goes on.
func (a *Announcer) Warm(ctx context.Context) {
	if a.cache == nil || a.tts == nil || a.quotaOff() {
		return
	}
	seen := map[string]bool{}
	made := 0
	for _, ph := range a.cfg.Phrases {
		text := normalize(ph)
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		if a.cache.has(text) {
			continue
		}
		if made > 0 && !sleep(ctx, a.warmGap) {
			return
		}
		if a.quotaOff() {
			return
		}
		if b, ok := a.gate.(Busier); ok && b.Busy() {
			slog.Info("announce: warm paused, voice round or announcement running")
			return
		}
		made++
		if err := a.synth(ctx, text); err != nil {
			slog.Warn("announce: cannot make phrase", "reason", reason(err), "err", err)
			if errors.Is(err, gemini.ErrQuota) || errors.Is(err, gemini.ErrUnavailable) || ctx.Err() != nil {
				return
			}
			continue
		}
		slog.Info("announce: phrase cached", "chars", len(text))
	}
}

// synth makes the speech of text and caches it, without playing it.
func (a *Announcer) synth(ctx context.Context, text string) error {
	pcm, rate, err := a.synthesize(ctx, text, nil)
	if err != nil {
		a.noteQuota(err)
		return err
	}
	return a.cache.Put(text, pcm, rate)
}

// synthesize collects the whole speech of text, handing each piece to each (if not nil) as it
// arrives; an error from each stops the synthesis. No audio at all is gemini.ErrEmpty.
func (a *Announcer) synthesize(ctx context.Context, text string, each func([]int16, int) error) ([]int16, int, error) {
	sctx, cancel := context.WithTimeout(ctx, speakTimeout)
	defer cancel()
	var pcm []int16
	rate := 0
	err := a.tts.SpeakStream(sctx, text, func(p []int16, r int) error {
		if rate != 0 && r != rate {
			return fmt.Errorf("announce: sample rate changed from %d to %d", rate, r)
		}
		rate = r
		pcm = append(pcm, p...)
		if each != nil {
			return each(p, r)
		}
		return nil
	})
	if err == nil && len(pcm) == 0 {
		err = gemini.ErrEmpty
	}
	return pcm, rate, err
}

// sleep waits d and reports false if ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
