// Command camcheck measures a camera on the device beside the running TECHO5: one snapshot (time,
// size) and the live stream through camera.OpenStream (time to the first frame, frames per second).
// It shows nothing on the screen and never prints the camera's address or login.
//
//	/data/local/tmp/camcheck -camera haustuer -seconds 15
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

func main() {
	cfgPath := flag.String("config", "/data/misc/techo-reloaded/config.json", "configuration with the cameras")
	name := flag.String("camera", "haustuer", "camera key in the configuration")
	seconds := flag.Int("seconds", 15, "how long to read the live stream")
	stream := flag.String("stream", "", `"main" or "sub" instead of the configured stream`)
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fail("config: cannot load") // the error could quote the file
	}
	cam, ok := cfg.Cameras[*name]
	if !ok {
		fail("no camera " + *name + " in the configuration")
	}
	if *stream != "" {
		cam.Stream = *stream
	}
	fmt.Printf("camera %s, stream %s\n", *name, cam.Stream)

	start := time.Now()
	img, err := camera.Snapshot(context.Background(), cam)
	if err != nil {
		fmt.Printf("snapshot: failed after %.2f s: %s\n", time.Since(start).Seconds(), camera.Redact(cam, err.Error()))
	} else {
		fmt.Printf("snapshot: %dx%d in %.2f s\n", img.Bounds().Dx(), img.Bounds().Dy(), time.Since(start).Seconds())
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*seconds)*time.Second+10*time.Second)
	defer cancel()
	start = time.Now()
	st, err := camera.OpenStream(ctx, cam)
	if err != nil {
		fail("live: " + camera.Redact(cam, err.Error()))
	}
	var first time.Time
	frames := 0
	until := time.NewTimer(time.Duration(*seconds) * time.Second)
	defer until.Stop()
	noFirst := time.NewTimer(10 * time.Second)
	defer noFirst.Stop()
loop:
	for {
		select {
		case f, ok := <-st.Frames():
			if !ok {
				fmt.Println("live: stream ended early")
				break loop
			}
			if len(f) != camera.FrameSize {
				fmt.Printf("live: frame of %d bytes, want %d\n", len(f), camera.FrameSize)
			}
			if frames == 0 {
				first = time.Now()
				fmt.Printf("live: first frame after %.2f s\n", first.Sub(start).Seconds())
			}
			frames++
		case <-noFirst.C:
			if frames == 0 {
				fmt.Println("live: no frame within 10 s")
				break loop
			}
		case <-until.C:
			break loop
		}
	}
	end := time.Now()
	closeStart := time.Now()
	_ = st.Close()
	fmt.Printf("live: closed in %.2f s\n", time.Since(closeStart).Seconds())
	if frames > 1 {
		fmt.Printf("live: %d frames, %.1f frames/s after the first\n", frames, float64(frames-1)/end.Sub(first).Seconds())
	} else {
		fmt.Printf("live: %d frames\n", frames)
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "camcheck:", msg)
	os.Exit(1)
}
