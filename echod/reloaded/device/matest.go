package device

import (
	"context"
	"errors"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
)

// maProbe is the part of *mass.Client the connection test uses.
type maProbe interface {
	Info(ctx context.Context) (mass.ServerInfo, error)
	FindPlayer(ctx context.Context, name, id string) (mass.Player, error)
	CloseIdleConnections()
}

// newMATest is api.Options.MATest: a fresh client for the address and token of the form (the run's own
// client keeps the saved ones), asked for its version and for the Show's player (by the set player, else
// by the AirPlay name). The result is one of the fixed sentences; nothing of the error reaches it.
func newMATest(airplayName func() string) func(ctx context.Context, url, token, player string) api.MATestResult {
	return func(ctx context.Context, url, token, player string) api.MATestResult {
		return probeMA(ctx, mass.New(url, token, nil), airplayName(), player)
	}
}

// probeMA asks c; its connections are closed when done, as each test has a client of its own.
func probeMA(ctx context.Context, c maProbe, airplayName, player string) api.MATestResult {
	defer c.CloseIdleConnections()
	info, err := c.Info(ctx)
	if err != nil {
		return maFailure(err)
	}
	// As the watch finds it: the set id, which may also be a name; else the AirPlay name.
	switch {
	case player != "":
		_, err = c.FindPlayer(ctx, "", player)
		if errors.Is(err, mass.ErrPlayerMissing) {
			_, err = c.FindPlayer(ctx, player, "")
		}
	default:
		name := airplayName
		if name == "" {
			name = board.PlayerName
		}
		_, err = c.FindPlayer(ctx, name, "")
	}
	switch {
	case err == nil:
		return api.MAConnected(info.Version, true)
	case errors.Is(err, mass.ErrPlayerMissing), errors.Is(err, mass.ErrPlayerAmbiguous):
		return api.MAConnected(info.Version, false)
	}
	return maFailure(err)
}

func maFailure(err error) api.MATestResult {
	if errors.Is(err, mass.ErrAuth) {
		return api.MARefused()
	}
	return api.MAUnreachable()
}

// airplayPart is api.Options.AirPlay: the receiver's state for the page.
func airplayPart(rcv interface{ State() airplay.State }) func() *api.AirPlay {
	return func() *api.AirPlay {
		return apiAirPlay(rcv.State())
	}
}

// apiAirPlay is the receiver's state as the API tells it.
func apiAirPlay(s airplay.State) *api.AirPlay {
	return &api.AirPlay{Enabled: s.Enabled, Running: s.Running, Mode: s.Mode, ClassicAvailable: s.ClassicAvailable, Error: s.LastError}
}
