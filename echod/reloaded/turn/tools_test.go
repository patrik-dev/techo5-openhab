package turn

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
)

func TestCheckCommand(t *testing.T) {
	cases := []struct {
		typ, cmd, want string // want "" = refused
	}{
		{"Switch", "ON", "ON"},
		{"Switch", "off", "OFF"},
		{"Switch", " ON ", "ON"},
		{"Switch", "UP", ""},
		{"Switch", "50", ""},
		{"Switch", "TOGGLE", ""},
		{"Dimmer", "ON", "ON"},
		{"Dimmer", "0", "0"},
		{"Dimmer", "100", "100"},
		{"Dimmer", "050", "50"},
		{"Dimmer", "101", ""},
		{"Dimmer", "-1", ""},
		{"Dimmer", "50.5", ""},
		{"Dimmer", "50%", ""},
		{"Dimmer", "UP", ""},
		{"Dimmer", "INCREASE", ""},
		{"Dimmer", "", ""},
		{"Rollershutter", "UP", "UP"},
		{"Rollershutter", "down", "DOWN"},
		{"Rollershutter", "STOP", "STOP"},
		{"Rollershutter", "30", "30"},
		{"Rollershutter", "ON", ""},
		{"Rollershutter", "1000", ""},
		{"Color", "OFF", "OFF"},
		{"Color", "70", "70"},
		{"Color", "120,100,100", ""},
		{"Color", "UP", ""},
		{"Number", "21.5", "21.5"},
		{"Number", "-3", "-3"},
		{"Number", "7", "7"},
		{"Number", "ON", ""},
		{"Number", "NaN", ""},
		{"Number", "Inf", ""},
		{"Number", "1e9", ""},
		{"Number", "0x10", ""},
		{"Number", "21,5", ""},
		{"Number:Power", "12.5", "12.5"},
		{"Number:Temperature", "UP", ""},
		{"Group", "ON", ""},
		{"Contact", "OPEN", ""},
		{"String", "hallo", ""},
		{"DateTime", "2026-01-01", ""},
		{"Player", "PLAY", ""},
		{"", "ON", ""},
	}
	for _, c := range cases {
		got, reason := checkCommand(c.typ, c.cmd)
		if got != c.want {
			t.Errorf("checkCommand(%q, %q) = %q (%s), want %q", c.typ, c.cmd, got, reason, c.want)
		}
		if c.want == "" && reason == "" {
			t.Errorf("checkCommand(%q, %q): refusal without reason", c.typ, c.cmd)
		}
	}
}

func toolRunner(t *testing.T, h *fakeHouse, voiceItems []string) *Runner {
	t.Helper()
	r := NewRunner(&fakeBrain{}, h, timer.New(stillClock{}, nil), &fakeVoice{}, nil, voiceItems, t.TempDir())
	if err := r.ensureItems(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNoSendAfterDeadline(t *testing.T) {
	h := house()
	r := toolRunner(t, h, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	var st turnState
	res := r.exec(ctx, send("Licht_Wohnzimmer", "ON"), &st)
	if len(h.sent()) != 0 {
		t.Fatalf("sent after deadline: %v", h.sent())
	}
	if res["error"] == nil || st.acted {
		t.Errorf("result %v, acted %v", res, st.acted)
	}
}

func TestSendAcceptsNumberArgument(t *testing.T) {
	h := house()
	r := toolRunner(t, h, nil)
	var st turnState
	res := r.exec(context.Background(), fc("send_command", map[string]any{"item": "Dimmer_Flur", "command": float64(40)}), &st)
	if res["ok"] != true || len(h.sent()) != 1 || h.sent()[0] != "Dimmer_Flur=40" || !st.acted {
		t.Fatalf("res %v sends %v", res, h.sent())
	}
}

func TestSendRefusesExplicitGroup(t *testing.T) {
	h := house()
	r := toolRunner(t, h, []string{"gDemoRaum"})
	var st turnState
	res := r.exec(context.Background(), send("gDemoRaum", "ON"), &st)
	if res["error"] == nil || len(h.sent()) != 0 {
		t.Fatalf("group switched: %v %v", res, h.sent())
	}
}

func TestSendRefusesNameCaseVariant(t *testing.T) {
	h := house()
	r := toolRunner(t, h, nil)
	var st turnState
	res := r.exec(context.Background(), send("licht_wohnzimmer", "ON"), &st)
	if !strings.Contains(respText(gemini.Result{Response: res}), "nicht freigegeben") || len(h.sent()) != 0 {
		t.Fatalf("res %v sends %v", res, h.sent())
	}
}

func TestSendErrorsAreReported(t *testing.T) {
	for _, c := range []struct {
		err      error
		downFlag bool
	}{
		{openhab.ErrUnreachable, true},
		{openhab.ErrUnauthorized, true},
		{openhab.ErrNoItem, false},
		{context.Canceled, false},
	} {
		h := house()
		h.sendErr = c.err
		r := toolRunner(t, h, nil)
		var st turnState
		res := r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st)
		if res["error"] == nil || st.acted || st.openhabDown != c.downFlag {
			t.Errorf("%v: res %v acted %v down %v", c.err, res, st.acted, st.openhabDown)
		}
	}
}

func TestGetState(t *testing.T) {
	h := house()
	r := toolRunner(t, h, []string{"Licht_Wohnzimmer"})
	var st turnState
	res := r.exec(context.Background(), fc("get_state", map[string]any{"item": "Licht_Wohnzimmer"}), &st)
	if res["state"] != "OFF" {
		t.Errorf("res %v", res)
	}
	res = r.exec(context.Background(), fc("get_state", map[string]any{"item": "Garage_Tor"}), &st)
	if !strings.Contains(respText(gemini.Result{Response: res}), "nicht freigegeben") || h.itemCalls != 1 {
		t.Errorf("res %v, item calls %d", res, h.itemCalls)
	}
	if st.acted {
		t.Error("get_state counted as action")
	}
}

func TestTimerToolErrors(t *testing.T) {
	r := toolRunner(t, house(), nil)
	var st turnState
	if res := r.exec(context.Background(), fc("timer_start", map[string]any{"name": "Tee", "seconds": float64(0)}), &st); res["error"] == nil {
		t.Errorf("zero duration accepted: %v", res)
	}
	if res := r.exec(context.Background(), fc("timer_start", map[string]any{"name": "Tee", "seconds": float64(90000)}), &st); res["error"] == nil {
		t.Errorf("25 h accepted: %v", res)
	}
	if res := r.exec(context.Background(), fc("timer_start", map[string]any{"name": "Tee", "seconds": float64(60)}), &st); res["ok"] != true {
		t.Errorf("start: %v", res)
	}
	if res := r.exec(context.Background(), fc("timer_start", map[string]any{"name": "Tee", "seconds": float64(60)}), &st); res["error"] == nil {
		t.Errorf("duplicate accepted: %v", res)
	}
	if res := r.exec(context.Background(), fc("timer_cancel", map[string]any{"name": "Kaffee"}), &st); res["error"] == nil {
		t.Errorf("cancel unknown: %v", res)
	}
	if res := r.exec(context.Background(), fc("timer_cancel", map[string]any{"name": "Tee"}), &st); res["ok"] != true {
		t.Errorf("cancel: %v", res)
	}
	if len(r.timers.List()) != 0 {
		t.Error("timer still running")
	}
}

func TestUnknownTool(t *testing.T) {
	r := toolRunner(t, house(), nil)
	var st turnState
	if res := r.exec(context.Background(), fc("delete_everything", nil), &st); res["error"] == nil {
		t.Errorf("unknown tool: %v", res)
	}
}

// fakeMusic is a turn.Music that plays nothing; it records what was asked.
type fakeMusic struct {
	radioPlayed string
	radioCands  []string
	radioErr    error
	songPlayed  string
	songCands   []string
	songErr     error
	ctlErr      error
	volume      int
	now         music.Track
	playing     bool
	calls       []string
}

func (m *fakeMusic) RadioPlay(_ context.Context, name string) (string, []string, error) {
	m.calls = append(m.calls, "radio "+name)
	if m.radioErr == nil && m.radioPlayed != "" {
		m.now, m.playing = music.Track{Source: "radio", Station: m.radioPlayed}, true
	}
	return m.radioPlayed, m.radioCands, m.radioErr
}

func (m *fakeMusic) SongPlay(_ context.Context, track, artist string) (string, []string, error) {
	m.calls = append(m.calls, "song "+track+"/"+artist)
	if m.songErr == nil && m.songPlayed != "" {
		m.now, m.playing = music.Track{Source: "airplay", Title: m.songPlayed, FromMA: true}, true
	}
	return m.songPlayed, m.songCands, m.songErr
}

func (m *fakeMusic) SongPlayOn(_ context.Context, target, track, artist string) (string, string, []string, error) {
	m.calls = append(m.calls, "song "+track+"/"+artist+" on "+target)
	return m.songPlayed, "Echo " + target, m.songCands, m.songErr
}

func (m *fakeMusic) RadioPlayOn(_ context.Context, target, name string) (string, string, []string, error) {
	m.calls = append(m.calls, "radio "+name+" on "+target)
	return m.radioPlayed, "Echo " + target, m.radioCands, m.radioErr
}

func (m *fakeMusic) StopOn(_ context.Context, target string) (string, error) {
	m.calls = append(m.calls, "stop on "+target)
	return "Echo " + target, m.ctlErr
}

func (m *fakeMusic) Pause(context.Context) error { m.calls = append(m.calls, "pause"); return m.ctlErr }
func (m *fakeMusic) Resume(context.Context) error {
	m.calls = append(m.calls, "resume")
	return m.ctlErr
}
func (m *fakeMusic) Next(context.Context) error { m.calls = append(m.calls, "next"); return m.ctlErr }
func (m *fakeMusic) Stop(context.Context) error {
	m.calls = append(m.calls, "stop")
	m.now, m.playing = music.Track{}, false
	return m.ctlErr
}

func (m *fakeMusic) Volume(level, delta *int) int {
	v := m.volume
	if level != nil {
		v = *level
	}
	if delta != nil {
		v += *delta
	}
	m.volume = max(0, min(10, v))
	return m.volume
}

func (m *fakeMusic) Now() (music.Track, bool) { return m.now, m.playing }

func musicRunner(t *testing.T, m Music) *Runner {
	t.Helper()
	r := NewRunner(&fakeBrain{}, house(), timer.New(stillClock{}, nil), &fakeVoice{}, nil, nil, t.TempDir())
	r.SetMusic(m)
	return r
}

func resText(res map[string]any) string { return respText(gemini.Result{Response: res}) }

func TestRadioAmbiguousReturnsCandidates(t *testing.T) {
	m := &fakeMusic{radioCands: []string{"Radio Bob", "Radio Bob Metal", "Radio Bob Rock"}}
	r := musicRunner(t, m)
	var st turnState
	res := r.exec(context.Background(), fc("radio_play", map[string]any{"name": "Bob"}), &st)
	s := resText(res)
	if m.playing || !strings.Contains(s, "Radio Bob Metal") || !strings.Contains(s, "nichts wird abgespielt") || st.acted {
		t.Fatalf("res %v playing %v acted %v", res, m.playing, st.acted)
	}
}

func TestRadioUnknownNothingPlayed(t *testing.T) {
	m := &fakeMusic{}
	r := musicRunner(t, m)
	var st turnState
	res := r.exec(context.Background(), fc("radio_play", map[string]any{"name": "Gibtsnicht FM"}), &st)
	s := resText(res)
	if res["error"] == nil || !strings.Contains(s, "nichts wird abgespielt") || m.playing {
		t.Fatalf("res %v", res)
	}
	m = &fakeMusic{radioErr: radio.ErrUnreachable}
	res = musicRunner(t, m).exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &st)
	if !strings.Contains(resText(res), "Der Sender ist gerade nicht erreichbar.") {
		t.Fatalf("unreachable: %v", res)
	}
}

func TestRadioPlays(t *testing.T) {
	m := &fakeMusic{radioPlayed: "SWR3"}
	r := musicRunner(t, m)
	var st turnState
	res := r.exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &st)
	if res["ok"] != true || !strings.Contains(resText(res), "spielt jetzt: SWR3") || !st.acted {
		t.Fatalf("res %v acted %v", res, st.acted)
	}
}

func TestVolumeRelativeAndClamp(t *testing.T) {
	m := &fakeMusic{volume: 10}
	r := musicRunner(t, m)
	var st turnState
	res := r.exec(context.Background(), fc("volume_set", map[string]any{"delta": float64(1)}), &st)
	if res["ok"] != true || res["volume"] != 10 || !strings.Contains(resText(res), "10") {
		t.Fatalf("res %v", res)
	}
	res = r.exec(context.Background(), fc("volume_set", map[string]any{"delta": float64(-1)}), &st)
	if res["volume"] != 9 {
		t.Fatalf("res %v", res)
	}
	res = r.exec(context.Background(), fc("volume_set", map[string]any{"level": float64(3)}), &st)
	if res["volume"] != 3 {
		t.Fatalf("res %v", res)
	}
	for _, bad := range []map[string]any{{}, {"level": float64(11)}, {"delta": float64(4)}, {"level": float64(2.5)}, {"level": float64(3), "delta": float64(1)}} {
		if res := r.exec(context.Background(), fc("volume_set", bad), &st); res["error"] == nil || m.volume != 3 {
			t.Errorf("%v accepted: %v (volume %d)", bad, res, m.volume)
		}
	}
}

func TestMusicControlTools(t *testing.T) {
	m := &fakeMusic{now: music.Track{Source: "radio", Station: "SWR3", Title: "Song"}, playing: true}
	r := musicRunner(t, m)
	var st turnState
	for _, name := range []string{"music_pause", "music_resume", "music_now", "music_stop"} {
		if res := r.exec(context.Background(), fc(name, nil), &st); res["ok"] != true {
			t.Errorf("%s: %v", name, res)
		}
	}
	m.ctlErr = music.ErrUnsupported
	m.now, m.playing = music.Track{Source: "radio", Station: "SWR3"}, true
	if res := r.exec(context.Background(), fc("music_next", nil), &st); res["error"] == nil || !strings.Contains(resText(res), "SWR3") {
		t.Errorf("next on radio: %v", res)
	}
	m.ctlErr = music.ErrNothingPlaying
	m.playing = false
	if res := r.exec(context.Background(), fc("music_pause", nil), &st); !strings.Contains(resText(res), "nichts wird abgespielt") {
		t.Errorf("pause on nothing: %v", res)
	}
}

// Next with a sender on AirPlay is the sender's to do: the sentence says so; on the radio it stays
// the radio's sentence.
func TestAirPlayNextUnsupportedSentence(t *testing.T) {
	m := &fakeMusic{now: music.Track{Source: "airplay", Title: "Lied", Sender: "Handy"}, playing: true, ctlErr: music.ErrUnsupported}
	r := musicRunner(t, m)
	var st turnState
	res := r.exec(context.Background(), fc("music_next", nil), &st)
	if res["error"] == nil || !strings.Contains(resText(res), "Nächstes Lied geht hier nur am Handy.") {
		t.Fatalf("next on airplay: %v", res)
	}
	if got := MusicSentenceFor(music.ErrUnsupported, "airplay"); got != "Nächstes Lied geht hier nur am Handy." {
		t.Errorf("airplay: %q", got)
	}
	if got := MusicSentenceFor(music.ErrUnsupported, "radio"); got != "Das geht beim Radio nicht." {
		t.Errorf("radio: %q", got)
	}
	if got := MusicSentenceFor(music.ErrNothingPlaying, "airplay"); got != "Es läuft gerade keine Musik." {
		t.Errorf("nothing playing: %q", got)
	}
}

func TestMusicToolsWithoutMusic(t *testing.T) {
	r := NewRunner(&fakeBrain{}, house(), nil, &fakeVoice{}, nil, nil, t.TempDir())
	if res := r.exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &turnState{}); res["error"] == nil {
		t.Fatalf("res %v", res)
	}
}

func TestMusicToolsWorkWithoutOpenHABPermission(t *testing.T) {
	h := house()
	h.itemsErr = openhab.ErrUnreachable // no item list, no allow-list at all
	m := &fakeMusic{radioPlayed: "SWR3"}
	r := NewRunner(&fakeBrain{}, h, nil, &fakeVoice{}, nil, []string{"Licht_Wohnzimmer"}, t.TempDir())
	r.SetMusic(m)
	var st turnState
	if res := r.exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &st); res["ok"] != true {
		t.Fatalf("radio: %v", res)
	}
	if res := r.exec(context.Background(), fc("volume_set", map[string]any{"level": float64(5)}), &st); res["ok"] != true {
		t.Fatalf("volume: %v", res)
	}
	if st.openhabDown {
		t.Error("music tool touched openHAB")
	}
}

// The old Spotify tool is gone; only song_play (through Music Assistant) names Spotify, so the
// model picks it when someone says "auf Spotify".
func TestNoSpotifyToolOffered(t *testing.T) {
	for _, tl := range tools {
		if tl.Name != "song_play" && strings.Contains(strings.ToLower(tl.Name+" "+tl.Description), "spotify") {
			t.Errorf("tool %s still names Spotify", tl.Name)
		}
	}
	r := musicRunner(t, &fakeMusic{})
	if res := r.exec(context.Background(), fc("spotify_"+"play", map[string]any{"track": "x"}), &turnState{}); res["error"] == nil {
		t.Errorf("the old Spotify tool still runs: %v", res)
	}
}

func TestSongPlayToolSchema(t *testing.T) {
	var tl *gemini.Tool
	for i := range tools {
		if tools[i].Name == "song_play" {
			tl = &tools[i]
		}
	}
	if tl == nil {
		t.Fatal("no song_play tool")
	}
	if !strings.Contains(tl.Description, "Music Assistant") || !strings.Contains(tl.Description, "Spotify") {
		t.Errorf("description %q", tl.Description)
	}
	props, _ := tl.Parameters["properties"].(map[string]any)
	if props["track"] == nil || props["artist"] == nil || props["target"] == nil || len(props) != 3 {
		t.Errorf("properties %v", tl.Parameters)
	}
	if req, ok := tl.Parameters["required"]; ok && len(req.([]string)) != 0 {
		t.Errorf("required %v", req)
	}
	for _, rules := range []string{rules, liveRules} {
		if !strings.Contains(rules, "song_play") {
			t.Error("the prompt does not name song_play")
		}
	}
	have := false
	for _, l := range liveTools {
		have = have || l.Name == "song_play"
	}
	if !have {
		t.Error("live tools lack song_play")
	}
}

// song_play: what plays, what starts, candidates, nothing found, and nothing asked without a title
// or an artist.
func TestSongPlayResults(t *testing.T) {
	m := &fakeMusic{songPlayed: "Hello – Adele"}
	var st turnState
	res := musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"track": " Hello ", "artist": "Adele"}), &st)
	if res["ok"] != true || !strings.Contains(resText(res), "spielt jetzt: Hello – Adele") || !st.acted || m.calls[0] != "song Hello/Adele" {
		t.Fatalf("plays: %v %v", res, m.calls)
	}
	m = &fakeMusic{songPlayed: "Hello – Adele", songErr: music.ErrStarting}
	st = turnState{}
	res = musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"track": "Hello"}), &st)
	if s := resText(res); res["ok"] != true || !strings.Contains(s, "startet: Hello – Adele") || strings.Contains(s, "spielt jetzt") || !st.acted {
		t.Fatalf("starting: %v", res)
	}
	m = &fakeMusic{songCands: []string{"Hello – Adele", "Hello – Lionel Richie"}, now: music.Track{Source: "radio", Station: "SWR3"}, playing: true}
	st = turnState{}
	res = musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"track": "Hello"}), &st)
	if s := resText(res); !strings.Contains(s, "Lionel Richie") || !strings.Contains(s, "SWR3") || st.acted {
		t.Fatalf("candidates: %v", res)
	}
	m = &fakeMusic{now: music.Track{Source: "radio", Station: "SWR3"}, playing: true}
	res = musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"artist": "Gibtsnicht"}), &turnState{})
	if s := resText(res); res["error"] == nil || !strings.Contains(s, "Dazu habe ich nichts gefunden.") || !strings.Contains(s, "SWR3") {
		t.Fatalf("nothing: %v", res)
	}
	m = &fakeMusic{}
	res = musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"track": " "}), &turnState{})
	if res["error"] == nil || len(m.calls) != 0 {
		t.Fatalf("empty: %v %v", res, m.calls)
	}
}

// The sentences for Music Assistant and AirPlay: fixed German, without details of the error.
func TestMASentences(t *testing.T) {
	for err, want := range map[error]string{
		mass.ErrNotConfigured:                     "Music Assistant ist noch nicht eingerichtet.",
		mass.ErrNetwork:                           "Music Assistant ist gerade nicht erreichbar.",
		mass.ErrAuth:                              "Music Assistant lehnt den Zugang ab – trag den Token auf der Webseite neu ein.",
		mass.ErrPlayerMissing:                     "Music Assistant findet den " + board.Short + " nicht als Lautsprecher.",
		mass.ErrPlayerAmbiguous:                   "Music Assistant findet den " + board.Short + " nicht als Lautsprecher.",
		mass.ErrServer:                            "Music Assistant hat einen Fehler gemeldet.",
		&mass.ServerError{Status: 500, Code: "x"}: "Music Assistant hat einen Fehler gemeldet.",
		mass.ErrBadAnswer:                         "Music Assistant hat einen Fehler gemeldet.",
		airplay.ErrOff:                            "AirPlay ist auf dem " + board.Short + " ausgeschaltet.",
	} {
		if got := musicSentence(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
		m := &fakeMusic{songErr: err, now: music.Track{Source: "radio", Station: "SWR3"}, playing: true}
		res := musicRunner(t, m).exec(context.Background(), fc("song_play", map[string]any{"track": "x"}), &turnState{})
		if s := resText(res); res["error"] == nil || !strings.Contains(s, want) || !strings.Contains(s, "SWR3") {
			t.Errorf("%v: %v", err, res)
		}
	}
	if got := musicSentence(errors.Join(mass.ErrNetwork)); got != "Music Assistant ist gerade nicht erreichbar." {
		t.Errorf("wrapped: %q", got)
	}
}

func TestLiveToolsIncludeMusic(t *testing.T) {
	want := []string{"radio_play", "song_play", "music_pause", "music_resume", "music_next", "music_stop", "volume_set", "music_now"}
	have := map[string]bool{}
	for _, tl := range liveTools {
		have[tl.Name] = true
		if tl.Description == "" {
			t.Errorf("%s has no description", tl.Name)
		}
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("live tools lack %s", n)
		}
	}
}

func TestRadioStartingAndSearchDown(t *testing.T) {
	m := &fakeMusic{radioPlayed: "SWR3", radioErr: music.ErrStarting}
	var st turnState
	res := musicRunner(t, m).exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &st)
	if s := resText(res); res["ok"] != true || !strings.Contains(s, "startet: SWR3") || strings.Contains(s, "spielt jetzt") || !st.acted {
		t.Fatalf("starting: %v", res)
	}
	m = &fakeMusic{radioErr: radio.ErrSearchUnavailable}
	res = musicRunner(t, m).exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &turnState{})
	if s := resText(res); res["error"] == nil || !strings.Contains(s, "Die Sendersuche ist gerade nicht erreichbar.") || !strings.Contains(s, "nichts wird abgespielt") {
		t.Fatalf("search down: %v", res)
	}
}

func TestPauseWithNothingPlayingAsksNobody(t *testing.T) {
	for _, m := range []*fakeMusic{
		{},
		{now: music.Track{Source: "airplay", Title: "x"}, playing: false}, // already paused
	} {
		var st turnState
		res := musicRunner(t, m).exec(context.Background(), fc("music_pause", nil), &st)
		if len(m.calls) != 0 || res["ok"] != true || st.acted {
			t.Errorf("res %v calls %v acted %v", res, m.calls, st.acted)
		}
	}
}

// A pause or next whose report is not back yet is answered from the command, with what
// plays (I3).
func TestControlPendingWorded(t *testing.T) {
	for tool, want := range map[string]string{
		"music_pause":  "Pause angefordert.",
		"music_next":   "Nächster Titel angefordert.",
		"music_resume": "Fortsetzen angefordert.",
	} {
		m := &fakeMusic{ctlErr: music.ErrPending, now: music.Track{Source: "airplay", Title: "Eins", Artist: "A"}, playing: true}
		var st turnState
		res := musicRunner(t, m).exec(context.Background(), fc(tool, nil), &st)
		if s := resText(res); res["ok"] != true || !strings.Contains(s, want) || !strings.Contains(s, "Eins") || !st.acted {
			t.Errorf("%s: %v acted %v", tool, res, st.acted)
		}
	}
}

// The pending wording says what was asked for, never that it happened ("angehalten").
func TestPendingSentenceWording(t *testing.T) {
	for tool, want := range map[string]string{"music_pause": "Pause angefordert.", "music_resume": "Fortsetzen angefordert."} {
		m := &fakeMusic{ctlErr: music.ErrPending, now: music.Track{Source: "airplay", Title: "Eins"}, playing: true}
		res := musicRunner(t, m).exec(context.Background(), fc(tool, nil), &turnState{})
		s := resText(res)
		if !strings.Contains(s, want) || strings.Contains(s, "angehalten") || strings.Contains(s, "fortgesetzt") {
			t.Errorf("%s: %q", tool, s)
		}
	}
}

// A station replaced or stopped while it started, and a search cut off by the turn's time, have
// their own sentences, not "unreachable".
func TestRadioReplacedAndTimeoutSentences(t *testing.T) {
	for err, want := range map[error]string{
		music.ErrReplaced:        "Inzwischen wurde die Wiedergabe geändert.",
		context.DeadlineExceeded: "Die Zeit ist abgelaufen.",
		context.Canceled:         "Die Zeit ist abgelaufen.",
	} {
		m := &fakeMusic{radioErr: err, now: music.Track{Source: "airplay", Title: "Eins"}, playing: true}
		res := musicRunner(t, m).exec(context.Background(), fc("radio_play", map[string]any{"name": "SWR3"}), &turnState{})
		if s := resText(res); !strings.Contains(s, want) || strings.Contains(s, "nicht erreichbar") || !strings.Contains(s, "Eins") {
			t.Errorf("%v: %q", err, s)
		}
	}
}
