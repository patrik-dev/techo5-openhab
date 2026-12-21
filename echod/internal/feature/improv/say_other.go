//go:build !dot && linux && !panel

package improv

import "github.com/patrik-dev/techo5-openhab/echod/internal/hardware/speaker"

// said is nothing on a device with a screen: what it would say is on the screen.
func said(string) []speaker.Note { return nil }
