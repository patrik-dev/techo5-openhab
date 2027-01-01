#!/usr/bin/env python3
"""techo5-openhab installer: puts reloaded on an Echo Show 5 (2nd gen) or, with --device dot,
dot3, dot4 or dot5, an Echo Dot (2nd, 3rd, 4th or 5th gen) running TECHO5, over SSH.

  python3 tools/install.py install   --host HOST --key KEYFILE [--version vX.Y.Z | --file PATH --sums PATH] [--force]
  python3 tools/install.py update    --host HOST --key KEYFILE [--version vX.Y.Z | --file PATH --sums PATH] [--force]
  python3 tools/install.py uninstall --host HOST --key KEYFILE [--purge]
  python3 tools/install.py restore   --host HOST --key KEYFILE
  python3 tools/install.py status    --host HOST --key KEYFILE
  python3 tools/install.py logs      --host HOST --key KEYFILE [--follow] [--lines N] [--boot]

Python 3.9 or newer, standard library only, and the system's OpenSSH client (ssh, scp). The steps
are those of tools/install.ps1 (the developer's PowerShell tools). Exit codes: 0 done, 1 failed,
2 usage or no ssh/scp, 3 the TECHO5 version is not one this release was tested on (--force).
"""
import argparse
import getpass
import os
import sys
import tempfile
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from installer import config_wizard, device, release  # noqa: E402
from installer.ssh import MissingTool, Ssh, SshError, bracket  # noqa: E402

RC_LOCAL_SOURCE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "rc.local")

EXIT_OK, EXIT_FAIL, EXIT_USAGE, EXIT_TECHO5 = 0, 1, 2, 3


class Stop(Exception):
    """Ends the command with a message and an exit code."""

    def __init__(self, message, code=EXIT_FAIL):
        super().__init__(message)
        self.code = code


def readme_ssh_links(repo):
    return ("https://github.com/{}#ssh-key".format(repo),
            "https://github.com/{}/blob/main/README.de.md#ssh-schlüssel".format(repo))


def ssh_check_message(why, repo):
    en, de = readme_ssh_links(repo)
    return (
        "After a reboot there would be no SSH: {why}\n"
        "Nothing was changed. Switch SSH on in TECHO5 (in Home Assistant, or on the Show's settings screen under "
        "Privacy & Security) and make sure TECHO5 has your SSH key (install-show.py --ssh-key), then run the "
        "installer again. See {en}\n"
        "Nach einem Neustart gäbe es kein SSH. Es wurde nichts geändert. SSH in TECHO5 einschalten "
        "(Home Assistant oder am Show in den Einstellungen unter Datenschutz & Sicherheit) und den SSH-Schlüssel in TECHO5 hinterlegen "
        "(install-show.py --ssh-key), dann den Installer erneut starten. Siehe {de}"
    ).format(why=why, en=en, de=de)


FOREIGN_RC_LOCAL = (
    "There is an rc.local on the Show ({path}) that this installer did not write. It is never touched; "
    "nothing was changed. Move it away yourself if it is no longer needed.\n"
    "Auf dem Show liegt ein rc.local ({path}), das nicht von diesem Installer stammt. Es bleibt, wie es ist; "
    "es wurde nichts geändert.").format(path=device.RC_LOCAL)


def unexpected_rc_local(answer):
    return ("The check for an rc.local on the Show gave an unexpected answer ({!r}); nothing was changed.\n"
            "Die Prüfung auf ein rc.local lieferte eine unerwartete Antwort; es wurde nichts geändert.").format(answer[:80])


def read_rc_local(data):
    """tools/rc.local as text with LF line ends, without a BOM (the shell could not exec it)."""
    return data.decode("utf-8-sig").replace("\r\n", "\n")


class Installer:
    def __init__(self, args, ssh, ask_line=input, ask_secret=getpass.getpass, sleep=time.sleep,
                 fetch=release.fetch_url, out=None):
        self.args = args
        self.ssh = ssh
        self.ask_line = ask_line
        self.ask_secret = ask_secret
        self.sleep = sleep
        self.fetch = fetch
        self.out = out or sys.stdout
        self._dropped = False

    def say(self, text=""):
        print(text, file=self.out, flush=True)

    def warn(self, text):
        print("WARNING: " + text, file=self.out, flush=True)

    # --- install / update -------------------------------------------------------------------------

    def install(self, update=False):
        a = self.args
        with tempfile.TemporaryDirectory(prefix="techo5-openhab-") as tmp:
            # The release is fetched and checked before the Show is even asked anything.
            if a.file:
                release.check_local(a.file, a.sums, a.device)
                binary, tested = a.file, None
                self.say("{} matches its checksum.".format(a.file))
            else:
                self.say("Downloading {} from {} ...".format(a.version or "the latest release", a.repo))
                binary, tested = release.download(a.repo, a.version, tmp, fetch=self.fetch, device=a.device)
                self.say("Download checked (SHA-256).")

            # Someone else's rc.local is never touched: stop before changing anything.
            state = self.rc_state()
            if update and state != "ours":
                raise Stop("reloaded is not installed on this Show (no rc.local of ours); use 'install'.\n"
                           "reloaded ist auf diesem Show nicht installiert; bitte 'install' verwenden.")

            if tested is not None:
                self.check_techo5_release(tested)

            # 0. No copy or swap from an earlier run may still be going on; folders; no stale config.
            if not device.wait_not_busy(self.ssh, sleep=self.sleep):
                raise Stop("Another install or update is still running on the Show (a copy or swap of "
                           "reloaded.new). Wait a minute and run this again.\n"
                           "Auf dem Show läuft noch eine andere Installation. Bitte in einer Minute erneut versuchen.")
            self.ssh.run(device.PREPARE_CMD)
            # From the upload until the swap is sent, every way out (a refusal, a lost connection,
            # Ctrl-C) removes reloaded.new and config.json.new again (best effort). After that the
            # detached swap owns them.
            try:
                with_config = self.upload_and_check(binary, update)
            except BaseException:
                self.drop_new()
                raise

            # 6. Detached, so a dropped connection cannot leave it half done (P5-R25).
            self.say("Starting reloaded (TECHO5 stops) ...")
            self.ssh.run(device.swap_cmd(with_config))

            # 7. The old reloaded gets up to 10 s to stop and TECHO5 up to 15 s, then reloaded starts.
            if not device.wait_swapped(self.ssh, 45, sleep=self.sleep):
                self.warn("The supervisor or reloaded is not running. What happened:")
                try:
                    self.say(self.ssh.run("tail -n 20 " + device.DIR + "/supervise.log; cat " + device.DIR +
                                          "/fallback 2>/dev/null; true"))
                except SshError:
                    self.warn("log not readable")
                self.warn("TECHO5 takes over by itself in that case. More: install.py logs --boot")
                raise Stop("reloaded did not start. / reloaded ist nicht gestartet.")
        page = "http://{}:8181/".format(bracket(self.args.host))
        if update:
            self.say("reloaded is updated and running. / reloaded ist aktualisiert und läuft.")
        else:
            self.say("reloaded is installed and runs under its supervisor; it starts at every power-on.")
            self.say("reloaded ist installiert und startet bei jedem Einschalten.")
            if a.device != "show":
                self.say("Settings / Einstellungen: {}\nHold the Dot's action button (the dot), then read the login code / "
                         "Aktionstaste (Punkt) lange drücken, dann den Code lesen:\n  ssh -i KEY root@{} cat {}".format(
                             page, a.host, device.LOGIN_CODE))
            else:
                self.say("Settings / Einstellungen: {} (login code on the Show's screen / Code auf dem Bildschirm)".format(page))
            self.say("Back to TECHO5: install.py restore (until the next reboot) or install.py uninstall (for good).")
        return EXIT_OK

    def upload_and_check(self, binary, update):
        """Steps 1-5: upload, the checks of the new binary, the wizard, rc.local. Returns whether a
        configuration from the wizard waits as config.json.new."""
        # 1. The binary waits as reloaded.new (a leftover from a broken run is replaced).
        self.say("Uploading reloaded ...")
        if self.args.device != "show":
            self.ssh.copy_stdin(binary, device.NEW_BINARY)
        else:
            self.ssh.copy(binary, device.NEW_BINARY)
        self.ssh.run("chmod 700 " + device.NEW_BINARY)

        self.compat_check()

        # 2. The boot counter goes first: install is the way out of a boot loop.
        rc, why = device.run_rc(self.ssh, "rm -f " + device.DIR + "/boots; " + device.NEW_BINARY + " -preflight")
        if rc != 0:
            raise Stop("reloaded may not start now: {}\nNothing was changed.".format(why))

        # 3. After a reboot only the supervisor can start SSH, and only as TECHO5 would (P5-R26).
        rc, why = device.run_rc(self.ssh, device.NEW_BINARY + " -ssh-check")
        if rc != 0:
            raise Stop(ssh_check_message(why, self.args.repo))

        with_config = False
        if not update:
            with_config = self.config_wizard()

        # 4. Checked again right before rc.local is written.
        self.rc_state()
        # 5. rc.local from tools/rc.local (LF, 0755, marker on line 2); update leaves it as it is.
        if not update:
            self.write_rc_local()
        else:
            self.ssh.run("rm -f " + device.DIR + "/boots " + device.DIR + "/fallback")
        return with_config

    def drop_new(self):
        if self._dropped:
            return
        self._dropped = True
        try:
            self.ssh.run(device.DROP_NEW_CMD)
        except (SshError, OSError):
            self.warn("{} could not be removed; the next install replaces it.".format(device.NEW_BINARY))

    def rc_state(self):
        """none or ours; a foreign rc.local, or any answer that is not one of the three, stops."""
        state = device.rc_local_state(self.ssh)
        if state == "foreign":
            raise Stop(FOREIGN_RC_LOCAL)
        if state not in ("none", "ours"):
            raise Stop(unexpected_rc_local(state))
        return state

    def check_techo5_release(self, tested):
        """Before any upload: the TECHO5 version on the Show against the release's compat.json."""
        r = self.ssh.run_raw("cat " + device.TECHO5_RELEASE)
        version = release.parse_techo5_release(r.out, self.args.device) if r.rc == 0 else None
        if version is None:
            why = ("{} has no TECHO5 daemon version".format(device.TECHO5_RELEASE) if r.rc == 0
                   else "{} cannot be read".format(device.TECHO5_RELEASE))
            self.techo5_problem("The TECHO5 version on this Show is unknown: {}.".format(why))
        elif version not in tested:
            self.techo5_problem("TECHO5 {} on this Show is not tested with this release (tested: {}).".format(
                version, ", ".join(tested)))

    def compat_check(self):
        """After the upload, the new binary itself (works for --file too): 0 tested, 3 not, 1 unknown.
        Anything else (126/127: not a binary for this Show, a signal, no answer) is not about TECHO5
        and --force does not pass it."""
        rc, why = device.run_rc(self.ssh, device.NEW_BINARY + " -compat-check")
        if rc == 0:
            return
        if rc == 3:
            self.techo5_problem(why + ".")
        elif rc == 1:
            self.techo5_problem("The TECHO5 version on this Show is unknown: {}.".format(why or "no reason given"))
        else:
            raise Stop("The uploaded reloaded does not run on this Show (exit code {}{}). Is it the {} "
                       "build? Nothing was changed.\n"
                       "Das hochgeladene reloaded läuft auf diesem Show nicht; es wurde nichts geändert.".format(
                           rc, ": " + why if why else "", release.ASSETS[self.args.device][0]))

    def techo5_problem(self, text):
        if self.args.force:
            self.warn(text + " Going on because of --force.")
            return
        raise Stop(text + " Nothing was changed; --force installs anyway.\n"
                   "Diese TECHO5-Version ist mit dieser Version nicht getestet (oder unbekannt). Es wurde nichts "
                   "geändert; mit --force wird trotzdem installiert.", EXIT_TECHO5)

    def config_wizard(self):
        """On a Show without config.json: ask, write config.json.new (0600) through ssh stdin.
        Returns whether one was written."""
        if self.ssh.run(device.HAS_CONFIG_CMD).strip() == "has-config":
            self.say("The Show's configuration is kept. / Die Konfiguration des Show bleibt.")
            return False
        defaults = self.ssh.run(device.NEW_BINARY + " -default-config")
        content = config_wizard.ask(defaults, self.ask_line, self.ask_secret, self.say)
        self.ssh.run("umask 077; cat > " + device.NEW_CONFIG + " && chmod 600 " + device.NEW_CONFIG, stdin=content)
        # Checked by the reloaded that will read it, as its start would: a file it refuses would make
        # every start fail and TECHO5 take over, with no page to correct it on.
        rc, why = device.run_rc(self.ssh, device.NEW_BINARY + " -check-config " + device.NEW_CONFIG)
        if rc != 0:
            raise Stop("reloaded refuses this configuration: {}\nNothing was changed. Run install again and "
                       "correct the answer, or skip it with Enter and enter it on the Show's page later.\n"
                       "reloaded lehnt diese Konfiguration ab. Es wurde nichts geändert. install erneut starten "
                       "und die Antwort korrigieren oder mit Enter überspringen.".format(why or "exit code {}".format(rc)))
        return True

    def write_rc_local(self):
        with open(RC_LOCAL_SOURCE, "rb") as f:
            text = read_rc_local(f.read())
        lines = text.split("\n")
        if len(lines) < 2 or lines[1] != device.RC_MARKER:
            raise Stop("tools/rc.local does not have the marker on line 2")
        self.ssh.run("cat > " + device.RC_LOCAL_NEW, stdin=text.encode("utf-8"))
        # Checked again right before the rename: an rc.local put there meanwhile is not overwritten.
        state = device.rc_local_state(self.ssh)
        if state not in ("none", "ours"):
            self._dropped = True
            self.ssh.run("rm -f " + device.RC_LOCAL_NEW + "; " + device.DROP_NEW_CMD)
            raise Stop(FOREIGN_RC_LOCAL if state == "foreign" else unexpected_rc_local(state))
        self.ssh.run("chmod 755 " + device.RC_LOCAL_NEW + "; mv -f " + device.RC_LOCAL_NEW + " " + device.RC_LOCAL +
                     "; rm -f " + device.DIR + "/boots " + device.DIR + "/fallback")

    # --- uninstall, restore, status, logs ---------------------------------------------------------

    def uninstall(self):
        if self.args.purge:
            self.say("--purge also deletes {} and {} (reloaded, its configuration with your openHAB token and "
                     "Gemini key, and its logs). This cannot be undone.".format(device.DIR, device.MISC))
            self.say("--purge löscht auch reloaded, seine Konfiguration und Protokolle. Das lässt sich nicht rückgängig machen.")
            if self.ask_line("Type 'yes' to go on (zum Fortfahren 'yes' eingeben): ").strip().lower() != "yes":
                raise Stop("Nothing was changed. / Es wurde nichts geändert.")
        state = device.rc_local_state(self.ssh)
        if state == "ours":
            self.ssh.run("rm -f " + device.RC_LOCAL)
            self.say("rc.local deleted: reloaded no longer starts at power-on.")
        elif state == "none":
            self.say("No rc.local on the Show.")
        else:
            # A foreign rc.local, or an answer that is none of the three: never touched.
            self.warn("The rc.local on the Show was not written by this installer and stays as it is.")
        self.ssh.run(device.STOP_ALL_CMD)
        if self.args.purge:
            self.ssh.run("rm -rf " + device.DIR + " " + device.MISC)
            self.say("reloaded's files are deleted. / Die Dateien von reloaded sind gelöscht.")
            self.say("TECHO5 starts again in a few seconds, and after every reboot.")
        else:
            self.say("TECHO5 starts again in a few seconds, and after every reboot. reloaded's data stays "
                     "on the Show; install.py install puts it back.")
        self.say("TECHO5 startet in wenigen Sekunden wieder, auch nach jedem Neustart.")
        return EXIT_OK

    def restore(self):
        supervised = self.ssh.run(device.SUPERVISOR_RUNNING_CMD).strip() == "yes"
        # The supervisor stops reloaded and removes the hold itself; otherwise the hold goes only once
        # reloaded is gone, so TECHO5 never starts while reloaded still holds the audio devices.
        self.ssh.run(device.STOP_ALL_CMD)
        self.say("Restore requested: TECHO5 starts again within a few seconds.")
        if supervised:
            self.say("Note: TECHO5 runs only until the next reboot, then reloaded starts again. For good: install.py uninstall")
            self.say("Hinweis: TECHO5 läuft nur bis zum nächsten Neustart. Dauerhaft: install.py uninstall")
        return EXIT_OK

    def status(self):
        d = device.DIR
        cmd = ("echo rc_local=$(" + device.RC_STATE_CMD + "); "
               "echo supervisor=$(" + device.SUPERVISOR_RUNNING_CMD + "); "
               "echo reloaded=$(if pgrep -f " + device.CHILD_MATCH + " >/dev/null; then echo yes; else echo no; fi); "
               "echo version=$(" + device.BINARY + " -version 2>/dev/null || echo none); "
               "echo config=$(if [ -e " + device.CONFIG + " ]; then echo present; else echo missing; fi); "
               "echo techo5=$(sed -n 's/.*daemon echod version \\(v[0-9.]*\\).*/\\1/p; s/^techo5-dot \\(v[0-9.]*\\).*/\\1/p' " + device.TECHO5_RELEASE +
               " 2>/dev/null | head -n 1); "
               "echo fallback=$(cat " + d + "/fallback 2>/dev/null | head -n 1)")
        for line in self.ssh.lines(cmd):
            k, _, v = line.partition("=")
            self.say("{:<11} {}".format(k + ":", v or "-"))
        return EXIT_OK

    def logs(self):
        a = self.args
        d = device.DIR
        n = int(a.lines)
        if a.boot:
            cmd = ("echo '== supervise.log =='; tail -n {n} {d}/supervise.log 2>/dev/null || echo '(missing)'; "
                   "echo '== fallback (why TECHO5 ran last) =='; cat {d}/fallback 2>/dev/null || echo '(none)'; "
                   "echo '== boots (starts without 10 min uptime) =='; cat {d}/boots 2>/dev/null || echo '(0)'; "
                   "echo '== crash.log (end) =='; tail -n 30 {d}/crash.log 2>/dev/null || echo '(missing)'").format(n=n, d=d)
            self.say(self.ssh.run(cmd).rstrip("\n"))
            return EXIT_OK
        follow = "-f " if a.follow else ""
        return EXIT_OK if self.ssh.stream("tail -n {} {}{}/reloaded.log".format(n, follow, d)) == 0 else EXIT_FAIL


def parser():
    p = argparse.ArgumentParser(prog="install.py", description="Install techo5-openhab (reloaded) on an Echo Show or Echo Dot running TECHO5.")
    p.add_argument("command", choices=["install", "update", "uninstall", "restore", "status", "logs"])
    p.add_argument("--host", required=True, help="the Show's address, e.g. 192.0.2.10 or show.local")
    p.add_argument("--key", required=True, help="the SSH private key TECHO5 was installed with")
    p.add_argument("--device", choices=sorted(release.ASSETS), default="show",
                   help="show: Echo Show 5 2nd gen, dot: Echo Dot 2nd gen, dot3: Echo Dot 3rd gen, dot4: Echo Dot 4th gen, dot5: Echo Dot 5th gen (default: %(default)s)")
    p.add_argument("--version", help="release tag, e.g. v1.0.0 (default: the latest release)")
    p.add_argument("--file", help="a local reloaded-arm instead of a download (needs --sums)")
    p.add_argument("--sums", help="SHA256SUMS for --file")
    p.add_argument("--force", action="store_true", help="install on a TECHO5 version this release was not tested on")
    p.add_argument("--repo", default=release.REPO, help="GitHub repository (default: %(default)s)")
    p.add_argument("--purge", action="store_true", help="uninstall: also delete reloaded's files, configuration and logs")
    p.add_argument("--follow", action="store_true", help="logs: keep following")
    p.add_argument("--lines", type=int, default=100, help="logs: number of lines (default: %(default)s)")
    p.add_argument("--boot", action="store_true", help="logs: what happened at boot (supervisor, fallback, crashes)")
    return p


def utf8_streams():
    """Redirected output on Windows is the ANSI code page, which whoever reads the file or pipe takes for
    UTF-8: umlauts come out garbled. A real console already handles Unicode (Python 3.9+), so only streams
    that are not a terminal are switched."""
    for stream in (sys.stdout, sys.stderr):
        reconfigure = getattr(stream, "reconfigure", None)
        if reconfigure is None:
            continue
        try:
            if stream.isatty():
                continue
            reconfigure(encoding="utf-8", errors="replace")
        except (AttributeError, ValueError, OSError):
            pass


def main(argv=None, runner=None, which=None, ask_line=input, ask_secret=getpass.getpass, sleep=time.sleep,
         fetch=release.fetch_url, out=None, err=None):
    utf8_streams()
    out = out or sys.stdout
    err = err or sys.stderr
    p = parser()
    try:
        args = p.parse_args(argv)
    except SystemExit as e:
        return EXIT_USAGE if e.code else EXIT_OK
    if args.command in ("install", "update"):
        if args.file and args.version:
            print("--file and --version exclude each other.", file=err)
            return EXIT_USAGE
        if bool(args.file) != bool(args.sums):
            print("--file needs --sums (the SHA256SUMS of that build), and --sums needs --file.", file=err)
            return EXIT_USAGE
    key = os.path.expanduser(args.key)
    if not os.path.isfile(key):
        print("SSH key not found: {}\nSSH-Schlüssel nicht gefunden.".format(key), file=err)
        return EXIT_USAGE
    kw = {"runner": runner}
    if which is not None:
        kw["which"] = which
    ssh = Ssh(args.host, key, **kw)
    try:
        ssh.check_tools()
    except MissingTool as e:
        print(str(e), file=err)
        return EXIT_USAGE
    inst = Installer(args, ssh, ask_line=ask_line, ask_secret=ask_secret, sleep=sleep, fetch=fetch, out=out)
    try:
        if args.command == "install":
            return inst.install()
        if args.command == "update":
            return inst.install(update=True)
        return getattr(inst, args.command)()
    except Stop as e:
        print(str(e), file=err)
        return e.code
    except (release.ReleaseError, SshError, OSError) as e:
        print("Failed: {}\nFehlgeschlagen.".format(e), file=err)
        return EXIT_FAIL
    except (KeyboardInterrupt, EOFError):
        print("\nInterrupted. / Abgebrochen.", file=err)
        return EXIT_FAIL


if __name__ == "__main__":
    sys.exit(main())
