package device

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// diagnose is the report of this device now.
func diagnose(c config.Config, t api.TECHO5, started time.Time, wakeEngine string) string {
	now := time.Now()
	facts := []diagFact{
		{"reloaded", Version},
		{"device", board.Name + " (" + board.Short + ")"},
		{"techo5", fmt.Sprintf("%s tested=%t", t.Version, t.Supported)},
		{"running", now.Sub(started).Round(time.Second).String()},
		{"kernel", firstLine("/proc/sys/kernel/osrelease")},
		{"uptime", firstLine("/proc/uptime")},
		{"load", firstLine("/proc/loadavg")},
		{"memory", memory()},
		{"free on /data", free("/data")},
		{"settings", diagSettings(c)},
		{"wake engine", wakeEngine},
		{"last fallback", fallbackText()},
	}
	return diagnosis(facts, c, tail(boot.DefaultOptions().Log, diagLines), now)
}

func firstLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "?"
	}
	s, _, _ := strings.Cut(string(b), "\n")
	return s
}

func memory() string {
	b, _ := os.ReadFile("/proc/meminfo")
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "MemTotal:") || strings.HasPrefix(l, "MemAvailable:") {
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
	}
	return strings.Join(out, ", ")
}

func free(path string) string {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return "?"
	}
	return fmt.Sprintf("%d MB", uint64(st.Bavail)*uint64(st.Bsize)>>20)
}
