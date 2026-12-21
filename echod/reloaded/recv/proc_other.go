//go:build !linux

package recv

import (
	"context"
	"errors"
)

// The receivers run only on the device.
var errNotLinux = errors.New("nur auf dem Gerät")

func platformStart(Spec) (Process, error) { return nil, errNotLinux }

// AvahiRunning is never true off the device.
func AvahiRunning(context.Context) bool { return false }
