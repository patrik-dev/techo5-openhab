package turn

import (
	"context"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// "Stopp" to a question ends the conversation without a word, also when the model takes it for the
// music and none plays.
func TestStopEndsTheConversationSilently(t *testing.T) {
	for _, tool := range []string{"end_conversation", "music_stop"} {
		check := func(path string, e *env, follow bool) {
			t.Helper()
			if follow {
				t.Errorf("%s %s: listens again", path, tool)
			}
			if p := e.voice.played(); len(p) != 0 {
				t.Errorf("%s %s: spoke %v", path, tool, p)
			}
			if rec := e.record(t); rec.Outcome != "dismissed" || rec.Answer != "" {
				t.Errorf("%s %s: %+v", path, tool, rec)
			}
		}
		e, _ := liveEnv(t, &fakeBrain{}, nil, 2*time.Second, func(c *livetest.Conn) {
			if !c.Ready() || !c.AwaitQuestion() {
				return
			}
			c.Hear("Stopp.")
			c.ToolCall("c1", tool, nil)
			c.TurnComplete()
			c.Wait(2 * time.Second)
		})
		e.r.SetMusic(&fakeMusic{})
		check("live", e, e.r.Handle(context.Background(), question, Meta{}))

		e = newEnv(t, &fakeBrain{steps: []step{{reply: calls(heard("Stopp"), fc(tool, nil))}}}, house(), nil)
		e.r.SetMusic(&fakeMusic{})
		check("tts", e, e.r.Handle(context.Background(), wav, Meta{}))
	}
}

func playing() *fakeMusic {
	return &fakeMusic{now: music.Track{Source: "radio", Station: "SWR3"}, playing: true}
}

// Whichever tool the model picks, "Stopp" stops the music, silently; to a question it ends only the
// conversation.
func TestStopStopsTheMusicUnlessItAnswersAQuestion(t *testing.T) {
	for _, c := range []struct {
		tool       string
		follow, on bool
	}{{"music_stop", false, false}, {"end_conversation", false, false}, {"end_conversation", true, true}} {
		m := playing()
		e := newEnv(t, &fakeBrain{steps: []step{{reply: calls(fc(c.tool, nil))}}}, house(), nil)
		e.r.SetMusic(m)
		e.r.Handle(context.Background(), wav, Meta{FollowUp: c.follow})
		if rec := e.record(t); rec.Outcome != "dismissed" || m.playing != c.on || len(e.voice.played()) != 0 {
			t.Errorf("%+v: music on %v, %+v", c, m.playing, rec)
		}
	}
}

// What did not work, or came with another command, is answered.
func TestStopWithSomethingToSayIsAnswered(t *testing.T) {
	failing := playing()
	failing.ctlErr = music.ErrPending
	for name, c := range map[string]struct {
		m     *fakeMusic
		calls []gemini.Call
	}{
		"pending":     {failing, []gemini.Call{fc("music_stop", nil)}},
		"and a timer": {&fakeMusic{}, []gemini.Call{fc("music_stop", nil), fc("timer_list", nil)}},
	} {
		e := newEnv(t, &fakeBrain{steps: []step{{reply: calls(c.calls...)}, {reply: text("Erledigt.")}}}, house(), nil)
		e.r.SetMusic(c.m)
		e.r.Handle(context.Background(), wav, Meta{})
		if rec := e.record(t); rec.Outcome != "ok" || rec.Answer != "Erledigt." || c.m.playing {
			t.Errorf("%s: %+v", name, rec)
		}
	}
}
