//go:build linux

package recv

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/ownca"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// receiverUser is who the receivers run as (TECHO5 proc.go receiverUser): a user that owns nothing and
// can only reach the network (group inet).
const receiverUser = "streaming"

// aidInet is the group these Android kernels give network sockets to.
const aidInet = 3003

// ReceiverCred is the receiver user, never root.
func ReceiverCred() (*syscall.Credential, error) {
	u, err := user.Lookup(receiverUser)
	if err != nil {
		return nil, errors.New("kein Benutzer streaming")
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err1 != nil || err2 != nil || uid == 0 || gid == 0 {
		return nil, errors.New("Benutzer streaming ungeeignet")
	}
	c := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{aidInet}}
	if g, err := user.LookupGroup("inet"); err == nil {
		if id, err := strconv.ParseUint(g.Gid, 10, 32); err == nil {
			c.Groups = []uint32{uint32(id)}
		}
	}
	return c, nil
}

// OwnDir makes dir (mode perm) and hands it, alone and not what is under it, to cred.
func OwnDir(dir string, perm os.FileMode, cred *syscall.Credential) error {
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
		if err := os.Remove(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	// Mode and owner go to the folder opened without following a link (fchmod, fchown), so a link
	// put at the name meanwhile cannot hand its target over.
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(perm); err != nil {
		return err
	}
	return f.Chown(int(cred.Uid), int(cred.Gid))
}

// Mkfifo makes a FIFO at path, 0600, owned by cred.
func Mkfifo(path string, cred *syscall.Credential) error {
	_ = os.Remove(path)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return err
	}
	return os.Lchown(path, int(cred.Uid), int(cred.Gid))
}

func platformStart(sp Spec) (Process, error) {
	attr := &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if sp.Receiver {
		cred, err := ReceiverCred()
		if err != nil {
			return nil, err
		}
		attr.Credential = cred
		attr.AmbientCaps = sp.AmbientCaps
	}
	cmd := exec.Command(sp.Path, sp.Args...)
	cmd.Dir = "/"
	cmd.Env = append(ownca.Environ(), sp.Env...)
	cmd.Stdout = sp.Stdout
	if cmd.Stdout == nil {
		cmd.Stdout = io.Discard
	}
	cmd.Stderr = sp.Stderr
	cmd.SysProcAttr = attr
	cmd.WaitDelay = TermWait // stderr copy does not outlive the process by more
	if err := cmd.Start(); err != nil {
		return nil, errors.New("Start fehlgeschlagen")
	}
	p := &osProcess{pid: cmd.Process.Pid, exited: make(chan struct{})}
	safego.Go("recv program wait", func() {
		defer close(p.exited)
		p.err = cmd.Wait()
	})
	return p, nil
}

type osProcess struct {
	pid    int
	exited chan struct{}
	err    error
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
func (p *osProcess) Err() error              { return p.err }
