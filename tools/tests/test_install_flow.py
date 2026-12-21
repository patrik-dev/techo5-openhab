"""install and update against a scripted Show (tools/tests/fakeshow.py): order, stops, secrets."""
import json
import unittest

from fakeshow import BINARY, Env, FakeShow, run, sums_for
from installer import device

INSTALL_ORDER = [
    "rc-state",            # a foreign rc.local stops everything before anything is changed
    "techo5-release",      # the release's compat.json against /etc/techo5-release, before any upload
    "busy",                # 0. no copy or swap still running
    "prepare",             # 0. mkdir, chmod 700, no stale config.json.new
    "upload",              # 1. reloaded.new
    "chmod-new",
    "compat-check",        # the new binary checks TECHO5 itself
    "preflight",           # 2. boot counter cleared first
    "ssh-check",           # 3.
    "has-config",          # wizard only on a Show without config.json
    "default-config",
    "write-config",
    "check-config",        # the new reloaded checks the wizard's file as its start would
    "rc-state",            # 4. foreign rc.local stops
    "write-rc-local",      # 5. rc.local.new
    "rc-state",            #    checked again right before the rename
    "install-rc-local",    #    0755, mv, rm -f boots fallback
    "swap",                # 6. detached
    "wait",                # 7.
]


class InstallTest(unittest.TestCase):
    def setUp(self):
        self.env = Env()

    def tearDown(self):
        self.env.close()

    def test_install_order(self):
        show = FakeShow()
        code, out, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        self.assertEqual(show.labels, INSTALL_ORDER)
        cmds = show.remote_commands()
        self.assertIn("rm -f /data/techo-reloaded/boots; /data/techo-reloaded/reloaded.new -preflight; echo rc=$?", cmds)
        self.assertEqual(show.uploads, [device.NEW_BINARY])
        swap = [c for c in cmds if c.startswith("setsid nohup sh -c")][0]
        # pkill -9 of the supervisor, child stopped, binary moved, config swapped, rc.local started.
        parts = ["pkill -9 -f", "kill -0", "mv -f /data/techo-reloaded/reloaded.new /data/techo-reloaded/reloaded",
                 "config.json.new", "setsid nohup /data/techo5-linux/rc.local"]
        pos = [swap.index(p) for p in parts]
        self.assertEqual(pos, sorted(pos), swap)
        self.assertTrue(any(c.startswith("mkdir -p /data/techo-reloaded /data/misc/techo-reloaded; "
                                         "chmod 700 /data/misc/techo-reloaded; rm -f " + device.NEW_CONFIG)
                            for c in cmds))

    def test_rc_local_written_lf_with_marker(self):
        show = FakeShow()
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        (text,) = show.stdin_for("write-rc-local")
        self.assertNotIn(b"\r", text)
        self.assertEqual(text.decode().split("\n")[1], device.RC_MARKER)
        self.assertTrue(any(c.startswith("chmod 755 " + device.RC_LOCAL_NEW) for c in show.remote_commands()))

    def test_foreign_rc_local_stops(self):
        show = FakeShow(rc_local="foreign")
        code, out, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertIn("rc.local", err)
        # Nothing after the check: no upload, no write, no swap.
        self.assertEqual(show.labels, ["rc-state"])

    def test_foreign_rc_local_appearing_later_stops_before_write(self):
        show = FakeShow(foreign_after=1)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        i = show.labels.index("rc-state", 1)
        self.assertEqual(show.labels[i + 1:], ["drop-new"])
        self.assertNotIn("swap", show.labels)

    def test_foreign_rc_local_right_before_rename(self):
        show = FakeShow(foreign_after=2)
        code, _, _ = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertEqual(show.labels[-2:], ["rc-state", "drop-rc-local-new"])
        self.assertNotIn("install-rc-local", show.labels)

    def test_unsupported_techo5_needs_force(self):
        release = b"techo5 rootfs v1.6.85 built x, daemon echod version v1.6.85 (abc, x)\n"
        show = FakeShow(release=release, compat_rc=3)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 3)
        self.assertIn("v1.6.85", err)
        self.assertIn("v1.6.84", err)
        self.assertNotIn("upload", show.labels)
        self.assertNotIn("prepare", show.labels)

        show = FakeShow(release=release, compat_rc=3)
        code, out, err = run(self.env, show, "install", "--force")
        self.assertEqual(code, 0, err)
        self.assertIn("--force", out)
        self.assertIn("swap", show.labels)

    def test_unknown_techo5_needs_force_and_names_reason(self):
        show = FakeShow(release=None)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 3)
        self.assertIn("cannot be read", err)
        self.assertNotIn("upload", show.labels)

        show = FakeShow(release=b"this is not a release file\n")
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 3)
        self.assertIn("no TECHO5 daemon version", err)

    def test_compat_check_on_device_with_local_file(self):
        f, s = self.env.write_local()
        for rc, reason in ((3, "v1.6.85"), (1, "no TECHO5 daemon version")):
            show = FakeShow(compat_rc=rc)
            code, _, err = run(self.env, show, "install", "--file", f, "--sums", s)
            self.assertEqual(code, 3)
            self.assertIn(reason, err)
            # --file has no compat.json: the uploaded binary checks, and is dropped again.
            self.assertNotIn("techo5-release", show.labels)
            self.assertEqual(show.labels[-2:], ["compat-check", "drop-new"])
            show = FakeShow(compat_rc=rc)
            code, _, err = run(self.env, show, "install", "--file", f, "--sums", s, "--force")
            self.assertEqual(code, 0, err)

    def test_preflight_failure_drops_new(self):
        show = FakeShow(preflight_rc=1)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertIn("slot on trial", err)
        self.assertEqual(show.labels[-2:], ["preflight", "drop-new"])

    def test_ssh_check_failure_bilingual(self):
        show = FakeShow(ssh_check_rc=1)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertEqual(show.labels[-2:], ["ssh-check", "drop-new"])
        self.assertIn("After a reboot there would be no SSH", err)
        self.assertIn("Nach einem Neustart gäbe es kein SSH", err)
        self.assertIn("https://github.com/patrik-dev/techo5-openhab#ssh-key", err)
        self.assertIn("Security", err)

    def test_checksum_mismatch_aborts_before_upload(self):
        self.env.assets["reloaded-arm"] = BINARY + b"tampered"
        show = FakeShow()
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertIn("checksum mismatch", err)
        self.assertEqual(show.calls, [])

        f, s = self.env.write_local(sums=sums_for({"reloaded-arm": b"something else"}))
        show = FakeShow()
        code, _, err = run(self.env, show, "install", "--file", f, "--sums", s)
        self.assertEqual(code, 1)
        self.assertIn("checksum mismatch", err)
        self.assertEqual(show.calls, [])

    def test_downloads_from_the_repo(self):
        show = FakeShow()
        code, _, err = run(self.env, show, "install", "--version", "v1.2.3")
        self.assertEqual(code, 0, err)
        self.assertIn("https://github.com/patrik-dev/techo5-openhab/releases/download/v1.2.3/reloaded-arm",
                      self.env.fetched)
        show = FakeShow()
        run(self.env, show, "install", "--repo", "someone/fork")
        self.assertIn("https://github.com/someone/fork/releases/latest/download/SHA256SUMS", self.env.fetched)

    def test_key_path_with_spaces(self):
        env = Env(key_name="my keys/show key")
        try:
            show = FakeShow()
            code, _, err = run(env, show, "install")
            self.assertEqual(code, 0, err)
            for argv, _ in show.calls:
                i = argv.index("-i")
                self.assertEqual(argv[i + 1], str(env.key))
        finally:
            env.close()

    def test_ssh_options_accept_new(self):
        show = FakeShow()
        run(self.env, show, "install")
        want = ["-i", str(self.env.key), "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new",
                "-o", "ConnectTimeout=8"]
        self.assertTrue(show.calls)
        for argv, _ in show.calls:
            i = argv.index("-i")
            self.assertEqual(argv[i:i + len(want)], want, argv)
            self.assertIn("root@192.0.2.10", " ".join(argv))
        scp = [argv for argv, _ in show.calls if argv[0].endswith("scp")]
        self.assertEqual(scp[0][1], "-O")

    def test_missing_ssh_binary(self):
        for missing in ("ssh", "scp"):
            show = FakeShow()
            code, _, err = run(self.env, show, "install",
                               which_fn=lambda t, m=missing: None if t == m else "/usr/bin/" + t)
            self.assertEqual(code, 2)
            self.assertIn(missing + " was not found", err)
            self.assertIn("OpenSSH", err)
            self.assertEqual(show.calls, [])

    def test_rerun_after_partial_install(self):
        # A run whose connection dropped left a half-written reloaded.new, and its swap still runs
        # for a moment (busy). The re-run waits, replaces the leftover and installs the new build.
        show = FakeShow(rc_local="ours", busy=2, leftover_new=b"\x7fELF half")
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        self.assertEqual(show.labels.count("busy"), 3)
        last_busy = len(show.labels) - 1 - show.labels[::-1].index("busy")
        self.assertLess(last_busy, show.labels.index("upload"))
        self.assertEqual(show.uploads, [device.NEW_BINARY])
        self.assertEqual(show.installed, BINARY)
        self.assertIsNone(show.new_binary)

    def test_busy_too_long_stops(self):
        show = FakeShow(busy=1000)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertIn("still running", err)
        self.assertNotIn("upload", show.labels)

    def test_secrets_never_in_argv(self):
        show = FakeShow()
        token, key = "oh.TOKENsecret123", "AIzaSECRETgeminiKEY"
        code, out, err = run(self.env, show, "install", answers=["http://openhab.local:8080"], secrets=[token, key])
        self.assertEqual(code, 0, err)
        for text in (out, err):
            self.assertNotIn(token, text)
            self.assertNotIn(key, text)
        for argv, _ in show.calls:
            joined = "\0".join(argv)
            self.assertNotIn(token, joined)
            self.assertNotIn(key, joined)
        (content,) = show.stdin_for("write-config")
        self.assertIn(token.encode(), content)

    def test_config_written_without_bom(self):
        show = FakeShow()
        code, _, err = run(self.env, show, "install", answers=["http://openhab.local:8080"],
                           secrets=["tok", "gem"])
        self.assertEqual(code, 0, err)
        (content,) = show.stdin_for("write-config")
        self.assertFalse(content.startswith(b"\xef\xbb\xbf"))
        self.assertNotIn(b"\r", content)
        cfg = json.loads(content.decode("utf-8"))
        self.assertEqual(cfg["openhab"]["url"], "http://openhab.local:8080")
        self.assertEqual(cfg["openhab"]["token"], "tok")
        self.assertEqual(cfg["gemini"]["api_key"], "gem")
        # Everything else is reloaded's own defaults, untouched.
        self.assertEqual(cfg["music"], {"volume": 4, "duck_volume": 1})
        cmd = [c for c in show.remote_commands() if c.startswith("umask 077; cat > ")][0]
        self.assertIn("chmod 600 " + device.NEW_CONFIG, cmd)

    def test_wizard_all_skipped_writes_defaults(self):
        show = FakeShow()
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        (content,) = show.stdin_for("write-config")
        cfg = json.loads(content)
        self.assertEqual((cfg["openhab"]["url"], cfg["openhab"]["token"], cfg["gemini"]["api_key"]), ("", "", ""))

    def test_wizard_intro_promises_no_count(self):
        # The token question is skipped without an address, so the intro must not say how many are asked.
        show = FakeShow()
        code, out, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        self.assertIn("no configuration yet", out)
        self.assertNotIn("Three questions", out)
        self.assertNotIn("Drei Fragen", out)

    def test_wizard_url_without_token_not_saved(self):
        show = FakeShow()
        code, out, err = run(self.env, show, "install", answers=["ftp://x", "http://user:pw@h", "http://openhab.local"],
                             secrets=["", "gem"])
        self.assertEqual(code, 0, err)
        cfg = json.loads(show.stdin_for("write-config")[0])
        self.assertEqual(cfg["openhab"]["url"], "")
        self.assertEqual(cfg["gemini"]["api_key"], "gem")
        self.assertIn("Without a token", out)

    def test_wizard_url_rules_as_go(self):
        # Addresses Go's url.Parse refuses (bad port, blank in the host) or that cannot be reached
        # (port beyond 65535) are asked again, not written.
        show = FakeShow()
        code, out, err = run(self.env, show, "install",
                             answers=["http://openhab:808O", "http://openhab:99999", "http://open hab:8080",
                                      "http://openhab.local:8080"],
                             secrets=["tok", ""])
        self.assertEqual(code, 0, err)
        self.assertEqual(out.count("Please enter an http or https address"), 3)
        cfg = json.loads(show.stdin_for("write-config")[0])
        self.assertEqual(cfg["openhab"]["url"], "http://openhab.local:8080")

    def test_refused_config_is_dropped(self):
        show = FakeShow(check_config_rc=2)
        code, out, err = run(self.env, show, "install", answers=["http://openhab.local"], secrets=["t", ""])
        self.assertEqual(code, 1)
        self.assertEqual(show.labels[-3:], ["write-config", "check-config", "drop-new"])
        self.assertIn(device.NEW_CONFIG, device.DROP_NEW_CMD)
        self.assertIn("openhab.url", err)
        self.assertIn("install", err)
        self.assertNotIn("swap", show.labels)

    def test_failure_after_upload_drops_new(self):
        # A lost connection, or Ctrl-C at a prompt, after the upload: reloaded.new and
        # config.json.new are removed (best effort) before the installer ends.
        show = FakeShow(fail="default-config")
        code, _, _ = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertEqual(show.labels[-2:], ["default-config", "drop-new"])
        self.assertEqual(show.labels.count("drop-new"), 1)

        show = FakeShow()
        code, _, _ = run(self.env, show, "install", answers=["http://openhab.local"], secrets=[KeyboardInterrupt()])
        self.assertEqual(code, 1)
        self.assertEqual(show.labels[-2:], ["default-config", "drop-new"])

        # After the swap was sent the detached swap owns reloaded.new: nothing is dropped.
        show = FakeShow(swapped=False)
        run(self.env, show, "install")
        self.assertNotIn("drop-new", show.labels)

    def test_foreign_check_fails_closed(self):
        for answer in ("", "Welcome to the Show", "ours-ish"):
            show = FakeShow(rc_local=answer)
            code, _, err = run(self.env, show, "install")
            self.assertEqual(code, 1, answer)
            self.assertEqual(show.labels, ["rc-state"])
            self.assertIn("rc.local", err)

    def test_compat_check_binary_does_not_run_is_hard_error(self):
        f, s = self.env.write_local()
        for rc in (126, 127):
            show = FakeShow(compat_rc=rc)
            code, _, err = run(self.env, show, "install", "--file", f, "--sums", s, "--force")
            self.assertEqual(code, 1, rc)
            self.assertIn("does not run on this Show", err)
            self.assertEqual(show.labels[-2:], ["compat-check", "drop-new"])

    def test_scp_without_O_retried(self):
        show = FakeShow(scp_legacy=True)
        code, _, err = run(self.env, show, "install")
        self.assertEqual(code, 0, err)
        self.assertEqual(show.labels[4:6], ["scp-unknown-option", "upload"])
        scp = [argv for argv, _ in show.calls if argv[0].endswith("scp")]
        self.assertNotIn("-O", scp[1])

    def test_ipv6_host_bracketed_for_scp(self):
        show = FakeShow()
        code, out, err = run(self.env, show, "install", host="2001:db8::10")
        self.assertEqual(code, 0, err)
        scp = [argv for argv, _ in show.calls if argv[0].endswith("scp")][0]
        self.assertEqual(scp[-1], "root@[2001:db8::10]:" + device.NEW_BINARY)
        ssh = [argv for argv, _ in show.calls if argv[0].endswith("ssh")][0]
        self.assertIn("root@2001:db8::10", ssh)
        self.assertIn("http://[2001:db8::10]:8181/", out)

    def test_timeouts(self):
        show = FakeShow()
        run(self.env, show, "install")
        for (argv, _), t in zip(show.calls, show.timeouts):
            self.assertEqual(t, 120 if argv[0].endswith("scp") else 60, argv)

    def test_existing_config_not_overwritten(self):
        show = FakeShow(has_config=True)
        code, _, err = run(self.env, show, "install", answers=["http://openhab.local"], secrets=["t", "g"])
        self.assertEqual(code, 0, err)
        self.assertIn("has-config", show.labels)
        self.assertNotIn("default-config", show.labels)
        self.assertNotIn("write-config", show.labels)
        swap = [c for c in show.remote_commands() if c.startswith("setsid nohup sh -c")][0]
        self.assertNotIn("mv -f " + device.NEW_CONFIG, swap)
        # And the swap's config step itself never replaces an existing config.json.
        self.assertIn("if [ -e " + device.CONFIG + " ]; then rm -f " + device.NEW_CONFIG, device.SWAP_CONFIG_CMD)

    def test_update_keeps_config_and_rc_local(self):
        show = FakeShow(rc_local="ours", has_config=False)
        code, _, err = run(self.env, show, "update")
        self.assertEqual(code, 0, err)
        for label in ("has-config", "default-config", "write-config", "write-rc-local", "install-rc-local"):
            self.assertNotIn(label, show.labels)
        self.assertEqual(show.labels, ["rc-state", "techo5-release", "busy", "prepare", "upload", "chmod-new",
                                       "compat-check", "preflight", "ssh-check", "rc-state", "clear-boots",
                                       "swap", "wait"])
        swap = [c for c in show.remote_commands() if c.startswith("setsid nohup sh -c")][0]
        self.assertNotIn("config.json", swap)

    def test_update_needs_installed(self):
        show = FakeShow(rc_local="none")
        code, _, err = run(self.env, show, "update")
        self.assertEqual(code, 1)
        self.assertIn("install", err)
        self.assertEqual(show.labels, ["rc-state"])

    def test_not_started_shows_log_and_fails(self):
        show = FakeShow(swapped=False)
        code, out, err = run(self.env, show, "install")
        self.assertEqual(code, 1)
        self.assertIn("TECHO5 takes over", out)

    def test_file_needs_sums(self):
        f, _ = self.env.write_local()
        code, _, err = run(self.env, FakeShow(), "install", "--file", f)
        self.assertEqual(code, 2)


if __name__ == "__main__":
    unittest.main()
