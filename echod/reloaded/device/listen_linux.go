//go:build linux

package device

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"syscall"
	"time"

	tconfig "github.com/patrik-dev/techo5-openhab/echod/internal/config"
	"github.com/patrik-dev/techo5-openhab/echod/internal/feature/detect"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/mic"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/speaker"
	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/audio"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/wake"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

const (
	preRoll     = 300 * time.Millisecond // audio before the wake word end that goes with the question
	minSpeechMs = 300                    // less than this after the wake word is silence
	ringFor     = 60 * time.Second       // a timer rings at most this long
	statsEvery  = 5 * time.Minute        // mic/wake health line in the log
	injectPoll  = time.Second
	// chimeSlack is how long the wake chime's sound floor outlasts the chime: the speaker's queue.
	chimeSlack = 300 * time.Millisecond
)

// injectPath is the dev hook: a 16 kHz mono WAV placed here is handled as if
// it had been said right after the wake word. /run is tmpfs and root-only.
const (
	injectDir  = "/run/techo-reloaded"
	injectPath = injectDir + "/inject.wav"
)

// modelDirs are searched in order for the wake model: the image's models,
// then the ones TECHO5 downloaded.
var modelDirs = []string{"/usr/share/techo5/models", layout.ModelDir}

// wakeWord is a loaded wake word detector that reports each crossing of the
// cutoff once, not once per frame the score stays above it.
type wakeWord struct {
	det    *detect.Detector
	id     string
	cutoff float64
	over   bool
	// amazon is Amazon's own engine, which listens beside det; nil: not chosen.
	amazon *amazonWake
}

// loadWake loads our own model; the choice amazonModel is ownModel with Amazon's engine beside it.
func loadWake(w config.Wake) (*wakeWord, error) {
	if w.Model == amazonModel {
		w.Model = ownModel
	}
	for _, dir := range modelDirs {
		models, err := wake.Installed(dir)
		if err != nil {
			slog.Warn("wake: cannot list models", "dir", dir, "err", err)
			continue
		}
		m, ok := wake.Find(models, w.Model)
		if !ok {
			continue
		}
		cutoff := w.Cutoff
		if cutoff <= 0 {
			cutoff = tconfig.DefaultThreshold
		}
		det, err := detect.NewDetector(m, cutoff)
		if err != nil {
			return nil, fmt.Errorf("wake model %s: %w", m.ID, err)
		}
		slog.Info("wake model loaded", "model", m.ID, "phrase", m.Phrase, "path", m.Path, "cutoff", cutoff,
			"front_end", detect.FrontEnd(m))
		return &wakeWord{det: det, id: m.ID, cutoff: cutoff}, nil
	}
	return nil, fmt.Errorf("wake model %q not found in %v", w.Model, modelDirs)
}

// feed runs one frame and reports whether a detection starts on it.
func (w *wakeWord) feed(frame []int16) (hit bool, score float64) {
	hit, score = w.feedOwn(frame)
	if w.amazon != nil {
		amazon, _ := w.amazon.feed(frame)
		hit = w.amazon.merge(hit, amazon)
	}
	return hit, score
}

// by says who heard the last wake, for the log.
func (w *wakeWord) by() string {
	if w.amazon == nil {
		return "own"
	}
	return w.amazon.by
}

func (w *wakeWord) feedOwn(frame []int16) (hit bool, score float64) {
	h := w.det.ProcessAudio(frame)
	score = w.det.SlidingAverage()
	if score < w.cutoff {
		w.over = false
	}
	if !h || w.over {
		return false, score
	}
	w.over = true
	return true, score
}

// speakerVoice plays replies on the device speaker (turn.Voice).
type speakerVoice struct{ p *speaker.Player }

func (v speakerVoice) Play(pcm []int16, rate int) {
	if rate <= 0 || len(pcm) == 0 {
		return
	}
	slog.Info("speaker: playing", "ms", len(pcm)*1000/rate, "rate", rate)
	v.p.PlayVoiceAt(pcm, rate)
}

func (v speakerVoice) Stream() turn.VoiceStream { return &speakerStream{p: v.p, start: time.Now()} }

// speakerStream plays a reply chunk by chunk. Every chunk is appended to the
// player's queue, so chunks play in order and back to back. Unlike
// PlayVoiceAt, which starts a fresh rate converter for every call, the stream
// keeps one converter for its whole length, so the joins between chunks are
// one continuous signal.
type speakerStream struct {
	p      *speaker.Player
	conv   *audio.Converter
	rate   int // rate conv converts from
	chunks int
	ms     int
	start  time.Time
}

func (s *speakerStream) Write(pcm []int16, rate int) {
	if rate <= 0 || len(pcm) == 0 {
		return
	}
	if s.chunks == 0 {
		slog.Info("speaker: reply starts", "rate", rate)
	}
	s.chunks++
	s.ms += len(pcm) * 1000 / rate
	switch rate {
	case speaker.VoiceRate:
		s.p.PlayVoice(pcm) // the player's voice resampler keeps its state between calls
	case speaker.Rate:
		s.p.Play(speaker.FullRateVoice(pcm, make([]int16, 0, len(pcm)*speaker.Channels)))
	default:
		if s.conv == nil || s.rate != rate {
			s.flush()
			s.conv, s.rate = audio.NewConverter(rate, speaker.Rate, 1), rate
			if s.conv == nil {
				slog.Warn("speech dropped, no way to its rate", "rate", rate)
				return
			}
		}
		s.convert(pcm)
	}
}

func (s *speakerStream) convert(pcm []int16) {
	// In int64: len*Rate passes a 32-bit int after about a second of speech.
	out := s.conv.Run(pcm, make([]int16, 0, int(int64(len(pcm))*speaker.Rate/int64(s.rate))+1))
	s.p.Play(speaker.FullRateVoice(out, make([]int16, 0, len(out)*speaker.Channels)))
}

// flush pushes the converter's last samples (its delay) out with silence.
func (s *speakerStream) flush() {
	if s.conv == nil {
		return
	}
	s.convert(make([]int16, s.conv.Delay()*s.rate/speaker.Rate+2))
	s.conv = nil
}

func (s *speakerStream) Close() {
	s.flush()
	slog.Info("speaker: reply queued", "chunks", s.chunks, "ms", s.ms, "took_ms", time.Since(s.start).Milliseconds())
}

// decision is a wake word waiting to learn whether this device answers it.
type decision struct {
	score float64
	c     <-chan nearest.Decision
}

type turnResult struct {
	id       int
	followUp bool
}

// assistant is the listening loop: wake word, capture, turn, follow-up, timer ring.
// Everything but the turn itself and the ringer runs on the loop goroutine.
type assistant struct {
	voice  config.Voice
	runner *turn.Runner
	sp     *speaker.Player
	busy   func() bool // the voice lane still plays (music does not count)
	src    *mic.Source
	wake   *wakeWord
	floor  *floor     // shared with the announcer
	scene  *voiceView // the voice scene on the screen
	// soundFloor keeps the voice lane audible at music volume 0 until released (P3-R14), for the
	// timer ring and the wake chime.
	soundFloor func() (release func())
	// wakeAllowed is the night schedule's WakeAllowed; nil: always.
	wakeAllowed func(time.Time) bool
	gate        wakeGate // the wake word model rests at night without Wake (P5-R27)

	// group is the other devices that hear the wake word too; nil: none. decide is the contest with them
	// about the last one: until it ends nothing is heard, but what is said is kept in pre.
	group *nearest.Group
	// spoke is when this device last spoke, for the others (nearest.Options.Speaking).
	spoke lastSpoke
	// readNotice reads the house's message out if there is one; nil: none is followed.
	readNotice func() bool
	decide     *decision

	pre     [][]int16 // last preRoll of frames
	boosted []int16   // the frame at the capture's level (boost), reused

	capture   *Capture
	capEnd    *turnEnd      // the capture's end detector, for the log
	pending   *turn.Pending // Live session opened for the capture (nil in voice mode "tts")
	injectQ   [][]int16     // injected frames still to feed, one per mic frame
	capScore  float64
	capFollow bool // follow-up capture: no wake word, dropped quietly if nothing is said
	capStart  time.Time

	turnID     int
	turnBusy   bool
	turnCancel context.CancelFunc
	turnDone   chan turnResult

	followPending bool

	injectStuck bool   // the inject file could not be removed: ignored until it is gone
	settle      settle // the voice lane's quiet before the follow-up window opens

	// ringReq asks the loop to ring for a finished timer; ringer rings (its stopReq carries the
	// ring scene's "Stopp" to the loop).
	ringReq chan timer.Timer
	ringer  *ringer
	// pressReq hands a tap of the action button to the loop.
	pressReq chan struct{}

	room roomMeter // the room's level while no capture runs (the room rule, room.go)
	near nearMiss  // wake score episodes that stayed below the cutoff

	// musicOn reports that music plays (not paused); nil: never. Such windows are not the room.
	musicOn func() bool

	// stats
	frames    uint64
	peak      float64
	bestScore float64
}

func newAssistant(v config.Voice, r *turn.Runner, sp *speaker.Player, src *mic.Source, w *wakeWord, f *floor, show func(display.Scene) func(), soundFloor func() func()) *assistant {
	a := &assistant{
		voice: v, runner: r, sp: sp, busy: voiceBusy(sp), src: src, wake: w, floor: f, scene: &voiceView{show: show},
		soundFloor: soundFloor,
		turnDone:   make(chan turnResult, 4),
		ringReq:    make(chan timer.Timer, 4),
		pressReq:   make(chan struct{}, 1),
	}
	a.near.cutoff = w.cutoff
	a.ringer = newRinger(show, soundFloor, a.ringSound, ringFor)
	a.ringer.onRing = a.scene.setRinging // no voice scene above the ring's "Stopp" (P4-R14)
	return a
}

// ring asks the loop to ring for the finished timer t; safe from any goroutine.
func (a *assistant) ring(t timer.Timer) {
	select {
	case a.ringReq <- t:
	default:
	}
}

func (a *assistant) run(ctx context.Context) error {
	a.gate.allowed = a.wakeAllowed
	frames, unlisten := a.src.Listen("reloaded")
	defer unlisten()
	if err := os.MkdirAll(injectDir, 0o700); err != nil {
		slog.Warn("inject dir unavailable", "err", err)
	}
	inject := time.NewTicker(injectPoll)
	defer inject.Stop()
	stats := time.NewTicker(statsEvery)
	defer stats.Stop()
	gap := newGapWatch(time.Now(), frameGapLimit)
	gapTick := time.NewTicker(time.Second)
	defer gapTick.Stop()
	defer a.stopRing("shutdown")
	defer func() {
		if a.turnCancel != nil {
			a.turnCancel()
		}
		a.dropPending()
		a.scene.set(voiceOff)
		a.floor.setVoice(false)
		a.floor.setRing(false)
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case f, ok := <-frames:
			if !ok {
				return errors.New("microphone stream ended")
			}
			gap.frame(time.Now())
			a.onFrame(ctx, f)
		case now := <-gapTick.C:
			if err := gap.check(now); err != nil {
				return err
			}
		case r := <-a.turnDone:
			a.onTurnDone(r)
		case t := <-a.ringReq:
			a.closeFollowUpForRing()
			a.startRing(ctx, t)
		case gen := <-a.ringer.stopReq:
			// A touch on "Stopp" (the ring scene, through ringer.requestStop): the ring ends as by
			// the wake word, and nothing else happens (no round, no follow-up window).
			if a.ringer.current(gen) {
				a.endRing("touch", a.floor.decideWake(true).drain)
			}
		case d := <-a.decided():
			a.onDecided(ctx, d)
		case <-a.pressReq:
			a.onPress(ctx)
		case <-a.ringer.doneC():
			a.ringer.ended()
		case <-inject.C:
			a.checkInject(ctx)
		case <-stats.C:
			a.logStats("mic running")
		}
		a.syncRound()
	}
}

// syncRound tells the floor whether a voice round runs (listening, a turn, or waiting for its
// follow-up window) and puts the matching voice scene up, or takes it down. While a timer rings the
// view keeps every voice scene down (voiceView.setRinging, P4-R14).
func (a *assistant) syncRound() {
	listening := a.capture != nil
	inRound := listening || a.turnBusy || a.followPending || a.decide != nil
	a.floor.setVoice(inRound)
	a.floor.setRing(a.ringer.ringing())
	switch {
	case a.decide != nil: // nothing to see yet: maybe another device answers
		a.scene.set(voiceOff)
	case listening:
		a.scene.set(display.VoiceListening)
	case inRound:
		a.scene.set(display.VoiceThinking)
	default:
		a.scene.set(voiceOff)
	}
}

func (a *assistant) onFrame(ctx context.Context, f []int16) {
	a.frames++
	// A timer's ring is no speech: nobody hears a wake word in it, and it may go on for a minute.
	if !a.ringer.ringing() && a.busy() {
		a.spoke.mark(time.Now())
	}
	for _, s := range f {
		a.peak = max(a.peak, math.Abs(float64(s)))
	}
	// At night without Wake the model is not run (P5-R27): no wake word, no score; the frame still
	// goes to a capture, the pre-roll and the stats below.
	var hit bool
	var score float64
	run, changed := a.gate.run(time.Now(), a.ringer.ringing())
	if changed {
		if a.gate.paused {
			a.near.in = false // an episode cut by the pause is no near miss
			slog.Info("wake: model paused for the night (night.wake off)")
		} else {
			slog.Info("wake: model running again")
		}
	}
	if run {
		hit, score = a.wake.feed(f)
		if peak, ok := a.near.score(score, hit, time.Now()); ok {
			slog.Info("wake near miss", "peak", peak, "cutoff", a.wake.cutoff)
		}
	}
	a.bestScore = max(a.bestScore, score)
	// From here on the frame is at the level the capture's rules and Gemini expect.
	a.boosted = boost(a.boosted, f, board.MicBoost)
	f = a.boosted
	if a.capture == nil {
		a.room.feed(f, a.busy() || (a.musicOn != nil && a.musicOn()))
	}
	if a.frames == 50 {
		a.logStats("mic frames flowing")
	}

	a.pre = append(a.pre, append([]int16(nil), f...))
	if a.decide != nil {
		return // onDecided goes on within nearest.Window
	}
	if n := int(preRoll / (20 * time.Millisecond)); len(a.pre) > n {
		a.pre = a.pre[len(a.pre)-n:]
	}

	if hit && (a.capture == nil || a.capFollow) {
		a.onWake(ctx, score)
		return
	}
	if hit && a.group != nil {
		// Said again while this device already listens: the others leave it to this one.
		a.group.Take(a.wake.id, nearest.RankTalking)
	}

	if a.capture != nil {
		frame, injected := f, len(a.injectQ) > 0
		if injected {
			// An injected question takes the place of the microphone, in real time.
			frame, a.injectQ = a.injectQ[0], a.injectQ[1:]
		}
		if done, injEnd := a.capture.Add(frame), injected && len(a.injectQ) == 0; done || injEnd {
			a.injectQ = nil
			a.finishCapture(ctx, injEnd)
		} else if a.capFollow && time.Since(a.capStart) >= a.voice.FollowUp.Duration && a.capture.SpeechMs() == 0 {
			slog.Info("follow-up: nothing said", captureDiag(a.capture, a.capEnd, endFollowUp)...)
			a.capture = nil
			a.dropPending()
		}
		return
	}

	if a.followPending && !a.turnBusy && !a.ringer.ringing() {
		if openFollowUpNow(a.followPending, a.turnBusy, a.ringer.ringing(), a.settle.done(time.Now(), a.busy())) {
			a.followPending = false
			a.startCapture(ctx, 0, true, nil)
			slog.Info("follow-up: listening without wake word", "window", a.voice.FollowUp.Duration.String())
		}
	}
}

func (a *assistant) logStats(msg string) {
	dbfs := -math.Inf(1)
	if a.peak > 0 {
		dbfs = 20 * math.Log10(a.peak/32768)
	}
	slog.Info(msg, "frames", a.frames, "peak_dbfs", math.Round(dbfs*10)/10, "best_wake_score", math.Round(a.bestScore*1000)/1000,
		"wake_near_misses", a.near.count)
	a.peak, a.bestScore, a.near.count = 0, 0, 0
}

// onWake handles a detected wake word: it stops a ringing timer (and does
// nothing else, at night too), is ignored at night unless the night mode
// allows it, or interrupts a running turn or reply and starts listening.
func (a *assistant) onWake(ctx context.Context, score float64) {
	allowed := a.wakeAllowed == nil || a.wakeAllowed(time.Now())
	do := a.floor.wakeAt(a.ringer.ringing(), allowed)
	if do.night {
		slog.Info("wake ignored: night", "score", math.Round(score*1000)/1000)
		return
	}
	if do.stopRing {
		slog.Info("wake word stops the timer ring", "score", score, "drain", do.drain)
		if a.group != nil {
			a.group.Take(a.wake.id, nearest.RankRinging)
		}
		a.endRing("wake word", do.drain)
		return
	}
	if !do.listen {
		slog.Info("wake word ignored, an announcement is speaking", "score", score)
		return
	}
	slog.Info("wake word", "model", a.wake.id, "score", score, "by", a.wake.by())
	rank := nearest.RankIdle
	if a.turnBusy || a.followPending || a.capture != nil || a.busy() {
		rank = nearest.RankTalking
	}
	if a.turnBusy && a.turnCancel != nil {
		slog.Info("wake word interrupts the running turn")
		a.turnCancel()
		a.turnBusy, a.turnCancel = false, nil
	}
	a.followPending = false
	a.sp.Drain()
	if a.group == nil {
		a.listenAfterWake(ctx, score)
		return
	}
	if a.capture != nil { // a follow-up window: the wake word opens a new round, here or elsewhere
		a.capture, a.injectQ = nil, nil
		a.dropPending()
	}
	a.decide = &decision{score: score, c: a.group.Claim(a.wake.id, rank, a.src.Standout(nearest.Heard), a.src.StandoutMean(nearest.Heard))}
}

func (a *assistant) listenAfterWake(ctx context.Context, score float64) {
	a.chime()
	a.startCapture(ctx, score, false, a.pre)
}

// decided is the contest's end; never while there is none.
func (a *assistant) decided() <-chan nearest.Decision {
	if a.decide == nil {
		return nil
	}
	return a.decide.c
}

// onDecided listens if this device heard the wake word best, and else leaves it to the other one.
func (a *assistant) onDecided(ctx context.Context, d nearest.Decision) {
	score := a.decide.score
	a.decide = nil
	args := []any{"answers_here", d.Won, "why", d.Why, "ms", d.Took.Milliseconds(), "rank", d.Mine.Rank,
		"score_db", math.Round(d.Mine.Score*10) / 10, "mean_db", math.Round(d.Mine.Mean*10) / 10,
		"floor_dbfs", math.Round(a.src.StandoutFloor()*10) / 10}
	if d.Best != nil {
		args = append(args, "other_rank", d.Best.Rank, "other_score_db", math.Round(d.Best.Score*10)/10, "other_mean_db", math.Round(d.Best.Mean*10)/10)
	}
	slog.Info("nearest: wake word decided", args...)
	switch {
	case !d.Won:
	case a.ringer.ringing(): // it began meanwhile
		a.endRing("wake word", a.floor.decideWake(true).drain)
	case !a.floor.startVoice():
		slog.Info("wake word ignored, an announcement is speaking")
	default:
		a.listenAfterWake(ctx, score)
	}
}

// press is a tap of the action button; safe from any goroutine.
func (a *assistant) press() {
	select {
	case a.pressReq <- struct{}{}:
	default:
	}
}

// onPress stops what runs (a ringing timer, a question being heard, an answer) or, with nothing
// running, listens as after the wake word. The night does not matter: someone stands at the device.
func (a *assistant) onPress(ctx context.Context) {
	a.decide = nil // the button is pressed here: no question who answers
	switch {
	case a.ringer.ringing():
		a.endRing("button", a.floor.decideWake(true).drain)
	case a.capture != nil || a.turnBusy || a.followPending:
		slog.Info("button ends the voice round")
		a.capture, a.injectQ = nil, nil
		a.dropPending()
		if a.turnBusy && a.turnCancel != nil {
			a.turnCancel()
		}
		a.turnBusy, a.turnCancel, a.followPending = false, nil, false
		a.sp.Drain()
	case a.readNotice != nil && a.readNotice():
		slog.Info("button reads the message out")
	case !a.floor.startVoice():
		slog.Info("button ignored, an announcement is speaking")
	default:
		slog.Info("button starts listening")
		a.sp.Drain()
		a.chime()
		a.startCapture(ctx, 0, false, nil)
	}
}

// chime plays the wake chime at the sound floor at least (P3-R14); the floor is let go once the chime
// has played, so the reply that follows is at the music's volume.
func (a *assistant) chime() {
	pcm := synthChime(wakeNotes, chimeLevel)
	release := a.soundFloor()
	a.sp.PlayVoiceAt(pcm, captureRate)
	time.AfterFunc(ms(len(pcm), captureRate)+chimeSlack, release)
}

// startCapture opens a capture. After a wake word the pre-roll goes into the
// WAV only and the end detector stays deaf while the chime plays. A follow-up
// gets the same held, fresh end detector, which in addition waits for someone
// to be heard (captureEnd): it ends after the answer's pause, and FollowUp
// and MaxListen still bound it. In voice mode "live" the turn's session is
// opened now, so its setup overlaps the capture; a follow-up's session is set
// up with the exchange it continues.
func (a *assistant) startCapture(ctx context.Context, score float64, follow bool, pre [][]int16) {
	a.dropPending()
	a.injectQ = nil
	if follow {
		a.pending = a.runner.PrepareFollowUp(ctx)
	} else {
		a.pending = a.runner.Prepare(ctx)
	}
	// The room's level before the capture: before a wake word without the windows that hold it.
	skip := roomSkipWake
	if follow {
		skip = 0
	}
	a.capEnd = captureEnd(follow, a.room.level(skip))
	a.capture = NewCapture(a.voice.MaxListen.Duration, a.capEnd.Feed)
	a.capScore, a.capFollow, a.capStart = score, follow, time.Now()
	for _, f := range pre {
		if a.capture.AddPre(f) {
			break
		}
	}
	a.pre = nil
}

// dropPending closes the Live session of a capture that ends without a turn.
func (a *assistant) dropPending() {
	a.pending.Close()
	a.pending = nil
}

// finishCapture ends the capture; injected says an injected WAV was fed to its end.
func (a *assistant) finishCapture(ctx context.Context, injected bool) {
	c := a.capture
	a.capture = nil
	m := turn.Meta{WakeScore: a.capScore, ListenMs: c.Ms(), FollowUp: a.capFollow, Round: a.scene.roundNow()}
	end := a.capEnd.Reason()
	switch {
	case end != "":
	case c.Full():
		end = endMaxListen
	case injected:
		end = endInject
	default:
		end = endOther
	}
	diag := captureDiag(c, a.capEnd, end)
	// A question asked for by the wake word or the button may be soft; a follow-up, which nobody asked
	// for, keeps the fixed floor.
	soft := !a.capFollow && c.QuietSpeechMs(a.capEnd.Floor()) >= minSpeechMs
	if c.SpeechMs() < minSpeechMs && !soft {
		a.dropPending()
		if a.capFollow {
			slog.Info("follow-up: nothing said", diag...)
			return
		}
		slog.Info("capture: silence, dropped", diag...)
		a.runner.LogSilence(m)
		return
	}
	slog.Info("capture done", append(diag, "follow_up", a.capFollow)...)
	p := a.pending
	a.pending = nil
	a.startTurn(ctx, c.WAV(), m, p)
}

// captureDiag is what the log says about how a capture ended: numbers only, never audio. room_rms
// is the room's level it started with (-1: not known), floor_rms the quietest window after the deaf
// part (what the room rule uses without room_rms), peak_rms the loudest window the end detector
// heard, room_armed how the room rule was armed (none, speech, or deaf: only by the part after the
// chime the end detector is deaf for), rms the level of each 100 ms window (the first trackMax).
func captureDiag(c *Capture, te *turnEnd, end string) []any {
	return []any{"listen_ms", c.Ms(), "speech_ms", c.SpeechMs(), "soft_ms", c.QuietSpeechMs(te.Floor()), "end", end,
		"room_rms", te.Room(), "floor_rms", te.Floor(), "peak_rms", te.Peak(), "room_armed", te.Armed(), "rms", c.Track()}
}

func (a *assistant) startTurn(ctx context.Context, wav []byte, m turn.Meta, p *turn.Pending) {
	a.turnID++
	id := a.turnID
	tctx, cancel := context.WithCancel(ctx)
	a.turnBusy, a.turnCancel = true, cancel
	safego.Go("voice turn", func() {
		f := false
		// Also after a panic: the loop learns the turn is over and listens again.
		defer func() { a.turnDone <- turnResult{id: id, followUp: f} }()
		defer cancel()
		f = a.runner.HandlePrepared(tctx, wav, m, p)
	})
}

func (a *assistant) onTurnDone(r turnResult) {
	if r.id != a.turnID || !a.turnBusy {
		return // interrupted by a newer wake word
	}
	a.turnBusy, a.turnCancel = false, nil
	slog.Info("turn done", "follow_up", r.followUp)
	if followUpAfterTurn(r.followUp, a.ringer.ringing()) {
		a.followPending = true
		a.settle.reset()
	} else if r.followUp {
		slog.Info("follow-up: not opened, a timer rings")
	}
}

// checkInject handles a dev injection: the WAV is treated exactly like a
// question said right after the wake word, fed in real time in place of the
// microphone (so a Live session opens while it is "said", as after a wake word).
// While a follow-up window is open (and nothing was injected into it yet) the
// WAV is said into it instead, as a follow-up without wake word.
// Only a regular file of at most MaxListen of audio (plus header room) is read.
func (a *assistant) checkInject(ctx context.Context) {
	fi, err := os.Lstat(injectPath)
	if err != nil {
		a.injectStuck = false
		return
	}
	intoFollowUp := a.capture != nil && a.capFollow && len(a.injectQ) == 0
	if a.injectStuck || (a.capture != nil && !intoFollowUp) || a.turnBusy || a.followPending || a.decide != nil {
		return // stuck, or busy: try again on the next poll
	}
	if !intoFollowUp && !a.floor.startVoice() {
		return // an announcement is speaking: try again on the next poll
	}
	limit := int64(a.voice.MaxListen.Seconds()*captureRate*2) + 1024
	var b []byte
	switch {
	case !fi.Mode().IsRegular():
		err = fmt.Errorf("not a regular file (%s)", fi.Mode().Type())
	case fi.Size() > limit:
		err = fmt.Errorf("%d bytes, more than %d", fi.Size(), limit)
	default:
		b, err = readInject(limit)
	}
	if rerr := os.Remove(injectPath); rerr != nil {
		slog.Warn("inject: cannot remove, ignoring the file until it is gone", "err", rerr)
		a.injectStuck = true
		return
	}
	if err != nil {
		slog.Warn("inject: rejected", "err", err)
		return
	}
	pcm, err := ParseWAV(b)
	if err != nil {
		slog.Warn("inject: bad wav", "err", err)
		return
	}
	if intoFollowUp {
		slog.Info("inject: handling as said in the follow-up window", "ms", len(pcm)*1000/captureRate)
	} else {
		slog.Info("inject: handling as a question after the wake word", "ms", len(pcm)*1000/captureRate)
		a.followPending = false
		a.sp.Drain()
		a.chime()
		a.startCapture(ctx, 0, false, nil)
	}
	for off := 0; off < len(pcm); off += mic.FrameSamples {
		a.injectQ = append(a.injectQ, pcm[off:min(off+mic.FrameSamples, len(pcm))])
	}
	if len(a.injectQ) == 0 {
		a.finishCapture(ctx, true)
	}
}

// readInject reads the inject file without following a link (it could have
// been swapped since Lstat), refusing anything but a regular file of at most
// limit bytes.
func readInject(limit int64) ([]byte, error) {
	f, err := os.OpenFile(injectPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("more than %d bytes", limit)
	}
	return b, err
}

// closeFollowUpForRing closes an open follow-up window when a timer starts ringing, so a "Stopp"
// without wake word cannot stop the music instead of the ring (followUpOnRing, P3-R12).
func (a *assistant) closeFollowUpForRing() {
	drop, cancel := followUpOnRing(a.capture != nil, a.capFollow, a.followPending)
	if drop {
		slog.Info("follow-up: closed by a timer ring")
		a.capture = nil
		a.injectQ = nil
		a.dropPending()
	}
	if cancel {
		slog.Info("follow-up: not opened, a timer rings")
		a.followPending = false
	}
}

// startRing rings for the finished timer t: chime and the "timer" phrase, again and again for at
// most ringFor, at the sound floor at least (P3-R14), with the ring scene (its name and "Stopp") on
// the screen, until the wake word or a touch on "Stopp" stops it. A timer that ends while one
// rings adds nothing.
func (a *assistant) startRing(ctx context.Context, t timer.Timer) {
	if a.ringer.start(ctx, t.Name) {
		slog.Info("timer: ringing")
	}
}

// ringSound is the ring's sound, on the ringer's goroutine, until rctx ends.
func (a *assistant) ringSound(rctx context.Context) {
	start := time.Now()
	rounds := 0
	phrase := true // a phrase that could not be played is not tried again: each try costs quota
	for rctx.Err() == nil {
		rounds++
		a.sp.PlayVoiceAt(synthChime(timerNotes, chimeLevel), captureRate)
		if phrase && a.runner.PlayPhrase(rctx, "timer") == "" {
			phrase = false
		}
		_ = waitVoiceQuiet(rctx, a.busy, 100*time.Millisecond) // music playing on is quiet
		sleepCtx(rctx, time.Second)
	}
	why := "time limit"
	if !errors.Is(rctx.Err(), context.DeadlineExceeded) {
		why = "stopped"
	}
	slog.Info("timer: ring ended", "why", why, "rounds", rounds, "ms", time.Since(start).Milliseconds())
}

// stopRing ends a ring now: its sound, its sound floor, its scene.
func (a *assistant) stopRing(why string) { a.ringer.stop(why) }

// endRing is the wake word's or a touch's stop of a ring: stopRing, and the speaker's queue (the
// last phrase) drained unless an announcement's audio is queued there (drain false, decideWake).
func (a *assistant) endRing(why string, drain bool) {
	endRingNow(a.stopRing, a.sp.Drain, why, drain)
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
