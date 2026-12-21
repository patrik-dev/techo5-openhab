//go:build !linux

package camera

import (
	"errors"
	"io"
)

// startDecoder: live video is decoded only on the device.
func startDecoder([]string) (io.ReadCloser, process, func() string, error) {
	return nil, nil, nil, errors.New("camera: live video only on the device")
}
