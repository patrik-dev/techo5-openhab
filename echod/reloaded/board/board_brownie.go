//go:build brownie

package board

// The Echo Dot 4th gen without clock (brownie, B7W64E). Built with -tags dot,cannoli,brownie, as TECHO5's
// own: it is built on the Echo Dot 5th gen's, and this file replaces board_cannoli.go.
const (
	Name       = "brownie"
	Short      = "Dot"
	PlayerName = "Echo Dot 4"

	TECHO5Daemon = "/usr/local/bin/echod"
	// SlotsDir: the store is on userdata, reached at runtime as /store/techo5, as on the Dot 5.
	SlotsDir = "/store/techo5/slots"

	// TriesPath, TriesBlock, TriesHealthy: TECHO5's count of boots that never became healthy, a file
	// on this board (etc/techo5/boot.sh).
	TriesPath    = "/store/techo5/tries"
	TriesBlock   = 0
	TriesHealthy = "0 healthy"

	HasRing = true
	// MP3Only: the techo5-brownie image has no ffmpeg.
	MP3Only = true

	// AmbientCaps: the kernel is 4.9.
	AmbientCaps = true

	// MicBoost: TECHO5 keeps the Show's near-voice levels for this board (near_levels_other.go).
	MicBoost = 1

	ReleaseVersion = `^techo5-brownie (v\d+\.\d+\.\d+)(?:\s|$|\()`

	// Asset, CompatAsset: this device's files in a release (.github/workflows/release.yml).
	Asset       = "reloaded-dot4-arm"
	CompatAsset = "compat-dot4.json"
)

// TestedTECHO5 are the TECHO5 Dot 4 versions reloaded was tested on.
var TestedTECHO5 = []string{"v1.0.121"}
