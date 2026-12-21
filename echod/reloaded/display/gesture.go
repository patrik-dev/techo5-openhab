package display

import (
	"context"
	"image"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// GestureKind is what the finger did.
type GestureKind int

const (
	GestureTap        GestureKind = iota // a short touch
	GestureHold                          // a finger that stayed put (about half a second)
	GestureRelease                       // the held finger lifted
	GestureSwipeLeft                     // a sideways swipe to the left
	GestureSwipeRight                    // a sideways swipe to the right
)

func (k GestureKind) String() string {
	switch k {
	case GestureTap:
		return "tap"
	case GestureHold:
		return "hold"
	case GestureRelease:
		return "release"
	case GestureSwipeLeft:
		return "swipe_left"
	case GestureSwipeRight:
		return "swipe_right"
	}
	return "gesture(" + strconv.Itoa(int(k)) + ")"
}

// Gesture is one gesture in canvas coordinates (960x480). At is where a tap or hold came down, where
// a held finger lifted, and where a swipe started (nothing for a swipe written to GesturePath).
type Gesture struct {
	Kind GestureKind
	At   image.Point
}

// GesturePath is where InjectGestures looks for gestures written by hand on the device.
const GesturePath = "/run/techo-reloaded/gesture"

const (
	injectMaxBytes = 256 // a bigger file is refused
	injectMaxLines = 8   // lines after these are ignored
	canvasW        = 960
	canvasH        = 480
)

// injectEvery is how often InjectGestures looks at its file.
var injectEvery = 250 * time.Millisecond

// InjectGestures lets a test on the device touch the screen without a finger: every 250 ms it reads
// path, removes it and sends the gestures listed there to out, until ctx ends. Only a regular file of
// at most 256 bytes is read (anything else is removed unread); each line is "tap X Y", "hold X Y",
// "release X Y", "swipe_left" or "swipe_right" in canvas coordinates, at most 8 lines. A bad line is
// logged and skipped. Sending does not block: a gesture with no room in out is dropped.
func InjectGestures(ctx context.Context, path string, out chan<- Gesture) {
	t := time.NewTicker(injectEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, g := range readInjected(path) {
			slog.Info("display: injected gesture", "kind", g.Kind.String(), "x", g.At.X, "y", g.At.Y)
			select {
			case out <- g:
			default:
				slog.Warn("display: injected gesture dropped, queue full", "kind", g.Kind.String())
			}
		}
	}
}

// readInjected reads and removes path; nil when there is nothing (good) to read.
func readInjected(path string) []Gesture {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	defer os.Remove(path)
	if !fi.Mode().IsRegular() || fi.Size() > injectMaxBytes {
		slog.Warn("display: gesture file refused (not a small regular file)", "size", fi.Size())
		return nil
	}
	f, err := os.OpenFile(path, gestureOpenFlags, 0)
	if err != nil {
		slog.Warn("display: gesture file refused (cannot open it as a plain file)")
		return nil
	}
	defer f.Close()
	// Checked again on the open file: the name may have been swapped since the Lstat.
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > injectMaxBytes {
		slog.Warn("display: gesture file refused (not a small regular file)")
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, injectMaxBytes+1))
	if err != nil || len(b) > injectMaxBytes {
		slog.Warn("display: gesture file refused (unreadable or grew)")
		return nil
	}
	var out []Gesture
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	if len(lines) > injectMaxLines {
		slog.Warn("display: gesture file has too many lines, the rest ignored", "lines", len(lines), "max", injectMaxLines)
		lines = lines[:injectMaxLines]
	}
	for i, l := range lines {
		g, ok := parseGesture(strings.TrimSpace(l))
		if !ok {
			slog.Warn("display: bad gesture line skipped", "line", i+1)
			continue
		}
		out = append(out, g)
	}
	return out
}

// parseGesture reads one line of the gesture file.
func parseGesture(l string) (Gesture, bool) {
	f := strings.Fields(l)
	if len(f) == 0 {
		return Gesture{}, false
	}
	kinds := map[string]GestureKind{"tap": GestureTap, "hold": GestureHold, "release": GestureRelease,
		"swipe_left": GestureSwipeLeft, "swipe_right": GestureSwipeRight}
	k, ok := kinds[f[0]]
	if !ok {
		return Gesture{}, false
	}
	if k == GestureSwipeLeft || k == GestureSwipeRight {
		return Gesture{Kind: k}, len(f) == 1
	}
	if len(f) != 3 {
		return Gesture{}, false
	}
	x, errX := strconv.Atoi(f[1])
	y, errY := strconv.Atoi(f[2])
	if errX != nil || errY != nil || x < 0 || y < 0 || x >= canvasW || y >= canvasH {
		return Gesture{}, false
	}
	return Gesture{Kind: k, At: image.Pt(x, y)}, true
}
