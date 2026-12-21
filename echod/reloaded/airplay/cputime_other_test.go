//go:build !linux && !windows

package airplay

import "time"

func cpuTime() time.Duration { return 0 }
