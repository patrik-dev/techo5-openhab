package airplay

// Herkunft: TECHO5 internal/feature/streaming/airplayvolume.go (airplayStep, Stand fefb1019), on
// reloaded's levels 0–10 instead of media's 30 steps; always on (P6-R4).

import (
	"math"
	"strconv"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// The ends of the AirPlay slider in decibels. The sender says -144 for the slider at the bottom (mute).
const (
	lowestDB  = -30.0
	highestDB = 0.0
)

// step is the Show's level for the data of a pvol item, "airplay_volume,volume,lowest,highest": the
// first is the slider, -30 to 0 dB, spread evenly over the levels 0 to music.MaxLevel. Mute (-144) and
// anything under the bottom is 0. ok is false for data that is not that.
func step(data string) (level int, ok bool) {
	first, _, _ := strings.Cut(strings.TrimSpace(data), ",")
	db, err := strconv.ParseFloat(strings.TrimSpace(first), 64)
	if err != nil || math.IsNaN(db) || math.IsInf(db, 0) {
		return 0, false
	}
	db = max(lowestDB, min(db, highestDB))
	return int(math.Round((db - lowestDB) / (highestDB - lowestDB) * music.MaxLevel)), true
}
