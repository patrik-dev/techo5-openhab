package share

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

// Updater is this device's own update (update.Installer).
type Updater interface {
	State() update.State
	Start(ctx context.Context, tag string) error
}

// updateAsk is what a device of the group asks: to update to Tag, or only how it stands.
type updateAsk struct {
	Tag string `json:"tag,omitempty"`
}

// SetUpdater lets the devices of the group ask this one, running version, to update. Before Run.
func (s *Sync) SetUpdater(version string, u Updater) { s.version, s.updater = version, u }

// UpdateAddrs are the devices that may be of the group; none while this one shares nothing.
func (s *Sync) UpdateAddrs() []string {
	if len(s.groupKey()) == 0 {
		return nil
	}
	return s.addrs()
}

func (s *Sync) groupKey() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Key
}

// UpdatePeer asks the device at addr. Only a device with the group's key can ask or answer; which program
// is installed is never said, only which published version.
func (s *Sync) UpdatePeer(ctx context.Context, addr, tag string) (update.Peer, error) {
	var p update.Peer
	key := s.groupKey()
	if len(key) == 0 {
		return p, errors.New("share: no group")
	}
	box, err := seal(key, "update", updateAsk{tag})
	if err != nil {
		return p, err
	}
	b, _ := json.Marshal(envelope{Kind: "update", ID: name("group", key), Box: box})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+Path, bytes.NewReader(b))
	if err != nil {
		return p, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultTransport.RoundTrip(req) // ctx is the bound: the other device asks GitHub first
	if err != nil {
		return p, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return p, fmt.Errorf("share: status %d", resp.StatusCode)
	}
	var ans envelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, bodyMax)).Decode(&ans); err != nil {
		return p, err
	}
	return p, open(key, "updated", ans.Box, &p)
}

// answerUpdate answers another device of the group. Not under mu: Start asks GitHub.
func (s *Sync) answerUpdate(ctx context.Context, e envelope) (envelope, bool) {
	key := s.groupKey()
	var q updateAsk
	if s.updater == nil || len(key) == 0 || e.ID != name("group", key) || open(key, "update", e.Box, &q) != nil {
		return envelope{}, false
	}
	p := update.Peer{Name: s.name(), Version: s.version}
	if q.Tag != "" && q.Tag != s.version {
		if err := s.updater.Start(ctx, q.Tag); err != nil {
			p.State = update.State{Target: q.Tag, Error: err.Error()}
		}
	}
	if p.State.Error == "" {
		p.State = s.updater.State()
	}
	box, err := seal(key, "updated", p)
	return envelope{Kind: "update", Box: box}, err == nil
}
