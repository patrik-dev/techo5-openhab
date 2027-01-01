//go:build donut

package board

import (
	"os"
	"strings"
)

// The Echo Dot 3rd gen: the 2018 one (donut, D9N29T) and its 2019 refresh (crumpet, C78MP8). Built with
// -tags dot,donut, as TECHO5's own: one program and one TECHO5 image (techo5-donut) for both. They share
// the sound card, the microphones, the ring and the keys; the refresh has raw NAND in place of the eMMC,
// half the memory and a 32-bit kernel.
const (
	Name       = "donut"
	Short      = "Dot"
	PlayerName = "Echo Dot 3"

	TECHO5Daemon = "/usr/local/bin/echod"
	SlotsDir     = "/store/techo5/slots"

	HasRing = true
	// MP3Only: the techo5-donut image has no ffmpeg.
	MP3Only = true

	// AmbientCaps: both have a 4.4 kernel.
	AmbientCaps = true

	// MicBoost: TECHO5 keeps the Show's near-voice levels for this board (near_levels_other.go, which
	// says it was measured with them).
	MicBoost = 1

	ReleaseVersion = `^techo5-donut (v\d+\.\d+\.\d+)(?:\s|$|\()`

	// Asset, CompatAsset: this device's files in a release (.github/workflows/release.yml).
	Asset       = "reloaded-dot3-arm"
	CompatAsset = "compat-dot3.json"
)

// TestedTECHO5 are the TECHO5 Dot 3 versions reloaded was tested on (on a crumpet).
var TestedTECHO5 = []string{"v1.0.121"}

// TriesPath, TriesBlock, TriesHealthy: TECHO5's count of boots that never became healthy
// (etc/techo5/boot.sh).
var TriesPath, TriesBlock, TriesHealthy = tries(refresh)

const (
	refreshName = "crumpet"
	refreshID   = "A1RABVCI4QCIKC"
)

// refresh is whether this is the 2019 one.
var refresh = isRefresh(os.ReadFile)

func isRefresh(read func(string) ([]byte, error)) bool {
	b, err := read("/proc/idme/device_type_id")
	return err == nil && strings.Trim(string(b), "\x00 \t\r\n") == refreshID
}

// tries is where the count is: a block of the misc partition as on the 2nd gen Dot, on the refresh, whose
// misc TECHO5 never writes, a file.
func tries(refresh bool) (path string, block int64, healthy string) {
	if refresh {
		return "/store/techo5/tries", 0, "0 healthy"
	}
	return "/dev/mmcblk0p8", 14, "TECHO5-TRIES 0 healthy"
}

// Running is the board this is, given what the TECHO5 code here takes it for, and whether this build is
// for it. That code is older than TECHO5's support for the refresh and takes it for a 2nd gen Dot.
func Running(known string) (name string, ok bool) { return running(known, refresh) }

func running(known string, refresh bool) (string, bool) {
	if refresh {
		return refreshName, true
	}
	return known, known == Name
}
