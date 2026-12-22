"""Talking to the Show with the system OpenSSH client (ssh, scp).

Arguments always go to ssh/scp as a list, never through a local shell, so a key path with spaces
stays one argument. Remote commands use single quotes only (as tools/device.ps1): Windows' ssh.exe
re-splits its arguments, so double quotes would not arrive. Secrets only ever travel on stdin.
"""
import shutil
import subprocess

# Always passed, in this order after -i KEY (tools/device.ps1, Get-DeviceSshArgs).
# Seconds a call may take before it counts as hung: an upload of the binary, any other command.
COPY_TIMEOUT = 120
COMMAND_TIMEOUT = 60

SSH_OPTIONS = ["-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=8"]


class MissingTool(Exception):
    """ssh or scp is not installed (exit 2)."""


class SshError(Exception):
    """A remote command or a copy failed."""


class Result:
    def __init__(self, rc, out=b"", err=b""):
        self.rc = rc
        self.out = out
        self.err = err


class Runner:
    """Runs local programs. Tests replace it with a fake that records the argv lists."""

    def run(self, argv, stdin=None, timeout=None):
        try:
            p = subprocess.run(argv, input=stdin if stdin is not None else b"",
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
        except subprocess.TimeoutExpired:
            raise SshError("{} timed out after {} s".format(argv[0], timeout))
        return Result(p.returncode, p.stdout, p.stderr)

    def stream(self, argv):
        """Runs argv with the terminal's output (logs --follow); returns the exit code."""
        try:
            return subprocess.call(argv, stdin=subprocess.DEVNULL)
        except KeyboardInterrupt:
            return 0


MISSING_HELP = (
    "{tool} was not found. The installer needs the OpenSSH client (ssh and scp) in PATH.\n"
    "  Windows: Settings > System > Optional features > OpenSSH Client, then open a new terminal.\n"
    "  macOS: included. Linux: install the openssh-client package.\n"
    "{tool} wurde nicht gefunden. Der Installer braucht den OpenSSH-Client (ssh und scp) im PATH."
)


def ssh_args(key):
    return ["-i", key] + SSH_OPTIONS


class Ssh:
    """root@host with key; every call goes through runner."""

    def __init__(self, host, key, runner=None, which=shutil.which, user="root"):
        self.host = host
        self.key = key
        self.user = user
        self.runner = runner or Runner()
        self.which = which
        self._ssh = None
        self._scp = None

    def check_tools(self):
        """Finds ssh and scp; raises MissingTool with the help text."""
        for tool in ("ssh", "scp"):
            path = self.which(tool)
            if not path:
                raise MissingTool(MISSING_HELP.format(tool=tool))
            if tool == "ssh":
                self._ssh = path
            else:
                self._scp = path

    def _target(self):
        return "{}@{}".format(self.user, self.host)

    def _scp_target(self):
        """scp reads user@host:path, so an IPv6 address goes in brackets."""
        return "{}@{}".format(self.user, bracket(self.host))

    def argv(self, command):
        if self._ssh is None:
            self.check_tools()
        return [self._ssh] + ssh_args(self.key) + [self._target(), command]

    def run_raw(self, command, stdin=None, timeout=COMMAND_TIMEOUT):
        """Runs command on the Show; returns the Result whatever the exit code."""
        return self.runner.run(self.argv(command), stdin, timeout=timeout)

    def run(self, command, stdin=None):
        """Runs command; its output as text. A non-zero exit raises SshError."""
        r = self.run_raw(command, stdin)
        if r.rc != 0:
            raise SshError("ssh command failed with exit code {}{}".format(r.rc, _detail(r.err)))
        return decode(r.out)

    def lines(self, command):
        return [ln for ln in self.run(command).splitlines()]

    def stream(self, command):
        return self.runner.stream(self.argv(command))

    def copy(self, local_path, remote_path):
        """scp in the legacy protocol (-O: the Show's Dropbear has no SFTP server). An scp older
        than OpenSSH 9 does not know -O and uses that protocol anyway: it is tried again without."""
        if self._scp is None:
            self.check_tools()
        tail = ssh_args(self.key) + [local_path, "{}:{}".format(self._scp_target(), remote_path)]
        r = self.runner.run([self._scp, "-O"] + tail, timeout=COPY_TIMEOUT)
        if r.rc != 0 and _unknown_option(r.err):
            r = self.runner.run([self._scp] + tail, timeout=COPY_TIMEOUT)
        if r.rc != 0:
            raise SshError("scp failed with exit code {}{}".format(r.rc, _detail(r.err)))

    def copy_stdin(self, local_path, remote_path):
        """The file through ssh's stdin, for a device without scp (the Dot)."""
        with open(local_path, "rb") as f:
            data = f.read()
        r = self.run_raw("cat > " + remote_path, data, timeout=COPY_TIMEOUT)
        if r.rc != 0:
            raise SshError("upload failed with exit code {}{}".format(r.rc, _detail(r.err)))


def bracket(host):
    """An IPv6 address in brackets (for scp targets and URLs); anything else as it is."""
    if ":" in host and not host.startswith("["):
        return "[" + host + "]"
    return host


def decode(b):
    if isinstance(b, str):
        return b
    return (b or b"").decode("utf-8", errors="replace")


def _unknown_option(err):
    e = decode(err)
    return ("illegal option" in e or "unknown option" in e) and "O" in e


def _detail(err):
    e = decode(err).strip()
    return ": " + e.splitlines()[-1] if e else ""
