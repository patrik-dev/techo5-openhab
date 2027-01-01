**English** · [Deutsch](../de/installation.md)

# Installation

The installer `tools/install.py` puts techo5-openhab on an Echo Show running TECHO5, updates it, takes it
off again and shows its state and logs. It is a Python script without extra packages and runs on
Windows, macOS and Linux. What you need first (TECHO5 with an SSH key, an openHAB token, a Gemini key) is
in the [README](../../README.md#what-you-need).

## Prepare your computer

- **Python 3.9** or newer. On Windows the command is `python` or `py -3` instead of `python3`.
- **OpenSSH** (`ssh` and `scp`). Windows 10/11, macOS and Linux have it built in.
- The repository: `git clone https://github.com/patrik-dev/techo5-openhab`, or the zip from GitHub. The
  installer needs the whole `tools/` folder, not just `install.py`.
- **Windows:** run the installer in **PowerShell or Command Prompt, not in Git Bash**: there the hidden
  questions for token and key hang.
- **macOS with Python from python.org:** run **Install Certificates.command** in the Python folder under
  Applications once, or the download from GitHub fails with a certificate error.
- The SSH key must work without a prompt: a key with a passphrase goes into `ssh-agent` first. On the
  first connection, `ssh` remembers the Show's host key.

## The commands

Every command needs `--host` (the Show's address, such as `192.0.2.10` or `show.local`) and `--key` (the
private SSH key whose public part TECHO5 has).

```sh
python3 tools/install.py install   --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py update    --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py status    --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py logs      --host show.local --key ~/.ssh/id_ed25519 [--follow] [--lines 300] [--boot]
python3 tools/install.py restore   --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py uninstall --host show.local --key ~/.ssh/id_ed25519 [--purge]
```

| Command | What it does |
|---|---|
| `install` | Installs reloaded for good: it starts at every power-on under its supervisor, in place of TECHO5's assistant. On a Show without a configuration, asks for the openHAB address, the openHAB token and the Gemini key. Also brings reloaded back after TECHO5 took over because of a boot loop. |
| `update` | Replaces reloaded with another release; configuration and `rc.local` stay. Only when reloaded is installed. |
| `status` | Shows whether `rc.local`, supervisor and reloaded are there, reloaded's version, whether there is a configuration, the TECHO5 version and the last reason why TECHO5 took over. |
| `logs` | reloaded's log (`--lines`, default 100; `--follow` keeps following it). With `--boot`: what happened at boot (supervisor, fallback reason, boot loop count, crash log). |
| `restore` | Stops reloaded; TECHO5 starts within a few seconds, but only until the next reboot. |
| `uninstall` | Removes the installer's `rc.local` and stops reloaded: TECHO5 runs again, also after every reboot. reloaded and its configuration stay on the Show; `install` brings it back. |
| `uninstall --purge` | As `uninstall`, and also deletes `/data/techo-reloaded` and `/data/misc/techo-reloaded` (program, configuration with tokens and keys, logs). Asks first (type `yes`); cannot be undone. |

Options for `install` and `update`:

| Option | Meaning |
|---|---|
| `--device dot`, `--device dot3`, `--device dot4`, `--device dot5` | For an Echo Dot, 2nd gen (`dot`), 3rd gen (`dot3`), 4th gen (`dot4`) or 5th gen (`dot5`), see [Echo Dot](#echo-dot). The default is `show`. |
| `--version v1.2.3` | This release instead of the latest. |
| `--file reloaded-arm --sums SHA256SUMS` | A file of your own instead of a download, for example one you built (below). Both together; not with `--version`. |
| `--force` | Install even on a TECHO5 version this release was not tested with (or whose version is unknown). At your own risk. |
| `--repo owner/name` | Another GitHub repository, such as your own fork (default `patrik-dev/techo5-openhab`). |

Exit codes: 0 done, 1 failed, 2 wrong usage (also: key file or `ssh`/`scp` missing), 3 TECHO5 version not
tested or unknown (without `--force`).

## Echo Dot

reloaded also runs on a 2nd gen (`biscuit`), a 3rd gen (`crumpet` of 2019; `donut` of 2018 not yet tried), a
4th gen without clock (`brownie`) and a 5th gen Echo Dot (`cannoli`) with TECHO5 Dot. Every command takes `--device dot`, `--device dot3`, `--device dot4` or `--device dot5` there. This is a preview; it differs from the Show:

- There is no screen: the **ring** shows listening, thinking, timers and the volume. Breathing orange means
  the Gemini key is missing, or TECHO5 is running in place of reloaded. That happens after three starts in a row
  without reloaded running for ten minutes in between, for example while trying it out by pulling the plug. Then run
  `install.py install`; the configuration is kept.
- The **action button** (the dot) starts listening without the wake word, stops a ringing timer or cancels.
  Held, it makes a new login code for the settings page (valid for 5 minutes, the ring lights up briefly).
  Read the code over SSH: `ssh -i KEY root@HOST cat /run/techo-reloaded/login-code`
- **Internet radio** plays MP3 stations only; stations with AAC or HLS do not show up in the search.
- The panel, the door picture and everything else that needs a screen are left out.

**Amazon's wake word engine (optional):** the settings page offers "Alexa – zusammen mit Amazons Erkennung" (together
with Amazon's) under **Weckwort**. Then the engine from Amazon's Fire OS, which is still on the Dot, listens too. The
device copies it to `/data/techo-reloaded/amazon` the first time (24 to 33 MB; 45 MB have to be free). reloaded does not
ship it and downloads nothing; if Fire OS has been overwritten, the choice is missing. It takes about 40 % of one
processor core all the time. Whenever it does not run, the usual engine listens alone.

Where the USB pads are: [Devices and their USB connection](devices.md).

To build it yourself: as below, with `go build -tags dot … -o ../dist/reloaded-dot-arm ./cmd/reloaded`,
for the 3rd gen with `-tags dot,donut … -o ../dist/reloaded-dot3-arm`,
for the 4th gen with `-tags dot,cannoli,brownie … -o ../dist/reloaded-dot4-arm`,
for the 5th gen with `-tags dot,cannoli … -o ../dist/reloaded-dot5-arm`.

## Several devices

When several devices hear "Alexa", only the one that heard you best answers. There is nothing to set up:
devices with reloaded in the same home network find each other, usually within half a minute. The settings page
shows under **Mehrere Geräte im Haus** (several devices) which ones were found. If a device answers too often or too rarely, **Vorrang
dieses Geräts** (this device's priority) shifts that by a few dB.

- If a device is not found (another network, some guest Wi-Fis), enter the address there and here, each on the
  other's page (up to 8, separated by commas).
- Anyone on the Wi-Fi could pose as a device and keep the others from answering, nothing more. To rule that out,
  switch off **Andere Geräte automatisch finden** (find other devices automatically) and enter the addresses.
- The chime comes up to 0.3 s later than with a single device.
- Music on a certain device or in a group: see [Music](music.md).

## What `install` does

1. Downloads the release's `reloaded-arm`, `compat.json` and `SHA256SUMS` from GitHub and checks both
   files against the sums. Only then does it talk to the Show.
2. If the Show has an `rc.local` that this installer did not write, it stops and changes nothing.
3. Reads the TECHO5 version from `/etc/techo5-release` and compares it with `compat.json` (section
   [Another TECHO5 version](#another-techo5-version)).
4. Uploads reloaded as `reloaded.new`. The new program then checks for itself: the TECHO5 version, whether
   it may start now (for example not while TECHO5 tries out an update) and whether there would be SSH
   after a reboot. If a check fails, `reloaded.new` is deleted again and nothing is changed.
5. If the Show has no configuration yet, it asks a few questions (Enter skips one; the token is only asked with an address). The answers go to the
   Show over SSH only (`config.json`, mode 0600), never into a file on your computer. reloaded checks the
   file before it counts. An existing configuration stays as it is.
6. Writes `/data/techo5-linux/rc.local` (TECHO5 runs it at the end of every boot) and swaps the program in
   a process of its own on the Show, which finishes even if the connection drops: TECHO5 stops, reloaded
   starts under its supervisor.
7. Waits up to 45 seconds for supervisor and reloaded to run, and names the settings page's address. If
   reloaded does not start, it shows the end of the supervisor's log; TECHO5 then takes over by itself.

What happens at power-on from then on, and when TECHO5 comes back by itself: [Operation](operation.md).

## Another TECHO5 version

Each release is tested with certain TECHO5 versions (`compat.json`). If the Show runs another one,
`install` or `update` stops with exit code 3, names the version and changes nothing. What you can do:

- look for a newer techo5-openhab release that lists this version;
- install anyway with `--force`, at your own risk;
- stay with TECHO5 until there is a matching release.

If reloaded is already installed and TECHO5 updates itself (it can only do that while it runs), reloaded
keeps running afterwards; the settings page then shows "TECHO5 vX ist mit dieser Version nicht getestet"
(TECHO5 vX is not tested with this version). That does not make TECHO5 take over.

## When the installer stops

| Message | Meaning and fix |
|---|---|
| "After a reboot there would be no SSH: ..." | After a reboot only the supervisor could start SSH, and here it could not (SSH switch off, no key, no Home Assistant key). See [SSH key](../../README.md#ssh-key). |
| "There is an rc.local on the Show ... that this installer did not write" | Someone else's `rc.local`. The installer never touches it; move it away yourself if it is no longer needed. |
| "TECHO5 vX on this Show is not tested with this release" | See above. |
| "Another install or update is still running on the Show" | An earlier run is still swapping. Wait a minute. |
| "reloaded may not start now: ..." | For example, TECHO5 is trying out an update. Try again later. |
| "reloaded refuses this configuration: ..." | An answer is invalid. Run `install` again and correct it, or skip it with Enter and enter it on the page later. |
| "SSH key not found" / "ssh not found" | Check the path given to `--key`, or install OpenSSH. |

## Build it yourself

With Go (the version is in `echod/go.mod`):

```sh
cd echod
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../dist/reloaded-arm ./cmd/reloaded
cd ../dist
sha256sum reloaded-arm > SHA256SUMS
cd ..
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519 --file dist/reloaded-arm --sums dist/SHA256SUMS
```

In PowerShell, set the environment variables with `$env:GOOS="linux"` and so on, and write the sum with
`(Get-FileHash dist/reloaded-arm).Hash.ToLower() + "  reloaded-arm" | Set-Content -Encoding ascii dist/SHA256SUMS`.
With `--file`, the installer checks the TECHO5 version only through the uploaded program itself.

The releases are built by GitHub Actions (`.github/workflows/release.yml`), which attests where
`reloaded-arm` comes from: `gh attestation verify reloaded-arm --repo patrik-dev/techo5-openhab`.
