package device

import (
	"context"
	"errors"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
)

type fakeProbe struct {
	infoErr, findErr error
	second           bool // the second lookup answers findErr2
	findErr2         error
	names, ids       []string
	closed           bool
}

func (f *fakeProbe) CloseIdleConnections() { f.closed = true }

func (f *fakeProbe) Info(context.Context) (mass.ServerInfo, error) {
	return mass.ServerInfo{Version: "2.5.0"}, f.infoErr
}

func (f *fakeProbe) FindPlayer(_ context.Context, name, id string) (mass.Player, error) {
	f.names, f.ids = append(f.names, name), append(f.ids, id)
	if len(f.names) > 1 && f.second {
		return mass.Player{}, f.findErr2
	}
	return mass.Player{}, f.findErr
}

func TestProbeMA(t *testing.T) {
	secret := errors.New("http://musicassistant.local:8095 token SECRET")
	for _, c := range []struct {
		name string
		p    *fakeProbe
		want api.MATestResult
	}{
		{"known", &fakeProbe{}, api.MAConnected("2.5.0", true)},
		{"unknown player", &fakeProbe{findErr: mass.ErrPlayerMissing}, api.MAConnected("2.5.0", false)},
		{"ambiguous player", &fakeProbe{findErr: mass.ErrPlayerAmbiguous}, api.MAConnected("2.5.0", false)},
		{"token refused", &fakeProbe{infoErr: mass.ErrAuth}, api.MARefused()},
		{"refused at the player", &fakeProbe{findErr: mass.ErrAuth}, api.MARefused()},
		{"unreachable", &fakeProbe{infoErr: mass.ErrNetwork}, api.MAUnreachable()},
		{"server error", &fakeProbe{infoErr: &mass.ServerError{Status: 500}}, api.MAUnreachable()},
		{"odd error", &fakeProbe{infoErr: secret}, api.MAUnreachable()},
		{"odd error at the player", &fakeProbe{findErr: secret}, api.MAUnreachable()},
	} {
		if got := probeMA(context.Background(), c.p, "Küche", ""); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if !c.p.closed {
			t.Errorf("%s: the test's connections left open", c.name)
		}
	}
}

func TestProbeMAPlayerLookup(t *testing.T) {
	p := &fakeProbe{}
	probeMA(context.Background(), p, "Küche", "")
	if len(p.names) != 1 || p.names[0] != "Küche" || p.ids[0] != "" {
		t.Errorf("by the AirPlay name: %v %v", p.names, p.ids)
	}
	p = &fakeProbe{}
	probeMA(context.Background(), p, "", "")
	if p.names[0] != board.PlayerName {
		t.Errorf("empty name: %v", p.names)
	}
	// A set player is an id first, then a name.
	p = &fakeProbe{findErr: mass.ErrPlayerMissing, second: true}
	if got := probeMA(context.Background(), p, "Küche", "ap1234"); !got.PlayerFound {
		t.Errorf("found by name: %+v", got)
	}
	if len(p.names) != 2 || p.ids[0] != "ap1234" || p.names[1] != "ap1234" {
		t.Errorf("lookups: %v %v", p.names, p.ids)
	}
}

func TestMATestWithoutServer(t *testing.T) {
	// A refused address (not private) never leaves the device: the client has none to dial.
	got := newMATest(func() string { return "Echo Show" })(context.Background(), "http://8.8.8.8:8095", "t", "")
	if got != api.MAUnreachable() {
		t.Errorf("%+v", got)
	}
}

type fakeState struct{ s airplay.State }

func (f fakeState) State() airplay.State { return f.s }

func TestAirPlayPart(t *testing.T) {
	a := airplayPart(fakeState{airplay.State{Enabled: true, Running: true, Mode: "classic", ClassicAvailable: true, LastError: "x"}})()
	if a == nil || !a.Enabled || !a.Running || a.Mode != "classic" || !a.ClassicAvailable || a.Error != "x" {
		t.Errorf("%+v", a)
	}
}

// A lookup that runs into the test's deadline is "nicht erreichbar", not a failure of the page.
func TestProbeMADeadline(t *testing.T) {
	p := &fakeProbe{infoErr: context.DeadlineExceeded}
	if got := probeMA(context.Background(), p, "Küche", ""); got != api.MAUnreachable() {
		t.Errorf("%+v", got)
	}
	p = &fakeProbe{findErr: context.DeadlineExceeded}
	if got := probeMA(context.Background(), p, "Küche", ""); got != api.MAUnreachable() {
		t.Errorf("%+v", got)
	}
}
