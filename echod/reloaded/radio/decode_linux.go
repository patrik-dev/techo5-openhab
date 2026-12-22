//go:build linux && !dot

package radio

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// decoderUsers is who ffmpeg runs as when the daemon is root, as TECHO5 and the camera run it: a user
// that owns nothing and can only reach the network.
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
	return nil, errors.New("radio: no user to run the decoder as")
}

// startDecoder starts ffmpeg with args through wrap, in its own process group, killed if the daemon
// dies. Run by root, it runs as the decoder user.
func startDecoder(args []string) (*decoder, error) {
	attr := &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() == 0 {
		cred, err := decoderCred()
		if err != nil {
			return nil, err
		}
		attr.Credential = cred
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("radio: %w", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return nil, fmt.Errorf("radio: %w", err)
	}
	stderr := &lastLine{}
	name, argv := wrap(ffmpegPath, args)
	cmd := exec.Command(name, argv...)
	cmd.Dir = "/"
	cmd.Env = decoderEnv
	cmd.Stdout = outW
	cmd.Stderr = stderr
	cmd.Stdin = inR
	cmd.SysProcAttr = attr
	closeAll := func(fs ...*os.File) {
		for _, f := range fs {
			f.Close()
		}
	}
	if err := cmd.Start(); err != nil {
		closeAll(outR, outW, inR, inW)
		return nil, fmt.Errorf("radio: starting the decoder: %w", err) // names the shell, not the arguments
	}
	closeAll(outW, inR) // the child's now
	p := &osProcess{pid: cmd.Process.Pid, exited: make(chan struct{})}
	safego.Go("radio decoder wait", func() {
		defer close(p.exited)
		_ = cmd.Wait()
	})
	return &decoder{stdin: inW, stdout: outR, p: p, errs: stderr.last}, nil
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
