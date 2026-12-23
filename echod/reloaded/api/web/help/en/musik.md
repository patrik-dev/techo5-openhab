# Music

The Show plays radio and, through Music Assistant, songs from your music library. Only one source plays
at a time: if you start a station or a song, the music before it ends.

## Music by voice

After “Alexa”, for example:

| You say | What happens |
|---|---|
| “Play SWR3” | The favourite with that name, otherwise a matching station from the internet |
| “Play Wonderwall by Oasis” | The song, through Music Assistant (only if it is set up) |
| “Pause” / “Resume” | Pauses the music or goes on with it |
| “Next song” | The next song for music from Music Assistant; for radio, the Show says that this is not possible |
| “Stop” | Music off |
| “Louder” / “Quieter” | One step louder or quieter |
| “Volume 3” | Volume 0 to 10 |
| “What’s playing?” | The station and, if the station sends it, the title |

- “**Go on**” means resume when the music is paused.
- When a **timer** rings, “Alexa, stop” only ends the ringing; a second “Alexa, stop” ends the
  music.
- If several stations match a vague request, the Show plays nothing and asks which one you mean.
- There is **one volume** for music, answers and device sounds; announcements have their own. Timers and the chime
  are always heard at step 3 at least. As soon as you say “Alexa”, the music goes down to step 1 until the end of the
  answer (setting “Music while listening”), it does not pause; then it goes on at its
  own volume. It is the same for announcements and ringing timers.

## Music Assistant

Music Assistant is the music centre in your home network: your music sources are set up
there. The Show is one of its speakers and plays over AirPlay whatever Music Assistant sends. That is how you
find and start songs by voice; pause, resume, next song and stop act on that music.

Under **Music Assistant** on the settings page, enter the address and the token and use
**Test connection** to see whether everything fits. Without an address and a token you only have the radio.

## AirPlay

Your iPhone or Mac can also send music to the Show over **AirPlay**. Anyone on the Wi-Fi may do that,
guests included, without a password. The name of the Show and the mode are set under **AirPlay**.
The volume on the iPhone and in Music Assistant sets the volume of the Show.

## Radio

Under **Music** you set up **radio favourites**: you simply search for the station by its name; the
address of the stream and the logo come from the free station directory Radio-Browser. The Show always
picks a favourite first. Upper and lower case, umlauts, spaces and a
leading “Radio” do not matter: “Radio SWR 3” finds the favourite “SWR3”. What you can set up and sort
is described under [Radio favourites](einstellungen.md#radio-favoriten).

Without a matching favourite the Show searches the free station directory on the internet. If a station drops out,
the Show reconnects up to three times; after that it says that the station cannot be reached.

## Radio view

The radio view is like a car radio: six large buttons with your favourites, on the left the card with the
station playing now, on the right the buttons, below them the stations heard last. Running timers count
down at the top next to the clock, as on the pages of the control panel.

- **Open:** on the first page of the control panel or on the music player, swipe from left to right
  (that is, to the right). To go back, swipe to the left; after 60 seconds without a touch
  the view closes by itself.
- **Tap** a button to play the station. The station playing now has stop or play as well as
  quieter and louder.
- **Hold** an empty button to save the station playing now in the first free place.
  If nothing plays, the message “Play a station first” appears; if the station already is a favourite,
  it is “Already a favourite”. The card of the station playing now also has a button for this, **Save as
  favourite**.
  Hold a button that is taken and you are asked: **Replace** with the station playing now, **Remove** or
  **Cancel**.
- **Heard last:** below the buttons are the last four stations that are not favourites. Tap to play
  one, hold to make it a favourite. The list survives a restart.
- **More than 6 favourites:** only the first 6 are on the buttons. You can still reach all the others
  by voice (“Alexa, play …”).
- **Logos:** the Show fetches the pictures of the stations from the internet itself (Radio-Browser). This only works
  with internet, only for small pictures (PNG, JPEG or GIF), and they arrive shortly after opening; a station
  without a logo has its initials instead. Pictures that were fetched are kept.

## When something does not work

| The Show says / the page tells you | What helps |
|---|---|
| “The station cannot be reached right now.” | The radio station does not answer; try again later or check the address of the favourite. |
| “Connected …”, but “the Show is not known there yet” | AirPlay on the Show must be on, and the AirPlay provider must be running in Music Assistant; then repeat the test. |
| “Music Assistant cannot be reached at this address.” | Check the address and port (usually 8095) and whether the computer with Music Assistant is running. |
| “The token is refused.” | Create a new token in Music Assistant and enter it here. |
