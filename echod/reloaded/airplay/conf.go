package airplay

// Herkunft: TECHO5 internal/feature/streaming/airplay.go (shairportConf, airplayName, confString,
// Stand fefb1019); without the screen switch (the Show always has one: covers always on) and the
// "AirPlay sets the volume" switch (always on here, P6-R4).

import (
	"fmt"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// The ports the classic receiver is reached on, fixed so the firewall can let them through (it does):
// the session on classicPort, audio, control and timing on classicUDPCount ports from classicUDPBase.
const (
	classicPort     = 5000
	classicUDPBase  = 6001
	classicUDPCount = 10
)

// airplay2Offset is how much later than its time the AirPlay 2 receiver hands over audio; told what is
// still to be heard (the delay file), it keeps in step on its own. 1 ms, by ear (TECHO5).
const airplay2Offset = 1 * time.Millisecond

// airplayLead is how far ahead of its time shairport-sync keeps audio on its way here: at 300 ms the
// queue ran dry every few seconds on an Echo (techo5-dot#96), none at 600 ms. Lead, not delay: the
// receiver counts it through the delay file.
const airplayLead = 600 * time.Millisecond

// shairportConf is shairport-sync's configuration: name as the AirPlay list shows it, audio to standard
// output as 16-bit stereo at 44.1 kHz, what plays (and its cover) to the metadata pipe metaPipe. The
// sender's slider does not scale the audio (ignore_volume_control); it moves the Show's volume instead
// (pvol, volume.go). airplay2 is the AirPlay 2 receiver, AirPlay 2 only, so it never quietly runs as
// classic under another name; otherwise the classic receiver on the fixed ports. interp is "basic" or
// "soxr"; anything else is basic: soxr took a whole core of the Show in Task 11 (P6-R12).
func shairportConf(name, metaPipe string, airplay2 bool, interp string) string {
	if interp != "soxr" {
		interp = "basic"
	}
	listen := fmt.Sprintf("\tport = %d;\n\tudp_port_base = %d;\n\tudp_port_range = %d;\n", classicPort, classicUDPBase, classicUDPCount)
	if airplay2 {
		listen = fmt.Sprintf("\tservice_type = \"airplay2\";\n\taudio_backend_latency_offset_in_seconds = %.3f;\n", airplay2Offset.Seconds()) +
			fmt.Sprintf("\taudio_backend_buffer_desired_length_in_seconds = %.3f;\n", airplayLead.Seconds())
	}
	listen += "\tignore_volume_control = \"yes\";\n"
	return fmt.Sprintf(`general = {
	name = %s;
	output_backend = "stdout";
	mdns_backend = "avahi";
	interpolation = %s;
%s};
sessioncontrol = {
	session_timeout = 60;
	allow_session_interruption = "yes";
};
stdout = {
	output_rate = %d;
	output_format = "S16_LE";
	output_channels = %d;
};
metadata = {
	enabled = "yes";
	include_cover_art = "yes";
	cover_art_cache_directory = "";
	pipe_name = %s;
	pipe_timeout = 5000;
};
`, confString(confName(name)), confString(interp), listen, inRate, channels, confString(metaPipe))
}

// defaultName is the name when none is set.
const defaultName = board.PlayerName

// confName is the name as the receiver is announced: unprintable and direction-changing characters
// out (a name in the AirPlay list must read as it is), cut to config.AirPlayNameMax characters, and
// to one DNS label less the 12 hex digits of the device id and the @ that come before it in the
// instance name, "AABBCCDDEEFF@Echo Show" (TECHO5 airplayName). Nothing left: "Echo Show".
func confName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if printable(r) {
			b.WriteRune(r)
		}
	}
	r := []rune(strings.TrimSpace(b.String()))
	if len(r) > config.AirPlayNameMax {
		r = r[:config.AirPlayNameMax]
	}
	n := strings.TrimSpace(layout.CutName(string(r), layout.LabelMax-len("AABBCCDDEEFF@")))
	if n == "" {
		return defaultName
	}
	return n
}

// printable is whether r may stand in a name: not a C0 or C1 control, DEL, or a character that turns
// the text's direction (which would show the name, or what follows it, reversed).
func printable(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7f && r < 0xa0:
		return false
	case r == 0x061c, r == 0x200e, r == 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return false
	}
	return true
}

// confString is s as a libconfig string: quoted, with quotes and backslashes escaped and anything
// unprintable left out (TECHO5 confString).
func confString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
