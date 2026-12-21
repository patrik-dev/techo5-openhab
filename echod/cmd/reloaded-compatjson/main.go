// Command reloaded-compatjson prints the compat.json release asset: the TECHO5 versions this reloaded is
// tested with (compat.SupportedTECHO5, the only copy of that list) and the board.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/compat"
)

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "reloaded-compatjson:", err)
		os.Exit(1)
	}
}

func run(w io.Writer) error {
	b, err := compat.JSON()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}
