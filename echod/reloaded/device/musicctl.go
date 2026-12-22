package device

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
)

var _ turn.Music = (*musicCtl)(nil)

// radioStartWait is how long RadioPlay waits for a station's first audio before it answers
// "startet" instead of "spielt" (ruling P3-R13).
const radioStartWait = 1500 * time.Millisecond

const (
	// songStartWait is how long SongPlay waits for MA's audio before it answers "startet" (P6-R6;
	// Task 11 measured about 1.2 s from the command to the sound).
	songStartWait = 5 * time.Second
	// maConfirmWait is how long MA's pause, resume and next wait for the receiver to show the change
	// before the answer is worded from the command (music.ErrPending); maConfirmPoll how often they look.
	maConfirmWait = time.Second
	maConfirmPoll = 50 * time.Millisecond
	// maStopSilence is the longest MA's audio is dropped after a stop: until MA says it stands (P6-R7).
	maStopSilence = 5 * time.Second
	// maStopWithin bounds the background stop of MA when the radio takes over (P6-R7).
	maStopWithin = 15 * time.Second
	// maStopSilenceAfter is how much longer than the background stop MA's audio is dropped, so the
	// stop's end decides what follows (MA stands, or its session stays silent), not the clock.
	maStopSilenceAfter = time.Second
)

// airplayRecv is the AirPlay receiver as musicCtl and maWatch use it (*airplay.Receiver).
type airplayRecv interface {
	State() airplay.State
	Session() airplay.Session
	// Silence drops the sender's audio until its session ends or a new one begins.
	Silence()
	// SilenceFor drops it until until says so, or d has passed (P6-R7).
	SilenceFor(d time.Duration, until func() bool)
	Unsilence()
	SetFromMA(v bool)
	SetFallbackTrack(title, artist string)
	// Started is closed when audio is next heard from a start; asked for before the start.
	Started() <-chan struct{}
}

// musicCtl is turn.Music on the device: radio and AirPlay through one music.Player, and Music
// Assistant (MA), which plays on the Show over AirPlay. A command goes to MA while MA reports its Show
// player playing or paused, otherwise it acts here: pause and resume mute the AirPlay source, next is
// the sender's alone, stop drops the sender's audio until its session ends (P6-R5). A stop of MA drops
// its audio only until MA stands (P6-R7).
type musicCtl struct {
	player *music.Player
	favs   func() []config.RadioStation
	rcv    airplayRecv // nil: no receiver
	ma     maClient    // nil: MA not set up
	w      *maWatch    // set with ma

	// Replaced in tests.
	find        func(ctx context.Context, favs []config.RadioStation, name string) ([]radio.Station, error)
	newRadio    func(radio.Station) music.Source
	startWait   time.Duration
	songWait    time.Duration
	confirmWait time.Duration
	stopWithin  time.Duration // maStopWithin

	// onStart, if set, gets every station that started or is still starting (PlayStation). Set
	// before the first command.
	onStart func(radio.Station)

	mu       sync.Mutex
	stopMA   context.CancelFunc // cancels a background stop of MA still running
	stopDone chan struct{}      // closed when that stop returned
	station  radio.Station      // the station last started with PlayStation
}

// newMusicCtl: favs gives the favorites now (nil: none); ma and w are nil when MA is not set up
// (both or neither).
func newMusicCtl(p *music.Player, favs func() []config.RadioStation, rcv airplayRecv, ma maClient, w *maWatch) *musicCtl {
	if ma == nil || w == nil {
		ma, w = nil, nil
	}
	return &musicCtl{player: p, favs: favs, rcv: rcv, ma: ma, w: w, find: radio.Find, newRadio: radio.NewSource,
		startWait: radioStartWait, songWait: songStartWait, confirmWait: maConfirmWait, stopWithin: maStopWithin}
}

// favorites are the favorite stations of the configuration now (P8-R1).
func (c *musicCtl) favorites() []config.RadioStation {
	if c.favs == nil {
		return nil
	}
	return c.favs()
}

// onAirPlay says whether a sender on AirPlay is the player's source.
func (c *musicCtl) onAirPlay() bool {
	t, _ := c.player.Now()
	return t.Source == airplay.Kind
}

// silenceAirPlay silences the sender on AirPlay if it is the player's source.
func (c *musicCtl) silenceAirPlay() {
	if c.rcv != nil && c.onAirPlay() {
		c.rcv.Silence()
	}
}

// distinct returns up to n different strings, in order.
func distinct(in []string, n int) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		k := strings.ToLower(strings.TrimSpace(s))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
		if len(out) == n {
			break
		}
	}
	return out
}

const candidates = 3

// RadioPlay plays a favorite, a station whose name is the one asked for, or the only station
// found; otherwise it returns the candidates. It answers once the station sent its first audio; a
// station that fails before returns its error, one still silent after startWait its name with
// music.ErrStarting (P3-R13).
func (c *musicCtl) RadioPlay(ctx context.Context, name string) (string, []string, error) {
	st, cands, err := c.pickStation(ctx, name)
	if err != nil || st.Name == "" {
		return "", cands, err
	}
	played, err := c.PlayStation(ctx, st)
	return played, nil, err
}

// pickStation is the station meant by name; without a clear one it has no name and the candidates.
func (c *musicCtl) pickStation(ctx context.Context, name string) (radio.Station, []string, error) {
	hits, err := c.find(ctx, c.favorites(), name)
	if err != nil {
		slog.Warn("music: station search failed", "err", err)
		if cerr := ctx.Err(); cerr != nil {
			return radio.Station{}, nil, cerr // the turn ran out of time: not the search's fault
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return radio.Station{}, nil, err
		}
		if !errors.Is(err, radio.ErrSearchUnavailable) {
			err = fmt.Errorf("%w: %v", radio.ErrSearchUnavailable, err)
		}
		return radio.Station{}, nil, err
	}
	if len(hits) == 0 {
		return radio.Station{}, nil, nil
	}
	pick := -1
	if hits[0].Favorite {
		pick = 0
	} else {
		for i, h := range hits {
			if radio.SameName(h.Name, name) {
				pick = i
				break
			}
		}
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = h.Name
	}
	if pick < 0 {
		if len(distinct(names, 2)) > 1 {
			return radio.Station{}, distinct(names, candidates), nil
		}
		pick = 0
	}
	return hits[pick], nil, nil
}

// PlayStation plays st: a sender on AirPlay gives way, MA is stopped in the background. It answers
// once the station sent its first audio; a station that fails before returns its error, one still
// silent after startWait its name with music.ErrStarting (P3-R13). A station that started or is
// still starting is handed to onStart.
func (c *musicCtl) PlayStation(ctx context.Context, st radio.Station) (string, error) {
	src := c.newRadio(st)
	// A sender on AirPlay gives way to the station: its audio is dropped until its session ends, so it
	// does not take the speaker back. MA is stopped in the background instead, its audio dropped until
	// it stands, for as long as the stop may take; a stop that fails drops it for the session (P6-R7).
	// In a group only this device leaves: the others play on, so the group is not stopped.
	if t, _ := c.player.Now(); t.Source == airplay.Kind && t.FromMA && c.w != nil && c.rcv != nil && !c.grouped(ctx) {
		c.w.expectStop()
		c.rcv.SilenceFor(c.stopWithin+maStopSilenceAfter, c.w.MAIdle)
		c.stopMAInBackground(c.rcv.Session())
	} else {
		c.silenceAirPlay()
	}
	c.mu.Lock()
	c.station = st
	c.mu.Unlock()
	if err := c.player.Play(ctx, src); err != nil {
		return "", err
	}
	// Only a station that sent audio is reported as playing (P3-R13).
	wctx, cancel := context.WithTimeout(ctx, c.startWait)
	started, err := c.player.WaitStarted(wctx, src)
	cancel()
	switch {
	case started:
		c.started(st)
		return st.Name, nil
	case errors.Is(err, music.ErrReplaced):
		// Stopped, or something else (a sender on AirPlay) took over while the station started:
		// not the station's fault.
		return "", err
	case err != nil:
		if !errors.Is(err, radio.ErrUnreachable) {
			err = fmt.Errorf("%w: %v", radio.ErrUnreachable, err)
		}
		return "", err
	}
	c.started(st)
	return st.Name, music.ErrStarting
}

// started hands st to onStart, if set.
func (c *musicCtl) started(st radio.Station) {
	if c.onStart != nil {
		c.onStart(st)
	}
}

// Station is the station last started with PlayStation, as long as the player plays it (source radio,
// its name); it never waits.
func (c *musicCtl) Station() (radio.Station, bool) {
	c.mu.Lock()
	st := c.station
	c.mu.Unlock()
	t, _ := c.player.Now()
	if st.Name == "" || t.Source != "radio" || t.Station != st.Name {
		return radio.Station{}, false
	}
	return st, true
}

// stopMAInBackground stops MA after the radio took over, at most stopWithin; a SongPlay, Resume, Stop
// or another station meanwhile cancels it, so it cannot stop the song just asked for. A stop that fails
// or gets no answer in time drops MA's audio until sess (MA's session) ends, so MA does not take the
// speaker back from the radio (I-1 of the final review).
func (c *musicCtl) stopMAInBackground(sess airplay.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), c.stopWithin)
	done := make(chan struct{})
	c.mu.Lock()
	if c.stopMA != nil {
		c.stopMA()
	}
	c.stopMA, c.stopDone = cancel, done
	c.mu.Unlock()
	safego.Go("music assistant stop", func() {
		defer close(done)
		defer cancel()
		err := c.w.do(ctx, func(q string) error { return c.ma.Stop(ctx, q) })
		c.w.forgetActive()
		switch {
		case err == nil:
			return
		case errors.Is(ctx.Err(), context.Canceled):
			return // taken over by a command: it decides
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			slog.Warn("music: Music Assistant did not answer the stop in time after the radio took over; its audio stays dropped until its session ends",
				"within", c.stopWithin)
		default:
			slog.Warn("music: Music Assistant not stopped after the radio took over; its audio stays dropped until its session ends", "err", err)
		}
		if now := c.rcv.Session(); sess.Active && now.Active && now.Since.Equal(sess.Since) {
			c.rcv.Silence()
		}
	})
}

// cancelMAStop cancels a background stop of MA and waits until it returned.
func (c *musicCtl) cancelMAStop() {
	c.mu.Lock()
	cancel, done := c.stopMA, c.stopDone
	c.stopMA, c.stopDone = nil, nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// sameTitle compares a title asked for with a hit's, ignoring case, spacing and a version suffix
// such as " - Remastered 2009" or " (Live)".
func sameTitle(hit, asked string) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.Join(strings.Fields(s), " "))
		for _, sep := range []string{" - ", " (", " ["} {
			if i := strings.Index(s, sep); i > 0 {
				s = s[:i]
			}
		}
		return strings.TrimSpace(s)
	}
	a := norm(asked)
	return a != "" && norm(hit) == a
}

// sameArtist reports whether one of a hit's artists (", "-joined) is the one asked for, or one of
// the two contains the other as whole words ("Beatles" and "The Beatles"), ignoring case, accents
// and punctuation.
func sameArtist(hit, asked string) bool {
	a := foldWords(asked)
	if a == "" {
		return false
	}
	for _, h := range strings.Split(hit, ",") {
		if h = foldWords(h); h != "" && (strings.Contains(" "+h+" ", " "+a+" ") || strings.Contains(" "+a+" ", " "+h+" ")) {
			return true
		}
	}
	return false
}

// foldWords lowers s, drops accents (é → e, ü → u) and keeps only letters and digits, as words
// joined by single spaces.
func foldWords(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// hitName names a hit: an artist by name, a track as "title – artists".
func hitName(it mass.Item) string {
	if len(it.Artists) == 0 {
		return it.Name
	}
	return it.Name + " – " + strings.Join(it.Artists, ", ")
}

// isSpotify says whether a hit comes from a Spotify provider.
func isSpotify(it mass.Item) bool {
	return strings.HasPrefix(strings.ToLower(it.Provider), "spotify") || strings.HasPrefix(strings.ToLower(it.URI), "spotify:")
}

// spotifyFirst puts Spotify's hits first, each part in MA's order: whatever providers MA has are
// searched, Spotify is preferred where it is one of them.
func spotifyFirst(in []mass.Item) []mass.Item {
	out := make([]mass.Item, 0, len(in))
	for _, it := range in {
		if isSpotify(it) {
			out = append(out, it)
		}
	}
	for _, it := range in {
		if !isSpotify(it) {
			out = append(out, it)
		}
	}
	return out
}

// pickSong chooses the clear best hit: with title and artist the first track by that artist; with
// only a title (or only an artist) the first track (artist) whose name is the one asked for, or the
// only one; otherwise the candidates. Nothing to choose from is neither.
func pickSong(res mass.Results, track, artist string) (mass.Item, []string, bool) {
	hits, asked := spotifyFirst(res.Tracks), track
	if track == "" {
		hits, asked = spotifyFirst(res.Artists), artist
	}
	if len(hits) == 0 {
		return mass.Item{}, nil, false
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = hitName(h)
	}
	if track != "" && artist != "" {
		for _, h := range hits {
			if sameArtist(strings.Join(h.Artists, ","), artist) {
				return h, nil, true
			}
		}
		return mass.Item{}, distinct(names, candidates), false
	}
	for _, h := range hits {
		if sameTitle(h.Name, asked) {
			return h, nil, true
		}
	}
	if cands := distinct(names, candidates); len(cands) > 1 {
		return mass.Item{}, cands, false
	}
	return hits[0], nil, true
}

// SongPlay searches MA and has it play the clear best hit on the Show's AirPlay player. The radio
// plays on until MA's audio arrives (the receiver takes over then); a search that fails or finds
// nothing clear changes nothing (P6-R6). It answers once the audio is there, or after songWait (or
// at the turn's end) with music.ErrStarting.
func (c *musicCtl) SongPlay(ctx context.Context, track, artist string) (string, []string, error) {
	track, artist = strings.TrimSpace(track), strings.TrimSpace(artist)
	if c.ma == nil {
		return "", nil, mass.ErrNotConfigured
	}
	if c.rcv == nil || !c.rcv.State().Enabled {
		return "", nil, airplay.ErrOff
	}
	res, err := c.ma.Search(ctx, track, artist)
	c.w.note(ctx, err)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", nil, cerr // the turn ran out of time: not MA's fault
		}
		return "", nil, err
	}
	hit, cands, ok := pickSong(res, track, artist)
	if !ok {
		return "", cands, nil
	}
	if _, err := c.w.Player(ctx); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", nil, cerr
		}
		return "", nil, err
	}
	c.cancelMAStop() // a stop of MA still on its way must not stop this song
	c.rcv.Unsilence()
	c.rcv.SetFromMA(true) // MA's session to come shows as MA at once (P6-R5)
	started := c.rcv.Started()
	err = c.w.do(ctx, func(q string) error { return c.ma.PlayMedia(ctx, q, hit.URI) })
	c.w.forgetActive()
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", nil, cerr
		}
		return "", nil, err
	}
	name := hitName(hit)
	t := time.NewTimer(c.songWait)
	defer t.Stop()
	select {
	case <-started:
		return name, nil, nil
	case <-t.C:
	case <-ctx.Done():
	}
	return name, nil, music.ErrStarting
}

// toMA says whether a command goes to MA: nothing but AirPlay (or nothing at all) plays here and MA
// reports its Show player playing or paused (P6-R5).
func (c *musicCtl) toMA(ctx context.Context) bool {
	if c.w == nil {
		return false
	}
	if t, _ := c.player.Now(); t.Source != airplay.Kind && t.Source != "" {
		return false
	}
	return c.w.MAActive(ctx)
}

// maCommand sends cmd to MA and waits up to confirmWait for the player to show it (seen, given what
// played before); music.ErrPending if it does not.
func (c *musicCtl) maCommand(ctx context.Context, cmd func(ctx context.Context, queueID string) error,
	seen func(before, now music.Track, playing bool) bool) error {
	before, _ := c.player.Now()
	err := c.w.doActive(ctx, func(q string) error { return cmd(ctx, q) })
	c.w.forgetActive()
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, c.confirmWait)
	defer cancel()
	tk := time.NewTicker(maConfirmPoll)
	defer tk.Stop()
	for {
		now, playing := c.player.Now()
		if seen(before, now, playing) {
			return nil
		}
		select {
		case <-wctx.Done():
			return music.ErrPending
		case <-tk.C:
		}
	}
}

func (c *musicCtl) Pause(ctx context.Context) error {
	if c.toMA(ctx) {
		return c.maCommand(ctx, c.ma.Pause, func(_, _ music.Track, playing bool) bool { return !playing })
	}
	return c.player.Pause()
}

func (c *musicCtl) Resume(ctx context.Context) error {
	if c.toMA(ctx) {
		c.cancelMAStop()
		return c.maCommand(ctx, c.ma.Resume, func(_, now music.Track, playing bool) bool {
			return playing && now.Source == airplay.Kind
		})
	}
	return c.player.Resume()
}

// Next skips on the current source: MA skips when it sends; another sender on AirPlay skips only on
// itself (music.ErrUnsupported).
func (c *musicCtl) Next(ctx context.Context) error {
	if c.toMA(ctx) {
		return c.maCommand(ctx, c.ma.Next, func(before, now music.Track, _ bool) bool {
			return now.Source != airplay.Kind || now.Title != before.Title
		})
	}
	if c.onAirPlay() {
		return music.ErrUnsupported
	}
	return c.player.Next()
}

// Stop ends the music. MA is stopped and its audio dropped until it stands, at most maStopSilence, so a
// start from the MA app afterwards is heard (P6-R7); if MA cannot be stopped, its audio is dropped
// until its session ends. Another sender on AirPlay is silenced until its session ends.
func (c *musicCtl) Stop(ctx context.Context) error {
	if c.rcv != nil && c.toMA(ctx) {
		c.cancelMAStop()
		c.w.expectStop()
		c.rcv.SilenceFor(maStopSilence, c.w.MAIdle)
		c.player.Stop()
		if err := c.w.doActive(ctx, func(q string) error { return c.ma.Stop(ctx, q) }); err != nil {
			slog.Warn("music: Music Assistant not stopped; its audio stays dropped until its session ends", "err", err)
			c.rcv.Silence()
		}
		c.w.forgetActive()
		return nil
	}
	c.silenceAirPlay()
	c.player.Stop()
	return nil
}

func (c *musicCtl) Volume(level, delta *int) int {
	switch {
	case level != nil:
		return c.player.SetVolume(*level)
	case delta != nil:
		return c.player.Step(*delta)
	}
	return c.player.Volume()
}

func (c *musicCtl) Now() (music.Track, bool) { return c.player.Now() }
