package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerURL(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.5":           "http://192.0.2.5:8095",
		"192.0.2.5:8096":      "http://192.0.2.5:8096",
		"http://ma.lan":       "http://ma.lan:8095",
		"https://ma.lan:443/": "https://ma.lan:443",
		" 198.51.100.2 ":      "http://198.51.100.2:8095",
	} {
		if got := serverURL(in); got != want {
			t.Errorf("serverURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunNeverPrintsValues(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte("# c\nmusicassistant-ip=musicassistant.local\nmusicassistant-secret=\"s3cr3t-token\"\n"), 0o600)
	cfg := filepath.Join(dir, "config.json")
	os.WriteFile(cfg, []byte(`{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh.lan:8080","token":"t"}}`), 0o600)
	msg, code := run(env, cfg)
	if code != 0 || msg != "ok" {
		t.Fatalf("run = %q, %d", msg, code)
	}
	b, _ := os.ReadFile(cfg)
	if !strings.Contains(string(b), "http://musicassistant.local:8095") || !strings.Contains(string(b), "s3cr3t-token") {
		t.Fatal("config lacks the values")
	}
	if _, err := os.Stat(cfg + ".bak"); err != nil {
		t.Fatal("no .bak")
	}
	os.WriteFile(env, []byte("musicassistant-ip=musicassistant.local\n"), 0o600)
	msg, code = run(env, cfg)
	if code == 0 || strings.Contains(msg, "musicassistant.local") || !strings.Contains(msg, keyToken) {
		t.Fatalf("missing: %q %d", msg, code)
	}
}
