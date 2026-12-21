//go:build linux

package recv

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// copyExe puts a copy of /bin/sleep at dir/name, so the program's own path is that.
func copyExe(t *testing.T, dir, name string) string {
	t.Helper()
	src, err := os.Open("/bin/sleep")
	if err != nil {
		t.Skip("no /bin/sleep")
	}
	defer src.Close()
	dst := filepath.Join(dir, name)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return dst
}

func TestKillLeftoversOnlyOurPaths(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ours, other := copyExe(t, dir, "ours"), copyExe(t, dir, "other")
	a := exec.Command(ours, "30")
	b := exec.Command(other, "30")
	for _, c := range []*exec.Cmd{a, b} {
		if err := c.Start(); err != nil {
			t.Skipf("cannot run copied binary: %v", err)
		}
		defer func(c *exec.Cmd) { _ = c.Process.Kill(); _, _ = c.Process.Wait() }(c)
	}
	doneA := make(chan error, 1)
	go func() { doneA <- a.Wait() }()
	KillLeftovers(ours)
	select {
	case <-doneA:
	case <-time.After(5 * time.Second):
		t.Fatal("our program was not ended")
	}
	if err := b.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the other program was ended: %v", err)
	}
}

func TestOwnDirNoFollow(t *testing.T) {
	base := t.TempDir()
	cred := &syscall.Credential{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "cache")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := OwnDir(link, 0o700, cred); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(link)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("cache: %v %v", st, err)
	}
	if ts, _ := os.Stat(target); ts.Mode().Perm() != 0o755 {
		t.Fatalf("link target changed: %v", ts.Mode())
	}
}
