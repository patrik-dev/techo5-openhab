package boot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// SSH under the supervisor (P5-R26). TECHO5's daemon is what starts dropbear (its security
// feature, settleSSH in internal/feature/security/security.go); while reloaded runs, TECHO5's
// daemon does not, so the supervisor does the same in its place: only when TECHO5's own SSH switch
// is on, with TECHO5's command line, host keys and pid file, and never a second one. It never
// stops one: the switch cannot change while TECHO5 does not run.

// sshRecheck is how often the supervisor looks again, as TECHO5 does (security.recheck), so a
// dropbear that died comes back.
const sshRecheck = time.Minute

// sshStartWithin bounds one start of dropbear.
const sshStartWithin = 15 * time.Second

// From internal/feature/security/ssh.go (unexported there): where dropbear's host keys live and
// the pid file it writes. The keys directories are security.KeysDir and security.HomeSSHDir
// (sshDirs, per platform).
const (
	sshHostKeys = "/data/techo5-linux/dropbear"
	sshPidFile  = "/run/dropbear.pid"
)

// sshState is what TECHO5's settleSSH decides on, read with TECHO5's own code (security.State on
// the device, ssh_linux.go).
type sshState struct {
	Available bool // a slot boot of the Linux image with dropbear in PATH
	On        bool // TECHO5's SSH switch (security.ssh in its state.json)
	Running   bool // the listener in /run/dropbear.pid runs
	Keys      int  // authorized keys TECHO5 would let in
	Encrypted bool // Home Assistant's link has a device key
}

// sshEnv is where the supervisor reads and starts SSH; a zero field takes its default.
type sshEnv struct {
	state                      func() sshState
	run                        func(name string, args ...string) ([]byte, error)
	keysDir, homeDir, hostKeys string
}

func (e sshEnv) withDefaults() sshEnv {
	if e.state == nil {
		e.state = techo5SSHState
	}
	if e.run == nil {
		e.run = func(name string, args ...string) ([]byte, error) {
			// dropbear puts itself in the background at once; a start that hangs must not hold up
			// the supervisor's loop (crash handling, fallback, shutdown).
			ctx, cancel := context.WithTimeout(context.Background(), sshStartWithin)
			defer cancel()
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.WaitDelay = time.Second // a child left holding the output pipe does not block either
			return cmd.CombinedOutput()
		}
	}
	keys, home := sshDirs()
	if e.keysDir == "" {
		e.keysDir = keys
	}
	if e.homeDir == "" {
		e.homeDir = home
	}
	if e.hostKeys == "" {
		e.hostKeys = sshHostKeys
	}
	return e
}

// sshKeeper keeps dropbear as TECHO5 would and logs each new outcome once.
type sshKeeper struct {
	env  sshEnv
	last string
	due  time.Time // when the supervisor checks again (sshRecheck after the last check)
}

func newSSHKeeper(o Options) *sshKeeper { return &sshKeeper{env: o.ssh.withDefaults()} }

// check settles SSH and logs the outcome when it differs from the last; it reports whether it
// logged.
func (k *sshKeeper) check() bool {
	msg := k.settle()
	if msg == k.last {
		return false
	}
	k.last = msg
	if strings.HasPrefix(msg, "ssh: start failed") {
		slog.Error(msg)
	} else {
		slog.Info(msg)
	}
	return true
}

// settle is TECHO5's settleSSH without the stop: it starts dropbear when TECHO5 would and says
// what it did or why not.
func (k *sshKeeper) settle() string {
	st := k.env.state()
	switch {
	case !st.Available:
		return "ssh: not available here (no slot boot or no dropbear)"
	case !st.On:
		return "ssh: off in TECHO5 settings"
	case st.Running:
		return "ssh: running"
	case st.Keys == 0:
		return "ssh: on in TECHO5 settings, but no authorized keys; not started"
	case !st.Encrypted:
		return "ssh: not started while Home Assistant's link has no device key"
	}
	if err := k.start(); err != nil {
		return "ssh: start failed: " + err.Error()
	}
	return "ssh: started"
}

// start is TECHO5's defaultStartSSH (internal/feature/security/ssh.go): the keys checked where
// dropbear reads them, the host keys' directory made, and dropbear started, which puts itself in
// the background. Keys only: -s turns password logins off for every account.
func (k *sshKeeper) start() error {
	ensureDropbearSees(k.env.keysDir, k.env.homeDir)
	if err := os.MkdirAll(k.env.hostKeys, 0o700); err != nil {
		return err
	}
	out, err := k.env.run("dropbear", "-R", "-s", "-p", "22", "-P", sshPidFile)
	if err != nil {
		return errors.New(strings.TrimSpace(err.Error() + ": " + string(out)))
	}
	return nil
}

// ensureDropbearSees is the part of TECHO5's ensureDropbearSees (internal/feature/security/
// rootssh.go, unexported there) that cannot cost anybody a key: dropbear reads root's own
// .ssh/authorized_keys, which on a slot boot is a symlink to TECHO5's keys directory. A missing
// entry or a symlink aimed elsewhere is replaced by that link, a right one has its permissions put
// right. A real directory (the rescue image's arrangement) is left alone and only reported: TECHO5
// merges into it with its record of its own lines, which this does not repeat. Its only output is
// the log.
func ensureDropbearSees(keysDir, homeDir string) {
	if missingFromHome(keysDir, homeDir) == 0 {
		return
	}
	slog.Error("ssh: dropbear cannot see TECHO5's keys: it reads root's own authorized_keys, and what joins the two is broken",
		"dropbear_reads", filepath.Join(homeDir, "authorized_keys"))
	how, err := repairHome(keysDir, homeDir)
	if err != nil {
		slog.Error("ssh: root's authorized_keys not repaired; the keys cannot log in until it is put right on the device", "repair", how, "err", err)
		return
	}
	if n := missingFromHome(keysDir, homeDir); n > 0 {
		slog.Error("ssh: root's authorized_keys still lacks TECHO5's keys", "repair", how, "missing", n)
		return
	}
	slog.Info("ssh: root's authorized_keys put right", "repair", how)
}

// missingFromHome is how many of TECHO5's key lines are not in the file dropbear reads (a file that
// cannot be read holds none). Lines compare with their spacing squeezed, as TECHO5's normalizeKey.
func missingFromHome(keysDir, homeDir string) int {
	keys := keyLines(filepath.Join(keysDir, "authorized_keys"))
	have := make(map[string]bool)
	for _, k := range keyLines(filepath.Join(homeDir, "authorized_keys")) {
		have[k] = true
	}
	n := 0
	for _, k := range keys {
		if !have[k] {
			n++
		}
	}
	return n
}

func keyLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if n := strings.Join(strings.Fields(line), " "); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// repairHome is TECHO5's repairHome without its merge into a real directory.
func repairHome(keysDir, homeDir string) (how string, err error) {
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		return "none", err
	}
	if err := os.Chmod(keysDir, 0o700); err != nil {
		return "none", err
	}
	fi, err := os.Lstat(homeDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "linked", linkHome(keysDir, homeDir)
	case err != nil:
		return "none", err
	case fi.Mode()&os.ModeSymlink != 0:
		target, rerr := os.Readlink(homeDir)
		if rerr == nil && filepath.Clean(target) == filepath.Clean(keysDir) {
			return "permissions", fixPerms(keysDir)
		}
		if err := os.Remove(homeDir); err != nil {
			return "relinked", err
		}
		return "relinked", linkHome(keysDir, homeDir)
	case fi.IsDir():
		return "none", fmt.Errorf("%s is a real directory; TECHO5 merges its keys into it on its next run", homeDir)
	default:
		return "none", fmt.Errorf("%s is a file, not a directory or a symlink", homeDir)
	}
}

func linkHome(keysDir, homeDir string) error {
	if err := os.MkdirAll(filepath.Dir(homeDir), 0o700); err != nil {
		return err
	}
	if err := os.Symlink(keysDir, homeDir); err != nil {
		return err
	}
	return fixPerms(keysDir)
}

// fixPerms is what dropbear insists on: the directory and the file the owner's alone.
func fixPerms(dir string) error {
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	err := os.Chmod(filepath.Join(dir, "authorized_keys"), 0o600)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// SSHComesBack is reloaded -ssh-check, for tools/install.ps1 before it changes anything: whether
// the supervisor will have SSH running after a reboot (TECHO5's switch on, a slot boot with
// dropbear, a key, an encrypted link). why is a German sentence for the owner when it is no.
func SSHComesBack(o Options) (ok bool, why string) {
	return sshComesBack(o.ssh.withDefaults().state())
}

func sshComesBack(st sshState) (bool, string) {
	switch {
	case !st.Available:
		return false, "SSH ist hier nicht verfügbar (kein Slot-Start oder kein dropbear) – nach einem Neustart wäre das Gerät nicht mehr per SSH erreichbar."
	case !st.On:
		return false, "SSH ist in den TECHO5-Einstellungen aus – nach einem Neustart unter reloaded gäbe es kein SSH. Erst in TECHO5 (Home Assistant oder Einstellungen, Sicherheit) SSH einschalten."
	case st.Keys == 0:
		return false, "TECHO5 hat keinen SSH-Schlüssel hinterlegt – nach einem Neustart gäbe es kein SSH."
	case !st.Encrypted:
		return false, "Die Verbindung zu Home Assistant hat keinen Geräteschlüssel; TECHO5 startet SSH dann nicht, also auch reloaded nicht."
	}
	return true, ""
}
