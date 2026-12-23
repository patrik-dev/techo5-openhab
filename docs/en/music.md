**English** · [Deutsch](../de/musik.md)

# Music

Music runs through one music player: only one source plays at a time (radio, Music Assistant or AirPlay);
when a new one starts, the previous one ends. The Show does not play Spotify itself but through Music
Assistant (setup: [Music Assistant](music-assistant.md)). The music commands act only on the device and
can be undone, so they need no permission in openHAB.

## Music by voice

After "Alexa", for example (examples in German; the Show understands other languages too):

| Said | Tool | What happens |
|---|---|---|
| "Spiel SWR3" (play SWR3) | `radio_play{name}` | the favourite of that name, otherwise a station search at Radio-Browser |
| "Spiel Yesterday von den Beatles" / "Spiel die Beatles" (also "auf Spotify") | `song_play{track, artist}` | Music Assistant (MA) searches and plays it on the Show, see below |
| "Pause" / "Fortsetzen" (resume) | `music_pause` / `music_resume` | pause or resume the music; if nothing plays, the Show only says there is nothing to pause |
| "Nächstes Lied" (next song) | `music_next` | with radio the Show says that this is not possible; with a phone as the sender "Nächstes Lied geht hier nur am Handy." (next song only works on the phone here) |
| "Stopp" | `music_stop` | music off, without a spoken answer |
| "Lauter" / "Leiser" (louder / quieter) | `volume_set{delta: +1/-1}` | one step; never to 10 without a stated value |
| "Lautstärke 3" (volume 3) | `volume_set{level: 3}` | volume 0 to 10 |
| "Was läuft gerade?" (what is playing?) | `music_now` | station and title (radio) or title and artist |

"Weiter" (go on) means resume when the music is paused.

Every answer says what actually happened: "spielt jetzt: …" (now playing), or on an error what keeps
playing or "nichts wird abgespielt" (nothing is playing). A station only counts as playing once its first
sound has arrived: the Show waits for it at most 1.5 s; if the station fails before that, the error
sentence comes; if it takes longer, the answer is "startet: …" (starting).

**"Stopp" and timers:** while a timer rings, "Alexa, stopp" only ends the ringing and the music keeps
playing; a second "Alexa, stopp" stops the music. An open follow-up window (answer without the wake word)
is closed as soon as a timer starts ringing, so that a "Stopp" in it does not hit the music instead of the
timer.

**Ambiguous:** if several stations match (no favourite, no station of exactly that name), the Show plays
nothing. Up to three candidates go back to the language model, and it asks which one was meant.

**Volume:** one volume for music, answers and device sounds; announcements have their own. Volume 0 mutes
only music and answers: timer ringing and the wake word chime always play at step 3 at least. During a
voice turn (from the wake word until the answer and the follow-up window are over), an announcement or a
ringing timer, the music is set to a fixed volume, not paused: `music.duck_volume`, default 1 (0 to 10,
0 = muted; "Musik beim Zuhören" in the settings page). Music already quieter stays as it is. Answers, the
chime and announcements keep their own volume. Changing the volume meanwhile changes the music's own: it
stays down until the turn ends and then comes back at the new volume.

## Spotify through Music Assistant

Music Assistant (MA) on a server in your home network fetches the music from Spotify (or from your library)
and sends it to the Show over AirPlay. Setup: [Music Assistant](music-assistant.md).

- **Searching:** "Spiel <song> von <artist>" searches in MA. With title and artist, the first hit by that
  artist counts (case and accents do not matter); if there is none, the Show names up to three hits and
  asks instead of guessing. Only an artist: MA plays them and picks the songs itself.
- **Search first, then switch:** the radio keeps playing until MA's sound really arrives. If MA finds
  nothing or cannot be reached, the radio simply keeps playing. The Show says "Spielt jetzt: …" if the
  sound arrives within a few seconds, otherwise "startet: …".
- **Who is the sender:** when MA reports that its Show player is playing or paused, pause, resume, next
  and stop go to MA; the Show waits up to 1 s for the confirmation ("Pause angefordert.", pause requested,
  if it is still missing). If another sender plays instead (for example an iPhone), pause and resume act
  only locally (the sound is muted, the sender keeps sending), "next" does not work, and stop discards this
  sender's sound until its connection ends.
- **Stop with MA:** MA is stopped, and the Show discards the remaining sound only briefly (until MA reports
  "stopped", at most 5 s). So a later start from the MA app is not silent, even if MA keeps the AirPlay
  connection open.
- **Radio while MA plays:** the radio takes over, MA is paused in the background.

Sentences when something is missing:

| Cause | Sentence |
|---|---|
| address or token missing | "Music Assistant ist noch nicht eingerichtet." (not set up yet) |
| MA does not answer | "Music Assistant ist gerade nicht erreichbar." (not reachable) |
| token refused | "Music Assistant lehnt den Zugang ab – trag den Token auf der Webseite neu ein." (access refused, enter the token again on the page) |
| Show not a speaker in MA | "Music Assistant findet den Show nicht als Lautsprecher." (MA does not find the Show as a speaker) |
| AirPlay off on the Show | "AirPlay ist auf dem Show ausgeschaltet." (AirPlay is off) |
| nothing found | "Dazu habe ich nichts gefunden." (I found nothing) |
| MA reports an error | "Music Assistant hat einen Fehler gemeldet." (MA reported an error) |
| other sender, "next" | "Nächstes Lied geht hier nur am Handy." (next song only on the phone) |

## On another device or a group

Add the speaker's name as it is called in Music Assistant ("Dot" is enough for "Echo Dot"):

- „Spiel Hello von Adele **auf dem Dot**“ (on the Dot), „Spiel SWR3 **überall**“ (everywhere, if a group is
  called "Überall"), „Stopp **auf dem Dot**“. Without a name the device that answered plays.
- If MA does not know the name, the answer lists the speakers there are.
- Radio stations are played there by MA, not by the device itself. A group takes about 5 s to the first sound.
- **In a group** pause, next and stop apply to all its devices. If you start something else on one of them, the
  others play on.
- The volume is always that of the device you talk to.

To create a group see [Music Assistant](music-assistant.md#4-airplay-player).

## AirPlay from a phone

iPhone, Mac and any other AirPlay device on the Wi-Fi see the Show under its AirPlay name (settings, card
"AirPlay") and can play music on it, **without a password, guests on the Wi-Fi too**. Music plays at night
like the radio. The Show takes only one source at a time: when the phone starts, the radio ends; when the
radio starts, AirPlay playback ends.

AirPlay 2 runs with shairport-sync and nqptp as a user of their own (not as root). For it, reloaded opens a
door in TECHO5's firewall, only while AirPlay 2 runs; with AirPlay off, in classic mode and when handing
back to TECHO5 it is closed. After a crash, the next start closes it first.

**Volume:** there is still one volume (0 to 10). The slider on the phone or in MA sets it (−30 to 0 dB
spread evenly over 0 to 10). The Show does not take the first value of a new connection, because that is
only the sender's old setting (everything in the first second, and after that the same value once more, is
ignored). If you change the volume on the Show (buttons, voice, player), the sender's slider stays where it
is; AirPlay cannot move it.

**Player source:** the top of the player says "Music Assistant" when MA is sending, otherwise "AirPlay ·
<sender's name>". Title, artist and cover come from the AirPlay data stream (cover JPEG or PNG only, up to
1 MiB, never loaded from the internet). If title and artist are missing while MA plays, the Show takes them
from MA's queue (without a cover).

## Favourites

On the settings page under **Musik** (in the configuration `radio.favorites`). The page searches Radio-Browser
from 2 characters; a hit is taken over with **Hinzufügen** (add) and brings name, stream address and logo
along. The order matches the buttons of the radio view (below): the first 6 favourites are on the buttons,
all of them can be reached by voice. To sort, tap ↑ and ↓ (always there) or drag the handle with a mouse. If a
station is not known to Radio-Browser, enter it under "Eigenen Sender von Hand eintragen" (enter your own
station by hand; folded away) with name and address. In the file an entry looks like this (`logo` is
optional):

```json
"radio": {
  "favorites": [
    {"name": "SWR3", "url": "https://example.invalid/swr3.mp3", "logo": "https://example.invalid/swr3.png"}
  ]
}
```

A favourite whose name matches (ignoring case, umlaut spelling, spaces, punctuation and a leading "Radio")
is always taken, without asking Radio-Browser. The address must be http or https and point to the internet
(not into your home network). Details on search and playback: [Radio](radio.md).

## Radio view

A view of its own, like a car radio: on the left the card with the station playing (logo, name, title,
stop/play, quieter/louder and "Als Favorit speichern" (save as favourite) if it is not one yet), on the
right 6 buttons with the favourites and below them "Zuletzt gehört" (heard last). Running timers count down
at the top beside the clock, as on the panel's pages.

- **Opening and closing:** swipe from left to right (a swipe to the right) on page 1 of the panel or on the
  player. A swipe to the left closes it; after 60 s without a touch it closes by itself.
- **Tap** a button to play the station.
- **Hold** an empty button to save the station playing in the first free place (a note on the screen:
  "Erst einen Sender spielen", play a station first, if nothing is playing; "Schon Favorit", already a
  favourite, if it is one). Holding a used button opens a sheet with **Durch … ersetzen** (replace by the
  station playing; only if another station is playing), **Entfernen** (remove) and **Abbrechen** (cancel).
  The sheet only acts if the favourites have not changed meanwhile ("Die Favoriten wurden inzwischen
  geändert", then nothing is saved).
- **Zuletzt gehört:** the last 4 different stations that were not a favourite when they started, newest
  first (two columns). A tap plays, a hold makes the station a favourite (added at the end). The list is
  kept in `radio-recent.json` and survives a restart.
- **More than 6 favourites:** the buttons show only the first 6; by voice all of them can be reached.
- **Logos:** the Show fetches them itself from the address in the `logo` field (Radio-Browser), from the
  internet only, only PNG, JPEG or GIF, at most 256 KB and 5 s per picture; it scales them to 160 × 160
  pixels and keeps them in the `logos/` folder (details: [Radio](radio.md#logos-and-recently-heard)).
  Without internet or without a logo the station's initials stand in its place.

## Error sentences

| Cause | Sentence |
|---|---|
| station not reachable or fails at start | "Der Sender ist gerade nicht erreichbar." (station not reachable) |
| Radio-Browser not reachable | "Die Sendersuche ist gerade nicht erreichbar." (station search not reachable) |
| station replaced while starting (e.g. by AirPlay) | "Inzwischen wurde die Wiedergabe geändert." (playback changed meanwhile) |
| voice turn timed out (e.g. during the station search) | "Die Zeit ist abgelaufen." (time is up) |

A command whose effect the source has not reported yet is answered with what was requested ("Pause
angefordert.", "Fortsetzen angefordert.", "Nächster Titel angefordert."); the same sentence appears in the
player's status line.

## Player on the screen

As soon as music plays (also paused), the Show shows the player over the panel:

- on the left the cover (from the AirPlay data stream; without one, the source's symbol on glass),
- on the right the source ("Radio · SWR3"), the title (at most two lines), the artist and a yellow status
  line that says for 4 s what was requested or what did not work (the same sentences as by voice),
- below them stop, play/pause and next track (pale for radio, where a tap does nothing),
- at the very bottom the volume: "−", ten steps to tap (tap step 7 = volume 7), the number and "+".

Title, artist and station are cleaned before drawing (no control or direction characters, no line breaks);
whatever does not fit ends with "…".

A swipe from left to right also opens the [radio view](#radio-view).

The arrow at the top left puts the player away: the panel comes back, the music keeps playing and shows as
a pill on the left of the panel. A tap on the pill brings the player back. It stays put away until another
source or station starts (a new title does not count) or the music ends. When the music ends (stop), the
player disappears. An announcement, a voice answer and the camera lie above the player.

## Status

`GET /api/status` (see [HTTP API](api.md#status)) shows under `music` what is playing: `playing`, `source`
(`radio`, `airplay` or empty), `station`, `title`, `artist`, `sender` (the AirPlay sender's name), `from_ma`
(MA is sending), `volume` and `error` (why the music last ended by itself, as a German sentence). The blocks
`airplay` and `music_assistant` come on top.

## Measured on the device (December 2026)

With Music Assistant as the sender:

- The Show appears in MA as an AirPlay player; the status shows `airplay.running=true`, `mode=airplay2`.
- From the command to MA to the first sound: 1.15 to 1.19 s.
- "Stop" in MA ends the connection; the player disappears at once.
- MA's slider sets the Show's volume; a new connection does not change it.
- During an announcement the music is lowered and raised again afterwards.
- If shairport-sync crashes, reloaded restarts it after about 2 s; MA then does not resume by itself.
- Voice commands (what is playing, pause, resume, next, stop) go to MA; "Spiel SWR3" while MA plays starts
  the radio and pauses MA; an unknown song leaves the radio playing; a wrong token is reported on the page
  and in the status, nothing hangs.
- The search for songs and artists needs Spotify as a **music provider** in MA; the "Spotify Connect"
  plugin alone finds nothing (see [Music Assistant](music-assistant.md#3-spotify-with-soloist)).
- AirPlay as a whole needs no more processor time than radio (interpolation is fixed to `basic`, because
  `soxr` alone needed almost a whole core).
