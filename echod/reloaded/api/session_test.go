package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionsSurviveReopen(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := OpenSessions(path, clk.Now)
	id, csrf := s.Create()
	if len(id) < 40 || len(csrf) < 40 || id == csrf {
		t.Fatalf("id %d csrf %d", len(id), len(csrf))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), id) {
		t.Fatal("the file holds the session ID itself")
	}
	s2 := OpenSessions(path, clk.Now)
	got, ok := s2.Check(id)
	if !ok || got != csrf {
		t.Fatalf("after reopen: ok=%v csrf equal=%v", ok, got == csrf)
	}
	if _, ok := s2.Check(id + "x"); ok {
		t.Fatal("other ID accepted")
	}
	if _, ok := s2.Check(""); ok {
		t.Fatal("empty ID accepted")
	}
	s2.Delete(id)
	if _, ok := OpenSessions(path, clk.Now).Check(id); ok {
		t.Fatal("deleted session survives a reopen")
	}
}

func TestSessionsExpireAfter7Days(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := OpenSessions(path, clk.Now)
	id, _ := s.Create()
	clk.Add(7*24*time.Hour - time.Second)
	if _, ok := s.Check(id); !ok {
		t.Fatal("expired early")
	}
	clk.Add(time.Second)
	if _, ok := s.Check(id); ok {
		t.Fatal("valid after 7 days")
	}
	if _, ok := OpenSessions(path, clk.Now).Check(id); ok {
		t.Fatal("valid after 7 days and a reopen")
	}
}

func TestSessionsCap8(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := OpenSessions(path, clk.Now)
	var ids []string
	for i := 0; i < 9; i++ {
		id, _ := s.Create()
		ids = append(ids, id)
		clk.Add(time.Minute)
	}
	if _, ok := s.Check(ids[0]); ok {
		t.Fatal("the oldest of 9 sessions survives")
	}
	s2 := OpenSessions(path, clk.Now)
	for i, id := range ids[1:] {
		if _, ok := s2.Check(id); !ok {
			t.Fatalf("session %d lost", i+1)
		}
	}
	if _, ok := s2.Check(ids[0]); ok {
		t.Fatal("the oldest is back after a reopen")
	}
}

func TestSessionsBrokenFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	if err := os.WriteFile(path, []byte("{nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := OpenSessions(path, newClock().Now)
	id, _ := s.Create()
	if _, ok := s.Check(id); !ok {
		t.Fatal("no session after a broken file")
	}
}

// A session created "in the future" (clock set back, edited file) counts as expired.
func TestSessionsFromTheFutureExpired(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := OpenSessions(path, clk.Now)
	id, _ := s.Create()
	clk.Add(-time.Hour)
	if _, ok := s.Check(id); ok {
		t.Fatal("session with negative age accepted")
	}
	if _, ok := OpenSessions(path, clk.Now).Check(id); ok {
		t.Fatal("session with negative age accepted after a reopen")
	}
}

func TestSessionsDeleteAllExcept(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := OpenSessions(path, clk.Now)
	a, _ := s.Create()
	b, _ := s.Create()
	c, _ := s.Create()
	s.DeleteAllExcept(b)
	s2 := OpenSessions(path, clk.Now)
	for _, x := range []*Sessions{s, s2} {
		if _, ok := x.Check(b); !ok {
			t.Fatal("caller's session ended")
		}
		if _, ok := x.Check(a); ok {
			t.Fatal("other session survives")
		}
		if _, ok := x.Check(c); ok {
			t.Fatal("other session survives")
		}
	}
}
