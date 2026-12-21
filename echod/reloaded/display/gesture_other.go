//go:build !linux

package display

import "os"

// gestureOpenFlags: off Linux (tests) there is no O_NOFOLLOW; the Lstat before opening refuses links.
const gestureOpenFlags = os.O_RDONLY
