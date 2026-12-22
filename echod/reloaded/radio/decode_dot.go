//go:build linux && dot

package radio

import (
	"bufio"
	"io"

	tmedia "github.com/patrik-dev/techo5-openhab/echod/internal/feature/media"
)

// startDecoder decodes inside the daemon with TECHO5's own decoders: the Dot's image has no ffmpeg.
// They play MP3 and Ogg; AAC and HLS end with a reason. args are ffmpeg's and mean nothing here.
func startDecoder([]string) (*decoder, error) {
	return newGoDecoder(func(r *bufio.Reader) (io.Reader, error) { return tmedia.DecodeStream(r, "") }), nil
}
