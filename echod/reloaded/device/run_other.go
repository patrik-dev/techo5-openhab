//go:build !linux

// Package device holds the parts of techo-reloaded that talk to the Echo Show hardware.
package device

import (
	"context"
	"errors"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

// Run is not available off the device.
func Run(context.Context, *settings.Store) error {
	return errors.New("device.Run läuft nur unter Linux")
}
