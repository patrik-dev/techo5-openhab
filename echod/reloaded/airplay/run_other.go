//go:build !linux

package airplay

import (
	"context"
	"errors"
)

// The receiver and the firewall door run only on the device.
var errNotLinux = errors.New("nur auf dem Gerät")

func platformPrepare(context.Context, *Receiver) (*plumbing, error) { return nil, errNotLinux }

func platformIptables(string, ...string) error { return errNotLinux }
