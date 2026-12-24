package update

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// Peer is another device that shares its settings with this one, and how its update stands.
type Peer struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	State   State  `json:"state"`
}

// Peers reaches the other devices (share.Sync).
type Peers interface {
	// UpdateAddrs are the devices to ask.
	UpdateAddrs() []string
	// UpdatePeer asks one how it stands and, with a tag, to update to that first.
	UpdatePeer(ctx context.Context, addr, tag string) (Peer, error)
}

const (
	peerWithin = 20 * time.Second // the other device asks GitHub before it answers
	peerDone   = 35 * time.Minute
	peerSilent = 4 * time.Minute // restarting
)

// house is the update of all devices, one after the other and this one last.
type house struct {
	Peers Peers

	hmu     sync.Mutex
	running bool
	now     string // the device being updated
	herr    string
	every   time.Duration
}

// HouseState is how an update of all devices stands.
type HouseState struct {
	Running bool   `json:"running"`
	Name    string `json:"name,omitempty"`
	Error   string `json:"error,omitempty"`
	Peers   []Peer `json:"peers"`
}

// Others asks every other device how it stands, all at once.
func (in *Installer) Others(ctx context.Context) []Peer {
	out := []Peer{}
	for _, p := range in.others(ctx) {
		out = append(out, p.Peer)
	}
	return out
}

type peerAt struct {
	Peer
	addr string
}

func (in *Installer) others(ctx context.Context) []peerAt {
	if in.Peers == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs := in.Peers.UpdateAddrs()
	got := make([]*peerAt, len(addrs))
	var wg sync.WaitGroup
	for i, a := range addrs {
		wg.Add(1)
		safego.Go("update: ask a device", func() {
			defer wg.Done()
			if p, err := in.Peers.UpdatePeer(ctx, a, ""); err == nil { // else not of the group, or too old for this
				got[i] = &peerAt{p, a}
			}
		})
	}
	wg.Wait()
	var out []peerAt
	for _, p := range got {
		if p != nil {
			out = append(out, *p)
		}
	}
	return out
}

func (in *Installer) House(ctx context.Context) HouseState {
	peers := in.Others(ctx)
	in.hmu.Lock()
	defer in.hmu.Unlock()
	return HouseState{Running: in.running, Name: in.now, Error: in.herr, Peers: peers}
}

// StartAll updates the other devices one after the other, then this one. After the first that fails the
// rest stay as they are.
func (in *Installer) StartAll(ctx context.Context) error {
	if !in.Supervised {
		return errors.New(msgAlone)
	}
	in.hmu.Lock()
	defer in.hmu.Unlock()
	if in.running || in.State().Phase != "" {
		return errors.New(msgBusy)
	}
	info, err := in.Checker.Look(ctx)
	if err != nil || info.Latest == "" {
		return errors.New(msgUnknown)
	}
	in.running, in.now, in.herr = true, "", ""
	safego.Go("update: all", func() {
		msg := msgPeerFail
		defer func() {
			in.hmu.Lock()
			in.running, in.now, in.herr = false, "", msg
			in.hmu.Unlock()
		}()
		msg = in.all(context.Background(), info)
	})
	return nil
}

func (in *Installer) all(ctx context.Context, info Info) string {
	for _, p := range in.others(ctx) {
		if !Fits(info.Latest, p.Version) {
			continue
		}
		in.hmu.Lock()
		in.now = p.Name
		in.hmu.Unlock()
		slog.Info("update: another device", "name", p.Name, "to", info.Latest)
		if msg := in.one(ctx, p.addr, info.Latest); msg != "" {
			slog.Error("update: another device failed, the rest stay", "name", p.Name, "why", msg)
			return msg
		}
	}
	if !Fits(info.Latest, info.Current) {
		return ""
	}
	if err := in.start(ctx, info.Latest); err != nil {
		return err.Error()
	}
	return ""
}

// one updates the device at addr and waits until it runs the new version.
func (in *Installer) one(ctx context.Context, addr, tag string) string {
	ask := func(tag string) (Peer, error) {
		ctx, cancel := context.WithTimeout(ctx, peerWithin)
		defer cancel()
		return in.Peers.UpdatePeer(ctx, addr, tag)
	}
	p, err := ask(tag)
	if err != nil {
		return msgPeer
	}
	every := in.every
	if every == 0 {
		every = 3 * time.Second
	}
	heard := time.Now()
	for until := heard.Add(peerDone); time.Now().Before(until); time.Sleep(every) {
		if err == nil {
			heard = time.Now()
			if p.Version == tag {
				return ""
			}
			if p.State.Error != "" {
				return msgPeerFail
			}
		} else if time.Since(heard) > peerSilent {
			return msgPeer
		}
		p, err = ask("")
	}
	return msgPeerFail
}
