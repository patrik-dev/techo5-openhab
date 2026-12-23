package turn

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

// Music is the device's music playback as the voice tools use it. The tools need no openHAB
// allow-list: they only act on the device and can be undone (ruling P3-R4).
type Music interface {
	// RadioPlay plays the station called name and returns once it sent audio. With several
	// plausible stations it plays nothing and returns up to three candidates; with none it returns
	// "" and no candidates. A station started but still silent after a short wait comes back with
	// its name and music.ErrStarting.
	RadioPlay(ctx context.Context, name string) (played string, candidates []string, err error)
	// SongPlay searches Music Assistant for a song and/or an artist and has it play the clear best hit
	// on this device (over AirPlay); for a vague term it plays nothing and returns up to three
	// candidates, with no hit "" and none. Until Music Assistant's audio arrives the radio plays on: a
	// hit whose audio is not there yet comes back with music.ErrStarting.
	SongPlay(ctx context.Context, track, artist string) (played string, candidates []string, err error)
	// Pause, Resume and Next act on the current source. music.ErrPending says a command was sent
	// but its effect not reported back yet.
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	Next(ctx context.Context) error
	Stop(ctx context.Context) error
	// SongPlayOn, RadioPlayOn and StopOn do it on another speaker or group of Music Assistant, by name;
	// on is its full name. An unknown name is a *mass.TargetError.
	SongPlayOn(ctx context.Context, target, track, artist string) (played, on string, candidates []string, err error)
	RadioPlayOn(ctx context.Context, target, name string) (played, on string, candidates []string, err error)
	StopOn(ctx context.Context, target string) (on string, err error)
	// Volume sets the level (0-10) or changes it by delta, clamped, and returns the new level.
	Volume(level *int, delta *int) int
	// Now is what is playing and whether it sounds (false: nothing, or paused).
	Now() (music.Track, bool)
}

// SetMusic gives the runner the music tools; without it they answer that music is not available.
func (r *Runner) SetMusic(m Music) { r.music = m }

// maxCandidates is how many candidates go back to the model to ask about.
const maxCandidates = 3

// nothingPlays is the phrase every result uses when no music sounds.
const nothingPlays = "nichts wird abgespielt"

// describe names a track for the model: station and title for radio, title and artist otherwise.
func describe(t music.Track) string {
	var parts []string
	switch t.Source {
	case "radio":
		parts = []string{t.Station, t.Title}
	default:
		parts = []string{t.Title, t.Artist}
	}
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return "Radio"
	}
	return strings.Join(out, " – ")
}

// musicNow says what actually plays now, as a sentence.
func (r *Runner) musicNow() string {
	t, playing := r.music.Now()
	switch {
	case playing:
		return "Es läuft: " + describe(t) + "."
	case t.Source != "":
		return "Pausiert: " + describe(t) + "; " + nothingPlays + "."
	}
	return "Im Moment: " + nothingPlays + "."
}

// musicFailed is an error result: the sentence for err (with the source that plays) and what plays now.
func (r *Runner) musicFailed(err error) map[string]any {
	var te *mass.TargetError
	if errors.As(err, &te) {
		// The model may have misheard a short name ("Nord" for "Dot"); it still has the sound.
		return errResult("%s Klang das Gesagte wie einer dieser Namen, rufe das Werkzeug mit genau diesem Namen noch einmal auf. Sonst sage, dass es den Lautsprecher nicht gibt, und nenne die vorhandenen.", musicSentence(err))
	}
	t, _ := r.music.Now()
	return errResult("%s %s", musicSentenceFor(err, t.Source), r.musicNow())
}

// MusicSentence is musicSentence for the status (GET /api/status music.error).
func MusicSentence(err error) string { return musicSentence(err) }

// MusicSentenceFor is musicSentenceFor, for the player's status line.
func MusicSentenceFor(err error, source string) string { return musicSentenceFor(err, source) }

// musicSentence turns a music error into a German sentence without details.
func musicSentence(err error) string { return musicSentenceFor(err, "") }

// musicSentenceFor is musicSentence for a command to source (music.Track.Source): only the sender of
// AirPlay skips to the next song.
func musicSentenceFor(err error, source string) string {
	var te *mass.TargetError
	if errors.As(err, &te) {
		return i18n.F("Diesen Lautsprecher kenne ich nicht. Es gibt: %s.", strings.Join(te.Names, ", "))
	}
	switch {
	case errors.Is(err, music.ErrUnsupported) && source == airplay.Kind:
		return i18n.T("Nächstes Lied geht hier nur am Handy.")
	case errors.Is(err, mass.ErrNotConfigured):
		return i18n.T("Music Assistant ist noch nicht eingerichtet.")
	case errors.Is(err, mass.ErrNetwork):
		return i18n.T("Music Assistant ist gerade nicht erreichbar.")
	case errors.Is(err, mass.ErrAuth):
		return i18n.T("Music Assistant lehnt den Zugang ab – trag den Token auf der Webseite neu ein.")
	case errors.Is(err, mass.ErrPlayerMissing), errors.Is(err, mass.ErrPlayerAmbiguous):
		return i18n.F("Music Assistant findet den %s nicht als Lautsprecher.", board.Short)
	case errors.Is(err, mass.ErrServer), errors.Is(err, mass.ErrBadAnswer):
		return i18n.T("Music Assistant hat einen Fehler gemeldet.")
	case errors.Is(err, airplay.ErrOff):
		return i18n.F("AirPlay ist auf dem %s ausgeschaltet.", board.Short)
	case errors.Is(err, radio.ErrSearchUnavailable):
		return i18n.T("Die Sendersuche ist gerade nicht erreichbar.")
	case errors.Is(err, radio.ErrUnreachable):
		return i18n.T("Der Sender ist gerade nicht erreichbar.")
	case errors.Is(err, music.ErrReplaced):
		return i18n.T("Inzwischen wurde die Wiedergabe geändert.")
	case errors.Is(err, music.ErrNothingPlaying):
		return i18n.T("Es läuft gerade keine Musik.")
	case errors.Is(err, music.ErrUnsupported):
		return i18n.T("Das geht beim Radio nicht.")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return i18n.T("Die Zeit ist abgelaufen.")
	}
	return i18n.T("Das hat nicht geklappt.")
}

// candidatesResult hands candidates back to the model so it asks which one is meant.
func (r *Runner) candidatesResult(what string, cands []string) map[string]any {
	if len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}
	return map[string]any{
		"played":     false,
		"candidates": cands,
		"result": fmt.Sprintf("Mehrere %s passen: %s. Frage nach, welcher gemeint ist. %s",
			what, strings.Join(cands, "; "), r.musicNow()),
	}
}

func (r *Runner) noMusic() map[string]any {
	return errResult("Musik ist auf diesem Gerät nicht verfügbar; %s.", nothingPlays)
}

func (r *Runner) radioPlay(ctx context.Context, name, target string, st *turnState) map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errResult("Welcher Sender? Es fehlt der Name. %s", r.musicNow())
	}
	target = strings.TrimSpace(target)
	var played, on string
	var cands []string
	var err error
	if target == "" {
		played, cands, err = r.music.RadioPlay(ctx, name)
	} else {
		played, on, cands, err = r.music.RadioPlayOn(ctx, target, name)
	}
	switch {
	case errors.Is(err, music.ErrStarting) && played != "":
		// Started, but no sound yet: it may still fail (P3-R13).
		st.acted = true
		return okResult("played", played, "result", "startet"+onText(on)+": "+played+" (noch kein Ton; kann einen Moment dauern)")
	case err != nil:
		return r.musicFailed(err)
	case played != "":
		st.acted = true
		return okResult("played", played, "result", "spielt jetzt"+onText(on)+": "+played)
	case len(cands) > 0:
		return r.candidatesResult("Sender", cands)
	}
	return errResult("Keinen Sender namens %q gefunden. %s", name, r.musicNow())
}

// onText is " auf <speaker>" for music that plays elsewhere.
func onText(on string) string {
	if on == "" {
		return ""
	}
	return " auf " + on
}

// musicStopOn ends the music on another speaker or group.
func (r *Runner) musicStopOn(ctx context.Context, target string, st *turnState) map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	on, err := r.music.StopOn(ctx, target)
	switch {
	case errors.Is(err, music.ErrNothingPlaying):
		return errResult("Auf %s läuft gerade nichts über Music Assistant.", on)
	case err != nil:
		return r.musicFailed(err)
	}
	st.acted = true
	st.dismissals++ // the silence says it
	return okResult("result", "Auf "+on+" beendet.")
}

// songPlay searches Music Assistant for track and/or artist and plays the hit on the device (P6-R6).
func (r *Runner) songPlay(ctx context.Context, track, artist, target string, st *turnState) map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	track, artist = strings.TrimSpace(track), strings.TrimSpace(artist)
	if track == "" && artist == "" {
		return errResult("Es fehlt ein Titel oder ein Künstler. %s", r.musicNow())
	}
	target = strings.TrimSpace(target)
	var played, on string
	var cands []string
	var err error
	if target == "" {
		played, cands, err = r.music.SongPlay(ctx, track, artist)
	} else {
		played, on, cands, err = r.music.SongPlayOn(ctx, target, track, artist)
	}
	switch {
	case errors.Is(err, music.ErrStarting) && played != "":
		// Asked for, its audio not there yet: the radio may still play meanwhile (P6-R6).
		st.acted = true
		return okResult("played", played, "result", "startet"+onText(on)+": "+played+" (noch kein Ton; kann einen Moment dauern)")
	case err != nil:
		return r.musicFailed(err)
	case played != "":
		st.acted = true
		return okResult("played", played, "result", "spielt jetzt"+onText(on)+": "+played)
	case len(cands) > 0:
		return r.candidatesResult("Treffer", cands)
	}
	return errResult("Dazu habe ich nichts gefunden. %s", r.musicNow())
}

// musicControl runs pause, resume, next or stop.
func (r *Runner) musicControl(ctx context.Context, name string, st *turnState) map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	if name == "music_pause" {
		if _, playing := r.music.Now(); !playing {
			return okResult("result", "Es gibt nichts zu pausieren. "+r.musicNow())
		}
	}
	var f func(context.Context) error
	switch name {
	case "music_pause":
		f = r.music.Pause
	case "music_resume":
		f = r.music.Resume
	case "music_next":
		f = r.music.Next
	default:
		f = r.music.Stop
	}
	_, playing := r.music.Now()
	err := f(ctx) // also with nothing playing: a station may be about to start
	if name == "music_stop" && !playing {
		st.dismissals++ // a "Stopp" that meant the conversation
		return okResult("result", r.musicNow())
	}
	switch {
	case errors.Is(err, music.ErrPending):
		// Sent, its report not back yet: the command is the answer (I3).
		st.acted = true
		return okResult("result", pendingSentence(name)+" "+r.musicNow())
	case err != nil:
		return r.musicFailed(err)
	}
	st.acted = true
	if name == "music_stop" {
		st.dismissals++ // the silence says it
	}
	return okResult("result", r.musicNow())
}

// pendingSentence words a command whose effect was not reported yet (music.Requested):
// spoken and shown the same.
func pendingSentence(tool string) string {
	return music.Requested(strings.TrimPrefix(tool, "music_"))
}

func (r *Runner) musicNowTool() map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	t, playing := r.music.Now()
	res := okResult("playing", playing, "result", r.musicNow())
	if t.Source != "" {
		res["source"] = t.Source
	}
	return res
}

// intArg reads a whole number in [lo, hi]; present is false when the argument is absent.
func intArg(args map[string]any, key string, lo, hi int) (v int, present, ok bool) {
	raw, present := args[key]
	if !present || raw == nil {
		return 0, false, true
	}
	f, ok := argNumber(raw)
	if !ok || f != math.Trunc(f) || f < float64(lo) || f > float64(hi) {
		return 0, true, false
	}
	return int(f), true, true
}

func (r *Runner) volumeSet(args map[string]any, st *turnState) map[string]any {
	if r.music == nil {
		return r.noMusic()
	}
	level, hasLevel, okLevel := intArg(args, "level", 0, music.MaxLevel)
	delta, hasDelta, okDelta := intArg(args, "delta", -3, 3)
	cur := func() string { return fmt.Sprintf("Die Lautstärke bleibt bei %d.", r.music.Volume(nil, nil)) }
	switch {
	case !okLevel:
		return errResult("level muss eine ganze Zahl von 0 bis 10 sein. %s", cur())
	case !okDelta:
		return errResult("delta muss eine ganze Zahl von -3 bis 3 sein. %s", cur())
	case hasLevel == hasDelta:
		return errResult("Gib genau eins an: level oder delta. %s", cur())
	}
	var v int
	if hasLevel {
		v = r.music.Volume(&level, nil)
	} else {
		v = r.music.Volume(nil, &delta)
	}
	st.acted = true
	return okResult("volume", v, "result", fmt.Sprintf("Lautstärke jetzt %d von 10.", v))
}
