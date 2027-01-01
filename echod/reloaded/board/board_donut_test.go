//go:build donut

package board

import (
	"errors"
	"testing"
)

func TestRefreshIsTold(t *testing.T) {
	for id, want := range map[string]bool{"A1RABVCI4QCIKC\x00": true, "A1RABVCI4QCIKC\n": true, "A32DOYMUN6DTXA\x00": false, "": false} {
		if got := isRefresh(func(string) ([]byte, error) { return []byte(id), nil }); got != want {
			t.Errorf("%q: %v, want %v", id, got, want)
		}
	}
	if isRefresh(func(string) ([]byte, error) { return nil, errors.New("no idme") }) {
		t.Error("taken for the refresh without an id")
	}
}

func TestRunning(t *testing.T) {
	for _, c := range []struct {
		known   string
		refresh bool
		name    string
		ok      bool
	}{
		{"donut", false, "donut", true},
		{"biscuit", true, "crumpet", true}, // what the older TECHO5 code says on a crumpet
		{"crumpet", true, "crumpet", true},
		{"biscuit", false, "biscuit", false},
		{"cupcake", false, "cupcake", false},
	} {
		if name, ok := running(c.known, c.refresh); name != c.name || ok != c.ok {
			t.Errorf("running(%q, %v) = %q, %v", c.known, c.refresh, name, ok)
		}
	}
}

// The refresh has no eMMC: its count is a file, never a partition.
func TestTriesPlace(t *testing.T) {
	if p, b, h := tries(true); p != "/store/techo5/tries" || b != 0 || h != "0 healthy" {
		t.Errorf("refresh: %s %d %q", p, b, h)
	}
	if p, b, h := tries(false); p != "/dev/mmcblk0p8" || b != 14 || h != "TECHO5-TRIES 0 healthy" {
		t.Errorf("2018: %s %d %q", p, b, h)
	}
}
