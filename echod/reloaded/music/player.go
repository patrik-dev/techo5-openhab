// Package music is the source-independent core of music playback: it owns the
// single active Source (radio or AirPlay), the volume and the ducking state.
package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// ErrUnsupported is returned by a Source that cannot do what was asked, for
// example Next on a radio station.
var ErrUnsupported = errors.New("music: not supported by this source")

// ErrStarting tells that a source was started but has not sent audio yet: it may still fail.
var ErrStarting = errors.New("music: source still starting")

// ErrNothingPlaying is returned by Pause, Resume and Next when no source is active.
var ErrNothingPlaying = errors.New("music: nothing is playing")

// ErrPending tells that a command was sent (to a source that plays elsewhere) but the change has not been seen yet.
var ErrPending = errors.New("music: command sent, change not seen yet")

// ErrReplaced tells that a source was stopped or replaced by another one before it sent audio. It
// is an ErrNothingPlaying.
var ErrReplaced = fmt.Errorf("%w: stopped or replaced before it played", ErrNothingPlaying)

// keepGone is how many runs that were taken off Player remembers, so WaitStarted can still tell
// why a source it was asked about is no longer current (quick changes of station play several).
const keepGone = 8

// defaultStopWait is how long Stop and Play wait for a cancelled source to return.
const defaultStopWait = 3 * time.Second

var errPanic = errors.New("music: source panicked")

// Level bounds of the human volume scale; the device step is StepPerLevel x level.
const (
	MaxLevel     = 10
	StepPerLevel = 3
)

// Track describes what is playing. Source is "radio" or "airplay".
type Track struct {
	Source                        string
	Station, Title, Artist, Album string
	// Sender is who plays to the AirPlay receiver as the sender names itself (raw, cleaned before it
	// is drawn); FromMA says the sender is Music Assistant. Both only for "airplay".
	Sender string
	FromMA bool
	// Cover is the key of a cover handed to the display with its bytes (display.Covers), "" if none.
	Cover string
}

// Sink takes decoded audio: 48 kHz stereo s16, interleaved. WritePCM blocks at
// real-time pace and must not keep the slice it is given. Flush drops what is
// queued but not yet played, and a WritePCM waiting for room when Flush is
// called returns at once (its audio may be dropped): the Player relies on that
// to cut off a source that ignores its cancellation.
type Sink interface {
	WritePCM(pcm []int16) error
	Flush()
}

// Out is where the player sends audio, volume and ducking.
//
// SetVolume takes a device step (0-30). Duck is called once per reason when
// that reason becomes active (on) or inactive (off); the player never repeats
// a call that changes nothing. While at least one reason is active the Out
// plays the music at no more than step (a device step, 0 for silent), whatever
// SetVolume says meanwhile, and goes back to the SetVolume step when the last
// reason ends; it must treat an off for an inactive reason as a no-op.
// Out must not call back into the Player.
type Out interface {
	Sink
	SetVolume(step int)
	Duck(why string, step int, on bool)
}

// Source is one music source. Run plays until ctx is cancelled, the source
// ends or fails, and reports what it plays through meta. Pause, Resume and Next
// are called from other goroutines while Run is active. Errors a source returns
// are logged and kept in Player.LastError, so they must not contain secrets or
// stream URLs; sources return redacted errors. For radio, Pause stops
// the sound without forgetting the station and Next returns ErrUnsupported.
type Source interface {
	Kind() string
	Run(ctx context.Context, out Sink, meta func(Track)) error
	Pause() error
	Resume() error
	Next() error
}

// run is one started source.
type run struct {
	src    Source
	cancel context.CancelFunc
	done   chan struct{}
	track  Track
	// started is closed when the source's first audio reached the output (WaitStarted).
	started chan struct{}
	stopped bool // ended by Stop or a replacing Play; set before done is closed
	// replaced is set (under Player.mu) when Stop or a replacing Play takes the run off, before it
	// returns; err is what its Run returned on its own (set before done is closed).
	replaced bool
	err      error
	paused   bool
	pmu      sync.Mutex // serializes Pause and Resume so paused matches the source
	g        *guard
}

// Player plays one source at a time and is safe for concurrent use. Its lock
// is never held while calling into a Source.
type Player struct {
	out       Out
	duckLevel int // the level (0-10) the music is held at, at most, while a duck reason is on

	life     context.Context // lifetime of all playback; ended by Close
	endLife  context.CancelFunc
	stopWait time.Duration

	ctl     sync.Mutex // serializes Play and Stop
	mu      sync.Mutex // guards the fields below
	lastErr error
	cur     *run
	gone    []*run // the runs taken off last (at most keepGone), newest last: for WaitStarted
	level   int
	reasons map[string]bool
	changed chan struct{}
}

// NewPlayer returns a Player at volume (0-10, clamped) that, while ducked,
// holds the music at duckLevel (0-10, clamped; 0 is silent). Playback lives
// until Stop or Close, independent of the context passed to Play.
func NewPlayer(out Out, volume int, duckLevel int) *Player {
	life, endLife := context.WithCancel(context.Background())
	p := &Player{
		life:      life,
		endLife:   endLife,
		stopWait:  defaultStopWait,
		out:       out,
		duckLevel: clamp(duckLevel),
		level:     clamp(volume),
		reasons:   map[string]bool{},
		changed:   make(chan struct{}, 1),
	}
	out.SetVolume(StepPerLevel * p.level)
	return p
}

func clamp(v int) int {
	if v < 0 {
		return 0
	}
	if v > MaxLevel {
		return MaxLevel
	}
	return v
}

// Changed returns a channel that receives after every change of what is
// playing, the volume or the ducking. It holds one pending signal and never
// blocks the player. It supports a single consumer; fanning out to several
// listeners is the caller's job.
func (p *Player) Changed() <-chan struct{} { return p.changed }

func (p *Player) notify() {
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

// guard is the Sink one run writes to. After detach, which Stop and Play call
// when the source ignored its cancellation, no write or flush of that run
// reaches the output any more.
type guard struct {
	ctx      context.Context
	out      Sink
	mu       sync.Mutex // held during a write, so detach waits for it
	detached atomic.Bool
	started  chan struct{} // closed after the first write that reached the output
	once     sync.Once
}

var errDetached = errors.New("music: source was detached")

func (g *guard) WritePCM(pcm []int16) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.detached.Load() {
		return errDetached
	}
	if err := g.ctx.Err(); err != nil {
		return err
	}
	err := g.out.WritePCM(pcm)
	if err == nil && len(pcm) > 0 && g.started != nil {
		g.once.Do(func() { close(g.started) })
	}
	return err
}

func (g *guard) Flush() {
	if g.detached.Load() {
		return
	}
	g.out.Flush()
}

// detach cuts the run off from the output. unblock (the output's Flush) lets a
// write that is in flight return; detach waits for it and then flushes again,
// since that write may have queued its chunk after the first flush.
func (g *guard) detach(unblock func()) {
	g.detached.Store(true)
	unblock()
	g.mu.Lock()
	g.mu.Unlock() //nolint:staticcheck // barrier: waits for an in-flight write
	unblock()
}

// runSafe runs src and turns a panic into an error without its value, which
// could hold secrets.
func runSafe(ctx context.Context, src Source, out Sink, meta func(Track)) (err error) {
	defer func() {
		if recover() != nil {
			err = errPanic
		}
	}()
	return src.Run(ctx, out, meta)
}

// LastError returns why the last source ended on its own: the error its Run
// returned (or a panic). It is nil after Stop, after a replacing Play and
// while a source plays.
func (p *Player) LastError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

// Close stops all playback. The Player must not be used for Play afterwards.
func (p *Player) Close() {
	p.endLife()
	p.Stop()
}

// Play ends the current source (waiting up to 3 s for it to return) and starts
// src. It returns once src is started, not when it ends. ctx only bounds the
// start: the music keeps playing after ctx ends (a voice turn's context ends
// with the turn) and stops with Stop, a replacing Play or Close. A failure of
// src.Run ends playback; Now then reports that nothing plays and LastError why.
func (p *Player) Play(ctx context.Context, src Source) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.ctl.Lock()
	defer p.ctl.Unlock()
	p.stopLocked()
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := p.life.Err(); err != nil {
		return err
	}
	rctx, cancel := context.WithCancel(p.life)
	r := &run{src: src, cancel: cancel, done: make(chan struct{}), track: Track{Source: src.Kind()}, started: make(chan struct{})}
	r.g = &guard{ctx: rctx, out: p.out, started: r.started}
	p.mu.Lock()
	p.lastErr = nil
	p.cur = r
	p.mu.Unlock()
	p.notify()

	safego.Go("music source", func() {
		meta := func(t Track) {
			if t.Source == "" {
				t.Source = src.Kind()
			}
			p.mu.Lock()
			if p.cur == r {
				r.track = t
			}
			p.mu.Unlock()
			p.notify()
		}
		err := runSafe(rctx, src, r.g, meta)
		stopped := rctx.Err() != nil
		cancel()
		p.mu.Lock()
		r.stopped = stopped
		if !stopped {
			r.err = err
		}
		if p.cur == r {
			p.cur = nil
			p.goneLocked(r)
			if err != nil && !stopped {
				p.lastErr = err
			}
		}
		p.mu.Unlock()
		close(r.done)
		if err != nil && !stopped {
			slog.Warn("music: source ended", "kind", src.Kind(), "err", err)
		}
		p.notify()
	})
	return nil
}

// WaitStarted waits until src, the source last passed to Play, has sent its first audio (started
// true), has ended (its error; ErrReplaced if it was stopped or replaced, even before WaitStarted
// was called; ErrNothingPlaying if it ended without an error or was never played), or ctx ends
// (false, nil: still starting). It does not use Changed.
func (p *Player) WaitStarted(ctx context.Context, src Source) (bool, error) {
	p.mu.Lock()
	r := p.runOfLocked(src)
	p.mu.Unlock()
	if r == nil {
		return false, ErrNothingPlaying
	}
	select {
	case <-r.started:
		return true, nil
	default:
	}
	if p.wasReplaced(r) {
		return false, ErrReplaced
	}
	select {
	case <-r.started:
		return true, nil
	case <-r.done:
		p.mu.Lock()
		stopped := r.stopped || r.replaced
		err := r.err
		p.mu.Unlock()
		switch {
		case stopped:
			return false, ErrReplaced
		case err != nil:
			return false, err
		}
		return false, ErrNothingPlaying
	case <-ctx.Done():
		return false, nil
	}
}

func (p *Player) wasReplaced(r *run) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return r.replaced
}

// runOfLocked is the run of src: the current one or one taken off lately; nil if none. Needs p.mu.
func (p *Player) runOfLocked(src Source) *run {
	if p.cur != nil && p.cur.src == src {
		return p.cur
	}
	for i := len(p.gone) - 1; i >= 0; i-- {
		if p.gone[i].src == src {
			return p.gone[i]
		}
	}
	return nil
}

// goneLocked remembers a run taken off (at most keepGone). Needs p.mu.
func (p *Player) goneLocked(r *run) {
	if len(p.gone) == keepGone {
		copy(p.gone, p.gone[1:])
		p.gone = p.gone[:keepGone-1]
	}
	p.gone = append(p.gone, r)
}

// Stop ends the current source, if any, and drops queued audio.
func (p *Player) Stop() {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	p.stopLocked()
}

// stopLocked needs p.ctl.
func (p *Player) stopLocked() {
	p.mu.Lock()
	r := p.cur
	p.cur = nil
	p.lastErr = nil
	if r != nil {
		r.replaced = true
		p.goneLocked(r)
	}
	p.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	t := time.NewTimer(p.stopWait)
	select {
	case <-r.done:
		t.Stop()
		p.out.Flush()
	case <-t.C:
		r.g.detach(p.out.Flush)
	}
	p.notify()
}

// active returns the current run, or nil.
func (p *Player) active() *run {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cur
}

// Pause pauses the current source.
func (p *Player) Pause() error {
	r := p.active()
	if r == nil {
		return ErrNothingPlaying
	}
	r.pmu.Lock()
	defer r.pmu.Unlock()
	if err := r.src.Pause(); err != nil {
		return err
	}
	p.setPaused(r, true)
	return nil
}

// Resume continues a paused source.
func (p *Player) Resume() error {
	r := p.active()
	if r == nil {
		return ErrNothingPlaying
	}
	r.pmu.Lock()
	defer r.pmu.Unlock()
	if err := r.src.Resume(); err != nil {
		return err
	}
	p.setPaused(r, false)
	return nil
}

func (p *Player) setPaused(r *run, v bool) {
	p.mu.Lock()
	if p.cur == r {
		r.paused = v
	}
	p.mu.Unlock()
	p.notify()
}

// SourcePaused records that src paused or resumed on its own (for example
// paused from the sender), so Now reports it. It does nothing unless src is the current source.
func (p *Player) SourcePaused(src Source, paused bool) {
	p.mu.Lock()
	r := p.cur
	if r == nil || r.src != src || r.paused == paused {
		p.mu.Unlock()
		return
	}
	r.paused = paused
	p.mu.Unlock()
	p.notify()
}

// Next skips to the next track; sources without a queue return ErrUnsupported.
func (p *Player) Next() error {
	r := p.active()
	if r == nil {
		return ErrNothingPlaying
	}
	return r.src.Next()
}

// Now returns the current track and whether sound is playing (false when
// nothing is active or the source is paused). While paused the track is kept.
func (p *Player) Now() (Track, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		return Track{}, false
	}
	return p.cur.track, !p.cur.paused
}

// SetVolume sets the level (0-10, clamped) and returns the level it set.
func (p *Player) SetVolume(level int) int {
	level = clamp(level)
	p.mu.Lock()
	p.level = level
	p.out.SetVolume(StepPerLevel * level)
	p.mu.Unlock()
	p.notify()
	return level
}

// Volume returns the current level (0-10).
func (p *Player) Volume() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.level
}

// Step changes the level by delta, clamped, and returns the new level.
func (p *Player) Step(delta int) int {
	p.mu.Lock()
	level := clamp(p.level + delta)
	p.level = level
	p.out.SetVolume(StepPerLevel * level)
	p.mu.Unlock()
	p.notify()
	return level
}

// Duck turns the ducking for one reason ("voice", "announce", "ring") on or
// off. While any reason is on the music plays at the duck level, or at its own
// volume where that is lower; the volume itself (Volume, SetVolume, Step) stays
// the music's own and is where the music goes back to. It never waits for a source.
func (p *Player) Duck(why string, on bool) {
	p.mu.Lock()
	if p.reasons[why] == on {
		p.mu.Unlock()
		return
	}
	if on {
		p.reasons[why] = true
	} else {
		delete(p.reasons, why)
	}
	p.out.Duck(why, StepPerLevel*p.duckLevel, on)
	p.mu.Unlock()
	p.notify()
}

// Requested words a command whose effect was not reported yet (ErrPending): what was asked for,
// not that it happened. action is "pause", "resume" or "next"; anything else is "Angefordert.".
func Requested(action string) string {
	switch action {
	case "pause":
		return "Pause angefordert."
	case "resume":
		return "Fortsetzen angefordert."
	case "next":
		return "Nächster Titel angefordert."
	}
	return "Angefordert."
}
