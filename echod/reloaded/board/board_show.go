//go:build !dot && !cannoli

package board

const (
	// Name is layout.Board of the device this build is for.
	Name = "cronos"
	// Short is what German sentences call the device ("auf dem Show").
	Short = "Show"
	// PlayerName is the AirPlay name of a device without one in its configuration.
	PlayerName = "Echo Show"

	// TECHO5Daemon is TECHO5's daemon as its techo5-run starts it.
	TECHO5Daemon = "/usr/local/bin/techo5"
	// SlotsDir holds the state of TECHO5's system slots.
	SlotsDir = "/store/slots"

	// TriesPath, TriesBlock, TriesHealthy: the Show has no count of unhealthy boots of a good slot, only
	// the tries of a slot on trial, which reloaded leaves to TECHO5 (boot.Preflight).
	TriesPath    = ""
	TriesBlock   = 0
	TriesHealthy = ""

	// HasRing: the device shows its state on a ring of lights instead of a screen.
	HasRing = false
	// MP3Only: the image has no ffmpeg, so only MP3 stations can be played.
	MP3Only = false

	// AmbientCaps: the kernel (4.3 and up) can start a program as another user with single rights.
	AmbientCaps = true

	// MicBoost multiplies the microphone's samples for everything but the wake word model.
	MicBoost = 1

	// ReleaseVersion finds TECHO5's version in /etc/techo5-release.
	ReleaseVersion = `daemon echod version (v\d+\.\d+\.\d+)(?:\s|$|\()`

	// Asset, CompatAsset: this device's files in a release (.github/workflows/release.yml).
	Asset       = "reloaded-arm"
	CompatAsset = "compat.json"
)

// TestedTECHO5 are the TECHO5 versions reloaded was tested on.
var TestedTECHO5 = []string{"v1.6.84"}
