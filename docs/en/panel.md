**English** · [Deutsch](../de/bedienfeld.md)

# Panel

The panel is the Echo Show's idle screen: a dark glass background with soft patches of colour, and frosted
glass tiles for openHAB on it. Its texts are in the language you set; the ones quoted here are German.

## What you see

On the left, the sidebar: clock and date, below them running timers, the music pill (when the player is
put away), the weather line and up to three power pills (watts, from 1000 W in kW). At the top right of the
sidebar, the gear. On the right, the tiles, 4 × 2 per page (with three rows 4 × 3, with three to five
columns accordingly). Dots at the bottom centre show where you are: the first stands for the radio view,
the others for the tile pages, the white one is the page shown.

A tile that is on is bright, one that is off is frosted glass. A long name takes two lines: broken at
spaces, after a hyphen, otherwise by German hyphenation (first between the parts of a compound word, such
as "Außen-temperatur"), if need be in the middle of a word; whatever still does not fit ends with "…". With
three rows, the state stands beside the icon and the name below it (one line for shutters). For a shorter
name, enter one as the tile's name on the settings page.

Short notes ("Nicht freigegeben": not allowed, "Keine Rückmeldung von openHAB": no answer from openHAB,
"openHAB nicht erreichbar": openHAB not reachable) appear at the bottom above the tiles. If openHAB cannot
be reached for longer, "openHAB getrennt" (openHAB disconnected) replaces the power pills.

## Using it

- **Tap** a tile: switches go on or off, a scene is triggered. Until openHAB reports the new state, the
  tile shows "…"; if no answer comes within 3 s, "Keine Rückmeldung von openHAB" appears.
- **Dimmer:** a tap on the tile opens its detail sheet (a tap does not switch a dimmer). The sheet's first
  row has **Aus** (off) and **An** (on): Aus switches off, An restores the brightness the dimmer last had
  above 0 (the Show remembers it until it restarts); if it knows none, An simply switches on. Below that,
  −10, +10 and fixed steps (25, 50, 75, 100 %); the current value is shown large on the sheet and follows
  changes while it is open.
- **Shutter:** three fields ▲ ■ ▼ at the bottom of the tile (up, stop, down); a tap on the rest of the tile
  opens the detail sheet.
- **Hold** a tile (about half a second) to open the detail sheet: dimmers with off, on, −10, +10 and fixed
  steps, shutters with directions and steps, setpoints with small steps. The sheet closes with the cross,
  with a tap beside it or after 20 s without a touch.
- **Swipe** left or right to turn the pages; after a minute without a touch, page 1 comes back. On page 1, a
  swipe from left to right opens the **radio view** (favourites like on a car radio, see
  [Music](music.md#radio-view)); a swipe to the left or a minute without a touch brings the panel back. If
  TimeTree is set up, a swipe to the left on the last tile page opens the **calendar page** (see below).
- Numbers, contacts and texts only display.
- A **firm press** (hold) on a banner or on a timer's "Stopp" button works like a tap.

## The calendar page

Only when [TimeTree](timetree.md) is set up, the calendar page lies behind the last tile page, **at the very
back** in the swipe order (one more dot at the bottom; like the radio view it is a state of the panel, not a
scene of its own: banners, timers, the camera and night come first). On the left, large, is the **next event that
has not started yet**, under "Als Nächstes" (next up) with its day, time and a pill saying how soon it comes ("in
25 Min.", "in 3 Std.", "morgen", "in 2 Wochen"). On the right is the list (up to 7 rows): first what is
**running** ("läuft bis 18:00", "läuft bis morgen", "heute" for all-day events), then the ones that follow
("Heute 19:00", "Morgen", "Fr 08.01. 10:00"), each with the calendar's colour dot (a cake for birthdays) and its
title. While nothing is loaded yet it says "Kalender wird geladen …" (loading), with nothing in the next year
"Keine Termine im nächsten Jahr" (no events in the next year). If the last sync failed, the events synced last
stay, with "Stand 13:10 –" (as of) and the reason at the bottom (the error texts are in
[TimeTree](timetree.md#error-messages)).

Only a swipe to the right counts on the page: it closes it, back on the last tile page. Taps do nothing. After
**60 seconds** without a touch, page 1 comes back. If TimeTree is taken out of the setup, the page closes by
itself.

## Buttons

The **volume up** and **volume down** buttons on top of the device change the music volume by one step,
like "lauter"/"leiser" by voice and − and + in the player; held, they change one more step every 0.2 s,
stopping at 0 and 10. The screen then shows the step as ten bars for 1.5 s (dimmed at night; not over a
banner, timer, voice answer or camera picture). While a timer rings, a press on either button stops the
ringing and leaves the volume as it is (as under TECHO5). The mute button turns the microphones off by
itself as before; reloaded does not read it.

## Why a tile shows a lock

The panel switches only what the voice could switch too. What counts is the item's openHAB metadata
`voiceSystem`: READ_WRITE can be switched, READ_ONLY and NO_ACCESS cannot; without an entry of its own, its
groups' entry or openHAB's default applies. On top of that, if set, the list of permissions on the settings
page applies (**Was die Sprache schalten darf**, in the configuration `openhab.voice_items`). If a tile is not allowed, a tap shows
"Nicht freigegeben" and from then on a lock at the tile's top right; nothing is sent. Changes to the
permissions in openHAB apply within 10 minutes (when the Show reads them again) or at once after a restart.

## Adding tiles, power and weather

On the settings page, cards **Kacheln** (tiles), **Strom-Anzeigen** (power) and **Wetter** (weather) (see
[Settings](settings.md)). In the configuration it is the `panel` section
([config.example.json](../config.example.json) shows it with placeholders):

- `tiles`: at most 40 tiles. `item` is the openHAB name; `label`, `icon` and `kind` are optional. `kind` is
  `switch`, `dimmer`, `rollershutter`, `number`, `setpoint`, `contact`, `string` or `scene`; otherwise the
  openHAB type decides.
- `columns` 3 to 5 (default 4), `rows` 2 to 3 (default 2).
- `power`: at most three power items (shown in W or kW).
- `weather`: `latitude` and `longitude` only together (Open-Meteo, every 15 minutes), and optionally
  `temp_item`, `high_item`, `low_item`, which replace the value from the internet.

## Brightness

After every touch the screen shines for 30 s with `display.brightness` (default 160), then with
`display.idle_brightness` (default 40). Banners, voice answers and the camera are fully bright too. At
night the night mode applies (below). On the device, the gear changes the brightness.

## Gear and night

- **Gear:** at the top of the sidebar it opens the settings sheet: brightness, volume, night mode on/off,
  and the settings page's address, QR code and login code (see [Settings](settings.md)). While the gear is
  visible, the clock is a little smaller (88 instead of 96 points), so that no time touches the gear.
- **Night:** from `night.from` to `night.to` (default 23:00 to 07:00) the screen shows a dark clock instead
  of the panel (or, depending on `night.screen`, the dimmed panel or nothing). The first tap only wakes it
  and switches nothing; only the next tap acts. After 30 seconds without a touch, the dark clock returns.
  "Alexa" listens at night only when `night.wake` is on (otherwise the wake word model rests and saves
  processor time). Announcements appear only as a banner at night. A ringing timer can be stopped at night
  too, with a tap on "Stopp".
- **In the daytime** the screen is fully bright only for a banner, a voice answer, the camera, or for 30
  seconds after a tap.

## For developers

**Gestures without a finger:** on the device, write a line to the file `/run/techo-reloaded/gesture`, for
example `echo 'tap 480 240' > /run/techo-reloaded/gesture`. Allowed are `tap X Y`, `hold X Y`,
`release X Y`, `swipe_left`, `swipe_right` (at most 8 lines). reloaded reads the file four times a second,
deletes it and logs every gesture ("display: injected gesture").

**Screenshot:** `echod/cmd/reloaded/fbshot` reads the frame buffer and writes it the right way round as a
PNG (960×480). It is silent and works next to TECHO5 just as next to reloaded.

**panelcheck:** `echod/cmd/reloaded/panelcheck` only reads from openHAB (GET, never a command), follows the
event stream and prints only numbers and formatted values, no item names, addresses or coordinates:
`panelcheck -seconds 120` (tiles from the configuration), `-items A,B -power X,Y` (names of your own) or
`-auto` (picks up to 6 existing items and up to 2 power items itself). Both are built like reloaded (see
[Installation](installation.md#build-it-yourself)), with `./cmd/reloaded/fbshot` or
`./cmd/reloaded/panelcheck`.

## Measured on the device (December 2026)

- **Tapping a tile:** first frame after 70 to 140 ms, the frame with the state openHAB confirmed after 330
  to 450 ms (measured from writing the test gesture, including up to 250 ms until reloaded reads the file).
  Target: 1 s.
- **Drawing time** in operation (log line `display: draws`, every 10 minutes): idle, about 22 ms on
  average, the longest frame about 26 ms. Longer than 40 ms (line `display: slow draw`) are only the first
  frame after the start (about 87 ms with 4 × 3) and opening and closing the detail sheet (about 45 ms). In
  operation the processor mostly runs at 600 instead of 1300 MHz.
- **States:** openHAB delivered 284 items in 0.04 s; all tile states were there in under 0.1 s (target:
  under 2 s). The event stream brought about 0.5 to 6 events per minute to the tiles.
- **Processor:** idle, the whole service needs about 22 % of one core, about 60 % of that for the wake
  word, a good 10 % for the microphone and the panel under 3 % (so under 1 % of a core). At night with the
  dark clock and the wake word resting, about 11 %.
- **Camera open:** the panel does not draw underneath; the first frame afterwards shows the current values
  at once.
- **Memory:** the German hyphenation patterns are read once at start (190 ms on the device); afterwards the
  service uses about 64 MB of memory.
