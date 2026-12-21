package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCrashOutputRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	old := bytes.Repeat([]byte("x"), 2<<20)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	var perms []os.FileMode
	defer func(f func(string, int, os.FileMode) (*os.File, error)) { openFile = f }(openFile)
	openFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
		perms = append(perms, perm)
		return os.OpenFile(name, flag, perm)
	}

	closeFn, err := setupCrashOutput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	if st, err := os.Stat(path + ".1"); err != nil || st.Size() != int64(len(old)) {
		t.Fatalf("crash.log.1 = %v, %v", st, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("new crash.log has %d bytes", st.Size())
	}
	if len(perms) != 1 || perms[0] != 0o600 {
		t.Fatalf("opened with %v, want 0600", perms)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("crash.log mode %v", st.Mode().Perm())
	}
}

func TestCrashOutputAppendsWhenSmall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	if err := os.WriteFile(path, []byte("earlier crash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	closeFn, err := setupCrashOutput(path)
	if err != nil {
		t.Fatal(err)
	}
	closeFn()
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("small log rotated: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "earlier crash\n" {
		t.Fatalf("crash.log = %q", b)
	}
}
