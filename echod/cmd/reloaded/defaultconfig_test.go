package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// -default-config prints exactly the file a Show without configuration writes for itself, so the
// installer's wizard (tools/installer/config_wizard.py) fills in the same defaults.
func TestDefaultConfigFlagMatchesLoadOrInit(t *testing.T) {
	var out bytes.Buffer
	if code := printDefaultConfig(&out); code != 0 {
		t.Fatalf("exit %d", code)
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if _, created, err := config.LoadOrInit(p); err != nil || !created {
		t.Fatalf("created %v err %v", created, err)
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Errorf("printed\n%s\nwant\n%s", out.String(), want)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for _, k := range []string{"openhab", "gemini"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %q section", k)
		}
	}
}
