//go:build !linux || dot

package display

import (
	"context"
	"errors"
	"image"
)

// errUnsupported: there is no Echo Show screen off Linux, nor on the Echo Dot. Tests use a fake Hardware.
var errUnsupported = errors.New("display: no screen on this device")

// Screen stands in for the device's screen off Linux and on the Echo Dot; Open always fails.
type Screen struct{}

var _ Hardware = (*Screen)(nil)

// Open fails off Linux.
func Open(context.Context) (*Screen, error) { return nil, errUnsupported }

func (*Screen) RunTouch(context.Context) error             { return errUnsupported }
func (*Screen) TouchErr() error                            { return errUnsupported }
func (*Screen) Close() error                               { return nil }
func (*Screen) PixFmt() string                             { return "" }
func (*Screen) Canvas() *image.RGBA                        { return nil }
func (*Screen) Present() error                             { return errUnsupported }
func (*Screen) PresentFrame([]byte, image.Rectangle) error { return errUnsupported }
func (*Screen) Settle() error                              { return errUnsupported }
func (*Screen) SetBacklight(int) error                     { return errUnsupported }
func (*Screen) Gestures() <-chan Gesture                   { return nil }
