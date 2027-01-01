**English** · [Deutsch](README.de.md)

# techo5-openhab

techo5-openhab turns an Echo Show 5 (2nd gen) that runs [TECHO5](https://github.com/HuskerMinion/techo5)
into a voice assistant and wall panel for **openHAB**. You say "Alexa" and speak your wish; Google
Gemini understands it and answers with speech, and switching goes straight to openHAB, limited to
the items openHAB allows for voice. The screen shows a panel of openHAB tiles (switches, dimmers,
shutters, setpoints, scenes), power readings, the weather, timers and a music player. The Show plays
internet radio, Spotify through Music Assistant and AirPlay from a phone, speaks announcements from
openHAB rules and shows a door station's picture when someone rings. A settings page on the Show
itself (port 8181, no cloud) sets it all up. It runs as a program called **reloaded** in place of
TECHO5's own assistant, and hands the Show back to TECHO5 by itself when something goes wrong.

It also runs, as a preview, on three **Echo Dots** (2nd, 3rd and 5th gen), without the panel. Several devices in one home
find each other, only the one that heard you best answers, and they can play music together as a group.

Your openHAB can also **leave a message**: write a text into a String item, and the devices light up orange until
someone listens to it. Several devices **share their settings**, so keys, items and tiles are entered once.

**German and English are built in**, for voice, panel, settings page and help. Sixteen more languages are translated by
your Gemini key the first time you choose one. A new device starts in German; change it on the page under
**Gerät → Anzeige- und Antwortsprache**. This documentation is in English and German.

![The panel: tiles, a message, a timer, weather and power readings](docs/bilder/bedienfeld-en.png)

| | |
|---|---|
| ![A message from openHAB](docs/bilder/meldung-en.png) | ![The calendar](docs/bilder/kalender-en.png) |

![The settings page](docs/bilder/webseite-en.jpg)

The pictures show made-up data.

## Compatibility

| Device | TECHO5 | Status |
|---|---|---|
| Echo Show 5, 2nd gen (2021, `cronos`, model C76N8S) | v1.6.84 | tested |
| Echo Show 5, 2nd gen | any other version | not tested: the installer stops and names it (see [Update](#update)) |
| Echo Dot, 2nd gen (2016, `biscuit`, model RS03QR) | TECHO5 Dot v1.0.113 | preview, see [Echo Dot](docs/en/installation.md#echo-dot) |
| Echo Dot, 3rd gen (2019, `crumpet`, model C78MP8) | TECHO5 Dot v1.0.121 | preview, see [Echo Dot](docs/en/installation.md#echo-dot) |
| Echo Dot, 3rd gen (2018, `donut`, model D9N29T) | TECHO5 Dot v1.0.121 | the same program, not yet tried on this model |
| Echo Dot, 4th gen without clock (2020, `brownie`, model B7W64E) | TECHO5 Dot v1.0.121 | preview, see [Echo Dot](docs/en/installation.md#echo-dot) |
| Echo Dot, 5th gen (2022, `cannoli`, model C2N6L4) | TECHO5 Dot v1.0.113 | preview, see [Echo Dot](docs/en/installation.md#echo-dot) |
| every other device TECHO5 or TECHO5 Dot supports (Show 5 1st gen, Show 8, Spot, other Dots, ...) | any | not supported |

Pictures of each device's USB connection: [docs/en/devices.md](docs/en/devices.md).

Each release lists the TECHO5 versions it was tested with (`compat.json` in the release, and the
release notes).

## What you need

- An Echo Show 5 (2nd gen) with **TECHO5** installed, with **your SSH key** and with **TECHO5's SSH
  switch on**. Home Assistant is not needed; see [SSH key](#ssh-key).
- **openHAB 5.2** in the same network, and an openHAB **API token** (in openHAB: your profile, API
  Tokens, Create new token).
- A **Google Gemini API key** from [Google AI Studio](https://aistudio.google.com/apikey). The free
  tier works, with daily limits. Your voice is sent to Google, see
  [Costs and privacy](#costs-and-privacy).
- A computer with **Python 3.9** or newer and **OpenSSH** (`ssh`, `scp`; built into Windows 10/11,
  macOS and Linux), and git (or download the repository as a zip).
- Optional: **Music Assistant** with Spotify (the Soloist engine, Spotify Premium) to play songs and
  artists by voice. Radio and AirPlay work without it. See [docs/en/music-assistant.md](docs/en/music-assistant.md).
- Optional: a **TimeTree** account (e-mail and password) to show your shared calendar and answer questions about
  events by voice. Unofficial and read-only, it may break at any time. See [docs/en/timetree.md](docs/en/timetree.md).
- Optional: a **Dahua door station** (or another Dahua camera) with an HTTP snapshot URL, for the
  picture when someone rings. See [docs/en/camera.md](docs/en/camera.md).

### SSH key

The installer works over SSH, as `root`, with a key. TECHO5 accepts SSH keys only from its own
installer or from Home Assistant, and starts SSH only while its SSH switch is on.

1. If you have no key yet, make one: `ssh-keygen -t ed25519`. It writes `~/.ssh/id_ed25519` (the
   private key, for `--key`) and `~/.ssh/id_ed25519.pub` (the public key, for TECHO5).
2. Install TECHO5 with that public key, as TECHO5's
   [install guide](https://github.com/HuskerMinion/techo5/blob/main/docs/install.md) describes:
   `python3 tools/install-show.py --ssh-key ~/.ssh/id_ed25519.pub`. `--ssh-key` writes the key and
   turns SSH on. No Home Assistant is needed for this, but TECHO5 starts SSH only once the Show has
   its Home Assistant key: a normal install writes one (kept in `backups/<serial>/home-assistant.key`).
   With `--let-home-assistant-add`, SSH stays off until a Home Assistant has added the Show.
3. TECHO5 already installed without your key: send it from Home Assistant (the
   `esphome.<device>_ssh_keys` action), or install TECHO5 again with `--ssh-key` (a full TECHO5
   install of the unit, see TECHO5's guide; not something to do casually).
4. Check that **SSH is on**: on the Show's settings screen under **Privacy & Security**, or in Home Assistant. Then
   `ssh -i ~/.ssh/id_ed25519 root@show.local` must give you a shell (leave it with `exit`).

A key with a passphrase must be loaded into `ssh-agent` first: the installer never asks for it.
If the installer stops with "After a reboot there would be no SSH", one of these steps is missing;
nothing was changed on the Show.

## Install

```sh
git clone https://github.com/patrik-dev/techo5-openhab
cd techo5-openhab
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519
```

`--host` is the Show's address (`192.0.2.10` or a name such as `show.local`), `--key` the private
key from [SSH key](#ssh-key). On Windows, type `python` (or `py -3`) instead of `python3`, and run it
in **PowerShell or Command Prompt, not Git Bash**: in Git Bash the hidden questions hang.

The installer downloads the latest release and checks it against its SHA-256 sums, checks the TECHO5
version on the Show, asks up to three questions (openHAB address, openHAB token, Gemini key; Enter skips
one and the settings page asks for it later), installs reloaded so that it starts at every power-on,
and starts it. TECHO5 stays on the Show and comes back by itself when reloaded cannot run. Every step
and option: [docs/en/installation.md](docs/en/installation.md).

On macOS with Python from python.org, run **Install Certificates.command** (in the Python folder
under Applications) once, or the download fails with a certificate error.

## First setup on the page

1. On the Show, tap the **gear** at the top of the sidebar. It shows the page's address
   (`http://<show>:8181/`), a QR code and a login code.
2. Open the address in a browser in your network and log in with the code (valid for 5 minutes,
   once).
3. Under **openHAB** and **Gemini**, enter what the installer did not get: address and token,
   Gemini key. **Speichern** (save); the Show restarts in about 15 seconds. For English, choose it at the same time
   under **Gerät → Anzeige- und Antwortsprache**; the labels below are then the English ones in brackets.
4. Add tiles under **Kacheln** (Tiles), choose which items the voice may switch under **Was die Sprache schalten darf**
   (What voice may switch), set night times under **Nacht** (Night). The **Hilfe** (Help) button and the **?** beside
   each section explain it.
5. For announcements and the doorbell picture from openHAB, create an API token under **API-Token**
   and use it in your rules: [docs/en/openhab-rules.md](docs/en/openhab-rules.md).

A second device needs only a code from the first one, see
[Shared settings](docs/en/settings.md#shared-settings).

More: [docs/en/guide.md](docs/en/guide.md) (everyday use), [docs/en/settings.md](docs/en/settings.md)
(the page), [docs/en/panel.md](docs/en/panel.md) (panel and night). For maintainers:
[docs/en/releasing.md](docs/en/releasing.md) (making a release).

## Update

```sh
git pull            # or download the new zip of the repository
python3 tools/install.py update --host show.local --key ~/.ssh/id_ed25519
```

Or without a computer: the settings page tells you when there is a new release (**Updates**, can be switched off), and
"Update now" installs it, if you like on all devices with shared settings. If the new version does not run reliably,
the previous one comes back by itself.

`update` installs the latest release (or the one named with `--version v1.2.3`) and keeps the
configuration.

**When TECHO5 updated itself.** TECHO5 updates only while it runs (for example after it took over).
While it tries out a new version, reloaded steps aside; afterwards reloaded starts again as before.
If that TECHO5 version is not one this release was tested with, the settings page shows a note
("TECHO5 vX has not been tested with this version") and reloaded keeps running. `install` and
`update` stop on such a version and name it. Then:

- look for a newer techo5-openhab release that lists this TECHO5 version, and run `update`;
- or leave things as they are, if everything works;
- or install anyway with `--force`, **at your own risk**;
- or go back to TECHO5 (below) until a tested release is out.

Please report a TECHO5 version that works or breaks in an issue.

## Uninstall and the way back to TECHO5

| Command | What it does |
|---|---|
| `python3 tools/install.py restore --host ... --key ...` | TECHO5 now, until the next reboot; then reloaded starts again. |
| `python3 tools/install.py uninstall --host ... --key ...` | TECHO5 for good, also after every reboot. reloaded's files and configuration stay on the Show; `install` brings it back. |
| `python3 tools/install.py uninstall --purge --host ... --key ...` | As `uninstall`, and also deletes reloaded, its configuration (with your tokens and key) and its logs. Asks first; cannot be undone. |

Without a computer: unplug the Show and plug it in again, each time only once reloaded's clock and
tiles are on the screen and 5 more seconds have passed, five to six times within 10 minutes. TECHO5
then stays until reloaded is installed again. Details: [docs/en/operation.md](docs/en/operation.md).

`status` shows what runs; `logs` (with `--follow` or `--boot`) shows the logs.

## Costs and privacy

- **Gemini:** every voice request (the audio recorded after "Alexa") and the answer go through
  Google, and so do the names and labels of the openHAB items the voice may use, the results of what
  the assistant looks up during a conversation (states of openHAB items it reads, music search hits,
  what is playing, running timers), and announcement texts that are not cached yet. The free tier costs nothing but has daily limits (when they are used
  up, the Show says so and the panel keeps working); under Google's terms for the free tier, Google
  may use what is sent to improve its products. A paid key is billed by Google. Check the current
  [Gemini API terms](https://ai.google.dev/gemini-api/terms) and your limits in AI Studio. More:
  [docs/en/gemini.md](docs/en/gemini.md).
- **openHAB, Music Assistant, door station:** only in your network. Tokens and passwords stay on the
  Show (file mode 0600), and the page never shows them again.
- **Other internet use:** the radio station search (radio-browser.info) and the stations themselves,
  the weather (Open-Meteo, with the coordinates you enter), Spotify through your Music Assistant,
  TimeTree's servers if you switch the calendar on (your e-mail and password go only there), and
  GitHub when you install or update, and at most twice a day while the settings page is open, to look for a new
  version (can be switched off). Nothing is sent to the author of this project; there is no
  telemetry.
- The settings page uses plain `http` in your network; see [docs/en/settings.md](docs/en/settings.md).

## Credits

techo5-openhab stands on [TECHO5](https://github.com/HuskerMinion/techo5) and its contributors: the
Linux system on the Show, the device daemon that this project's `echod/` is a copy of (release
v1.6.84, unchanged outside `echod/reloaded/` and `echod/cmd/reloaded*/` apart from the module path in
its imports, `github.com/patrik-dev/techo5-openhab/echod`; see [UPSTREAM.md](UPSTREAM.md)), the wake
word, the audio
and the installers. TECHO5 in turn grew from [EchoLocal](https://github.com/ygelfand/echolocal) by
Yuri Gelfand and carries code from echo-dot-assist and others. Their licences and notices are in
[NOTICE](NOTICE). Thank you.

## Disclaimer

This is a hobby project. It is **not affiliated with or endorsed by Amazon, TECHO5 or openHAB**.
techo5-openhab is an unofficial add-on to TECHO5: **please report problems with it in this repository's
issues, not at TECHO5.**
"Amazon", "Echo", "Echo Show" and "Alexa" are trademarks of Amazon.com, Inc. or its affiliates;
"Alexa" is used here only as the name of the wake word. Running TECHO5 needs an unlocked Echo, which
voids the warranty and can brick it. Other names (Google, Gemini, Spotify, Dahua, ...) are
trademarks of their owners. Use this software at your own risk; it comes without any
warranty (see the licence). Security problems: [SECURITY.md](SECURITY.md).

## Licence

MIT, see [LICENSE](LICENSE). The code taken from TECHO5 and EchoLocal keeps their MIT licences and
copyright notices ([NOTICE](NOTICE)).
