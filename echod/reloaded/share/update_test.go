package share

import (
	"context"
	"errors"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

type fakeUpdater struct {
	tags []string
	err  error
}

func (f *fakeUpdater) State() update.State {
	if len(f.tags) > 0 {
		return update.State{Phase: update.Loading, Target: f.tags[0]}
	}
	return update.State{}
}

func (f *fakeUpdater) Start(_ context.Context, tag string) error {
	if f.err != nil {
		return f.err
	}
	f.tags = append(f.tags, tag)
	return nil
}

func TestUpdatePeer(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	addr := a.UpdateAddrs()
	if len(addr) != 1 {
		t.Fatalf("%v", addr)
	}
	if _, err := a.UpdatePeer(ctx, addr[0], ""); err == nil {
		t.Error("a device without an updater answered")
	}
	u := &fakeUpdater{}
	b.SetUpdater("v1.0.0", u)
	if p, err := a.UpdatePeer(ctx, addr[0], ""); err != nil || p.Version != "v1.0.0" || p.State.Phase != "" || p.Name == "" {
		t.Errorf("%+v %v", p, err)
	}
	if p, err := a.UpdatePeer(ctx, addr[0], "v2.0.0"); err != nil || p.State.Target != "v2.0.0" || len(u.tags) != 1 {
		t.Errorf("%+v %v", p, err)
	}
	u.err = errors.New("no")
	if p, err := a.UpdatePeer(ctx, addr[0], "v2.0.0"); err != nil || p.State.Error != "no" {
		t.Errorf("%+v %v", p, err)
	}
	// Another key: refused, and nothing starts.
	u.err, u.tags = nil, nil
	a.mu.Lock()
	a.f.Key = random(32)
	a.mu.Unlock()
	if _, err := a.UpdatePeer(ctx, addr[0], "v2.0.0"); err == nil || len(u.tags) != 0 {
		t.Errorf("a stranger: %v %v", err, u.tags)
	}
	if err := a.Leave(); err != nil {
		t.Fatal(err)
	}
	if len(a.UpdateAddrs()) != 0 {
		t.Error("asks others without a group")
	}
}
