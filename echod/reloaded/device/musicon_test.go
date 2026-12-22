package device

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

var speakers = []mass.Player{
	{ID: "dot1", Name: "Echo Dot", QueueID: "dot1", Available: true},
	{ID: "all1", Name: "Überall", QueueID: "all1", Available: true, Members: []string{"show1", "dot1"}},
	{ID: "k1", Name: "Küche oben", QueueID: "k1", Available: true},
	{ID: "k2", Name: "Küche unten", QueueID: "k2", Available: true},
	{ID: "tv", Name: "Fernseher", QueueID: "tv"},
}

func TestPickTarget(t *testing.T) {
	for name, want := range map[string]string{
		"Echo Dot": "dot1", "dot": "dot1", "auf dem Dot": "dot1", "Gruppe überall": "all1", "uberall": "all1", "küche unten": "k2",
		"Küche": "", "Fernseher": "", "Garten": "", "Gruppe": "", "": "", "echo": "",
	} {
		p, err := pickTarget(speakers, name)
		var te *mass.TargetError
		if p.ID != want || (want == "" && (!errors.As(err, &te) || len(te.Names) != 4)) {
			t.Errorf("%q: %q %v", name, p.ID, err)
		}
	}
}

func onCtl(t *testing.T) (*musicCtl, *fakeRecv, *fakeMA) {
	t.Helper()
	c, _, rcv, ma, _ := maCtl(t)
	ma.others = speakers
	ma.results = mass.Results{Tracks: []mass.Item{{URI: "spotify://track/1", Name: "Hello", Artists: []string{"Adele"}}}}
	return c, rcv, ma
}

func TestSongAndRadioOnAnotherSpeaker(t *testing.T) {
	c, _, ma := onCtl(t)
	ctx := context.Background()
	if played, on, _, err := c.SongPlayOn(ctx, "Dot", "Hello", ""); played != "Hello – Adele" || on != "Echo Dot" || err != nil {
		t.Fatalf("%q on %q: %v", played, on, err)
	}
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return []radio.Station{{Name: "SWR3", URL: "http://swr3/live"}}, nil
	}
	if played, on, _, err := c.RadioPlayOn(ctx, "überall", "SWR3"); played != "SWR3" || on != "Überall" || err != nil {
		t.Fatalf("%q on %q: %v", played, on, err)
	}
	if got := ma.got(); !slices.Equal(got, []string{"play dot1 spotify://track/1", "play all1 http://swr3/live"}) {
		t.Errorf("sent %v", got)
	}
	if tr, on := c.Now(); tr.Source != "radio" || !on {
		t.Errorf("the radio here stopped: %+v", tr)
	}
	if _, _, _, err := c.SongPlayOn(ctx, "Garten", "Hello", ""); err == nil {
		t.Error("unknown speaker accepted")
	}
	ma.playErr = mass.ErrServer
	if _, _, _, err := c.SongPlayOn(ctx, "Dot", "Hello", ""); !errors.Is(err, mass.ErrServer) {
		t.Errorf("failed start: %v", err)
	}
}

// The device's own name is the device itself: a station plays here and not over MA.
func TestTargetIsThisDevice(t *testing.T) {
	c, _, ma := onCtl(t)
	c.find = func(context.Context, []config.RadioStation, string) ([]radio.Station, error) {
		return []radio.Station{{Name: "SWR3"}}, nil
	}
	if played, _, _, err := c.RadioPlayOn(context.Background(), "Show", "SWR3"); played != "SWR3" || (err != nil && !errors.Is(err, music.ErrStarting)) {
		t.Fatalf("%q %v", played, err)
	}
	if got := ma.got(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// In a group every command goes to the group's queue; a station played here only leaves it.
func TestCommandsInAGroup(t *testing.T) {
	c, _, ma := onCtl(t)
	ma.group = "all1"
	ma.setState("playing")
	playAirPlay(t, c.player, &idleSource{name: "Lied"})
	_ = c.Pause(context.Background())
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := ma.got(); !slices.Equal(got, []string{"pause all1", "stop all1"}) {
		t.Errorf("sent %v", got)
	}
	if !c.grouped(context.Background()) {
		t.Error("not grouped")
	}
}

func TestStopOn(t *testing.T) {
	c, _, ma := onCtl(t)
	if on, err := c.StopOn(context.Background(), "Dot"); on != "Echo Dot" || !errors.Is(err, music.ErrNothingPlaying) {
		t.Errorf("idle: %q %v", on, err)
	}
	ma.setState("playing")
	if _, err := c.StopOn(context.Background(), "Dot"); err != nil {
		t.Error(err)
	}
	if got := ma.got(); !slices.Equal(got, []string{"stop dot1"}) {
		t.Errorf("sent %v", got)
	}
}

// A station asked for on one device of a group must not stop the music on the others.
func TestStationLeavesTheGroupPlaying(t *testing.T) {
	c, rcv, ma := onCtl(t)
	ma.group = "all1"
	ma.setState("playing")
	playAirPlay(t, c.player, &idleSource{name: "Lied", fromMA: true})
	if _, err := c.PlayStation(context.Background(), radio.Station{Name: "SWR3"}); err != nil && !errors.Is(err, music.ErrStarting) {
		t.Fatal(err)
	}
	if got := ma.got(); len(got) != 0 || rcv.silences() != 1 {
		t.Errorf("sent %v, silenced %d times", got, rcv.silences())
	}
}

// A misheard name stops the only music there is, a group's as one; with none, or two, it is refused.
func TestStopOnMisheardName(t *testing.T) {
	for _, tc := range []struct {
		group   string
		playing []string
		want    []string
	}{
		{"", []string{"dot1"}, []string{"stop dot1"}},
		{"all1", []string{"dot1", "all1"}, []string{"stop all1"}},
		{"", nil, nil},
		{"", []string{"dot1", "k1"}, nil},
	} {
		c, _, ma := onCtl(t)
		ma.others = slices.Clone(speakers)
		for i := range ma.others {
			if slices.Contains(tc.playing, ma.others[i].ID) {
				ma.others[i].State = "playing"
			}
		}
		ma.group = tc.group
		ma.setState("playing")
		_, err := c.StopOn(context.Background(), "Nord")
		var te *mass.TargetError
		if got := ma.got(); !slices.Equal(got, tc.want) || errors.As(err, &te) != (tc.want == nil) {
			t.Errorf("%+v: sent %v, %v", tc, got, err)
		}
	}
}
