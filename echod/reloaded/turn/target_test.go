package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

func TestMusicOnAnotherSpeaker(t *testing.T) {
	unknown := &mass.TargetError{Names: []string{"Echo Dot", "Überall"}}
	for _, c := range []struct {
		tool  string
		args  map[string]any
		m     *fakeMusic
		call  string
		says  string
		fails bool
	}{
		{"song_play", map[string]any{"track": "Hello", "target": " Dot "}, &fakeMusic{songPlayed: "Hello – Adele"}, "song Hello/ on Dot", "spielt jetzt auf Echo Dot: Hello – Adele", false},
		{"song_play", map[string]any{"track": "Hello", "target": "Dot"}, &fakeMusic{songPlayed: "Hello – Adele", songErr: music.ErrStarting}, "song Hello/ on Dot", "startet auf Echo Dot: Hello – Adele", false},
		{"song_play", map[string]any{"track": "Hello", "target": "Bad"}, &fakeMusic{songErr: unknown}, "song Hello/ on Bad", "Es gibt: Echo Dot, Überall.", true},
		{"radio_play", map[string]any{"name": "SWR3", "target": "Dot"}, &fakeMusic{radioPlayed: "SWR3"}, "radio SWR3 on Dot", "spielt jetzt auf Echo Dot: SWR3", false},
		{"music_stop", map[string]any{"target": "Dot"}, &fakeMusic{}, "stop on Dot", "Auf Echo Dot beendet.", false},
		{"music_stop", map[string]any{"target": "Dot"}, &fakeMusic{ctlErr: music.ErrNothingPlaying}, "stop on Dot", "Auf Echo Dot läuft gerade nichts", true},
	} {
		var st turnState
		res := musicRunner(t, c.m).exec(context.Background(), fc(c.tool, c.args), &st)
		if (res["error"] != nil) != c.fails || !strings.Contains(resText(res), c.says) || len(c.m.calls) != 1 || c.m.calls[0] != c.call || st.acted == c.fails {
			t.Errorf("%s %v: %v, calls %v", c.tool, c.args, res, c.m.calls)
		}
		if st.dismissed() != (c.tool == "music_stop" && !c.fails) {
			t.Errorf("%s %v: dismissed %v", c.tool, c.args, st.dismissed())
		}
	}
}
