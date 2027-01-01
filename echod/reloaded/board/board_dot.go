//go:build dot && !cannoli && !donut

package board

const (
	Name       = "biscuit"
	Short      = "Dot"
	PlayerName = "Echo Dot"

	TECHO5Daemon = "/usr/local/bin/echod"
	SlotsDir     = "/store/techo5/slots"

	// TriesPath, TriesBlock, TriesHealthy: TECHO5's count of boots that never became healthy, on this
	// board a 512-byte block of the misc partition (tools/linux/init, etc/techo5/boot.sh). At five, no
	// slot is booted any more.
	TriesPath    = "/dev/mmcblk0p8"
	TriesBlock   = 14
	TriesHealthy = "TECHO5-TRIES 0 healthy"

	HasRing = true
	MP3Only = true

	// AmbientCaps: the Dot's kernel is 3.18.
	AmbientCaps = false

	// MicBoost: the Dot's microphones read at least 12 dB under the Show's (TECHO5's measurements,
	// internal/hardware/mic/near_levels_dot.go: speech from 1 to 2 m at -52 to -57 dBFS, a quiet room
	// at -72 to -74). Five times (14 dB) brings both to where the capture's absolute levels
	// (speechFloor, roomNearMin), set on the Show, expect them. The wake word model has its own gain
	// control and gets the samples as they are.
	MicBoost = 5

	ReleaseVersion = `^techo5-dot (v\d+\.\d+\.\d+)(?:\s|$|\()`

	// Asset, CompatAsset: this device's files in a release (.github/workflows/release.yml).
	Asset       = "reloaded-dot-arm"
	CompatAsset = "compat-dot.json"
)

// TestedTECHO5 are the TECHO5 Dot versions reloaded was tested on.
var TestedTECHO5 = []string{"v1.0.113"}
