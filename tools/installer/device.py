"""The Show's side of the installer: the same remote commands as tools/device.ps1.

Processes are matched by command line with an anchored pattern (BusyBox pgrep/pkill -x do not match
there), and the anchor keeps the remote shell's own command line out of the match.
"""
import time

from .ssh import SshError

DIR = "/data/techo-reloaded"
MISC = "/data/misc/techo-reloaded"
BINARY = DIR + "/reloaded"
NEW_BINARY = DIR + "/reloaded.new"
CONFIG = MISC + "/config.json"
NEW_CONFIG = CONFIG + ".new"
RC_LOCAL = "/data/techo5-linux/rc.local"
RC_LOCAL_NEW = RC_LOCAL + ".new"
# Line 2 of an rc.local the installer wrote; only such an rc.local is replaced or removed. The same
# text as tools/install.ps1 writes, so either tool recognises the other's.
RC_MARKER = "# techo-reloaded (tools/install.ps1)"
TECHO5_RELEASE = "/etc/techo5-release"
LOGIN_CODE = "/run/techo-reloaded/login-code"

# The boot supervisor (rc.local execs it) and the reloaded it starts.
SUPERVISOR_MATCH = "'^/data/techo-reloaded/reloaded -supervise'"
CHILD_MATCH = "'^/data/techo-reloaded/reloaded$'"

# Stops the running reloaded by its PID (SIGTERM, up to 10 s, then SIGKILL); the hold stays.
STOP_CHILD_CMD = ("for p in $(pgrep -f " + CHILD_MATCH + "); do kill $p; n=0; while kill -0 $p 2>/dev/null && "
                  "[ $n -lt 10 ]; do sleep 1; n=$((n+1)); done; if kill -0 $p 2>/dev/null; then kill -9 $p; fi; done; true")

# Stops the supervisor (it stops reloaded and removes the hold itself; up to 20 s, then it is killed),
# then any reloaded left, and removes the hold: init starts TECHO5 again.
STOP_ALL_CMD = (
    "pkill -f " + SUPERVISOR_MATCH + "; n=0; while pgrep -f " + SUPERVISOR_MATCH +
    " >/dev/null && [ $n -lt 20 ]; do sleep 1; n=$((n+1)); done; pkill -9 -f " + SUPERVISOR_MATCH + "; "
    "pkill -f ^/data/techo-reloaded/reloaded; n=0; while pgrep -f ^/data/techo-reloaded/reloaded >/dev/null && "
    "[ $n -lt 10 ]; do sleep 1; n=$((n+1)); done; if pgrep -f ^/data/techo-reloaded/reloaded >/dev/null; then "
    "pkill -9 -f ^/data/techo-reloaded/reloaded; sleep 1; fi; rm -f /run/techo5/hold; true")

# Starts rc.local as boot.sh does, detached from the SSH session.
START_RC_LOCAL_CMD = "setsid nohup " + RC_LOCAL + " >/dev/null 2>&1 </dev/null &"

# Puts the configuration the wizard wrote in place, in the same remote command as the binary swap,
# after the preflight passed (P5-R24). Unlike device.ps1's (whose -Config overwrites on purpose) it
# never replaces a config.json that exists by then: install never overwrites the device's
# configuration.
SWAP_CONFIG_CMD = ("if [ -f " + NEW_CONFIG + " ]; then if [ -e " + CONFIG + " ]; then rm -f " + NEW_CONFIG +
                   "; else mv -f " + NEW_CONFIG + " " + CONFIG + "; fi; fi")
# Removes what was copied, when it is not swapped in.
DROP_NEW_CMD = "rm -f " + NEW_BINARY + " " + NEW_CONFIG

# An update the device made itself (boot/trial.go) is over once a program was put in place from here.
FORGET_UPDATE_CMD = "rm -f " + " ".join(DIR + "/" + f for f in ("update.json", "reloaded.update", "reloaded.old"))

# Step 0: the folders (the configuration's 700) and no configuration left from an earlier failed run:
# only the one written now is ever swapped in.
PREPARE_CMD = "mkdir -p " + DIR + " " + MISC + "; chmod 700 " + MISC + "; rm -f " + NEW_CONFIG

# A copy of reloaded.new or a detached swap still running (an install whose connection dropped).
# The bracket keeps this command's own command line out of the match.
BUSY_CMD = ("if pgrep -f '[s]cp -t " + NEW_BINARY + "' >/dev/null || pgrep -f '[c]at > " + NEW_BINARY +
            "' >/dev/null || pgrep -f '[m]v -f " + NEW_BINARY +
            " ' >/dev/null; then echo busy; else echo free; fi")

RC_STATE_CMD = ("if [ ! -e " + RC_LOCAL + " ]; then echo none; elif sed -n 2p " + RC_LOCAL +
                " | grep -qxF '" + RC_MARKER + "'; then echo ours; else echo foreign; fi")

HAS_CONFIG_CMD = "if [ -e " + CONFIG + " ]; then echo has-config; else echo no-config; fi"

WAIT_SWAPPED_CMD = ("if [ -e " + NEW_BINARY + " ] || [ -e " + NEW_CONFIG + " ]; then echo wait; "
                    "elif pgrep -f " + SUPERVISOR_MATCH + " >/dev/null && pgrep -f " + CHILD_MATCH +
                    " >/dev/null; then echo yes; else echo no; fi")

SUPERVISOR_RUNNING_CMD = "if pgrep -f " + SUPERVISOR_MATCH + " >/dev/null; then echo yes; else echo no; fi"


def detached(command):
    """Runs command to its end detached from the SSH session: a dropped connection must not stop it
    between stopping the old reloaded and starting the new one (P5-R25)."""
    return "setsid nohup sh -c '" + command.replace("'", "'\\''") + "' >/dev/null 2>&1 </dev/null &"


def swap_cmd(with_config):
    """Step 6: the old supervisor killed (SIGKILL keeps the hold), reloaded stopped, the new binary
    (and with_config the wizard's configuration) put in place, rc.local started as at boot."""
    parts = ["pkill -9 -f " + SUPERVISOR_MATCH, STOP_CHILD_CMD, "mv -f " + NEW_BINARY + " " + BINARY,
             FORGET_UPDATE_CMD]
    if with_config:
        parts.append(SWAP_CONFIG_CMD)
    parts.append(START_RC_LOCAL_CMD)
    return detached("; ".join(parts))


def rc_local_state(ssh):
    """none, ours (written by an installer of this project) or foreign (never touched)."""
    return ssh.run(RC_STATE_CMD).strip()


def run_rc(ssh, command):
    """Runs `command; echo rc=$?` and returns (rc, the other lines joined)."""
    lines = ssh.lines(command + "; echo rc=$?")
    rc = None
    rest = []
    for ln in lines:
        if ln.startswith("rc="):
            rc = ln[3:].strip()
        else:
            rest.append(ln)
    try:
        code = int(rc)
    except (TypeError, ValueError):
        code = -1
    return code, " ".join(x.strip() for x in rest if x.strip())


def wait_not_busy(ssh, seconds=45, sleep=time.sleep):
    """True once no copy or swap of reloaded.new runs (at once, or within seconds)."""
    waited = 0
    while True:
        if ssh.run(BUSY_CMD).strip() != "busy":
            return True
        if waited >= seconds:
            return False
        sleep(3)
        waited += 3


def wait_swapped(ssh, seconds=45, sleep=time.sleep):
    """Waits for a detached swap to be done: the .new files gone and the supervisor and the reloaded
    under it running (the old one gets up to 10 s to stop and TECHO5 up to 15 s)."""
    for _ in range(0, seconds, 3):
        sleep(3)
        try:
            if ssh.run(WAIT_SWAPPED_CMD).strip() == "yes":
                return True
        except SshError:
            pass  # the Show may be busy for a moment; try again
    return False
