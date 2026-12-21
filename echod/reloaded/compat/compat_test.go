package compat

import (
	"path/filepath"
	"testing"
)

func TestReadTECHO5(t *testing.T) {
	v, err := ReadTECHO5(filepath.Join("testdata", "techo5-release-v1.6.84.txt"))
	if err != nil || v != "v1.6.84" {
		t.Fatalf("got %q, %v; want v1.6.84", v, err)
	}
	if _, err := ReadTECHO5(filepath.Join("testdata", "missing.txt")); err == nil {
		t.Error("missing file: no error")
	}
	if v, err := ReadTECHO5(filepath.Join("testdata", "techo5-release-garbled.txt")); err == nil {
		t.Errorf("garbled line: got %q, no error", v)
	}
}

func TestSupported(t *testing.T) {
	for v, want := range map[string]bool{"v1.6.84": true, "v1.6.85": false, "": false} {
		if got := Supported(v); got != want {
			t.Errorf("Supported(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestMessageAndJSON(t *testing.T) {
	if got, want := Message("v1.6.85"), "TECHO5 v1.6.85 is not tested with this reloaded (tested: v1.6.84)"; got != want {
		t.Errorf("Message = %q, want %q", got, want)
	}
	b, err := JSON()
	if err != nil || string(b) != `{"techo5":["v1.6.84"],"board":"cronos"}` {
		t.Errorf("JSON = %s, %v", b, err)
	}
}
