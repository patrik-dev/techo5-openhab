//go:build !linux

package boot

// Off the Show (host tests) there is no TECHO5 and no dropbear: SSH is never available.
func techo5SSHState() sshState { return sshState{} }

// sshDirs are security.KeysDir and security.HomeSSHDir on the Show (ssh_linux.go).
func sshDirs() (keys, home string) { return "/data/misc/techo5/ssh", "/root/.ssh" }
