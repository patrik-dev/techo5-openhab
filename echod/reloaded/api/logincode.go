package api

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const (
	codeLife  = 5 * time.Minute
	codeTries = 5 // wrong tries after which a code is no longer valid
	// loginCodePath is where the device keeps the current code for its own tests (root only).
	loginCodePath = "/run/techo-reloaded/login-code"
)

// LoginCodes is the one-time login code the device shows on its settings sheet: 6 digits, valid
// for 5 minutes, once; 5 wrong tries make it invalid. Safe for concurrent use.
type LoginCodes struct {
	now  func() time.Time
	path string // "" writes no file (off the device)

	mu    sync.Mutex
	code  string
	until time.Time
	wrong int
}

// NewLoginCodes makes the login codes; no code is valid until Issue. A code file left from an
// earlier run (a crash, a restart) is removed: that code is no longer valid.
func NewLoginCodes(now func() time.Time) *LoginCodes {
	path := ""
	if runtime.GOOS == "linux" {
		path = loginCodePath
	}
	return newLoginCodes(now, path)
}

// newLoginCodes is NewLoginCodes with the code file at path ("" none).
func newLoginCodes(now func() time.Time, path string) *LoginCodes {
	c := &LoginCodes{now: now, path: path}
	c.clear()
	return c
}

// Close ends the current code and removes the code file (at the daemon's end).
func (c *LoginCodes) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clear()
}

// Issue makes a new code (6 digits from crypto/rand) that replaces the one before and is valid for
// 5 minutes from now; until is when it ends. On the device it is also written to
// /run/techo-reloaded/login-code (mode 0600) for the device tests.
func (c *LoginCodes) Issue() (code string, until time.Time) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err) // crypto/rand does not fail on Linux or Windows
	}
	code = fmt.Sprintf("%06d", n.Int64())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.code, c.until, c.wrong = code, c.now().Add(codeLife), 0
	c.writeFile(code)
	return code, c.until
}

// Check reports whether code is the current code. A right code is used up; a wrong one counts, and
// the fifth wrong one ends the current code.
func (c *LoginCodes) Check(code string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.code == "" {
		return false
	}
	if !c.now().Before(c.until) {
		c.clear()
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(c.code)) == 1 {
		c.clear()
		return true
	}
	c.wrong++
	if c.wrong >= codeTries {
		c.clear()
	}
	return false
}

// clear ends the current code; under mu.
func (c *LoginCodes) clear() {
	c.code, c.wrong = "", 0
	if c.path != "" {
		if err := os.Remove(c.path); err != nil && !os.IsNotExist(err) {
			slog.Warn("web: login code file not removed", "err", err)
		}
	}
}

// writeFile writes the code file: a temporary file of mode 0600 renamed over it; under mu.
func (c *LoginCodes) writeFile(code string) {
	if c.path == "" {
		return
	}
	if err := writePrivate(c.path, []byte(code+"\n")); err != nil {
		slog.Warn("web: login code file not written", "err", err)
	}
}

// writePrivate writes b to path (mode 0600, its folder 0700 if it is made) so that the file is
// either the old or the new one.
func writePrivate(path string, b []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
