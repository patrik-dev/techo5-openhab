"""uninstall, restore, status and logs against a scripted Show; the device constants."""
import io
import re
import sys
import unittest
from unittest import mock

from fakeshow import REPO_ROOT, Env, FakeShow, run
import install
from installer import device


class OtherCommandsTest(unittest.TestCase):
    def setUp(self):
        self.env = Env()

    def tearDown(self):
        self.env.close()

    def test_uninstall_restores_techo5(self):
        # As tools/uninstall.ps1: our rc.local deleted, then the supervisor and reloaded stopped and
        # the hold removed; reloaded's data stays.
        show = FakeShow(rc_local="ours")
        code, out, err = run(self.env, show, "uninstall")
        self.assertEqual(code, 0, err)
        self.assertEqual(show.labels, ["rc-state", "rm-rc-local", "stop-all"])
        self.assertIn("rm -f /run/techo5/hold", device.STOP_ALL_CMD)
        self.assertIn("TECHO5 starts again", out)

        show = FakeShow(rc_local="foreign")
        code, out, _ = run(self.env, show, "uninstall")
        self.assertEqual(code, 0)
        self.assertEqual(show.labels, ["rc-state", "stop-all"])
        self.assertIn("stays as it is", out)

        show = FakeShow(rc_local="none")
        code, _, _ = run(self.env, show, "uninstall")
        self.assertEqual(show.labels, ["rc-state", "stop-all"])

    def test_uninstall_purge_asks(self):
        show = FakeShow(rc_local="ours")
        code, _, _ = run(self.env, show, "uninstall", "--purge", answers=["no"])
        self.assertEqual(code, 1)
        self.assertEqual(show.calls, [])

        show = FakeShow(rc_local="ours")
        code, _, err = run(self.env, show, "uninstall", "--purge", answers=["yes"])
        self.assertEqual(code, 0, err)
        self.assertEqual(show.labels, ["rc-state", "rm-rc-local", "stop-all", "purge"])

    def test_restore(self):
        show = FakeShow(rc_local="ours")
        code, out, _ = run(self.env, show, "restore")
        self.assertEqual(code, 0)
        self.assertEqual(show.labels, ["supervisor?", "stop-all"])
        self.assertIn("until the next reboot", out)

    def test_status_never_reads_config(self):
        show = FakeShow()
        code, _, _ = run(self.env, show, "status")
        self.assertEqual(code, 0)
        (cmd,) = show.remote_commands()
        self.assertNotIn("cat " + device.CONFIG, cmd)

    def test_logs(self):
        show = FakeShow()
        run(self.env, show, "logs", "--follow", "--lines", "20")
        self.assertEqual(show.streams, ["tail -n 20 -f /data/techo-reloaded/reloaded.log"])
        show = FakeShow()
        run(self.env, show, "logs", "--boot")
        self.assertIn("supervise.log", show.remote_commands()[0])

    def test_missing_key(self):
        import io
        import install
        err = io.StringIO()
        code = install.main(["status", "--host", "192.0.2.10", "--key", "/nonexistent/key"], runner=FakeShow(),
                            out=io.StringIO(), err=err)
        self.assertEqual(code, 2)


def ps_string(expr, env):
    """Evaluates a PowerShell concatenation of '...' strings and $variables (device.ps1's style)."""
    out, i = [], 0
    while i < len(expr):
        c = expr[i]
        if c == "'":
            j, buf = i + 1, []
            while True:
                if expr[j] == "'" and j + 1 < len(expr) and expr[j + 1] == "'":
                    buf.append("'")
                    j += 2
                elif expr[j] == "'":
                    break
                else:
                    buf.append(expr[j])
                    j += 1
            out.append("".join(buf))
            i = j + 1
        elif c == "$":
            m = re.match(r"\$(?:script:)?(\w+)", expr[i:])
            out.append(env[m.group(1)])
            i += m.end()
        elif c in " +\r\n\t":
            i += 1
        else:
            raise ValueError("unexpected {!r} in {!r}".format(c, expr[i:i + 40]))
    return "".join(out)


def ps_assignments(text):
    """$script:Name = <concatenation> at the top of device.ps1 (continued while a line ends in +)."""
    env, lines, k = {}, text.splitlines(), 0
    while k < len(lines):
        m = re.match(r"^\$script:(\w+) = (.*)$", lines[k])
        k += 1
        if not m:
            continue
        expr = m.group(2)
        if not expr.startswith("'"):
            continue  # paths computed by cmdlets, not commands
        while expr.rstrip().endswith("+"):
            expr += lines[k]
            k += 1
        env[m.group(1)] = ps_string(expr, env)
    return env


class Utf8StreamsTest(unittest.TestCase):
    """Redirected output on Windows would be cp1252, read back as UTF-8: umlauts garbled."""

    def fake(self, tty):
        raw = io.BytesIO()
        stream = io.TextIOWrapper(raw, encoding="cp1252", errors="strict", newline="\n")
        stream.isatty = lambda: tty
        return raw, stream

    def test_redirected_streams_become_utf8(self):
        (raw_o, out), (raw_e, err) = self.fake(False), self.fake(False)
        with mock.patch.object(sys, "stdout", out), mock.patch.object(sys, "stderr", err):
            install.utf8_streams()
            print("Schlüssel Ärger \u2192 ok", file=sys.stdout)
            print("Größe", file=sys.stderr)
            out.flush()
            err.flush()
        self.assertEqual(raw_o.getvalue().decode("utf-8"), "Schlüssel Ärger \u2192 ok\n")
        self.assertEqual(raw_e.getvalue().decode("utf-8"), "Größe\n")

    def test_console_is_left_alone(self):
        raw, out = self.fake(True)
        with mock.patch.object(sys, "stdout", out):
            install.utf8_streams()
        self.assertEqual(out.encoding, "cp1252")

    def test_stream_without_reconfigure_is_skipped(self):
        class Plain:
            def isatty(self):
                return False

            def write(self, s):
                return len(s)

        with mock.patch.object(sys, "stdout", Plain()), mock.patch.object(sys, "stderr", Plain()):
            install.utf8_streams()

    def test_main_does_it_at_start(self):
        raw, out = self.fake(False)
        with mock.patch.object(sys, "stdout", out):
            install.main(["--help"], out=io.StringIO(), err=io.StringIO())
        self.assertEqual(out.encoding, "utf-8")


class DeviceConstantsTest(unittest.TestCase):
    def test_marker_is_line_two_of_rc_local(self):
        text = (REPO_ROOT / "tools" / "rc.local").read_bytes().decode().replace("\r\n", "\n")
        self.assertEqual(text.split("\n")[1], device.RC_MARKER)

    def test_device_ps1_exact(self):
        # The PowerShell tools stay for development: both must recognise the same rc.local and
        # run the same commands, character for character (only the config swap differs on purpose).
        ps1 = (REPO_ROOT / "tools" / "device.ps1").read_text(encoding="utf-8-sig")
        env = ps_assignments(ps1)
        pairs = {
            "SupervisorMatch": device.SUPERVISOR_MATCH, "ChildMatch": device.CHILD_MATCH,
            "RcLocal": device.RC_LOCAL, "RcMarker": device.RC_MARKER, "StopChildCmd": device.STOP_CHILD_CMD,
            "StopAllCmd": device.STOP_ALL_CMD, "StartRcLocalCmd": device.START_RC_LOCAL_CMD,
            "DeviceConfig": device.CONFIG, "DropNewCmd": device.DROP_NEW_CMD,
        }
        for name, value in pairs.items():
            self.assertEqual(value, env[name], name)

        def in_function(fn, var):
            body = ps1[ps1.index("function " + fn):]
            m = re.search(r"\$" + var + r" = (.*?)\n(?!\s*')", body, re.S)
            return ps_string(m.group(1), env)
        self.assertEqual(device.WAIT_SWAPPED_CMD, in_function("Wait-Swapped", "cmd"))
        self.assertEqual(device.RC_STATE_CMD, in_function("Get-RcLocalState", "cmd"))
        prep = re.search(r"Invoke-Device \(('mkdir -p .*?)\)\n", ps1).group(1)
        self.assertEqual(device.PREPARE_CMD, ps_string(prep, dict(env, deviceConfig=env["DeviceConfig"])))
        detached = re.search(r"function Get-DetachedCmd.*?\n    ('setsid.*?)\n", ps1, re.S).group(1)
        self.assertEqual(device.detached("X"), ps_string(detached.replace(
            "$Command.Replace(\"'\", \"'\\''\")", "'X'"), env))

    def test_same_commands_as_device_ps1(self):
        # The PowerShell tools stay for development; both must recognise the same rc.local and
        # stop the same processes.
        ps1 = (REPO_ROOT / "tools" / "device.ps1").read_text(encoding="utf-8-sig")
        for text in (device.RC_MARKER, device.RC_LOCAL, "'^/data/techo-reloaded/reloaded -supervise'",
                     "'^/data/techo-reloaded/reloaded$'", "setsid nohup ",
                     "rm -f /run/techo5/hold; true", "do sleep 1; n=$((n+1)); done; if kill -0 $p 2>/dev/null; then kill -9 $p; fi; done; true"):
            self.assertIn(text, ps1)

    def test_runner_timeout(self):
        from installer.ssh import Runner, SshError
        with self.assertRaises(SshError) as cm:
            Runner().run([sys.executable, "-c", "import time; time.sleep(5)"], timeout=0.5)
        self.assertIn("timed out", str(cm.exception))

    def test_rc_local_bom_stripped(self):
        import install
        self.assertEqual(install.read_rc_local(b"\xef\xbb\xbf#!/bin/sh\r\n# m\r\n"), "#!/bin/sh\n# m\n")

    def test_detached_quotes(self):
        self.assertEqual(device.detached("echo 'a'"),
                         "setsid nohup sh -c 'echo '\\''a'\\''' >/dev/null 2>&1 </dev/null &")


if __name__ == "__main__":
    unittest.main()
