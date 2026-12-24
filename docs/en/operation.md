**English** · [Deutsch](../de/betrieb.md)

# Operation: reloaded starts at power-on

After `install.py install`, reloaded runs on the Echo Show without a computer: at every power-on it starts
by itself in place of TECHO5's assistant. If something goes wrong, TECHO5 comes back by itself – the Show is
never left without a voice assistant and never restarts endlessly.

## What happens at power-on

1. The Show boots TECHO5's Linux as always. At the very end, TECHO5 runs the file
   `/data/techo5-linux/rc.local` (written by the installer).
2. `rc.local` first checks whether reloaded can start at all; if the file is broken, it does nothing and
   TECHO5 starts as usual. Otherwise it creates the "hold" file `/run/techo5/hold` – while it exists,
   TECHO5's assistant does not start – and starts the **supervisor** (`reloaded -supervise`).
3. The supervisor first checks whether reloaded may run now (see the next section). If not, it deletes the
   hold file and TECHO5 starts as usual.
4. Otherwise it counts the start (file `boots`), stops TECHO5 if it had already started, waits – only if
   TECHO5 was not running – up to a minute for Wi-Fi, and starts reloaded.
5. From then on it watches: if reloaded exits cleanly (for example after an `update`), it restarts it at
   once. If it crashes, it restarts it after 2 seconds. When a saved setting needs a restart, reloaded
   restarts itself (it reloads itself in the same process); the supervisor does not notice, and it does
   not count as a crash.

The panel appears after about as long as TECHO5's screen would.

**SSH under the supervisor:** normally TECHO5 itself starts SSH (dropbear); under the supervisor TECHO5's
assistant does not run. So the supervisor starts SSH right after it has stopped TECHO5, exactly as TECHO5
would: only when SSH is switched on in TECHO5's settings, a key is there and the Show has its Home
Assistant key; keys only (no password), with TECHO5's host keys, and never a second one. It looks again
every minute and restarts an SSH service that ended – even if reloaded itself keeps crashing. The
supervisor's log (`supervise.log`) says, for example, `ssh: started` or `ssh: off in TECHO5 settings`. If
SSH is off in TECHO5, it stays off. The installer checks this first (`reloaded -ssh-check`) and stops
without changing anything when there would be no SSH after a reboot.

## When TECHO5 comes back by itself

The supervisor hands the Show back to TECHO5 (it deletes the hold file, TECHO5 starts within a few
seconds) and writes the reason with the time into the file `fallback` when:

- **TECHO5 is checking an update** – a new system (slot) or a new kernel is "on trial". The trial only
  passes once TECHO5 itself has run for a while; reloaded would prevent that. After the trial, reloaded
  starts again at the next power-on.
- **reloaded crashes five times within 10 minutes.** reloaded tries again at the next power-on.
- **TECHO5 cannot be stopped within 15 seconds.**
- **the supervisor itself hits an error and crashes** – it stops reloaded first.
- **the Show is in a boot loop:** reloaded has started three times in a row without running 10 minutes in
  one go in between. From the fourth power-on TECHO5 runs – until `install.py install` is run again. If
  reloaded runs 10 minutes in one go, the count starts from zero again. The settings page calls this "bis
  reloaded neu eingerichtet wird" (until reloaded is set up again).

When reloaded runs again afterwards, the top of the settings page shows "Zuletzt hat TECHO5 übernommen"
(TECHO5 took over last) with reason and time, until someone presses "Gelesen" (read). `install.py status`
shows the reason too.

A TECHO5 version reloaded was not tested with is **not** a reason to fall back: reloaded keeps running,
and the settings page shows a note (see [Installation](installation.md#another-techo5-version)).

## Update from the settings page

"Update now" (settings, **Updates**) downloads the latest release from GitHub to
`/data/techo-reloaded/reloaded.update`. Before the swap the device checks the checksum from `SHA256SUMS`, the TECHO5
version, and that the new program starts here and accepts the configuration. Then reloaded ends and the supervisor
swaps the program. The old one stays as `reloaded.old`.

The new version is on trial for ten minutes. If it crashes three times in that time, or the device restarts four times,
the supervisor brings the old one back and the settings page says so. After that `reloaded.old` is deleted. The state is
in `update.json` and survives a power cut.

The checksum protects against a damaged download, not against a forged release: it comes from the same source.

## Emergency way without a computer

**Unplug the Show and plug it in again, each time only once reloaded's clock and tiles are on the screen
and you have waited 5 more seconds. Do that five to six times within 10 minutes – then TECHO5 runs. Once
more does no harm.**

This is the boot loop from above, on purpose. A start only counts once reloaded's panel appears – the logo
while booting is not enough. TECHO5 then stays, also across further reboots, until `install.py install` is
run again. The start by the installer already counts as the first start, so a reboot within 10 minutes
after it already counts as the second.

## The commands

All as `python3 tools/install.py <command> --host <show> --key <key>`; details in
[Installation](installation.md).

| Command | What it does |
| --- | --- |
| `install` | Downloads reloaded, copies it to the Show, checks whether it may start now, writes `rc.local` and starts the supervisor right away. Resets the boot loop count and the last fallback reason. If there is an `rc.local` the installer did not write, it stops. |
| `update` | A new version of reloaded; only reloaded is replaced and restarted. |
| `uninstall` | Deletes `rc.local` (only the installer's) and stops supervisor and reloaded: TECHO5 runs again, also after every reboot. reloaded, configuration and logs stay on the Show (not with `--purge`). |
| `restore` | TECHO5 back at once – but only until the next reboot, then reloaded starts again. |
| `logs --boot` | What happened at boot: the supervisor's log, the last fallback reason, the boot loop count and the end of the crash log. |
| `logs` | reloaded's own log (`--follow` keeps following it). |
| `status` | What is running, the versions and the last fallback reason. |

## Where the files are

Program and logs are on the Show in the folder `/data/techo-reloaded/`:

- `reloaded` – the program
- `supervise.log` – what the supervisor did (starts, crashes, hand-back to TECHO5); over 1 MB it is copied
  to `supervise.log.1` and emptied when the supervisor starts
- `reloaded.log` – reloaded's log; over 5 MB it becomes `reloaded.log.1` at the next start, and while
  reloaded runs, the supervisor checks every 10 minutes and copies it to `reloaded.log.1` and empties it
  when it is over 5 MB
- `crash.log` – a report if reloaded crashed (only the kind and place, mode 0600; over 1 MiB it becomes
  `crash.log.1` at start)
- `fallback` – time and reason why TECHO5 took over last
- `boots` – how often reloaded started in a row without running 10 minutes

The configuration is in `/data/misc/techo-reloaded/config.json` (mode 0600). `rc.local` itself is
`/data/techo5-linux/rc.local`; what it prints at boot is in `/data/techo5-linux/rc.local.log`.

## Checked on the device (December 2026)

- The installer writes `rc.local` and starts the supervisor; reloaded runs under it.
- `kill -9` of reloaded: a new process after about 2 s, the Show does not reboot.
- Five crashes in 10 minutes: TECHO5 takes over, `fallback` names the reason.
- After a reboot, supervisor, reloaded and SSH are there after about 30 seconds (`ssh: started`).
- `restore`: TECHO5 at once, reloaded again after the reboot. `uninstall`: TECHO5 after the reboot too. A
  truncated program file: TECHO5 starts after the reboot, no hold file. `install` after each, and
  everything ran again.
- After 10 minutes of running, `boots` is back at 0.
- At night with the dark clock, the whole service needs about 11 % of one core when the wake word rests at
  night.
