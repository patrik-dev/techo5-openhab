//go:build !linux

package radio

import "errors"

// startDecoder: radio is decoded only on the device.
func startDecoder([]string) (*decoder, error) {
	return nil, errors.New("radio: decoding only on the device")
}
