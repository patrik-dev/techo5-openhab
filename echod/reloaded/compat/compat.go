// Package compat knows which TECHO5 versions this reloaded was tested on. A TECHO5 version that is
// not on the list only earns a warning and a note on the configuration page: reloaded keeps running
// and the boot supervisor never hands back to TECHO5 because of it.
package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
)

// SupportedTECHO5 are the TECHO5 versions (the daemon's version in /etc/techo5-release) reloaded
// was tested on.
var SupportedTECHO5 = board.TestedTECHO5

// Board is the device these versions are for.
const Board = board.Name

// ReleasePath is the file TECHO5 leaves on the Show; a variable so tests can point elsewhere.
var ReleasePath = "/etc/techo5-release"

var daemonVersion = regexp.MustCompile(board.ReleaseVersion)

// ReadTECHO5 returns the TECHO5 version named in the release file at path (the Show: "daemon echod
// version vX.Y.Z", the Dots: "techo5-dot vX.Y.Z",
// "techo5-donut vX.Y.Z", "techo5-brownie vX.Y.Z", "techo5-cannoli vX.Y.Z"); an unreadable file or one without that phrase is an error.
func ReadTECHO5(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("compat: %w", err)
	}
	m := daemonVersion.FindSubmatch(b)
	if m == nil {
		return "", errors.New("compat: no TECHO5 daemon version in " + path)
	}
	return string(m[1]), nil
}

// Supported reports whether v is a version reloaded was tested on.
func Supported(v string) bool {
	for _, s := range SupportedTECHO5 {
		if s == v {
			return true
		}
	}
	return false
}

// Message is the text of -compat-check for an unsupported version v.
func Message(v string) string {
	return fmt.Sprintf("TECHO5 %s is not tested with this reloaded (tested: %s)", v, strings.Join(SupportedTECHO5, ", "))
}

// JSON is the machine-readable list printed by -compat-json.
func JSON() ([]byte, error) {
	return json.Marshal(struct {
		TECHO5 []string `json:"techo5"`
		Board  string   `json:"board"`
	}{SupportedTECHO5, Board})
}
