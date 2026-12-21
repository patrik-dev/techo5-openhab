package device

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

// Version is the daemon's version, for GET /api/status; cmd/reloaded sets it.
var Version = "dev"

// errPartPanic is a soft part's error after a panic (logged by safego.Run).
var errPartPanic = errors.New("panic")

// soft makes a part that is not vital (display, touch, announcements, API): if it fails or stops
// (a panic included) before ctx ends, that is logged and the part waits for ctx, so supervise does
// not end the daemon over it (R35/R38: only microphone and speaker may).
func soft(name string, run func(ctx context.Context) error) part {
	return part{name, func(ctx context.Context) error {
		var err error
		// The panic is logged by its type and stack only: its value could hold a secret.
		if safego.Run("part "+name, func() { err = run(ctx) }) {
			err = errPartPanic
		}
		if ctx.Err() == nil {
			if err != nil {
				slog.Error("part failed, running on without it", "part", name, "err", err)
			} else {
				slog.Warn("part stopped, running on without it", "part", name)
			}
			<-ctx.Done()
		}
		return nil
	}}
}

// showOn is d's Show, or, without a display, a show that puts nothing up.
func showOn(d *display.Display) func(display.Scene) func() {
	if d == nil {
		return func(display.Scene) func() { return func() {} }
	}
	return d.Show
}

// voiceOff is voiceView's state outside a voice round: no voice scene.
const voiceOff display.VoiceState = -1

// exchangeFor is how long what was heard and the answer stay on the screen after a turn.
const exchangeFor = 8 * time.Second

// voiceView keeps the voice scene in step with the voice loop (listening, thinking and answering,
// nothing outside a round) and shows each turn's exchange (what was heard and the answer) for 8 s,
// until the next round starts listening. While a timer rings it shows nothing (P4-R14): the voice
// scenes are above the ring's, and its "Stopp" must stay reachable. Only the voice loop calls set
// and setRinging; exchange is the runner's observer, called on the turn's goroutine.
type voiceView struct {
	show func(display.Scene) func()
	now  func() time.Time // nil: time.Now

	state     display.VoiceState // shown by close; meaningless while close is nil
	close     func()             // nil: no voice scene up
	listening bool               // the loop's last set was VoiceListening

	// ringing is set while a timer rings; round counts the rounds that started listening (a turn's
	// Meta.Round). Both are written under mu, so an exchange checked against them under mu cannot
	// slip in after a ring started or a new round began.
	ringing atomic.Bool
	round   atomic.Uint64

	mu        sync.Mutex
	closeExch func() // the exchange shown last
}

// set shows the voice scene for st (voiceOff: none), or none while a timer rings. A new round
// starting to listen closes the last exchange and counts the round.
func (v *voiceView) set(st display.VoiceState) {
	listening := st == display.VoiceListening
	if listening && !v.listening {
		v.mu.Lock()
		v.round.Add(1)
		v.mu.Unlock()
		v.closeExchange() // a new question: the last answer is done with
	}
	v.listening = listening
	if v.ringing.Load() {
		st = voiceOff
	}
	if (st == voiceOff && v.close == nil) || (v.close != nil && st == v.state) {
		return
	}
	if v.close != nil {
		v.close()
		v.close = nil
	}
	if st == voiceOff {
		return
	}
	v.state, v.close = st, v.show(display.NewVoice(st))
}

// setRinging tells the view that a timer started (on) or stopped ringing. A ring that starts takes
// the voice scene and the exchange down at once; when it ends, the loop's next set brings the
// round's scene back.
func (v *voiceView) setRinging(on bool) {
	v.mu.Lock()
	v.ringing.Store(on)
	v.mu.Unlock()
	if !on {
		return
	}
	v.closeExchange()
	if v.close != nil {
		v.close()
		v.close = nil
	}
}

// roundNow is the number of the round now (for Meta.Round). Only the voice loop calls it.
func (v *voiceView) roundNow() uint64 { return v.round.Load() }

func (v *voiceView) closeExchange() {
	v.mu.Lock()
	c := v.closeExch
	v.closeExch = nil
	v.mu.Unlock()
	if c != nil {
		c()
	}
}

// exchange shows what rec heard and answered for exchangeFor, in place of the exchange before. A
// record with neither shows nothing, nor does one while a timer rings (P4-R14) or one of an older
// round (a turn that ended after the next round began must not cover "Ich höre …").
func (v *voiceView) exchange(rec turn.Record) {
	if rec.Heard == "" && rec.Answer == "" {
		return
	}
	now := time.Now
	if v.now != nil {
		now = v.now
	}
	s := display.NewExchange(rec.Heard, rec.Answer, now().Add(exchangeFor))
	v.mu.Lock()
	if v.ringing.Load() || rec.Round != v.round.Load() {
		v.mu.Unlock()
		return
	}
	old := v.closeExch
	v.closeExch = v.show(s)
	v.mu.Unlock()
	if old != nil {
		old()
	}
}

// shower tells whether the camera view is open (camera.Viewer).
type shower interface{ Showing() bool }

// nowPlaying is the music player as the status sees it (music.Player).
type nowPlaying interface {
	Now() (music.Track, bool)
	Volume() int
	LastError() error
}

// airplayState is the AirPlay receiver as the status sees it (*airplay.Receiver).
type airplayState interface{ State() airplay.State }

// maStatus is the link to Music Assistant as the status sees it (*maWatch; a nil one is MA not set up).
type maStatus interface{ Status() api.MusicAssistant }

// statusFunc answers GET /api/status: speaking is a voice round or an announcement. ap is the AirPlay
// receiver (nil: none, no airplay part), ma the link to Music Assistant (nil: no music_assistant part).
func statusFunc(version string, start time.Time, f *floor, cam shower, mp nowPlaying, ap airplayState, ma maStatus) func() api.Status {
	return func() api.Status {
		t, playing := mp.Now()
		st := api.Status{
			Version:    version,
			UptimeS:    int64(time.Since(start).Seconds()),
			Speaking:   f.Busy(),
			CameraOpen: cam.Showing(),
			Music: api.Music{Playing: playing, Source: t.Source, Station: t.Station,
				Title: t.Title, Artist: t.Artist, Sender: display.CleanText(t.Sender), FromMA: t.FromMA,
				Volume: mp.Volume()},
		}
		if ap != nil {
			st.AirPlay = apiAirPlay(ap.State())
		}
		if ma != nil {
			m := ma.Status()
			st.MusicAssistant = &m
		}
		if err := mp.LastError(); err != nil {
			st.Music.Error = turn.MusicSentence(err) // German, no addresses
		}
		return st
	}
}
