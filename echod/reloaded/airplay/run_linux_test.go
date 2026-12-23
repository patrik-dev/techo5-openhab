//go:build linux

package airplay

import (
	"bytes"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/recv"
)

// lockedBuf is a Writer safe to read while the program writes.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestCapNetBindServiceIsTheKernels(t *testing.T) {
	if capNetBindService != unix.CAP_NET_BIND_SERVICE {
		t.Errorf("capNetBindService = %d, want %d", capNetBindService, unix.CAP_NET_BIND_SERVICE)
	}
}

// nqptp's spec, started for real by recv.Start, runs as the receiver user (not root) with exactly
// CAP_NET_BIND_SERVICE as its ambient capability. Needs root and a user streaming (the device, or a
// container: useradd -r streaming); skipped otherwise.
func TestNqptpRunsAsStreamingWithBindCap(t *testing.T) {
	if !board.AmbientCaps {
		t.Skip("this board's nqptp starts as root and drops it itself")
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if _, err := user.Lookup("streaming"); err != nil {
		t.Skip("no user streaming")
	}
	r := newTestReceiver(t, Options{Enabled: true})
	sp := r.nqptpSpec()
	sp.Path = "/bin/sh"
	sp.Args = []string{"-c", "id -u; grep -E '^Cap(Amb|Eff):' /proc/self/status"}
	out := &lockedBuf{}
	sp.Stdout = out
	p, err := recv.Start(sp)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Exited():
	case <-time.After(10 * time.Second):
		_ = p.Kill()
		t.Fatal("did not end")
	}
	if p.Err() != nil {
		t.Fatalf("exit: %v (%s)", p.Err(), out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("output %q", out.String())
	}
	if uid, err := strconv.Atoi(lines[0]); err != nil || uid == 0 {
		t.Errorf("runs as uid %q", lines[0])
	}
	want := strconv.FormatUint(1<<unix.CAP_NET_BIND_SERVICE, 16)
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		v, err := strconv.ParseUint(f[1], 16, 64)
		if err != nil || strconv.FormatUint(v, 16) != want {
			t.Errorf("%s, want only CAP_NET_BIND_SERVICE (%s)", l, want)
		}
	}
}
