package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
)

// crashLog is where the Go runtime writes the report of a crash that ends the daemon (an unrecovered
// panic, a fatal error): type and stack. It holds what the runtime prints, never what reloaded logs.
const crashLog = "/data/techo-reloaded/crash.log"

// crashLogMax is the size above which the crash log is moved to crash.log.1 at start.
const crashLogMax = 1 << 20

// openFile opens the crash log; replaced in tests.
var openFile = os.OpenFile

// setupCrashOutput makes the runtime append its crash report to path (0600) as well as to stderr.
// A log over crashLogMax is moved to path.1 first (replacing an older one). closeFn takes the crash
// output back.
func setupCrashOutput(path string) (closeFn func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > crashLogMax {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	f, err := openFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()    // SetCrashOutput keeps its own copy of the descriptor
	_ = f.Chmod(0o600) // a log left by an older run keeps no wider mode
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		return nil, err
	}
	return func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) }, nil
}
