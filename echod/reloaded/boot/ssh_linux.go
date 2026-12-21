//go:build linux

package boot

import "github.com/patrik-dev/techo5-openhab/echod/internal/feature/security"

// techo5SSHState reads TECHO5's SSH state with TECHO5's own code: security.State checks for a slot
// boot with dropbear, reads the switch from TECHO5's state.json (config.Get), the listener from
// /run/dropbear.pid, the authorized keys as settleSSH counts them, and whether Home Assistant's link
// has a device key. TECHO5's config is loaded once per process (config.Get), so the switch is the one
// at the supervisor's start: right while TECHO5 does not run, as nothing else changes it.
func techo5SSHState() sshState {
	st := security.Get().State()
	return sshState{Available: st.SSHAvailable, On: st.SSH, Running: st.SSHRunning, Keys: len(st.Keys), Encrypted: st.Encrypted}
}

func sshDirs() (keys, home string) { return security.KeysDir, security.HomeSSHDir }
