//go:build linux

package camera

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// decoderUsers is who ffmpeg runs as when the daemon is root, as TECHO5 runs it
// (internal/feature/video/proc.go): a user that owns nothing and can only reach the network.
var decoderUsers = []string{"techo5-video", "nobody"}

// decoderEnv is the decoder's whole environment: nothing of the daemon's.
var decoderEnv = []string{"PATH=/usr/bin:/bin", "HOME=/"}

// aidInet is the group these Android kernels give network sockets to.
const aidInet = 3003

// decoderCred is the user to run the decoder as, never root.
func decoderCred() (*syscall.Credential, error) {
	for _, name := range decoderUsers {
		u, err := user.Lookup(name)
		if err != nil {
			continue
		}
		uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
		gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
		if err1 != nil || err2 != nil || uid == 0 || gid == 0 {
			continue
		}
		c := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{aidInet}}
		if g, err := user.LookupGroup("inet"); err == nil {
			if id, err := strconv.ParseUint(g.Gid, 10, 32); err == nil {
				c.Groups = []uint32{uint32(id)}
			}
		}
		return c, nil
	}
	return nil, errors.New("camera: no user to run the decoder as")
}

// startDecoder starts ffmpeg with args through wrap, its standard output a pipe whose read end is
// returned. Run by root, it runs as the decoder user; by anyone else, as that user (never root).
func startDecoder(args []string) (io.ReadCloser, process, func() string, error) {
	attr := &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() == 0 {
		cred, err := decoderCred()
		if err != nil {
			return nil, nil, nil, err
		}
		attr.Credential = cred
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("camera: %w", err)
	}
	growPipe(r)
	stderr := &lastLine{}
	name, argv := wrap(ffmpegPath, args)
	cmd := exec.Command(name, argv...)
	cmd.Dir = "/"
	cmd.Env = decoderEnv
	cmd.Stdout = w
	cmd.Stderr = stderr
	cmd.SysProcAttr = attr
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return nil, nil, nil, fmt.Errorf("camera: starting the decoder: %w", err) // names the shell, not the arguments
	}
	w.Close() // the child's now
	p := &osProcess{pid: cmd.Process.Pid, exited: make(chan struct{})}
	safego.Go("camera decoder wait", func() {
		defer close(p.exited)
		_ = cmd.Wait()
	})
	return r, p, stderr.last, nil
}

// growPipe gives the pipe a megabyte (half a frame), through SyscallConn so the file stays
// non-blocking.
func growPipe(f *os.File) {
	rc, err := f.SyscallConn()
	if err != nil {
		return
	}
	_ = rc.Control(func(fd uintptr) { _, _ = unix.FcntlInt(fd, unix.F_SETPIPE_SZ, 1<<20) })
}

type osProcess struct {
	pid    int
	exited chan struct{}
}

func (p *osProcess) signal(sig syscall.Signal) error {
	select {
	case <-p.exited:
		return nil // waited for: the pid may be someone else's now
	default:
	}
	return syscall.Kill(-p.pid, sig)
}

func (p *osProcess) Terminate() error        { return p.signal(syscall.SIGTERM) }
func (p *osProcess) Kill() error             { return p.signal(syscall.SIGKILL) }
func (p *osProcess) Exited() <-chan struct{} { return p.exited }

// lastLine keeps the last non-empty line the decoder wrote on standard error (bounded).
type lastLine struct {
	mu   sync.Mutex
	line string
}

func (l *lastLine) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range strings.Split(string(p), "\n") {
		if s = strings.TrimSpace(s); s != "" {
			l.line = s[:min(len(s), 4096)] // redacted, then cut shorter, by stream.ended
		}
	}
	return len(p), nil
}

func (l *lastLine) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.line
}
