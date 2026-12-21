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
)

// SupportedTECHO5 are the TECHO5 versions (the daemon's version in /etc/techo5-release) reloaded
// was tested on.
var SupportedTECHO5 = []string{"v1.6.84"}

// Board is the device these versions are for.
const Board = "cronos"

// ReleasePath is the file TECHO5 leaves on the Show; a variable so tests can point elsewhere.
var ReleasePath = "/etc/techo5-release"

var daemonVersion = regexp.MustCompile(`daemon echod version (v\d+\.\d+\.\d+)(?:\s|$|\()`)

// ReadTECHO5 returns the TECHO5 daemon version named in the release file at path ("daemon echod
// version vX.Y.Z"); an unreadable file or one without that phrase is an error.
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
