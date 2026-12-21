//go:build linux

package diag

import "github.com/patrik-dev/techo5-openhab/echod/internal/lib/bootreason"

func rebootForFSCheck() error {
	return bootreason.Reboot(bootreason.Restart)
}
