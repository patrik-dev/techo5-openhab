//go:build linux

package display

import "syscall"

// gestureOpenFlags open the gesture file without following a link (a link fails) and without
// waiting on a FIFO put there.
const gestureOpenFlags = syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
