//go:build !linux

package main

import "errors"

// readFB: there is no framebuffer to read off Linux.
func readFB() ([]byte, fbVar, int, error) {
	return nil, fbVar{}, 0, errors.New("fbshot runs on the device (linux) only")
}
