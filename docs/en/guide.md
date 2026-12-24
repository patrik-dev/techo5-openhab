**English** · [Deutsch](../de/anleitung.md)

# Guide

**The guide for everyday use is on the Show's settings page under Hilfe (Help)**, in German and English. It describes
using the Show, the settings, music, and operation with the emergency way back, and the **?** beside each
section of the page opens the matching explanation. To open the page: tap the **gear** at the top of the
Show's sidebar, enter the address shown under "Webseite" in a browser (or scan the QR code) and log in
with the code shown. The help can be read without logging in.

This page covers what the settings page cannot show: what to do on your computer. Run the commands in the
repository's folder; `--host` and `--key` as for the [installation](installation.md).

## In short: using the Show

- **Speaking** (in the language you set; the examples are German): "Alexa", then your wish, such as "Mach das Licht im Flur an" (turn on the
  hall light), "Stell einen Timer auf zehn Minuten" (a ten-minute timer), "Spiel SWR3" (play SWR3). If
  the answer ends with a question, reply without a new "Alexa".
- **Weather:** "Wie wird das Wetter morgen?" (tomorrow's weather): today and the next six days, at the
  configured location only.
- **Panel:** tap a tile to switch, hold it to open its detail sheet, swipe to turn the page. See
  [Panel](panel.md).
- **Gear:** brightness, volume, night mode and the login to the settings page. See [Settings](settings.md).
- **Music:** radio, Spotify through Music Assistant, AirPlay from a phone. See [Music](music.md).
- **Calendar:** with TimeTree (unofficial, read-only) the Show shows your events on the calendar page at the
  very back of the panel and answers questions such as "Was steht morgen an?" (what is on tomorrow?). See
  [TimeTree](timetree.md).

## When the settings page does not open

The page exists only while reloaded runs (not when TECHO5 has taken over). On your computer, open
`http://<address of the Show>:8181/` in a browser. If the touchscreen does not work and you cannot get to
the code, log in with the **API token** ("Mit API-Token anmelden").

If TECHO5 is running, `install.py status` tells you why (the `fallback` line).

## When something goes wrong (on the computer)

What happened at boot (supervisor, fallback reason, boot loop count, crash log):

```sh
python3 tools/install.py logs --boot --host show.local --key ~/.ssh/id_ed25519
```

reloaded's own log (`--follow` keeps following it):

```sh
python3 tools/install.py logs --host show.local --key ~/.ssh/id_ed25519
```

For a bug report, an excerpt of these two is usually enough. Read it first: item names can appear in it,
tokens and keys cannot.

### Bring reloaded back after TECHO5 took over

After a series of crashes or a TECHO5 update, reloaded tries again by itself at the next power-on. After a
boot loop (also after the emergency way with the plug), TECHO5 stays until you set reloaded up again:

```sh
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519
```

The configuration is kept.

### Back to TECHO5 until the next reboot

```sh
python3 tools/install.py restore --host show.local --key ~/.ssh/id_ed25519
```

### Back to TECHO5 for good

```sh
python3 tools/install.py uninstall --host show.local --key ~/.ssh/id_ed25519
```

TECHO5 then runs after every reboot too. Configuration and logs stay on the Show; `--purge` deletes them.

### Install a new version

On the settings page under **Updates** with "Update now", or from a computer:

```sh
git pull
python3 tools/install.py update --host show.local --key ~/.ssh/id_ed25519
```

## Further reading

- [Installation](installation.md): every command and option of the installer
- [Operation](operation.md): start at power-on, fallback to TECHO5, emergency way, logs
- [Settings](settings.md): settings page and gear
- [Panel](panel.md): tiles, gestures, night
- [Music](music.md), [Radio](radio.md), [Music Assistant](music-assistant.md), [TimeTree](timetree.md)
- [HTTP API](api.md), [openHAB rules](openhab-rules.md), [Camera](camera.md)
- [Gemini](gemini.md): key, models, limits
