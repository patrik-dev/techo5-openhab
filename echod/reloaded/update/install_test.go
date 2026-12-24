package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
)

// published is a made-up release v2.0.0.
type published struct {
	program, compat, sums string
	loads                 atomic.Int32
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func release(t *testing.T) *published {
	p := &published{program: strings.Repeat("program ", 50000), compat: `{"techo5":["v1.0.1"],"board":"x"}`}
	p.sums = sum(p.program) + "  prog\n" + sum(p.compat) + " *compat.json\n"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			fmt.Fprint(w, `{"tag_name":"v2.0.0"}`)
		case "/download/v2.0.0/SHA256SUMS":
			fmt.Fprint(w, p.sums)
		case "/download/v2.0.0/compat.json":
			fmt.Fprint(w, p.compat)
		case "/download/v2.0.0/prog":
			p.loads.Add(1)
			w.Header().Set("Content-Length", fmt.Sprint(len(p.program)))
			fmt.Fprint(w, p.program)
		default:
			t.Errorf("asked for %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	old1, old2 := releases, latest
	releases, latest = s.URL, s.URL+"/api"
	t.Cleanup(func() { releases, latest = old1, old2 })
	return p
}

func device(t *testing.T, version string) (*Installer, *atomic.Int32) {
	var restarts atomic.Int32
	in := (&Installer{Checker: New(version), Dir: t.TempDir(), Asset: "prog", Compat: "compat.json",
		TECHO5: func() (string, error) { return "v1.0.1", nil }, Config: "cfg",
		Restart: func() { restarts.Add(1) }, Supervised: true}).Init()
	in.run = func(_ context.Context, _ string, args ...string) (int, string, error) {
		if args[0] == "-version" {
			return 0, "v2.0.0\n", nil
		}
		return 0, "", nil
	}
	return in, &restarts
}

func wait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

func TestInstall(t *testing.T) {
	for _, from := range []string{"v1.9.0", "dev"} {
		p := release(t)
		in, restarts := device(t, from)
		if err := in.Start(context.Background(), "v2.0.0"); err != nil {
			t.Fatal(err)
		}
		wait(t, "restart", func() bool { return restarts.Load() == 1 })
		b, err := os.ReadFile(filepath.Join(in.Dir, boot.NewFile))
		if err != nil || string(b) != p.program {
			t.Errorf("program: %d bytes, %v", len(b), err)
		}
		if got := boot.ReadTrial(in.Dir); got != (boot.Trial{Phase: boot.Staged, From: from, To: "v2.0.0"}) {
			t.Errorf("%+v", got)
		}
		if s := in.State(); s.Phase != Restarting || s.Done != s.Total || s.Total != int64(len(p.program)) {
			t.Errorf("%+v", s)
		}
		if err := in.Start(context.Background(), ""); err == nil || err.Error() != msgBusy {
			t.Errorf("a second one: %v", err)
		}
	}
}

func TestInstallRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		change func(p *published, in *Installer)
		want   string
		loads  int32
	}{
		"wrong sum":      {func(p *published, _ *Installer) { p.program = strings.Replace(p.program, "p", "q", 1) }, msgSum, 1},
		"compat changed": {func(p *published, _ *Installer) { p.compat += " " }, msgSum, 0},
		"no sums":        {func(p *published, _ *Installer) { p.sums = "" }, msgLoad, 0},
		"TECHO5":         {func(_ *published, in *Installer) { in.TECHO5 = func() (string, error) { return "v9.0.0", nil } }, msgTECHO5, 0},
		"space": {func(p *published, in *Installer) {
			in.free = func(string) (uint64, error) { return uint64(len(p.program)), nil }
		}, msgSpace, 1},
		"will not run": {func(_ *published, in *Installer) {
			in.run = func(context.Context, string, ...string) (int, string, error) { return 126, "", nil }
		}, msgRefuses, 1},
		"another version": {func(_ *published, in *Installer) {
			in.run = func(context.Context, string, ...string) (int, string, error) { return 0, "v1.0.0", nil }
		}, msgRefuses, 1},
	} {
		t.Run(name, func(t *testing.T) {
			p := release(t)
			in, restarts := device(t, "v1.0.0")
			c.change(p, in)
			if err := in.Start(context.Background(), ""); err != nil {
				t.Fatal(err)
			}
			wait(t, "an end", func() bool { return in.State().Phase == "" })
			if s := in.State(); s.Error != c.want || p.loads.Load() != c.loads || restarts.Load() != 0 {
				t.Errorf("%+v, %d loads, %d restarts", s, p.loads.Load(), restarts.Load())
			}
			if _, err := os.Stat(in.file()); err == nil {
				t.Error("the download is still there")
			}
			if boot.ReadTrial(in.Dir).Phase != "" {
				t.Error("staged")
			}
			in.mu.Lock()
			defer in.mu.Unlock()
			if in.busy {
				t.Error("still busy")
			}
		})
	}
}

func TestStartRefusals(t *testing.T) {
	release(t)
	ctx := context.Background()
	in, _ := device(t, "v2.0.0")
	for _, tag := range []string{"", "v2.0.0"} {
		if err := in.Start(ctx, tag); err == nil || err.Error() != msgNothing {
			t.Errorf("%q: %v", tag, err)
		}
	}
	in, _ = device(t, "v1.0.0")
	if err := in.Start(ctx, "v1.5.0"); err == nil || err.Error() != msgNothing {
		t.Errorf("not the newest: %v", err)
	}
	in.Supervised = false
	if err := in.Start(ctx, ""); err == nil || err.Error() != msgAlone {
		t.Errorf("%v", err)
	}
	in.Supervised = true
	if err := os.WriteFile(filepath.Join(in.Dir, "update.json"), []byte(`{"phase":"trial"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := in.Start(ctx, ""); err == nil || err.Error() != msgTrial {
		t.Errorf("on trial: %v", err)
	}
	in.Checker.url = "http://127.0.0.1:1/"
	if err := os.Remove(filepath.Join(in.Dir, "update.json")); err != nil {
		t.Fatal(err)
	}
	if err := in.Start(ctx, ""); err == nil || err.Error() != msgUnknown {
		t.Errorf("no answer: %v", err)
	}
}

func TestUndoneIsTold(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "update.json"), []byte(`{"phase":"undone","from":"v1.0.0","to":"v2.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	in := (&Installer{Dir: dir}).Init()
	if s := in.State(); s.Error != msgUndone || s.Target != "v2.0.0" {
		t.Errorf("%+v", s)
	}
}

// fakePeers are devices that need two questions until they are done.
type fakePeers struct {
	version map[string]string
	fail    string
	asked   []string
	left    int
}

func (f *fakePeers) UpdateAddrs() []string { return []string{"a", "b"} }

func (f *fakePeers) UpdatePeer(_ context.Context, addr, tag string) (Peer, error) {
	mu.Lock()
	defer mu.Unlock()
	if tag != "" {
		f.asked, f.left = append(f.asked, addr), 2
	}
	p := Peer{Name: addr, Version: f.version[addr]}
	if len(f.asked) > 0 && f.asked[len(f.asked)-1] == addr && f.version[addr] != "v2.0.0" {
		if f.left--; f.left < 0 {
			if addr == f.fail {
				p.State.Error = msgLoad
			} else {
				f.version[addr] = "v2.0.0"
			}
		}
	}
	return p, nil
}

var mu = make(chanMutex, 1)

type chanMutex chan struct{}

func (m chanMutex) Lock()   { m <- struct{}{} }
func (m chanMutex) Unlock() { <-m }

func TestAll(t *testing.T) {
	for _, c := range []struct {
		fail, asked, herr string
		restarts          int32
	}{{"", "a b", "", 1}, {"a", "a", msgPeerFail, 0}} {
		release(t)
		in, restarts := device(t, "v1.0.0")
		f := &fakePeers{version: map[string]string{"a": "v1.0.0", "b": "v1.0.0"}, fail: c.fail}
		in.Peers, in.every = f, time.Millisecond
		if err := in.StartAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		wait(t, "an end", func() bool {
			return !in.House(context.Background()).Running && restarts.Load() == c.restarts
		})
		h := in.House(context.Background())
		mu.Lock()
		asked := strings.Join(f.asked, " ")
		mu.Unlock()
		if asked != c.asked || h.Error != c.herr || len(h.Peers) != 2 {
			t.Errorf("asked %q, %+v", asked, h)
		}
	}
}
