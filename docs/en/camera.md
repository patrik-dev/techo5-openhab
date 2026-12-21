**English** · [Deutsch](../de/kamera.md)

# Camera (door station)

When someone rings, the Show can show a door station's picture: first a snapshot after about half a
second, a good second later the live picture. openHAB triggers it, either through the HTTP API
(`POST /api/camera`, see [HTTP API](api.md#camera-doorbell-picture) and [openHAB rules](openhab-rules.md))
or through a trigger item without a rule. A tap on the picture closes it; otherwise it closes after the
time set. There is no sound.

## Which cameras

Tested is a **Dahua door station**. The Show expects the addresses Dahua devices offer:

- snapshot: `http://<address>/cgi-bin/snapshot.cgi?channel=1` with HTTP Digest login (MD5 or SHA-256),
  JPEG up to 2 MiB, answered within 3 s;
- live picture: `rtsp://<address>/cam/realmonitor?channel=1&subtype=0` (main stream, `main`) or
  `subtype=1` (sub stream, `sub`), H.264.

Other cameras that understand the same addresses (many Dahua cameras and their rebadged twins) should work
too; that is not tested. You can check on your computer: if the browser opens the snapshot address as a
picture after logging in, it fits.

## Setting it up

1. On the door station, create a user of its own for viewing only (recommended), and give the station a
   fixed address in your router.
2. On the Show's settings page under **Zugänge → Kameras** (access → cameras), choose "+ Kamera" and enter:
   - **Name**, such as `haustuer`; openHAB names it later in `POST /api/camera`;
   - **Adresse** (address): host name or IP only (`192.0.2.30` or `door.local`), without `http://`, user or
     password; snapshot and live picture use the standard ports (80 and 554);
   - **Benutzer** and **Passwort** (user and password) of the door station;
   - **Bild** (picture): Hauptstream (main, sharp) or Unterstream (sub, faster, needs less processor time);
   - **Anzeigedauer in Sekunden** (how many seconds it shows; default 60, at most 600);
   - optionally a **trigger item** (below).
3. **Speichern** (save). The Show restarts.
4. Test it, for example from your computer:

   ```sh
   curl -X POST http://show.local:8181/api/camera \
     -H "Authorization: Bearer <API-TOKEN>" -H "Content-Type: application/json" \
     -d '{"name":"haustuer","seconds":20}'
   ```

The page never shows the password again. If the camera's address changes, the password must be entered
again. Error messages in reloaded's log contain no credentials.

## Trigger item

Instead of a rule in openHAB, each camera can have a **Switch** item, such as the doorbell. When it changes
to `ON`, the Show shows this camera for its display time. The Show never switches the item back itself;
openHAB does that (for example with `expire`). Details:
[HTTP API](api.md#alternative-a-trigger-item-no-rule-in-openhab).

## How it runs on the device

- The snapshot is fetched and decoded in Go (the device's `techo5-ffmpeg` cannot open this JPEG answer).
- `techo5-ffmpeg` decodes the live picture as its own user `techo5-video`, with limited memory (640 MiB of
  address space) and lower priority, over TCP, without sound, rotated and scaled to the portrait screen
  (480×960).
- The camera picture comes before everything else, even a voice answer in progress; the panel does not
  draw underneath.
- TECHO5's firewall is not changed for the camera: the Show opens the connection to the door station
  itself.

## Measured on the device (December 2026)

Dahua door station, main stream 1280×720 and sub stream 352×288, both H.264 at 25 frames/s.

| | Main stream (`main`) | Sub stream (`sub`) |
|---|---|---|
| Snapshot | 1280×720 in 0.18 s | 1280×720 in 0.18 s (always full size) |
| First live frame | about 1.6 s | about 1.4 s |
| Frames/s | about 25–27 | about 25–27 |
| ffmpeg | about 2.2 to 2.7 of 4 cores | about 40 % of the whole processor |
| ffmpeg's memory | about 29 MB | about 16 MB |
| Closing | about 0.35 s | about 0.4 s |

In operation (doorbell from openHAB): snapshot on screen after 0.48 s, first live frame after 1.57 s, 26.6
frames/s. After closing, no ffmpeg process is left. The default is the main stream; if processor time runs
short (picture and voice at the same time), the sub stream is the choice.
