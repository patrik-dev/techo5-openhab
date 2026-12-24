# Settings

This page runs on the Echo Show itself. It needs no internet and loads nothing from other servers.
The **?** next to a section opens the matching explanation from here.
On a PC the bar on the left leads to the sections, on a phone the **Sections** menu at the top.

## Logging in

1. On the Show, tap the **gear** at the top of the sidebar.
2. Under “Web page” you find the address of this page and a QR code (for your phone).
3. Next to it is “Code 123 456 · 4 min left”. Enter this code here and press **Log in**.

A code is valid for **5 minutes** and **only once**. After five wrong attempts it expires; opening the gear
again gives you a new one. You stay logged in for **7 days**, even if the Show restarts.
**Log out** ends that at once.

If the touchscreen does not work, log in with the **API token** (“Log in with API token”).

## First setup

A new Show starts without any access: it runs, has the control panel and this page, but asks neither openHAB
nor Gemini. If you talk to it, the screen says “I’m not set up yet. Open the
settings page.” (it can only speak with Gemini). The top of this page then says “This Show is not set
up yet”.

1. Log in as described above (the code is on the Show under the gear).
2. Under **openHAB** enter the address and token, under **Gemini** the key.
3. **Save.** The Show restarts and connects.

If another device with reloaded is already running, there is a faster way: get a code there and enter it here under
**Shared settings**. The Show then takes over all the access data at once.

You can also do just one of them: without Gemini the control panel already switches openHAB, without openHAB the
voice already answers questions. An API token for openHAB (announcements, camera) is only needed later.

## Saving and restart

At the bottom there is always the bar with **Save**. It also tells you whether there are unsaved changes.

These take effect at once, without a restart:

- **Night** (all fields except “Doorbell chime during quiet hours”),
- **Brightness** and **Idle brightness**,
- the **Start volume** of the music,
- the **Radio favourites** (search, add, sort, remove),
- **TimeTree** (on/off, e-mail, password).

Everything else needs a **restart**. The page then says “Applying – the Show is restarting (about
15 s), music stops.” and reloads by itself as soon as the Show is back.

## Layout of the page

The sections are sorted by topic:

- **Control panel:** tiles, power readings, screen, cameras
- **Weather & calendar:** weather, TimeTree
- **Voice:** wake word and sensitivity, what voice may switch
- **Music:** radio favourites, Music Assistant, AirPlay
- **Sound & quiet:** volume, announcements, notifications, night
- **Connections:** openHAB, Gemini, several devices in the house, shared settings, API token
- **Device:** language, backup and restore, updates, diagnostics

## Keys and passwords

The page **never** displays stored keys, tokens and passwords; for a stored value it only says
“set ✓”. An **empty field** keeps the stored value. If you enter something, it replaces it.

## Tiles

Here you decide which devices are on the control panel.

- **Add:** enter part of the name in the search field (such as “kitchen”) and press
  **+ Tile** on a result. If the page cannot reach openHAB, enter the item name by hand.
- **Order:** drag the handle ☰ (on a PC) or tap ↑ and ↓ (on a phone). ✕ removes the tile.
- **Name:** left empty, the label from openHAB is used. If that is too long, enter a shorter
  name here; it takes up to two lines on the control panel and only applies there.
- **Kind:** with “automatic” the Show chooses by the openHAB type. Otherwise switch, dimmer, shutter, number,
  setpoint, contact, text or scene.
- **Icon:** “automatic” or one from the list.
- **Grid:** columns (3 to 5) and rows (2 or 3) per page; 4 × 3 suits most names well.

Up to 40 tiles are possible; what does not fit on one page goes on the next.

## Power readings

Up to three small readings on the left of the control panel, for example solar, consumption and grid. The item must
deliver a power in W or kW. You are free to choose the name and icon.

## Screen

- **Brightness:** for 30 seconds after a touch and for a banner, an answer or a camera.
- **Idle brightness:** how bright the screen stays after that.

## Cameras

- **Cameras:** name, address (host name or IP only), user, password, picture (main or sub stream)
  and how long it is displayed. If the address changes, you have to enter the password again.
- **Trigger item** (per camera, optional): a switch from openHAB, chosen by searching for its name or
  label, or none. When the item turns ON, the picture of this camera appears. When you
  save, the page checks whether the item exists and whether it is a switch; if openHAB cannot be reached at the
  moment, it is saved unchecked. Each item can only trigger one camera.

## Weather

Two ways, which you can also combine:

- **Latitude and longitude** of your place: the weather then comes from the internet every 15 minutes. Both fields
  belong together; a comma or a point are both fine.
- **Your own items** for the temperature, high and low, for example from a weather station in openHAB. They take
  precedence over the value from the internet.

## TimeTree (unofficial)

The Show can **only read** the shared calendar from TimeTree: it is displayed on the calendar page
(see [Calendar page](bedienung.md#kalender-seite)), and you can ask about appointments. **Unofficial**
means: the connection uses the web interface of TimeTree, is not made by TimeTree and may break at any time
if TimeTree changes something. The Show cannot add appointments yet.

- **Read calendars from TimeTree:** on or off. Off means: the Show does not sign in, and there is no calendar page
  and no search for appointments by voice.
- **E-mail** and **password** of the TimeTree account; only an account with e-mail and password works, no
  sign-in with Apple, Google or the like. The password is never displayed; “set ✓” means that one
  is stored, and an empty field keeps it. If the e-mail address changes, you have to enter the password again.
- Below the section you see how it is going: “connected, 2 calendars, last synced 13:10” or the reason
  why it does not work. The line is read when the page loads.

All calendars of the account are read with appointments, repetitions and birthdays, about a year back and
a year ahead; notes, places and participants are not. The Show syncs every 15 minutes, and fully once after
every start. The change takes effect without a restart.

When you ask by voice, only what matches the question goes to Google: title, date, time, end and whether it is a
birthday, 8 results at most.

**If it does not work**, the reason is given below the section and on the calendar page:

- “E-mail or password wrong – please check the settings.” The Show then no longer signs in
  until you change the e-mail or password. That way it does not lock your account by accident.
- “TimeTree reported too many sign-ins; next attempt at HH:MM.” Just wait; after an hour
  the Show tries again by itself.
- “Signing in to TimeTree did not work (TimeTree may be asking for a confirmation); please enter
  it again in the settings.” Check whether you can still sign in to TimeTree yourself, and enter the e-mail and
  password again. Until then the Show does not try any more.
- “TimeTree cannot be reached right now.” Usually the network; the Show tries again after 15 minutes, and
  with growing pauses of up to 2 hours if it keeps failing.
- “TimeTree answers differently than expected (the unofficial interface may have changed).” Then
  only a new update of the Show helps.

If there is an error, the appointments synced last stay visible, with “As of” and the time.

## Wake word

- **Wake word:** the word the Show listens for.
- **Sensitivity:** “Normal” usually fits. More sensitive also hears quiet calls but reacts by mistake more
  often; stricter only reacts to words spoken clearly.
- **Own value:** at the very end of the list is “Own value …”; a slider from 0.4 to
  0.99 then appears. Smaller numbers also hear quiet and distant calls but trigger by mistake more often; larger ones
  are stricter. “Normal” is 0.85. Change it in small steps and try it for a day.

- **Alexa – together with Amazon’s detection:** available on the Echo Dot if its old Fire OS is still there.
  Then two detections listen at the same time, the usual one and Amazon’s, and one of the two is enough. That
  way fewer quiet and distant calls are missed. In return, a similar name such as “Alexander” may trigger more often.
  The first time, the device copies Amazon’s detection from its own storage; this takes up to a
  minute. If that does not work, the usual one goes on listening alone. Below the list you see whether both are running.

## Voice permissions

Here you decide what voice may switch. Empty means: everything openHAB allows. If you select items,
your voice may only switch those. The control panel follows the same permissions (lock on the tile).

## Radio favourites

The Show plays these stations first when you say their name.
The first 6 are on the radio buttons of the Show. Changes take effect at once. More under [Radio](musik.md#radio) and [Radio view](musik.md#radio-ansicht).

- **Search:** enter at least 2 characters in the field “Search station” (for example “SWR3”). The results
  (8 at most) come from Radio-Browser; press **Add** on one of them. The page fills in the name, stream address and
  logo by itself.
- **Order:** tap ↑ and ↓ (always there) or, on a PC, drag the station by its handle (mouse only). The top 6 are on the
  buttons, the others can only be reached by voice. ✕ removes a station.
- **Enter by hand:** under “Enter your own station by hand” (folded) you enter the name and
  the address of the stream yourself, for stations Radio-Browser does not know.

## Music Assistant

Through Music Assistant the Show plays songs by voice. More under [Music Assistant](musik.md#music-assistant).

- **Address:** as you open Music Assistant in the browser, with http at the start and the port (usually 8095). Only
  addresses in your own network are allowed.
- **Token:** is never displayed. “set ✓” means that one is stored; an empty field keeps it. If the address
  changes, you have to enter the token again, because the stored one is not sent to another server.
- **Advanced, player ID:** only needed if Music Assistant lists the Show under a different name.
- **Test connection:** checks with what is in the form whether Music Assistant answers, the token fits
  and the Show is known there as a speaker. The test saves nothing.

A change needs a restart of the Show.

## Speaker groups

A group plays the same music on several speakers at once. You can also say the name of the
group: “Play SWR3 on the ground floor”.

- **New group:** enter a name, switch on at least two speakers, “Create”.
- **Change:** the name and speakers of a group. If music is playing there, it may stop for a moment.
- **Delete:** only removes the group, the speakers stay.
- **Greyed out:** this speaker cannot play in time with the selected ones.

The groups live in Music Assistant, not in the device. So changes take effect at once and for all devices, without
“Save”. For this, the address and token must be saved above, and the token must come from an
administrator.

## AirPlay

With AirPlay, an iPhone, a Mac and Music Assistant play music on the Show. More under [AirPlay](musik.md#airplay).

- **Turn on AirPlay:** anyone on the Wi-Fi may then play on the Show without a password, guests included.
- **Name:** the name of the Show on the iPhone and in Music Assistant (40 characters at most).
- **Mode:** “AirPlay 2” is recommended. “Classic AirPlay” can only be chosen if it is set up on the Show.
- Below you see whether AirPlay is running.

A change needs a restart of the Show.

## Volume

- **Start volume** (0 to 10): how loud the music starts.
- **Music while listening** (0 to 10, default 1): the music goes down to this volume as soon as you say
  “Alexa”, until the answer is finished, so that the Show understands you well; the same for announcements and ringing
  timers. If the music is already quieter, it stays that way. Then it goes on at its own volume,
  even if you changed that in the meantime. 0 mutes the music for that time. Answers,
  the chime and announcements do not get quieter.
- **Announcement volume** (0 to 10) for announcements from openHAB.

## Announcements

- **Banner time:** how long a banner stays, in seconds.
- **Fixed announcements:** the Show stores these sentences as sound in advance, so that they can be heard at once
  even without internet, such as “Someone is at the front door.”

## Notifications

This lets your home speak up: the washing machine is done, it will be cold tomorrow, a window is open. You decide
in openHAB what is reported. The device only needs an item of type **String**.

- **Text item:** when a rule writes a text to this item, the device lights up **orange** until someone listens to
  the notification or marks it as done. Then the device empties the item. If several devices use
  the same item, it disappears on all of them.
- **Read aloud at once:** this device speaks new texts right away. It stays orange all the same until someone
  confirms them. At night it does not speak by itself.
- If openHAB empties the item itself, the notification is gone as well. A new text replaces the old
  one. 500 characters at most are displayed.

How to listen to them is described under [Notifications](bedienung.md#benachrichtigungen).

## Night

- **Night mode** on or off, **from** and **to**.
- **Screen at night:** dark clock, dimmed control panel or off.
- **Night brightness:** how bright the dark clock or the dimmed control panel is.
- **Voice control at night:** if it is off, “Alexa” does not listen at night (so a false trigger wakes nobody).
- **Doorbell chime during quiet hours:** if someone rings at night, the chime sounds all the same. At night,
  announcements are always banners only.

How the Show behaves at night is described under [Night](bedienung.md#nacht).

## openHAB

The address as you open openHAB in the browser (with http or https at the start, usually with port 8080), and the
token. If the address leads to **another server**, you have to enter the token again. That way it never ends up on
a stranger’s server.

## Gemini

The API key for the language model. Without it the voice does not answer.

## Several devices

If several devices hear the wake word, only the one that hears you best answers. A ringing timer is always
ended on the device that rings.

- **Find other devices automatically:** devices in the same home network find each other by themselves; there is
  nothing to enter. Below you see which ones were found. If a device is off, the others answer without it.
- **Other devices by hand:** only for devices that are not found, for example in another network. Then enter the
  addresses on **both** sides.
- **Priority of this device:** if the wrong device answers too often, set the one you prefer a little higher or
  the other one lower.

## Shared settings

If you have several devices, you enter most things only once. Connected devices keep each other in step: what
you change on one, the others take over shortly after. A device that needs a restart for that restarts.

**Shared** are: openHAB, Gemini, Music Assistant and TimeTree with their access data, voice permissions, weather,
tiles and power readings, cameras, radio favourites, fixed announcements, the text item of the notifications and the
language.

**Each device keeps its own:** name, volumes, brightness, night, wake word and sensitivity, AirPlay, priority,
“Read aloud at once” and the API token.

This is how you connect two devices:

1. On the device that is already set up: **Code for another device**.
2. On the page of the other device, enter the code and press **Connect**. It takes over the shared
   settings; what was only entered there goes to the others.

The code is valid for 10 minutes and only once. The devices must be switched on and see each other under **Several
devices in the house**. The data goes directly from device to device and is encrypted; nothing goes to the internet.

- **Own tiles on this device:** tiles and power readings are then not shared.
- **Disconnect this device:** its settings stay as they are but are no longer kept in step.
- If someone changes the same thing on two devices while they cannot see each other, the state with the most
  changes applies afterwards.

## API token

openHAB uses it to log in to the Show (announcements, camera). **Create new API token** displays the
new token **exactly once**. Copy it and enter it in openHAB. After that the old one is no longer valid, other
logged-in browsers are logged out, and the Show restarts.

## Display and answer language

The language applies to the spoken answers, the display, this page and the help. **German** and
**English** are built in. Any other language is translated once by Gemini when you choose it for the first time; the
Gemini key must be entered for that. It takes a few minutes and happens in the background; until then the rest is
in English. If the free quota is not enough, it goes on by itself later.

The wake word and the names of your items do not change. Fixed announcements are spoken the way you
entered them. A change needs a restart.

## Backup and restore

- **Download backup** saves all settings of this device in a file. Keys, tokens and
  passwords are **not** in it.
- **Load backup** fills the form with the values from the file. Nothing is saved yet: look
  through them and press **Save**.

If the file comes from another device, the name, player ID and priority of this device stay as they are. The
stored keys and passwords stay where the address is the same; otherwise you enter them again.

## Updates

If the top of this page says “Version … is available”, there is a newer version of reloaded. Nothing is installed
by itself. **Update now** downloads it from GitHub, checks it and restarts the device as soon as nothing is speaking or
ringing. Music stops, your settings and timers are kept. If something does not fit, everything stays as it was.

The new version is watched for ten minutes. If it keeps crashing, the previous one comes back by itself, and it says here
that the update did not run reliably.

**Update all devices** appears when devices share their settings. They are updated one after the other, the device you are
on last. If one fails, the remaining ones keep their version.

**Check now** asks GitHub at once.

**Look for new versions** asks GitHub twice a day at most, and only when someone opens this
page. Nothing about the device is sent. Switched off, the device does not ask at all.

## Diagnostics

If something does not work and someone is to help you, **Create report** makes a text with versions, state
and the last 300 lines of the log. Keys, passwords, addresses, e-mail, names and items are replaced by
placeholders in it. The report does not leave the device by itself: you see it, can **copy** or
**download** it and decide who gets it. Take a quick look at it first.

## If something is wrong when saving

- **Red field:** the value is invalid, such as a latitude above 90. The explanation is below the field, and the
  section opens by itself. **Nothing** was saved.
- **“The settings have been changed in the meantime …”:** someone has saved something with the gear or in
  another window in the meantime. The page does not overwrite that. **Reload** fetches the current state;
  then enter your changes once more.
- **“Your login has expired”:** get a new code with the gear and log in. What you entered is
  kept; then **Save** once more.
- **“TECHO5 took over last time”:** what this means is described under
  [When TECHO5 takes over](betrieb.md#wenn-techo5-uebernimmt).
  **Read** hides the message; it also disappears when reloaded is installed again.

## Security

- The page runs without encryption in your home network. Anyone who can listen in there could read your
  login. Only use the page in your own network and log out afterwards.
- It can only be opened by the address or the name of the device; other websites cannot change anything
  through it.
- Someone who tries wrong codes on purpose can block logging in for a short time, but cannot break in.
  Wait a few minutes and try again.
