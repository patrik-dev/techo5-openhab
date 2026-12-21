"""A scripted Show for the installer tests: records every argv list (and stdin) and answers the remote
commands of tools/installer/device.py from a small state. Nothing here reaches a network."""
import hashlib
import json
import os
import sys
import tempfile
from pathlib import Path

TOOLS = Path(__file__).resolve().parent.parent
REPO_ROOT = TOOLS.parent
if str(TOOLS) not in sys.path:
    sys.path.insert(0, str(TOOLS))

import install  # noqa: E402
from installer import device  # noqa: E402
from installer.ssh import Result  # noqa: E402

RELEASE_TESTDATA = REPO_ROOT / "echod" / "reloaded" / "compat" / "testdata"
TECHO5_RELEASE = (RELEASE_TESTDATA / "techo5-release-v1.6.84.txt").read_bytes()

# The shape of reloaded -default-config (config.DefaultJSON), cut down.
DEFAULT_CONFIG = json.dumps({
    "gemini": {"api_key": "", "model": "", "live_model": ""},
    "openhab": {"url": "", "token": "", "voice_items": None},
    "music": {"volume": 4, "duck_volume": 1},
    "web": {"enabled": True},
}, indent=2) + "\n"

BINARY = b"\x7fELF fake reloaded-arm"
COMPAT = b'{"techo5":["v1.6.84"],"board":"cronos"}'


def sums_for(files):
    return "".join("{}  {}\n".format(hashlib.sha256(data).hexdigest(), name) for name, data in files.items()).encode()


def _answer(a):
    """An exception in the scripted answers is raised (Ctrl-C at a prompt)."""
    if isinstance(a, BaseException):
        raise a
    return a


class FakeShow:
    """state: rc_local (none/ours/foreign), has_config, busy (answers before free), and the exit codes
    of -compat-check, -preflight and -ssh-check."""

    def __init__(self, rc_local="none", has_config=False, compat_rc=0, preflight_rc=0, ssh_check_rc=0,
                 release=TECHO5_RELEASE, busy=0, foreign_after=None, swapped=True, check_config_rc=0,
                 leftover_new=None, fail=None, scp_legacy=False):
        self.rc_local = rc_local
        self.has_config = has_config
        self.compat_rc = compat_rc
        self.preflight_rc = preflight_rc
        self.ssh_check_rc = ssh_check_rc
        self.release = release
        self.busy = busy
        # After this many rc.local checks it reads foreign (someone put one there meanwhile).
        self.foreign_after = foreign_after
        self.swapped = swapped
        self.check_config_rc = check_config_rc
        # The content of reloaded.new on the Show (a leftover from a broken run, or the upload) and of
        # the installed reloaded after the swap.
        self.new_binary = leftover_new
        self.installed = None
        # A label whose command fails as a lost connection would (ssh exit 255), or raises.
        self.fail = fail
        # An scp older than OpenSSH 9 that does not know -O.
        self.scp_legacy = scp_legacy
        self.timeouts = []
        self.calls = []  # (argv, stdin)
        self.labels = []
        self.rc_checks = 0
        self.uploads = []
        self.streams = []

    # Runner interface
    def run(self, argv, stdin=None, timeout=None):
        self.calls.append((list(argv), stdin))
        self.timeouts.append(timeout)
        if os.path.basename(argv[0]).startswith("scp"):
            if self.scp_legacy and "-O" in argv:
                self.labels.append("scp-unknown-option")
                return Result(1, b"", b"scp: illegal option -- O\nusage: scp ...\n")
            self.labels.append("upload")
            self.uploads.append(argv[-1].rsplit(":", 1)[1])
            with open(argv[-2], "rb") as f:
                self.new_binary = f.read()
            return Result(0)
        label, out, rc = self.answer(argv[-1])
        self.labels.append(label)
        if label == self.fail:
            return Result(255, b"", b"Connection reset\n")
        if label == "swap" and self.new_binary is not None:
            self.installed, self.new_binary = self.new_binary, None
        if label == "drop-new":
            self.new_binary = None
        return Result(rc, out.encode("utf-8") if isinstance(out, str) else out)

    def stream(self, argv):
        self.calls.append((list(argv), None))
        self.streams.append(argv[-1])
        self.labels.append("stream")
        return 0

    def answer(self, cmd):
        if cmd == device.RC_STATE_CMD:
            self.rc_checks += 1
            state = self.rc_local
            if self.foreign_after is not None and self.rc_checks > self.foreign_after:
                state = "foreign"
            return "rc-state", state + "\n", 0
        if cmd == "cat " + device.TECHO5_RELEASE:
            if self.release is None:
                return "techo5-release", "", 1
            return "techo5-release", self.release, 0
        if cmd == device.BUSY_CMD:
            if self.busy > 0:
                self.busy -= 1
                return "busy", "busy\n", 0
            return "busy", "free\n", 0
        if cmd == device.PREPARE_CMD:
            return "prepare", "", 0
        if cmd == "chmod 700 " + device.NEW_BINARY:
            return "chmod-new", "", 0
        if cmd.endswith("-compat-check; echo rc=$?"):
            msg = {0: "", 127: "sh: reloaded.new: not found\n", 126: "", 3: "TECHO5 v1.6.85 is not tested with this reloaded (tested: v1.6.84)\n",
                   1: "compat: no TECHO5 daemon version in /etc/techo5-release\n"}[self.compat_rc]
            return "compat-check", msg + "rc={}\n".format(self.compat_rc), 0
        if cmd.endswith("-preflight; echo rc=$?"):
            return "preflight", ("slot on trial\n" if self.preflight_rc else "") + "rc={}\n".format(self.preflight_rc), 0
        if cmd.endswith("-ssh-check; echo rc=$?"):
            msg = "SSH ist in den TECHO5-Einstellungen aus\n" if self.ssh_check_rc else ""
            return "ssh-check", msg + "rc={}\n".format(self.ssh_check_rc), 0
        if cmd == device.HAS_CONFIG_CMD:
            return "has-config", ("has-config\n" if self.has_config else "no-config\n"), 0
        if cmd == device.NEW_BINARY + " -default-config":
            return "default-config", DEFAULT_CONFIG, 0
        if cmd.endswith("-check-config " + device.NEW_CONFIG + "; echo rc=$?"):
            msg = ("openhab.url: config: openhab.url must be an http or https URL with a host\n"
                   "Bitte eine http- oder https-Adresse mit Rechnernamen eingeben.\n" if self.check_config_rc else "")
            return "check-config", msg + "rc={}\n".format(self.check_config_rc), 0
        if cmd.startswith("umask 077; cat > " + device.NEW_CONFIG):
            return "write-config", "", 0
        if cmd == "cat > " + device.RC_LOCAL_NEW:
            return "write-rc-local", "", 0
        if cmd.startswith("chmod 755 " + device.RC_LOCAL_NEW + "; mv -f"):
            return "install-rc-local", "", 0
        if cmd == "rm -f " + device.DIR + "/boots " + device.DIR + "/fallback":
            return "clear-boots", "", 0
        if cmd.startswith("setsid nohup sh -c"):
            return "swap", "", 0
        if cmd == device.WAIT_SWAPPED_CMD:
            return "wait", ("yes\n" if self.swapped else "no\n"), 0
        if cmd == device.DROP_NEW_CMD:
            return "drop-new", "", 0
        if cmd.startswith("rm -f " + device.RC_LOCAL_NEW):
            return "drop-rc-local-new", "", 0
        if cmd == "rm -f " + device.RC_LOCAL:
            return "rm-rc-local", "", 0
        if cmd == device.STOP_ALL_CMD:
            return "stop-all", "", 0
        if cmd == device.SUPERVISOR_RUNNING_CMD:
            return "supervisor?", "yes\n", 0
        if cmd == "rm -rf " + device.DIR + " " + device.MISC:
            return "purge", "", 0
        return "other", "", 0

    def remote_commands(self):
        return [argv[-1] for argv, _ in self.calls if not os.path.basename(argv[0]).startswith("scp")]

    def stdin_for(self, label):
        return [stdin for (argv, stdin), lb in zip(self.calls, self.labels) if lb == label]


class Env:
    """A temp key file, local release files and a fetch that serves them."""

    def __init__(self, key_name="id_ed25519"):
        self.tmp = tempfile.TemporaryDirectory()
        d = Path(self.tmp.name)
        self.key = d / key_name
        self.key.parent.mkdir(parents=True, exist_ok=True)
        self.key.write_text("not a real key\n")
        self.assets = {"reloaded-arm": BINARY, "compat.json": COMPAT}
        self.assets["SHA256SUMS"] = sums_for(self.assets)
        self.fetched = []

    def fetch(self, url):
        self.fetched.append(url)
        return self.assets[url.rsplit("/", 1)[1]]

    def write_local(self, data=BINARY, sums=None):
        d = Path(self.tmp.name)
        f = d / "reloaded-arm"
        f.write_bytes(data)
        s = d / "SHA256SUMS"
        s.write_bytes(sums if sums is not None else sums_for({"reloaded-arm": data}))
        return str(f), str(s)

    def close(self):
        self.tmp.cleanup()


def which(tool):
    return "/usr/bin/" + tool


def run(env, show, *args, answers=(), secrets=(), which_fn=which, host="192.0.2.10"):
    """Runs install.main against the fake Show; returns (exit code, stdout text, stderr text)."""
    import io
    out, err = io.StringIO(), io.StringIO()
    lines = list(answers)
    secs = list(secrets)
    argv = list(args) + ["--host", host, "--key", str(env.key)]
    code = install.main(argv, runner=show, which=which_fn,
                        ask_line=lambda prompt="": lines.pop(0) if lines else "",
                        ask_secret=lambda prompt="": _answer(secs.pop(0)) if secs else "",
                        sleep=lambda s: None, fetch=env.fetch, out=out, err=err)
    return code, out.getvalue(), err.getvalue()
