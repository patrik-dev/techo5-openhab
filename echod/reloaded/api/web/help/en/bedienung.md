# Everyday use

This is how you use the Echo Show every day: by voice, on the screen and with the gear.

## Talking

1. Say “Alexa”. A chime and “Listening …” tell you that the Show can hear you.
2. Say what you want, for example “Turn on the hall light”, “Set a timer for ten minutes”,
   “Play SWR3”, “What will the weather be like tomorrow?” (today and up to six days ahead, for the place set under **Weather**).
3. If the answer ends with a question, just reply; there is no need to say “Alexa” again.
4. When a timer rings, say “Alexa, stop” or tap “Stop”.

What your voice may switch is decided in openHAB (and on this page in the section **What voice may switch**).
The commands for music are listed under [Music](musik.md#musik-per-sprache). With TimeTree, the Show
also answers questions about your appointments, such as “What’s on tomorrow?” or “When is the dentist?”.

## The control panel

On the left is the **sidebar**: time and date, below them any running timers, the music pill (when the player
is put away), the weather and up to three **power readings** (watts, in kW from 1000 W). At the top of the
sidebar is the **gear**.

On the right are the **tiles**, 4 × 3 per page (depending on the settings also 3, 4 or 5 columns and 2 or 3
rows). Dots at the bottom centre tell you where you are: the first one stands for the radio view, the others
for the pages of tiles, and the white one is the page you are looking at. A tile that is on is bright,
one that is off is frosted glass.

**Names on the tiles:** A long name takes **two lines**. It is broken at a space or after a hyphen.
Whatever still does not fit ends with “…”. You can enter a **shorter name** on this page in the tile’s
**Name** field; it only applies to the control panel, openHAB stays as it is.
See [Tiles](einstellungen.md#kacheln).

## Using the tiles

- **Tap:** switches turn on or off, a scene is triggered. Until openHAB reports the new state,
  the tile says “…”. If there is no answer after 3 seconds, “No response from openHAB” appears.
- **Dimmer:** a tap opens the detail sheet. There, **Off** switches it off and **On** brings back the brightness
  the dimmer had last.
- **Shutter:** at the bottom of the tile are three fields ▲ ■ ▼ (up, stop, down). A tap on the rest
  of the tile opens the detail sheet.
- **Hold** (about half a second) opens the **detail sheet**: dimmers with Off, On, −10, +10 and fixed steps,
  shutters with directions and steps, setpoints (such as the heating) in steps of 0.5 °C. The sheet
  closes with the cross, with a tap beside it or after 20 seconds without a touch.
- **Swipe** left or right to change pages. After a minute without a touch, page 1 comes
  back. On page 1, a swipe to the right opens the radio view (see [Radio view](musik.md#radio-ansicht)).
  If TimeTree is set up, the calendar page comes after the last page of tiles (see below).
- Numbers, contacts and texts are for reading only.
- Short messages such as “Not allowed” or “openHAB not reachable” appear at the bottom above the tiles.
  If openHAB is gone for longer, “openHAB disconnected” takes the place of the power readings.

### The lock on a tile

A **lock** means: voice control may not switch this device, so the control panel does not switch it either.
This is decided by the permission in openHAB (and, if set, by the selection under
**What voice may switch**). Changes in openHAB take effect within 10 minutes.

## Calendar page

If **TimeTree** is set up (see [TimeTree (unofficial)](einstellungen.md#timetree-inoffiziell)), the
calendar page is the very last one: on the last page of tiles, swipe left; one more dot at the bottom stands for it.
On the left, in large type, is the next appointment that has not started yet, under **Up next**, with day and time
and below that how soon it is, such as “in 3 h” or “tomorrow”. On the right is the list: first the appointments
going on now (“until 18:00”), then those that follow, each with its time, the colour dot of its calendar (a cake for
a birthday) and its title. If the calendar cannot be reached, “As of 13:10” is shown at the bottom with the
reason, and the appointments synced last stay visible.

On this page only the swipe to the right counts: it leads back to the last page of tiles. After a minute
without a touch, page 1 comes back. The Show cannot add appointments yet; it only reads.

## Music player

When music plays, the player appears: station, or title and artist, below that stop,
play/pause and next track (not for radio), and at the very bottom the volume in ten steps to tap.
The arrow at the top left puts the player away: the music goes on and becomes a small pill on the left of the
control panel. A tap on the pill brings the player back.

## The gear

A tap on the **gear** at the top of the sidebar opens the settings sheet:

- **Brightness** and **volume** (one strip of segments each),
- **night mode** on or off,
- the **address of this page** with a QR code and the **login code** (“Code 123 456 · 4 min left”).

Without a touch the sheet closes after 30 seconds. Every time you open it, it shows a new code; how to
log in is described under [Logging in](einstellungen.md#anmelden).

## Notifications

When your home has something to tell you, the text is shown as an **orange pill** on the left of the control panel,
and during the day it also appears in large type for a moment. There are two buttons:

- **Read aloud:** the device speaks the text, then the notification is gone.
- **Done:** it is gone without being read.

The cross only closes the picture; the pill stays, and a tap on it opens the picture again. You can also use your
voice: “Alexa, are there any notifications?” or “Alexa, delete the notification”. Once someone confirms it on
one device, it is gone on all of them. What is reported is up to you, in openHAB; see
[Notifications](einstellungen.md#benachrichtigungen).

## Night

At night (23:00 to 07:00 by default, set under **Night**):

- The screen has a **dark clock** (or, depending on the settings, the dimmed control panel or nothing).
- The **first tap only wakes** the screen and switches nothing. Only the next tap does something. After 30 seconds
  without a touch the dark clock comes back.
- “**Alexa**” only listens at night if “Voice control at night” is on.
- **Announcements** only appear as a banner at night, without speech. The **doorbell chime** sounds according to
  the setting “Doorbell chime during quiet hours”.
- **Timers** ring all the same, at a minimum volume. A tap on “Stop” ends them at night, too.

## Brightness during the day

After every touch the screen is bright for 30 seconds, then it goes to the idle brightness. It is also fully bright
for banners, spoken answers and the camera picture. You set both under **Screen** or with the
gear.

## Doorbell and camera

When openHAB sends an announcement, such as “Someone is at the front door”, the Show speaks it (at night it is
only a banner). If a camera is set up, the picture of the door camera appears with it, for as long as set for
that camera under **Cameras**.

A camera can also have a **trigger item**, a switch from openHAB, for example the
doorbell or a motion detector. When the item turns ON, the picture of this camera appears. You do not need a rule
in openHAB for that. If the item stays on, the picture does not come again; only after OFF and ON again.
The Show never switches the item back by itself.
