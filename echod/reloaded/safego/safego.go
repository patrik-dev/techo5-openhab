// Package safego runs background work so that a panic in it is logged and swallowed instead of
// ending the daemon.
package safego

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// Run calls f and recovers a panic in it. The panic's value is logged only by its type: it could
// hold a secret or a stream address. It reports whether f panicked.
func Run(name string, f func()) (panicked bool) {
	defer func() {
		if v := recover(); v != nil {
			panicked = true
			slog.Error("background task panicked; it ended, the daemon runs on",
				"task", name, "panic_type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
		}
	}()
	f()
	return false
}

// Go runs f on a new goroutine through Run.
func Go(name string, f func()) {
	go Run(name, f)
}

// Crash calls f for work whose panic is meant to end the process (the daemon's vital parts: the
// supervisor starts it again). If f panics, Crash panics anew with a value that names only the task
// and the panic's type and carries the original stack: the runtime prints the value of the panic
// that ends the process (stderr, crash log), and the original one could hold a secret or house data.
func Crash(name string, f func()) {
	var typ string
	var stack []byte
	func() {
		defer func() {
			if v := recover(); v != nil {
				typ, stack = fmt.Sprintf("%T", v), debug.Stack()
			}
		}()
		f()
	}()
	if stack != nil {
		// Outside the recovering call: the runtime prints only this panic, not the original as
		// "[recovered]".
		panic(fmt.Sprintf("%s panicked (%s); its value is not shown\noriginal stack:\n%s", name, typ, stack))
	}
}
