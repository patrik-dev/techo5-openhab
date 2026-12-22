package config

import "testing"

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
	// Changing the list needs a restart.
	d := c.Clone()
	d.Nearest.Peers = []string{"x"}
	if live, _ := LiveOnly(c, d); live {
		t.Error("a new peer took effect without a restart")
	}
}
