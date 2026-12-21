//go:build linux

package airplay

// Herkunft: TECHO5 internal/feature/streaming/airplay.go,
// avahi.go, airplay2_door.go (iptables), Stand fefb1019.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/rootonly"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/recv"
)

// avahiRunDir is where avahi keeps its pid.
const avahiRunDir = "/run/avahi-daemon"

// platformPrepare ends what an earlier run left, makes the run folder (root's alone), avahi's
// configuration, the metadata FIFO and the audio pipe, and makes sure the system bus is up.
func platformPrepare(_ context.Context, r *Receiver) (*plumbing, error) {
	cred, err := recv.ReceiverCred()
	if err != nil {
		return nil, err
	}
	recv.KillLeftovers(recv.AvahiPath, r.o.ClassicPath, r.o.AirPlay2Path, r.o.NqptpPath)
	// What the daemon opens and writes there as root cannot be a link another user put at the name.
	if !rootonly.MkdirAll(r.o.RunDir, 0o755) {
		return nil, errors.New("Laufzeit-Ordner fehlt oder gehört nicht root")
	}
	pl := &plumbing{
		metaPath:  filepath.Join(r.o.RunDir, "airplay-metadata"),
		avahiConf: filepath.Join(r.o.RunDir, "avahi-daemon.conf"),
	}
	mac, _ := layout.FactoryMAC()
	if err := os.WriteFile(pl.avahiConf, []byte(recv.AvahiConf(recv.MediaHost(r.o.Name, mac))), 0o644); err != nil {
		return nil, err
	}
	// avahi starts as root and makes its pid folder its own; only a link or a non-folder goes first.
	if st, err := os.Lstat(avahiRunDir); err == nil && !st.IsDir() {
		_ = os.Remove(avahiRunDir)
	}
	_ = os.MkdirAll(avahiRunDir, 0o755)
	recv.EnsureBus()

	if err := recv.Mkfifo(pl.metaPath, cred); err != nil {
		return nil, fmt.Errorf("Metadaten-FIFO: %w", err)
	}
	meta, err := openFIFO(pl.metaPath, os.O_RDWR) // read-write: never ends while shairport-sync restarts
	if err != nil {
		return nil, err
	}
	ar, aw, err := os.Pipe()
	if err != nil {
		meta.Close()
		return nil, err
	}
	pl.meta, pl.audioR, pl.audioW = meta, ar, aw
	var once sync.Once
	pl.close = func() {
		once.Do(func() {
			meta.Close()
			ar.Close()
			aw.Close()
		})
	}
	return pl, nil
}

// openFIFO opens the FIFO at path as root, refusing anything else at the name.
func openFIFO(path string, flag int) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Type() != os.ModeNamedPipe {
		return nil, errors.New("kein FIFO")
	}
	f, err := os.OpenFile(path, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || st.Mode().Type() != os.ModeNamedPipe {
		f.Close()
		return nil, errors.New("kein FIFO")
	}
	return f, nil
}

// platformIptables runs one iptables command as root (TECHO5 airplay2_door.go iptables), at most 10 s;
// the arguments, -w included, are door's. The image keeps the programs in /usr/sbin.
func platformIptables(tool string, args ...string) error {
	path, err := exec.LookPath(tool)
	if err != nil {
		path = filepath.Join("/usr/sbin", tool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, path, args...).Run()
}
