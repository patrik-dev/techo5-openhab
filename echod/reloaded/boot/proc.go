package boot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// isTECHO5 matches TECHO5's daemon as techo5-run starts it: /usr/local/bin/techo5 run on
// the Show, /usr/local/bin/echod run on the Dot.
func isTECHO5(args [][]byte) bool {
	return len(args) >= 2 && string(args[0]) == board.TECHO5Daemon && string(args[1]) == "run"
}

// isTECHO5Run matches init's techo5-run (a shell script: /bin/sh /usr/local/sbin/techo5-run,
// on the Dot /bin/busybox.static sh /usr/local/sbin/techo5-run) before it becomes TECHO5's daemon.
func isTECHO5Run(args [][]byte) bool {
	if len(args) > 2 && string(args[1]) == "sh" {
		args = args[1:]
	}
	for i := 0; i < len(args) && i < 2; i++ {
		if string(args[i]) == "/usr/local/sbin/techo5-run" {
			return true
		}
	}
	return false
}

// findProcs lists the processes under proc whose command line match accepts.
func findProcs(proc string, match func(args [][]byte) bool) []int {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline"))
		if err != nil {
			continue // gone meanwhile
		}
		if match(bytes.Split(bytes.TrimRight(b, "\x00"), []byte{0})) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func signalPID(pid int, sig os.Signal) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Signal(sig)
}

// hasIPv4 reports whether wlan0 has an IPv4 address.
func hasIPv4() bool {
	ifc, err := net.InterfaceByName("wlan0")
	if err != nil {
		return false
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return true
		}
	}
	return false
}

// start runs bin with env, its output and errors to out. The supervisor stops it with signals of
// its own, so ctx does not kill it.
func start(_ context.Context, bin string, env []string, out io.Writer) (Child, error) {
	cmd := exec.Command(bin)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &proc{cmd}, nil
}

type proc struct{ cmd *exec.Cmd }

// Wait waits for the process to end; a process ended by a signal reports -1.
func (p *proc) Wait() (int, error) {
	err := p.cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), err
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func (p *proc) Signal(s os.Signal) error { return p.cmd.Process.Signal(s) }
