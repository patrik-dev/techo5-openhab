package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNearestPeers(t *testing.T) {
	for peer, ok := range map[string]bool{"192.0.2.20": true, "echo-dot.fritz.box": true, "dot:8181": true,
		"http://dot": false, "a b": false, "": false, "dot/": false, "-x": false} {
		c := defaultConfig()
		c.applyDefaults()
		c.Nearest.Peers = []string{peer}
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("%q: %v", peer, err)
		}
	}
	c := defaultConfig()
	c.applyDefaults()
	c.Nearest.Offset = 21
	if c.Validate() == nil {
		t.Error("offset 21 accepted")
	}
	// On unless the file says otherwise, also in a file from before there was discovery.
	for file, want := range map[string]bool{`{}`: true, `{"nearest":{"peers":["dot"],"offset":3}}`: true, `{"nearest":{"discover":false}}`: false} {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(p); err != nil || got.Nearest.Discover != want {
			t.Errorf("%s: discover %v, %v, want %v", file, got.Nearest.Discover, err, want)
		}
	}
	// Changing the list needs a restart.
	d := c.Clone()
	d.Nearest.Peers = []string{"x"}
	if live, _ := LiveOnly(c, d); live {
		t.Error("a new peer took effect without a restart")
	}
}
