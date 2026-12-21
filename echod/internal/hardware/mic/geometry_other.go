//go:build !(dot && cannoli) || churro

package mic

import "github.com/patrik-dev/techo5-openhab/echod/internal/lib/array"

// arrayGeometry is unmeasured on this board, which keeps the delay and sum over the seven-microphone
// ring (beam.go) and its facing.
var arrayGeometry array.Geometry
