// Command fbshot saves what the Echo Show's screen shows as a PNG, in the landscape orientation the
// daemon draws (960x480). It only reads the framebuffer, so it runs beside TECHO5 or reloaded and
// changes nothing on the screen; tools/screenshot.ps1 runs it and fetches the picture.
//
//	/data/local/tmp/fbshot -o /data/local/tmp/shot.png
package main

import (
	"flag"
	"fmt"
	"image/png"
	"os"
)

func main() {
	out := flag.String("o", "/data/local/tmp/shot.png", "where to write the PNG")
	flag.Parse()

	buf, v, line, err := readFB()
	if err != nil {
		fail(err)
	}
	if v.BitsPerPixel != 32 {
		fail(fmt.Errorf("%d bits per pixel, want 32", v.BitsPerPixel))
	}
	img := toCanvas(buf, v, line)
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		fail(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		os.Remove(*out) // no half-written picture left behind
		fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(*out)
		fail(err)
	}
	fmt.Printf("%dx%d from a %dx%d panel (yoffset %d) -> %s\n", img.Rect.Dx(), img.Rect.Dy(), v.Xres, v.Yres, v.Yoffset, *out)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fbshot:", err)
	os.Exit(1)
}
