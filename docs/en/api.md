**English** · [Deutsch](../de/api.md)

# HTTP API

The device takes requests from openHAB (or `curl`) on **port 8181**. The API is active only when the device
configuration has a token (`api.token`); without a token it is off. Example rules for openHAB are in
[openHAB rules](openhab-rules.md).

## Authentication

Every request needs the header `Authorization: Bearer <TOKEN>`. The settings page creates the token
(**API-Token**, "API-Token neu erzeugen"); it has at least 32 characters and is kept on the Show only in
`config.json` (mode 0600). Without a token or with a wrong one, the device answers `401` with
`WWW-Authenticate: Bearer`.

Limits: body at most 8 KiB, at most 10 requests per second (above that `429`). Requests without a token or
with a wrong one have a limit of their own, also 10 per second: a flood of failed attempts does not slow
down openHAB's requests. Refused requests (`401`, `429`) appear only in the debug log.

## Announcement

`POST /api/announce`

```sh
curl -X POST http://show.local:8181/api/announce \
  -H "Authorization: Bearer <TOKEN>" -H "Content-Type: application/json" \
  -d '{"text":"Die Waschmaschine ist fertig.","volume":5,"banner":true,"doorbell":false}'
```

| Field | Meaning |
|---|---|
| `text` | required, at most 500 characters after trimming white space |
| `volume` | 0 to 10; 0 or left out = the volume from the configuration |
| `banner` | `true`: also show it as a banner |
| `doorbell` | `true`: its only effect: in quiet time the chime still sounds if `announce.ring_in_quiet` is on (otherwise only the banner). Otherwise the field changes nothing. |

Answer `202`: the announcement is queued. Unknown fields lead to `400`.

An announcement that is not spoken (quiet time, a voice turn takes too long, quota used up, no speech)
always shows its banner, even with `"banner":false`.

The spoken text may be up to 500 characters long; the banner shows at most about 5 lines (about 130
characters) and cuts longer text with "…".

## Camera (doorbell picture)

`POST /api/camera` shows the camera of that name from the configuration; `seconds` is optional (0 or left
out = the camera's `view_seconds`, at most 600).

```sh
curl -X POST http://show.local:8181/api/camera \
  -H "Authorization: Bearer <TOKEN>" -H "Content-Type: application/json" \
  -d '{"name":"haustuer","seconds":60}'
```

Answer `202`, at once (the picture builds up afterwards). Unknown name: `404`. Without a screen (the display
could not be opened): `503`. Only when this replaces *another* open camera can the answer take up to 2
seconds.

`POST /api/camera/close` closes the picture, answer `204`.

```sh
curl -X POST http://show.local:8181/api/camera/close -H "Authorization: Bearer <TOKEN>"
```

### Alternative: a trigger item (no rule in openHAB)

Instead of a rule that calls `POST /api/camera`, each camera can have an optional **trigger item**
(`cameras.<name>.trigger_item`, chosen on the settings page under **Kameras**). Only items of type
**Switch** are allowed. When the item changes to `ON` (from `OFF`, `NULL` or `UNDEF`), the Show shows this
camera for its `view_seconds`, just like `POST /api/camera` without `seconds`: same priority, same behaviour
at night and in quiet time; triggering again while the picture is shown only extends it.

- Only the change to `ON` triggers. If the item stays `ON`, the picture does not come again. The state at
  reloaded's start and after reconnecting to openHAB never triggers.
- The Show reads the item only through the event stream the panel keeps open anyway (no second
  connection). It **never** sends the item a command, so it does not set it back to `OFF` either; openHAB
  does that (e.g. an item with `expire`).
- On saving, the page checks whether openHAB knows the item and whether it is a Switch ("Das Item gibt es
  nicht": no such item, "Nur Schalter (Switch) sind erlaubt": switches only), and only for new or changed
  trigger items: an item that has meanwhile disappeared from openHAB does not block any other change. If
  openHAB cannot be reached at that moment, it is saved unchecked; reloaded checks it at start and logs a
  finding (only the camera's name).
- Several cameras each have their own trigger item. The page refuses two cameras with the same item
  ("Dieses Item löst schon die Kamera „…“ aus": this item already triggers camera "…"). `POST /api/camera`
  keeps working unchanged.

## Status

`GET /api/status`

```sh
curl http://show.local:8181/api/status -H "Authorization: Bearer <TOKEN>"
# {"version":"dev","uptime_s":1234,"speaking":false,"camera_open":false,
#  "music":{"playing":true,"source":"radio","station":"SWR3","title":"Titel","artist":"Künstler","volume":4,"error":""},
#  "airplay":{"enabled":true,"running":true,"mode":"airplay2","classic_available":false,"error":""},
#  "music_assistant":{"configured":true,"reachable":true,"player_found":true,"error":""},
#  "techo5":{"version":"v1.6.84","supported":true}}
```

`speaking` is `true` while a voice turn runs (from the wake word to the end of the answer and the follow-up
window) or an announcement is spoken. `camera_open` is `true` while the camera picture is open.

`music` shows the music player: `source` is `radio`, `airplay` or empty (nothing active); `playing` is
`false` when nothing plays or the music is paused (titles then stay); `station` exists only for radio;
`title`/`artist` are the ICY title for radio (empty with HLS), title and artist for AirPlay; `sender` (only
for AirPlay) is the name the sender gives itself, cleaned for display; `from_ma` is `true` when Music
Assistant is the sender (left out otherwise); `volume` is the volume 0 to 10 (music and answers, see
[Music](music.md)); `error` says as a German sentence without addresses why the music last ended by itself
(e.g. "Der Sender ist gerade nicht erreichbar."), and is empty after "Stopp", at a new start and while music
plays.

`airplay` shows the AirPlay receiver: `enabled` (on in the configuration), `running` (running now), `mode`
(`airplay2` or `classic`, the receiver running or last started), `classic_available` (the classic program
exists on this Show) and `error` (a German sentence without names and addresses, empty when all is well).
The block is left out where the service has no receiver.

`music_assistant` shows the link to Music Assistant: `configured` (address and token are in the
configuration), `reachable` (the last question was answered), `player_found` (MA knows the Show as a
speaker) and `error` (a German sentence about the last error, never address, token or text from MA). The
block is left out where the service has none. Address and token are never in the status.

`techo5` names the TECHO5 version on the Show (`version`, empty if it could not be read) and whether
reloaded was tested with it (`supported`). `openhab` is there only while no openHAB address is set, and
then has the value `"not_configured"`.

## Error codes

| Code | Cause |
|---|---|
| 400 | broken JSON, unknown field, empty or too long text, `volume` outside 0 to 10 |
| 401 | token missing or wrong |
| 404 | unknown camera or unknown path |
| 405 | wrong method |
| 413 | body larger than 8 KiB |
| 429 | more than 10 requests per second (counted separately with and without a valid token) |
| 500 | internal error (without details) |
| 503 | announcement queue full |

Error answers contain only a short text in the language set (German here), never credentials.

## Settings page

On the same port 8181 the device serves the settings page (`GET /`, switched off with
`web.enabled: false`). It has routes of its own under `/web/` and is used with a login code or the API
token, not with the `Authorization` header. The `/api` routes above stay unchanged. A guide for people is
in [Settings](settings.md); here only the overview for developers.

| Route | Purpose |
|---|---|
| `GET /help/bedienung.md`, `einstellungen.md`, `musik.md`, `betrieb.md` | help texts (Markdown, without login, like the page itself) |
| `POST /web/login` | log in with a code or the API token, sets the session cookie |
| `POST /web/logout` | log out |
| `GET /web/session` | checks the session, returns the token against cross-site requests (CSRF) |
| `GET /web/config`, `PUT /web/config` | read and save the configuration (secrets never in plain text) |
| `POST /web/api-token` | create a new API token (shown only once) |
| `GET /web/items`, `/web/models`, `/web/icons` | lists for the page (items, models, icons) |
| `GET /lang.js` | the page's texts in the language set |
| `GET /web/share`, `POST /web/share/code`, `/join`, `/leave` | shared settings: state, create a code, connect with `{"code":"…"}`, disconnect |
| `GET /web/update`, `/web/diagnose`, `/web/translation` | new version, diagnostic report, progress of the translation |
| `POST /web/update/look`, `/start`, `/all`, `GET /web/update/house` | look now, install with `{"version":"v1.2.3"}` (the latest only), all devices of the group, their state |
| `POST /web/restart` | ask for a restart of the service |
| `POST /web/fallback/clear` | clear the note "Zuletzt hat TECHO5 übernommen" ("Gelesen"): removes only the Show's fallback file (if it is missing, that counts as done); answer `{"cleared":true}`, `500` on an error, `503` without a link to the daemon. No body, no path from the request |
| `POST /web/ma/test` | test the connection to Music Assistant (see below) |
| `GET /web/ma/groups` | speakers and permanent groups of the saved Music Assistant: `{"speakers":[{"id","name","available","fits"}],"groups":[{"id","name","members","playing"}]}`; `404` if it is not set up |
| `POST /web/ma/group` | change a group: `{"action":"create"\|"change"\|"remove","id","name","members"}`; answer as `GET /web/ma/groups`. `400` for a bad name or fewer than two speakers, `409` if the group or speakers do not fit, `502` if Music Assistant refuses or does not answer |

**`POST /web/ma/test`** (session, Origin and CSRF header like every change, body at most 4 KiB, one test per
session every 2 s, otherwise `429`): body `{"url":"…","token":"…","player":"…"}`; every field may be empty
and then means the saved value. The saved token only goes to the same server; with a new address but no new
token the route answers `400` at the field `music_assistant.token`, with an invalid or public address `400`
at the field `music_assistant.url` (the value entered is never repeated). The answer is
`{"ok":bool,"sentence":"…","version":"…","player_found":bool}`: `sentence` is a fixed German sentence
("Verbunden mit Music Assistant …", "… nicht erreichbar.", "Der Token wird abgelehnt."), never address,
token or text from MA. The whole test has 6 s. It saves nothing.

Protection: the page refuses foreign origins (`Origin`) and foreign host names (`Host`, against DNS
rebinding); every change needs the CSRF header in addition. Wrong logins and failed attempts are limited
together (`429`). Error messages contain only short texts in the language set, never credentials.

`POST /share` is only for connected devices among themselves: request and answer are encrypted, everything else gets `403`.
