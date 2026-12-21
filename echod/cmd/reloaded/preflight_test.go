package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
)

func TestPreflightFlagExitCode(t *testing.T) {
	root := t.TempDir()
	o := boot.Options{
		StateDir:    filepath.Join(root, "state"),
		SlotFile:    filepath.Join(root, "slot"),
		SlotsDir:    filepath.Join(root, "slots"),
		KernelState: filepath.Join(root, "kernel-state"),
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(o.SlotFile, "b\n")
	write(filepath.Join(o.SlotsDir, "b.state"), "good\n")

	var out bytes.Buffer
	if code := preflight(o, &out); code != 0 || out.Len() != 0 {
		t.Errorf("good slot: exit %d, printed %q; want 0 and nothing", code, out.String())
	}
	write(filepath.Join(o.StateDir, "boots"), "3\n")
	out.Reset()
	if code := preflight(o, &out); code != 1 || !strings.Contains(out.String(), "Startschleife") {
		t.Errorf("boot loop: exit %d, printed %q; want 1 and the reason", code, out.String())
	}
}

// Off a Show (no slot boot, no dropbear) -ssh-check says SSH would not come back and exits 1.
func TestSSHCheckFlagExitCode(t *testing.T) {
	var out bytes.Buffer
	if code := checkSSH(boot.Options{}, &out); code != 1 || !strings.Contains(out.String(), "SSH") {
		t.Errorf("exit %d, printed %q; want 1 and the reason", code, out.String())
	}
}
