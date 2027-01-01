//go:build cannoli && !brownie

package board

// The Echo Dot 5th gen (cannoli, C2N6L4). Built with -tags dot,cannoli: it is a Dot, so the
// dot-tagged files (MP3-only radio decode, no display, the Dot's helper programs) apply, and this
// file replaces board_dot.go's biscuit constants (board_dot.go is dot && !cannoli). The split mirrors
// TECHO5's own, whose cannoli build is -tags dot,cannoli and whose few cannoli-specific files guard
// with !cannoli (internal/hardware/mic/near_levels_dot.go, for one).
const (
	Name  = "cannoli"
	Short = "Dot"
	// PlayerName is not the 2nd gen Dot's: Music Assistant tells players apart by name.
	PlayerName = "Echo Dot 5"

	// TECHO5Daemon: install-cannoli installs TECHO5's daemon as usr/local/bin/echod, the same as the
	// 2nd gen Dot.
	TECHO5Daemon = "/usr/local/bin/echod"
	// SlotsDir: cannoli's store sits on userdata at /data/techo5-store/techo5, reached at runtime as
	// /store/techo5 (install-cannoli reads /store/techo5/tries), so the slots are /store/techo5/slots,
	// as on the 2nd gen Dot.
	SlotsDir = "/store/techo5/slots"

	// TriesPath, TriesBlock, TriesHealthy: TECHO5's count of boots that never became healthy, a file
	// on this board (init-cannoli, etc/techo5/boot.sh). At five, no slot is booted any more.
	TriesPath    = "/store/techo5/tries"
	TriesBlock   = 0
	TriesHealthy = "0 healthy"

	// HasRing: the Dot 5 shows its state on a ring of lights, not a screen.
	HasRing = true
	// MP3Only: the cannoli rootfs has no ffmpeg (techo5-cannoli-rootfs-v1.0.113), so only MP3 stations
	// play, as on the 2nd gen Dot.
	MP3Only = true

	// AmbientCaps: cannoli's kernel is 5.4, well past the 4.3 the Show needs for a program to start as
	// another user with single rights. Unlike the 2nd gen Dot (kernel 3.18), cannoli has it.
	AmbientCaps = true

	// MicBoost: cannoli's microphones are not the 2nd gen Dot's. TECHO5 groups cannoli with the Show
	// for near levels (internal/hardware/mic/near_levels_other.go is !dot || donut || cannoli, while
	// near_levels_dot.go is dot && !donut && !cannoli), so cannoli reads at the absolute levels the
	// capture's speechFloor and roomNearMin were set to on the Show. No boost. (Verify on the device:
	// the biscuit value came from TECHO5's own measurements, and cannoli has not been heard yet.)
	MicBoost = 1

	ReleaseVersion = `^techo5-cannoli (v\d+\.\d+\.\d+)(?:\s|$|\()`

	// Asset, CompatAsset: this device's files in a release (.github/workflows/release.yml).
	Asset       = "reloaded-dot5-arm"
	CompatAsset = "compat-dot5.json"
)

// TestedTECHO5 are the TECHO5 Dot 5 versions reloaded was tested on.
var TestedTECHO5 = []string{"v1.0.113"}
