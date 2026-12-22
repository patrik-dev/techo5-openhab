package airplay

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// Classic AirPlay listens on the fixed ports the firewall already lets in: 5000, 6001–6010.
func TestConfClassicPorts(t *testing.T) {
	c := shairportConf("Echo Show", "/run/x/meta", false, "soxr")
	for _, want := range []string{"\tport = 5000;\n", "\tudp_port_base = 6001;\n", "\tudp_port_range = 10;\n"} {
		if !strings.Contains(c, want) {
			t.Errorf("classic configuration lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "service_type") {
		t.Errorf("classic configuration names a service type:\n%s", c)
	}
}

// AirPlay 2 is AirPlay 2 only: no classic ports, so it never quietly runs as classic under another name.
func TestConfAirPlay2Only(t *testing.T) {
	c := shairportConf("Echo Show", "/run/x/meta", true, "soxr")
	if !strings.Contains(c, "\tservice_type = \"airplay2\";\n") {
		t.Errorf("AirPlay 2 configuration lacks the service type:\n%s", c)
	}
	for _, no := range []string{"port = 5000", "udp_port_base"} {
		if strings.Contains(c, no) {
			t.Errorf("AirPlay 2 configuration has %q:\n%s", no, c)
		}
	}
	for _, want := range []string{"output_backend = \"stdout\";", "output_rate = 44100;", "output_channels = 2;",
		"include_cover_art = \"yes\";", "pipe_name = \"/run/x/meta\";", "interpolation = \"soxr\";", "mdns_backend = \"avahi\";"} {
		if !strings.Contains(c, want) {
			t.Errorf("AirPlay 2 configuration lacks %q:\n%s", want, c)
		}
	}
	if b := shairportConf("Echo Show", "/m", true, "basic"); !strings.Contains(b, "interpolation = \"basic\";") {
		t.Errorf("basic interpolation not taken:\n%s", b)
	}
	if o := shairportConf("Echo Show", "/m", true, "\"; evil"); !strings.Contains(o, "interpolation = \"basic\";") {
		t.Errorf("an unknown interpolation is not replaced by basic:\n%s", o)
	}
	// P6-R12: soxr took a whole core on the Show, so the default (empty) is basic.
	if d := shairportConf("Echo Show", "/m", true, ""); !strings.Contains(d, "interpolation = \"basic\";") {
		t.Errorf("the default interpolation is not basic:\n%s", d)
	}
}

// Both receivers pass the audio as it comes (P6-R4), in the general section, and keep the metadata.
func TestConfIgnoresVolume(t *testing.T) {
	for _, ap2 := range []bool{false, true} {
		c := shairportConf("Echo Show", "/m", ap2, "soxr")
		i := strings.Index(c, "\tignore_volume_control = \"yes\";\n")
		if i < 0 || i > strings.Index(c, "sessioncontrol") {
			t.Errorf("AirPlay 2 %v: volume not ignored in the general section:\n%s", ap2, c)
		}
		if !strings.Contains(c, "metadata = {\n\tenabled = \"yes\";") {
			t.Errorf("AirPlay 2 %v: no metadata:\n%s", ap2, c)
		}
	}
}

// The name is a libconfig string whatever it holds (quotes, backslashes, control and bidi characters
// out or escaped), cut to config.AirPlayNameMax runes and to the mDNS label.
func TestConfNameQuotedAndCut40(t *testing.T) {
	c := shairportConf("Kai's \"Box\" \\ \x01a\u202eb\u2066c\x7f", "/m", true, "soxr")
	if !strings.Contains(c, "\tname = \"Kai's \\\"Box\\\" \\\\ abc\";\n") {
		t.Errorf("name not escaped:\n%s", c)
	}
	long := strings.Repeat("a", 45)
	c = shairportConf(long, "/m", true, "soxr")
	if !strings.Contains(c, "\tname = \""+strings.Repeat("a", config.AirPlayNameMax)+"\";\n") {
		t.Errorf("name not cut to %d:\n%s", config.AirPlayNameMax, c)
	}
	// 40 runes of three bytes are 120 bytes: cut to what one label holds beside the device id.
	wide := strings.Repeat("台", 40)
	n := confName(wide)
	if len(n) > layout.LabelMax-len("AABBCCDDEEFF@") || !utf8.ValidString(n) || !strings.HasPrefix(wide, n) || n == "" {
		t.Errorf("wide name cut to %q (%d bytes)", n, len(n))
	}
	if confName("") != board.PlayerName || confName("  ") != board.PlayerName {
		t.Errorf("empty name is %q", confName(""))
	}
}
