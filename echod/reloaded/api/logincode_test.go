package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is a settable clock safe for concurrent use.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock { return &fakeClock{t: time.Unix(1_800_000_000, 0)} }

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newCodes(t *testing.T, clk *fakeClock) *LoginCodes {
	t.Helper()
	return newLoginCodes(clk.Now, filepath.Join(t.TempDir(), "run", "login-code"))
}

// A code file left from an earlier run is removed at the start, and the daemon's end (Close) removes
// the current one: no code file outlives the daemon, and none from before is taken for valid.
func TestLoginCodeFileRemovedAtStartAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "login-code")
	if err := os.WriteFile(path, []byte("123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newLoginCodes(newClock().Now, path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old code file kept at start: %v", err)
	}
	code, _ := c.Issue()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("code file not written: %v", err)
	}
	c.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("code file kept after Close: %v", err)
	}
	if c.Check(code) {
		t.Fatal("code valid after Close")
	}
}

func TestLoginCodeIssue(t *testing.T) {
	clk := newClock()
	c := newCodes(t, clk)
	code, until := c.Issue()
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		t.Fatalf("code %q", code)
	}
	if !until.Equal(clk.Now().Add(5 * time.Minute)) {
		t.Fatalf("until %v", until)
	}
	b, err := os.ReadFile(c.path)
	if err != nil || strings.TrimSpace(string(b)) != code {
		t.Fatalf("code file: %v", err)
	}
	// A new code replaces the old one.
	code2, _ := c.Issue()
	for code2 == code {
		code2, _ = c.Issue()
	}
	if c.Check(code) {
		t.Fatal("old code still valid")
	}
	if !c.Check(code2) {
		t.Fatal("new code refused")
	}
	if c.Check(code2) {
		t.Fatal("code valid twice")
	}
	if _, err := os.Stat(c.path); !os.IsNotExist(err) {
		t.Fatalf("code file stays after use: %v", err)
	}
}

func TestLoginCodeUnitFiveWrong(t *testing.T) {
	clk := newClock()
	c := newCodes(t, clk)
	code, _ := c.Issue()
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	for i := 0; i < 4; i++ {
		if c.Check(wrong) {
			t.Fatal("wrong code accepted")
		}
	}
	if !c.Check(code) {
		t.Fatal("4 wrong tries already invalidate")
	}
	code, _ = c.Issue()
	for i := 0; i < 5; i++ {
		c.Check(wrong)
	}
	if c.Check(code) {
		t.Fatal("valid after 5 wrong tries")
	}
}

func TestLoginCodeUnitExpiry(t *testing.T) {
	clk := newClock()
	c := newCodes(t, clk)
	code, _ := c.Issue()
	clk.Add(5*time.Minute - time.Second)
	if !c.Check(code) {
		t.Fatal("refused before 5 min")
	}
	code, _ = c.Issue()
	clk.Add(5 * time.Minute)
	if c.Check(code) {
		t.Fatal("valid after 5 min")
	}
	if c.Check("") {
		t.Fatal("empty code accepted")
	}
}
