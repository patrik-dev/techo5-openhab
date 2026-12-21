//go:build linux

package recv

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The system bus avahi registers on, and the program that starts one.
const (
	busSocket = "/run/dbus/system_bus_socket"
	dbusPath  = "/usr/bin/dbus-daemon"
)

// AvahiRunning is whether avahi says, on the system bus, that it is up and its name is settled.
func AvahiRunning(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "dbus-send", "--system", "--print-reply", "--dest=org.freedesktop.Avahi",
		"/", "org.freedesktop.Avahi.Server.GetState").Output()
	// AVAHI_SERVER_RUNNING is 2.
	return err == nil && strings.Contains(string(out), "int32 2")
}

// EnsureBus starts the system bus if nothing has (TECHO5 avahi.go ensureBus, without its lock against
// Bluetooth's start: TECHO5's daemon is not running beside reloaded). Started detached, as TECHO5 does.
func EnsureBus() {
	if _, err := os.Stat(busSocket); err == nil {
		return
	}
	if out, err := exec.Command("pidof", "dbus-daemon").Output(); err == nil && len(out) > 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(busSocket), 0o755)
	_ = exec.Command("dbus-uuidgen", "--ensure").Run()
	if err := exec.Command(dbusPath, "--system", "--fork", "--nopidfile").Run(); err != nil {
		slog.Warn("recv: starting the system bus failed; avahi needs it", "err", err)
		return
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(busSocket); err == nil {
			return
		}
	}
}

// KillLeftovers ends programs left from an earlier run whose executable is exactly one of paths (TECHO5
// avahi.go killLeftovers): a second avahi will not start beside the first. Nothing else is touched.
func KillLeftovers(paths ...string) {
	ours := map[string]bool{}
	for _, p := range paths {
		ours[p] = true
	}
	isOurs := func(pid int) bool {
		exe, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
		return err == nil && ours[exe]
	}
	dirs, _ := os.ReadDir("/proc")
	var found []int
	for _, d := range dirs {
		if pid, err := strconv.Atoi(d.Name()); err == nil && pid != os.Getpid() && isOurs(pid) {
			found = append(found, pid)
		}
	}
	if len(found) == 0 {
		return
	}
	slog.Warn("recv: ending what an earlier run left behind", "pids", found)
	for _, pid := range found {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	time.Sleep(time.Second)
	for _, pid := range found {
		// Only what is still one of them: a number freed in that second may be something else's now.
		if isOurs(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
