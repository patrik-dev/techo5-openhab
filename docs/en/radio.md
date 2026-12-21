**English** · [Deutsch](../de/radio.md)

# Internet radio

For using it (voice commands, favourites, player) see [Music](music.md). This page describes the technology
behind it: how stations are found, played and kept away from addresses in your own network.

Package `echod/reloaded/radio`: station search, fetching the stream in Go (with ICY titles), decoding with
`techo5-ffmpeg` as `techo5-video`, limited reconnecting. It is a `music.Source` (kind `"radio"`).

## Station search (`radio.Find`)

1. **Favourites** from `radio.favorites` in the configuration. They are compared ignoring case, with
   umlauts written out (ä→ae, ö→oe, ü→ue, ß→ss, also decomposed umlauts), letters and digits only, and
   without a leading "Radio" ("Radio SWR 3" = "SWR3"). If a favourite matches, only the matching favourites
   come back; Radio-Browser is not asked then.
2. Otherwise **Radio-Browser**, with a small client of its own in `radio` (`GET /json/stations/search` on
   the mirrors de1, de2, fi1, nl1, one after the other, 12 s deadline; the same parameters as
   `radiobrowser.Search`): up to 8 hits, most votes first, only those marked as working. Hits with the
   codec OGG or FLAC are dropped (ffmpeg on the device has no Vorbis and no FLAC decoder), and so are hits
   with addresses outside the internet (`radiobrowser.Public`) and with an address already seen. `hls=1` or
   `.m3u8` marks an HLS station.
3. No hit is an empty list, not an error.

User agent towards Radio-Browser and the stations: `techo-reloaded/<version>` (`radio.UserAgent`, set by
`main`). `radiobrowser.Search` is not used (it calls itself "TECHO5/…" for good); `radio` changes nothing
in `http.DefaultTransport`.

## Logos and recently heard

The radio view (using it: [Music](music.md#radio-view)) comes with two things the Show keeps, both under
`/data/misc/techo-reloaded/`:

- **`radio-recent.json`** (`radio.Recent`): the station started last (a favourite too) and the last 4
  different stations that were not a favourite when they started, newest first; per entry `name`, `url` and
  optionally `logo`. A station is known by its stream address. A missing or broken file is an empty store;
  entries that are not an address on the internet are dropped when reading, names are cut to 100 characters.
- **`logos/`** (`radio.Logos`): the logos, scaled to 160 × 160 pixels, as PNG, named by a hash of the logo
  address, at most 200, the least recently used dropped first. The address is the field `logo` of the
  favourite (`radio.favorites[].logo`: empty or http/https with a host, without credentials, up to 2048
  bytes) and in the entry of the station heard last. When a favourite is added through the page's search,
  the page fills it in from Radio-Browser.

A logo address is as little to be trusted as a stream address. It is fetched from the internet only (the same
address check as below), with at most 2 fetches at a time, at most 5 s per fetch and at most 256 KB; only
PNG, JPEG and GIF (first frame); the picture size is checked before decoding (at most 1024 pixels a side),
and one picture is decoded at a time. A failed fetch leaves a `.miss` file and is not tried again for 24
hours. Nothing waits for a logo while drawing: the radio view shows it as soon as it is there (the station's
initials until then), the web page waits for the PNG. Without the folder there are no logos, and everything
else works.

## Playback (`radio.NewSource`)

- **Non-HLS** (MP3, AAC, …): Go fetches the stream itself with `Icy-MetaData: 1`, removes the metadata
  blocks (`icy-metaint`) and writes the audio bytes to ffmpeg's stdin. `StreamTitle='A - B'` becomes artist
  A, title B; without " - " only a title. Titles that are not UTF-8 are read as Latin-1. SHOUTcast answers
  "ICY 200 OK" are read as HTTP/1.0.
- **Playlists** (`.pls`, `.m3u`, `audio/x-scpls`, `audio/x-mpegurl` …): the first http(s) entry is taken
  (up to 3 levels), with the same address check.
- **HLS** (`.m3u8`, `hls=1` or a playlist with `#EXT-X-`) is fetched by Go too: master playlist → the audio
  variant with the lowest bandwidth from 64 kbit/s (if there is no audio-only variant, among all; if none
  meets the limit, the first) → media playlist → segments, all through the checked client. Live: start 3
  segments before the end, reload after `#EXT-X-TARGETDURATION` (half as long if nothing new came), every
  segment (media sequence number) exactly once, no buffer except the segment being copied (ffmpeg sets the
  pace). Missing segments (4xx) are skipped (up to 3 in a row); a reload with 4xx leads to a reconnect. The
  segment bytes (MPEG-TS or ADTS/AAC, recognised by ffmpeg) go to ffmpeg's stdin; no titles. fMP4
  (`#EXT-X-MAP`) and encrypted streams (`#EXT-X-KEY` with METHOD ≠ NONE) are `ErrUnreachable` at once; so
  is a playlist that contains any address outside the internet — nothing is fetched from it then.
- An answer that is not audio (`text/html`, JSON, XML, image) is `ErrUnreachable` at once, without a retry;
  so are 4xx answers (except 408/429) and refused addresses.
- ffmpeg call: `techo5-ffmpeg -hide_banner -nostats -loglevel error -protocol_whitelist pipe -i pipe:0
  -vn -ac 2 -ar 48000 -f s16le pipe:1` — ffmpeg never gets an address and may only open its pipes —,
  started through `/bin/sh -c 'ulimit -v 262144; exec nice -n 5 "$0" "$@"'` as `techo5-video` (group inet),
  its own process group, `Pdeathsig` SIGKILL, empty environment.
- A reading goroutine hands the PCM to the sink in 20 ms blocks (1920 frames, 48 kHz stereo s16).
- **Stopping:** SIGTERM to the process group, SIGKILL after 2 s, then `Wait`. From the stop on, ffmpeg's
  output is only drained (no longer handed to the sink), so that an ffmpeg waiting on a full pipe sees its
  SIGTERM. After the context is cancelled, `Run` returns only once ffmpeg has ended and been reaped and all
  goroutines are done.
- **Reconnecting:** if the stream breaks off (end, network error, 5xx, 15 s without PCM), it reconnects
  after 1 s, 2 s and 4 s; the next break ends the station with `ErrUnreachable`. A stream that ran for at
  least a minute resets the count.
- If the sink refuses audio without `Run`'s context having ended (e.g. broken output), `Run` ends at once
  with `errOutput` ("radio: sound output failed"), without reconnecting.
- **Pause** ends connection and ffmpeg and empties the sink, the station stays; **Resume** connects again
  (does not count as a break). **Next** returns `music.ErrUnsupported`.
- Error texts and log lines contain no addresses and no host names: network errors become fixed sentences
  ("name not resolved", "connection failed", "timed out", "request failed", "address not on the
  internet"), otherwise URLs are replaced by `[url]`; ffmpeg's last stderr line (also when pieced together
  from several writes) is redacted first and then cut at a character boundary. Titles and station names
  lose control characters; line breaks become spaces.

## Address check (LAN protection)

Station addresses cannot be trusted (anyone can add Radio-Browser entries), and the fetching in Go runs as
root. Refused are addresses into the LAN, to the device itself, link-local, CGNAT (100.64/10) and the
other ranges of `radiobrowser.PublicAddr`:

- the address itself (`radiobrowser.Public`: http/https only, no credentials, no localhost/.local, no
  private addresses),
- every HTTP redirect (its own `CheckRedirect`, at most 5),
- every IP actually dialled after name resolution (`Dialer.Control`), so also names that point into the
  LAN,
- every address in an HLS playlist (variants, segments) before anything is fetched from it; segments and
  reloads then again through `CheckRedirect` and `Dialer.Control`.
- ffmpeg fetches nothing itself (`-protocol_whitelist pipe`); `radiobrowser.Resolves` is therefore no
  longer needed.

No proxy from the environment. This applies to logos and favourites too: a station in your own network cannot be
played.

## Measurement on the device (`radiocheck`)

Measured on 2026-12-19 with `echod/cmd/reloaded/radiocheck` on the device; stock TECHO5 kept running,
nothing went to the speaker. `radiocheck` finds the station like `radio.Find` (Radio-Browser, no favourites
configured), plays it for 20 s through `radio.NewSource` into a sink that only counts and takes the PCM at
real-time pace (up to 2 s ahead, like a speaker), and measures gaps in which the buffer would have run
empty. CPU per ffmpeg process from `/proc/<pid>/stat` (utime+stime), given in percent of **one** core, so
that it does not depend on core hotplug.

| Station (hit) | Codec / path | first PCM after | bytes/s (2nd half) | gaps | ffmpeg CPU | titles |
|---|---|---|---|---|---|---|
| SWR3 | MP3, Go + stdin | 0.33 to 0.72 s | 192 000 | 0 | 3.6 to 3.8 % | yes |
| SWR3 | AAC, HLS (first measurement: ffmpeg fetched itself) | 2.1 to 7.1 s | 192 000 | 0 | 10.5 to 12.1 % | no (HLS) |
| Deutschlandfunk, AAC 192k | AAC, Go + stdin | 0.25 to 0.32 s | 192 384 | 0 | 4.3 to 4.8 % | yes |
| Deutschlandfunk, MP3 128k | MP3, Go + stdin | 0.30 s | about 192 700 | – | 3.5 % | yes |
| RADIO BOB! (Metal) | MP3, Go + stdin | 0.23 to 0.38 s | 192 000 | 0 | 5.7 to 5.9 % | yes |
| MANGORADIO (40 s) | MP3, Go + stdin | 0.52 s | 192 000 | 0 | 5.9 % | yes |

- The target of 192 000 bytes/s (48 kHz × 2 channels × 2 bytes) was reached; over the whole time a little
  more, because the stations send a supply when connecting, which the sink takes as its 2 s lead.
- ffmpeg ran with uid/gid 89 (`techo5-video`), group 3003 (inet), nice 5, address space limit 268 435 456
  bytes (256 MiB); peak memory about 12 MB.
- During all runs only cores 0-1 were online (once briefly 0-2): radio wakes no further cores.
- After every run: no ffmpeg left, no zombies. `Run` returned 0.03 to 0.4 s after the end (SIGTERM was
  enough; a first version without draining the output needed up to 1 s, see "Stopping" above).
- HLS takes much longer to the first sound (playlist, then several segments) and more CPU (ffmpeg's own
  HTTPS fetching). Where a station offers both, the direct AAC/MP3 stream is preferable.
- Read without real-time pace (first try), HLS and some stations seem to deliver too few bytes/s in the
  second half: they send a large supply at the start and real time afterwards. With the real-time sink
  there was no gap.
- Radio-Browser answered in 0.07 to 0.7 s; once a search ran into the 15 s deadline (normal again
  afterwards).

### Measured again: HLS in Go (2026-12-19)

Same setup, HLS now fetched in Go and passed to ffmpeg over stdin (only `pipe` allowed):

| Station (hit) | Path | first PCM after | bytes/s (2nd half) | gaps | ffmpeg CPU |
|---|---|---|---|---|---|
| SWR3 HLS (audio master, AAC, 2 variants) | Go HLS → stdin | 0.82 to 0.94 s | 192 000 | 0 | 4.2 % |
| SWR3 Visual Radio (video variants only, 270p TS chosen, sound from it) | Go HLS → stdin | 3.3 s | 178 176 | 1 (0.16 s) | 3.7 % |
| SWR3 MP3 (cross-check) | Go + stdin | 0.37 s | 192 000 | 0 | 3.9 % |
| Deutschlandfunk AAC 192k (cross-check) | Go + stdin | 0.34 s | 192 384 | 0 | 4.3 % |

- HLS in Go reaches the first sound faster (under 1 s instead of 2 to 7 s) and needs less than half the
  CPU (4.2 instead of 10.5 to 12.1 % of a core): ffmpeg no longer does HTTPS.
- Visual Radio has no audio-only variant; the smallest video variant (about 1.3 Mbit/s) is fetched and only
  its sound decoded (`-vn`). The first try ended after 3 s with a 404 on a listed but not delivered segment;
  since then missing segments are skipped (the one short gap).
- Afterwards no ffmpeg left each time; ffmpeg ran as uid/gid 89, group 3003; `Run` returned 0.01 to 0.14 s
  after the end.
