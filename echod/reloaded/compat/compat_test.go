package compat

import (
	"path/filepath"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// The tested version and the release file it was read from, per device.
var (
	tested  = board.TestedTECHO5[len(board.TestedTECHO5)-1]
	release = map[string]string{"cronos": "techo5-release-v1.6.84.txt", "biscuit": "techo5-release-dot-v1.0.113.txt", "cannoli": "techo5-release-cannoli-v1.0.113.txt", "donut": "techo5-release-donut-v1.0.121.txt", "brownie": "techo5-release-brownie-v1.0.121.txt"}[board.Name]
)

func TestReadTECHO5(t *testing.T) {
	v, err := ReadTECHO5(filepath.Join("testdata", release))
	if err != nil || v != tested {
		t.Fatalf("got %q, %v; want %s", v, err, tested)
	}
	if _, err := ReadTECHO5(filepath.Join("testdata", "missing.txt")); err == nil {
		t.Error("missing file: no error")
	}
	if v, err := ReadTECHO5(filepath.Join("testdata", "techo5-release-garbled.txt")); err == nil {
		t.Errorf("garbled line: got %q, no error", v)
	}
}

func TestSupported(t *testing.T) {
	for v, want := range map[string]bool{tested: true, "v9.9.9": false, "": false} {
		if got := Supported(v); got != want {
			t.Errorf("Supported(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestMessageAndJSON(t *testing.T) {
	if got, want := Message("v9.9.9"), "TECHO5 v9.9.9 is not tested with this reloaded (tested: "+tested+")"; got != want {
		t.Errorf("Message = %q, want %q", got, want)
	}
	b, err := JSON()
	if err != nil || string(b) != `{"techo5":["`+tested+`"],"board":"`+board.Name+`"}` {
		t.Errorf("JSON = %s, %v", b, err)
	}
}
