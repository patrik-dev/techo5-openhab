**English** · [Deutsch](../de/einstellungen.md)

# Settings in the browser

The Echo Show has a settings page of its own. It runs on the device itself, needs no internet and loads
nothing from other servers. It works on a computer and on a phone. German and
English are built in, see [Language of the devices](#language-of-the-devices). A new device starts in German, so the
table below names the German labels with their translation.

## Open the page

1. On the Echo Show, tap the **gear** at the top of the panel.
2. Under "Webseite" (web page) are the address (for example `http://192.0.2.10:8181/`) and a QR code.
   Enter the address in a browser, or scan the QR code with your phone.
3. Beside it is "Code 123 456 · noch 4 min" (4 min left). Enter this code on the page and press
   "Anmelden" (log in). A code is valid for **5 minutes** and **only once**. After five wrong tries it
   expires. When you open the gear again, a new code appears.

The login lasts 7 days, also across restarts of the Show. "Abmelden" (log out) at the top right ends it
at once. You can also log in with the API token ("Mit API-Token anmelden").

The page opens only in your own network, through the device's IP address or name. Other websites cannot
change anything through it.

## First setup

A freshly installed Show without access data already runs: it shows the panel and this page, but asks
neither openHAB nor Gemini. Anyone speaking to it reads "Ich bin noch nicht eingerichtet. Öffne die
Einstellungsseite." (I am not set up yet. Open the settings page.) on the screen. At the top of the page
it says "Dieser Show ist noch nicht eingerichtet" (this Show is not set up yet).

1. Log in as described above.
2. Under **openHAB**, enter the address (such as `http://openhab.local:8080`) and an
   openHAB API token; under **Gemini**, the key.
3. **Speichern** (save). The Show restarts and connects.

Each works on its own as well: without Gemini, the panel already switches openHAB; without openHAB, the
voice already answers questions. Afterwards, create the Show's own API token (for announcements and the
camera from openHAB) under **API-Token**.

## What the page has

On a computer, a bar on the left lists the sections and "Hilfe" (help); a click opens the section and
jumps there. From about 1000 points wide the page uses the width: tiles, stations, power readings and
cameras stand side by side, short fields in two columns. On a phone (up to 700 points) everything stays in
one column, and the sections are listed at the top under "Bereiche" (sections).

The cards come in groups: **Bedienfeld** (panel: tiles to cameras), **Wetter & Kalender** (weather and
calendar), **Sprache** (voice), **Musik** (music), **Ton & Ruhe** (sound and quiet: volume, announcements,
notifications, night), **Verbindungen** (connections: openHAB, Gemini, several devices, shared settings, API token)
and **Gerät** (device: language, backup, updates, diagnostics). A device without a
screen has no Bedienfeld group.

| Card | Contents |
|---|---|
| **Kacheln** (tiles) | Search for an item and add it; choose name, icon and kind for each tile. Change the order by dragging a tile by its handle ☰ or by tapping ↑ and ↓ (on a phone). Also the grid: columns (3–5), rows (2–3). If a name from openHAB is too long for the tile, enter a shorter one here; it applies to the panel only. |
| **Strom-Anzeigen** (power readings) | up to three power items with name and icon |
| **Bildschirm** (screen) | brightness, idle brightness |
| **Kameras** (cameras) | address, access, stream and display time for each camera, optionally a trigger item |
| **Wetter** (weather) | latitude/longitude (Open-Meteo) or items of your own |
| **TimeTree (inoffiziell)** (unofficial) | on/off, e-mail and password (write only) of the TimeTree account the calendar is read from, and a line with how the sync is going; see [TimeTree](timetree.md) |
| **Weckwort** (wake word) | wake word and sensitivity: fixed steps, or "Eigener Wert …" (own value) with a slider from 0.4 to 0.99 (smaller = hears more, but triggers by mistake more often; "Normal" is 0.85). On the Dots also "Alexa – zusammen mit Amazons Erkennung" (together with Amazon's): the engine from the device's own Fire OS listens too, either one is enough |
| **Was die Sprache schalten darf** (what the voice may switch) | permissions: which items the voice may switch (empty = all that openHAB allows) |
| **Radio-Favoriten** (radio favourites) | search for a station (from 2 characters, at most 8 hits, Radio-Browser) and add it, change the order (↑ ↓ always, dragging only with a mouse; the first 6 are on the buttons of the radio view), entry by hand folded away |
| **Music Assistant** | server address (for example `http://192.0.2.20:8095`), token (write only), under "Erweitert" (advanced) the player ID, and the button **Verbindung testen** (test connection) |
| **Lautsprecher-Gruppen** (speaker groups) | create, rename and delete groups in Music Assistant and choose their speakers. Applies at once, without saving; the token has to be an administrator's |
| **AirPlay** | AirPlay on/off, name, mode (AirPlay 2, recommended, or classic) and a line with its state |
| **Lautstärke** (volume) | start volume, music while listening, announcement volume (0 to 10 each) |
| **Ansagen** (announcements) | banner duration, fixed announcement sentences |
| **Benachrichtigungen** (notifications) | text item, and "Sofort vorlesen" (read aloud at once); see [Notifications](#notifications) |
| **Nacht** (night) | night mode on/off, from/to, screen (dark clock, dimmed, off), night brightness, voice control at night, door chime in quiet time |
| **openHAB** | address and token |
| **Gemini** | API key |
| **Mehrere Geräte im Haus** (several devices at home) | automatic discovery with the devices found, addresses by hand, priority of this device |
| **Gemeinsame Einstellungen** (shared settings) | connect devices, own tiles, disconnect; see [Shared settings](#shared-settings) |
| **API-Token** | create a new token for openHAB |
| **Anzeige- und Antwortsprache** (display and answer language) | language of voice, display, page and help |
| **Sichern und Wiederherstellen** (backup and restore), **Updates**, **Diagnose** (diagnostics) | see [below](#backup-updates-diagnostics) |

**Music Assistant:** enter the address the way Music Assistant opens in the browser (with `http` and the
port, in your own network only), and the long-lived token from MA (setup: [Music Assistant](music-assistant.md)).
**Verbindung testen** asks MA with the values on the page (empty fields = the saved ones) and answers in
one sentence: reachable and which version, token refused, not reachable, and whether MA knows the Show as
a speaker. The test saves nothing. You need the player ID only if MA lists the Show under another name.
Without address and token only the voice search for songs does not work; radio and AirPlay keep working.

**AirPlay:** anyone on the Wi-Fi may play on the Show without a password (guests too). AirPlay 2 opens a
door in the device's firewall for this while it runs; "klassisch" (classic) can only be chosen if the
program for it is on the Show. The state is shown on the card ("läuft als AirPlay 2", "läuft klassisch"
or an error). The name appears on the iPhone and in MA (at most 40 characters). Changes on both cards
restart the Show.

**Cameras** (Kameras): name, address, user and password of a Dahua door station, stream (main or
sub) and how long the picture stays; setup in [Camera](camera.md). **A camera's trigger item**
(optional): a switch (Switch) from openHAB, chosen by searching its name or label (the list shows Switch
items only), or "keins" (none). When the item turns ON, the Show shows this camera's picture, as if
openHAB had called `POST /api/camera`, but without a rule in openHAB. The Show never switches the item
itself. On saving, the page checks the item ("Das Item gibt es nicht": no such item; "Nur Schalter
(Switch) sind erlaubt": switches only); if openHAB cannot be reached at that moment, it is saved unchecked.
Details: [HTTP API](api.md#alternative-a-trigger-item-no-rule-in-openhab).

At the bottom there is always the bar with **Speichern** (save). It also shows whether changes are still
unsaved.

**Help:** the "Hilfe" button at the top (also before logging in) shows the guide for everyday use: using
the Show, settings, music, operation and the emergency way back. The **?** beside each section opens the
matching place directly. The texts are Markdown files in `echod/reloaded/api/web/help/` (English: `help/en/`) and ship with the
program (`GET /help/<page>.md`, no login); the page renders them itself, without taking any HTML from the
texts.

### Keys and passwords

The page **never** shows saved keys, tokens or passwords. A saved value only shows "gesetzt ✓" (set).

- If you leave the field empty, the saved value stays.
- If you enter something, it replaces the saved value.
- If the **openHAB address** points to another server, you must enter the openHAB token again. The same
  goes for the password of a camera whose **address** changes, for the **Music Assistant token** when
  you change Music Assistant's address (without a new token the old one is deleted, never sent to the new
  server), and for the **TimeTree password** when you change the e-mail address. So a token never ends up on a foreign server. The page points this out at that field.

**Create a new API token**: the new token appears **exactly once**. Copy it with "Kopieren" (copy) and
enter it in openHAB. In some browsers copying does not work over a plain http address. The token is then
selected, and you copy it by hand. After a new token:
- The old token no longer works.
- Other logged-in browsers are logged out.
- The Show restarts.

## Shared settings

Several devices keep each other in step once they are connected. On the device that is set up, press **Code for another
device** under **Connections → Shared settings**; on the other one's page enter the code and press **Connect**. The code
has 20 characters and is valid for 10 minutes and only once; if the device restarts meanwhile, it needs a new one.

| Shared | Per device |
|---|---|
| openHAB, Gemini, Music Assistant and TimeTree with their access data, voice permissions, weather, tiles and power readings (can be switched off: "Own tiles on this device"), cameras, radio favourites, fixed announcements, text item, language | name, player ID, volumes, brightness, night, wake word, AirPlay, priority, "Read aloud at once", API token |

- **When connecting**, the state of the others applies. What only the new device knows goes to the others.
- **Afterwards** the latest change applies, for each section of the table. If two devices change the same thing while they
  cannot see each other, the one with more changes wins.
- **Transfer** is directly between the devices (`POST /share`, port 8181), encrypted with a key only connected devices
  have (AES-256-GCM). It is in `/data/misc/techo-reloaded/share.json` (mode 0600).
- **Whoever has the code gets all shared access data.** Enter it on your own device only.
- "Disconnect this device" deletes the key on this device. The others go on sharing.

## Notifications

Under **Sound & quiet → Notifications** there is an item of type String. As long as it holds a text, the devices light up
orange; the Show also displays it on the panel. To hear it: on the Show tap the message and "Read aloud", on a Dot press
the action button, or ask "Alexa, what's new?". The device then empties the item, and the message is gone everywhere.
Examples: [openHAB rules](openhab-rules.md#messages-through-a-text-item).

## Language of the devices

German and English are built in. Gemini translates all others once, which takes a few minutes depending on your quota;
the translation then stays on the device (`/data/techo-reloaded/lang/`). Until then, and where something is missing,
the text is English. Names of items, tiles and stations are not translated.

## Backup, updates, diagnostics

- **Download backup** saves all settings as a file, but **without** keys, tokens and passwords. **Load backup** enters
  them on the page; nothing is saved until you press "Save". Access data already on the device stays; on a new device
  you enter it by hand.
- **Updates** names a new version and installs it at the press of a button, if you like on all devices with shared
  settings. If it does not run reliably, the previous one comes back (see [Operation](operation.md#update-from-the-settings-page)).
- **Diagnostics** creates a report with versions, state and the last lines of the log. Keys, addresses, names and items
  are made unrecognisable in it. Still take a quick look before you put it into an issue.

## What applies at once and what needs a restart

These settings apply **at once**, without a restart:
- Night (all fields except "Türgong in der Ruhezeit", the door chime in quiet time)
- Brightness and idle brightness
- Start volume of the music
- Radio favourites (search, add, sort, remove)
- TimeTree (on/off, e-mail, password)
- "Look for new versions" and "Own tiles on this device"

All other changes (tiles, announcements, voice, openHAB, Gemini, cameras, Music Assistant, AirPlay) need a
**restart**. The page then shows:

> Wird übernommen – der Show startet neu (ca. 15 s), Musik stoppt.
> (Applying – the Show restarts (about 15 s), music stops.)

The page then reloads by itself as soon as the Show is back. If it is not back after 90 seconds, the page
says so. If reloaded fails to start several times in a row, TECHO5 takes over. The top of the page then
shows "Zuletzt hat TECHO5 übernommen" (TECHO5 took over last) with the reason (see [Operation](operation.md)).

## When saving goes wrong

- **Field red**: the value is invalid, for example a latitude above 90. The explanation is below the
  field, and the card opens by itself. **Nothing** was saved; the file on the device is unchanged.
- **"Die Einstellungen wurden inzwischen geändert …"** (the settings were changed meanwhile): someone saved
  on the device (gear) or in another browser window in the meantime. The page does not overwrite that.
  "Neu laden" (reload) fetches the current state. Your entries on the page are lost; enter them again.
- **"Die Anmeldung ist abgelaufen"** (the login has expired): get a new code at the gear and log in. Your
  entries on the page stay; press "Speichern" again.

## Where the configuration lives

The page and the gear write the configuration **on the device**, in
`/data/misc/techo-reloaded/config.json` (mode 0600). The installer writes it only on the first install and
only if there is none yet; `update` and a repeated install leave it as it is. `uninstall --purge` deletes
it. [config.example.json](../config.example.json) shows its structure with placeholders.

## The gear on the device

The gear at the top of the sidebar opens a sheet with brightness, volume (each a strip of segments), the
night mode (on/off) and the settings page's address, QR code and login code. Without a tap it closes after
30 seconds. Tiles and Wi-Fi cannot be changed here: tiles are set on the settings page, and Wi-Fi stays
TECHO5's business.

Every opening of the sheet makes a **new code**. The code is valid for 5 minutes, after that it shows
"Code abgelaufen" (code expired). Close the sheet and open it again.

## Limits and security

- **No HTTPS.** The page runs over plain `http` in your home network. Anyone who can read the traffic in
  your home network sees the session cookie and could then use the page. The cookie is not limited to the
  page's port, because cookies know no ports. Use the page only in your own network and log out
  afterwards.
- **Wrong address in the network.** Anyone who wants to give the browser a false address for the Show
  (mDNS) has to be in your home network already.
- **Locking the login.** Someone in your home network can lock the login for a short time with deliberate
  wrong tries (the limit is shared by everyone). They cannot break in that way. Wait a few minutes and try
  again.
- **Touch broken.** Without a working touchscreen there is no login code. Then log in on the page with the
  **API token** ("Mit API-Token anmelden").
- **IPv6 zone IDs** (for example `fe80::1%eth0`) are refused by the page. Use the device's name or its
  IPv4 address.
