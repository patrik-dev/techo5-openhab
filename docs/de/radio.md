[English](../en/radio.md) · **Deutsch**

# Internetradio

Für die Bedienung (Sprachbefehle, Favoriten, Player) siehe [Musik](musik.md). Diese Seite beschreibt die
Technik dahinter: wie Sender gesucht, abgespielt und gegen Adressen im eigenen Netz geschützt werden.

Paket `echod/reloaded/radio`: Sendersuche, Abruf des Streams in Go (mit ICY-Titeln), Dekodieren mit
`techo5-ffmpeg` als `techo5-video`, begrenztes Wiederverbinden. Es ist eine `music.Source` (Art `"radio"`).

## Sendersuche (`radio.Find`)

1. **Favoriten** aus `radio.favorites` der Konfiguration. Verglichen wird ohne Groß/Klein, mit
   ausgeschriebenen Umlauten (ä→ae, ö→oe, ü→ue, ß→ss, auch zerlegt geschriebene Umlaute), nur Buchstaben
   und Ziffern, und ohne ein führendes „Radio“ („Radio SWR 3“ = „SWR3“). Passt ein Favorit, kommen nur die
   passenden Favoriten zurück; Radio-Browser wird dann nicht gefragt.
2. Sonst **Radio-Browser**, mit einem eigenen kleinen Client in `radio` (`GET /json/stations/search`
   auf den Spiegeln de1, de2, fi1, nl1, nacheinander, 12 s Frist; dieselben Parameter wie
   `radiobrowser.Search`): bis 8 Treffer, meiste Stimmen zuerst, nur als funktionierend markierte.
   Treffer mit Codec OGG oder FLAC fallen weg (ffmpeg auf dem Gerät hat keinen Vorbis- und keinen
   FLAC-Dekoder), ebenso Treffer mit Adressen außerhalb des Internets (`radiobrowser.Public`) und mit
   schon gesehener Adresse. `hls=1` oder `.m3u8` markiert einen HLS-Sender.
3. Kein Treffer ist eine leere Liste, kein Fehler.

User-Agent gegenüber Radio-Browser und den Sendern: `techo-reloaded/<version>` (`radio.UserAgent`, von
`main` zu setzen). `radiobrowser.Search` wird nicht benutzt (es nennt sich fest „TECHO5/…“); an
`http.DefaultTransport` ändert `radio` nichts.

## Logos und Zuletzt gehört

Zur Radio-Ansicht (Bedienung: [Musik](musik.md#radio-ansicht)) gehören zwei Dinge, die der Show ablegt, beide
unter `/data/misc/techo-reloaded/`:

- **`radio-recent.json`** (`radio.Recent`): der zuletzt gestartete Sender (auch ein Favorit) und die
  letzten 4 verschiedenen Sender, die beim Start kein Favorit waren, neueste zuerst; je Eintrag `name`, `url`
  und freiwillig `logo`. Ein Sender gilt über seine Stream-Adresse. Eine fehlende oder kaputte Datei ist ein
  leerer Speicher; Einträge, die keine Adresse im Internet sind, fallen beim Lesen weg, Namen werden auf 100
  Zeichen gekürzt.
- **`logos/`** (`radio.Logos`): die Logos, auf 160 × 160 Punkte verkleinert, als PNG, benannt nach einem Hash
  der Logo-Adresse, höchstens 200, das am längsten nicht benutzte fällt zuerst. Die Adresse steht als Feld
  `logo` am Favoriten (`radio.favorites[].logo`: leer oder http/https mit Rechnername, ohne Anmeldedaten, bis
  2048 Bytes) und im Eintrag des zuletzt gehörten Senders. Beim Anlegen eines Favoriten über die Suche der
  Seite trägt die Seite sie aus Radio-Browser ein.

Eine Logo-Adresse ist so wenig vertrauenswürdig wie eine Stream-Adresse. Sie wird nur aus dem Internet
geholt (dieselbe Adressprüfung wie unten), mit höchstens 2 Abrufen gleichzeitig, höchstens 5 s je Abruf und
höchstens 256 KB; nur PNG, JPEG und GIF (erstes Bild); die Bildgröße wird vor dem Dekodieren geprüft
(höchstens 1024 Punkte je Seite), ein Bild wird nach der Prüfung einzeln dekodiert. Schlägt ein Abruf fehl,
bleibt eine `.miss`-Datei, und es wird 24 Stunden lang nicht erneut versucht. Beim Zeichnen wartet nichts auf
ein Logo: die Radio-Ansicht zeigt es, sobald es da ist (bis dahin die Anfangsbuchstaben des Senders), die
Webseite wartet auf das PNG. Ohne den Ordner gibt es keine Logos, sonst funktioniert alles.

## Wiedergabe (`radio.NewSource`)

- **Nicht-HLS** (MP3, AAC, …): Go holt den Stream selbst mit `Icy-MetaData: 1`, entfernt die
  Metadatenblöcke (`icy-metaint`) und schreibt die Audiobytes in ffmpegs stdin. `StreamTitle='A - B'`
  wird zu Artist A, Titel B; ohne „ - “ nur Titel. Titel, die kein UTF-8 sind, werden als Latin-1 gelesen.
  SHOUTcast-Antworten „ICY 200 OK“ werden als HTTP/1.0 gelesen.
- **Playlists** (`.pls`, `.m3u`, `audio/x-scpls`, `audio/x-mpegurl` …): der erste http(s)-Eintrag wird
  genommen (bis 3 Ebenen), mit derselben Adressprüfung.
- **HLS** (`.m3u8`, `hls=1` oder eine Playlist mit `#EXT-X-`) holt ebenfalls Go: Master-Playlist
  → die Audio-Variante mit der kleinsten Bandbreite ab 64 kbit/s (gibt es keine reine Audio-Variante,
  unter allen; erfüllt keine die Grenze, die erste) → Media-Playlist → Segmente, alles über den geprüften
  Client. Live: Start 3 Segmente vor dem Ende, Neuladen nach `#EXT-X-TARGETDURATION` (halb so lang, wenn
  nichts Neues kam), jedes Segment (Media-Sequenznummer) genau einmal, kein Puffer außer dem Segment, das
  gerade kopiert wird (ffmpeg bestimmt das Tempo). Fehlende Segmente (4xx) werden übersprungen (bis 3 in
  Folge); ein Neuladen mit 4xx führt zum Wiederverbinden. Die Segmentbytes (MPEG-TS oder ADTS/AAC, von
  ffmpeg erkannt) gehen in ffmpegs stdin; keine Titel. fMP4 (`#EXT-X-MAP`) und verschlüsselte Streams
  (`#EXT-X-KEY` mit METHOD ≠ NONE) sind sofort `ErrUnreachable`; ebenso eine Playlist, die irgendeine
  Adresse außerhalb des Internets enthält — dann wird nichts aus ihr geholt.
- Eine Antwort, die kein Audio ist (`text/html`, JSON, XML, Bild), ist sofort `ErrUnreachable`, ohne
  Wiederholung; ebenso 4xx-Antworten (außer 408/429) und abgelehnte Adressen.
- ffmpeg-Aufruf: `techo5-ffmpeg -hide_banner -nostats -loglevel error -protocol_whitelist pipe -i pipe:0
  -vn -ac 2 -ar 48000 -f s16le pipe:1` — ffmpeg bekommt nie eine Adresse und darf nur seine Pipes öffnen —,
  gestartet über `/bin/sh -c 'ulimit -v 262144; exec nice -n 5 "$0" "$@"'`
  als `techo5-video` (Gruppe inet), eigene Prozessgruppe, `Pdeathsig` SIGKILL, leere Umgebung.
- Ein Lese-Goroutine gibt das PCM in 20-ms-Blöcken (1920 Frames, 48 kHz Stereo s16) an den Sink.
- **Beenden:** SIGTERM an die Prozessgruppe, nach 2 s SIGKILL, dann `Wait`. Ab dem Beenden wird ffmpegs
  Ausgabe nur noch geleert (nicht mehr an den Sink gegeben), damit ein auf eine volle Pipe wartendes
  ffmpeg sein SIGTERM sieht. `Run` kehrt nach Abbruch des Kontexts erst zurück, wenn ffmpeg beendet und
  abgeholt ist und alle Goroutinen fertig sind.
- **Wiederverbinden:** Bricht der Stream ab (Ende, Netzfehler, 5xx, 15 s kein PCM), wird nach 1 s, 2 s
  und 4 s neu verbunden; der nächste Abbruch beendet den Sender mit `ErrUnreachable`. Ein Stream, der
  mindestens eine Minute lief, setzt den Zähler zurück.
- Lehnt der Sink Audio ab, ohne dass der Kontext von `Run` endete (z. B. Ausgabe kaputt), endet `Run`
  sofort mit `errOutput` („radio: sound output failed“), ohne Wiederverbinden.
- **Pause** beendet Verbindung und ffmpeg und leert den Sink, der Sender bleibt; **Resume** verbindet neu
  (zählt nicht als Abbruch). **Next** liefert `music.ErrUnsupported`.
- Fehlertexte und Logzeilen enthalten keine Adressen und keine Hostnamen: Netzfehler werden zu festen
  Sätzen („name not resolved“, „connection failed“, „timed out“, „request failed“, „address not on the
  internet“), sonst werden URLs durch `[url]` ersetzt; ffmpegs letzte stderr-Zeile (auch aus mehreren
  Schreibvorgängen zusammengesetzt) wird erst geschwärzt, dann an einer Zeichengrenze gekürzt. Titel und
  Sendernamen verlieren Steuerzeichen, Zeilenumbrüche werden zu Leerzeichen.

## Adressprüfung (LAN-Schutz)

Senderadressen sind nicht vertrauenswürdig (jeder kann Radio-Browser-Einträge anlegen), und der Abruf in
Go läuft als root. Abgelehnt werden Adressen ins LAN, auf das Gerät selbst, link-local, CGNAT
(100.64/10) und die übrigen Bereiche aus `radiobrowser.PublicAddr`:

- die Adresse selbst (`radiobrowser.Public`: nur http/https, keine Anmeldedaten, kein localhost/.local,
  keine privaten Adressen),
- jede HTTP-Weiterleitung (eigenes `CheckRedirect`, höchstens 5),
- jede tatsächlich gewählte IP nach der Namensauflösung (`Dialer.Control`), also auch Namen, die ins LAN
  zeigen,
- jede Adresse in einer HLS-Playlist (Varianten, Segmente), bevor irgendetwas daraus geholt wird; Segmente
  und Neuladen danach wieder über `CheckRedirect` und `Dialer.Control`.
- ffmpeg holt nichts selbst (`-protocol_whitelist pipe`); `radiobrowser.Resolves` wird daher nicht mehr
  gebraucht.

Kein Proxy aus der Umgebung. Das gilt auch für Logos und für Favoriten: ein Sender im eigenen Netz ist nicht abspielbar.

## Messung auf dem Gerät (`radiocheck`)

Gemessen am 2026-12-19 mit `echod/cmd/reloaded/radiocheck` auf dem Gerät; Standard-TECHO5 lief weiter,
nichts ging an den Lautsprecher. `radiocheck` sucht den Sender wie `radio.Find` (Radio-Browser, keine
Favoriten konfiguriert), spielt ihn 20 s über `radio.NewSource` in einen Sink, der nur zählt und das PCM
im Echtzeittempo annimmt (bis 2 s Vorlauf, wie ein Lautsprecher), und misst Lücken, in denen der Puffer
leer gelaufen wäre. CPU je ffmpeg-Prozess aus `/proc/<pid>/stat` (utime+stime), angegeben in Prozent
**eines** Kerns, damit unabhängig vom Kern-Hotplug.

| Sender (Treffer) | Codec / Weg | erstes PCM nach | Bytes/s (2. Hälfte) | Lücken | ffmpeg-CPU | Titel |
|---|---|---|---|---|---|---|
| SWR3 | MP3, Go + stdin | 0,33 bis 0,72 s | 192 000 | 0 | 3,6 bis 3,8 % | ja |
| SWR3 | AAC, HLS (erste Messung: ffmpeg holte selbst) | 2,1 bis 7,1 s | 192 000 | 0 | 10,5 bis 12,1 % | nein (HLS) |
| Deutschlandfunk, AAC 192k | AAC, Go + stdin | 0,25 bis 0,32 s | 192 384 | 0 | 4,3 bis 4,8 % | ja |
| Deutschlandfunk, MP3 128k | MP3, Go + stdin | 0,30 s | ca. 192 700 | – | 3,5 % | ja |
| RADIO BOB! (Metal) | MP3, Go + stdin | 0,23 bis 0,38 s | 192 000 | 0 | 5,7 bis 5,9 % | ja |
| MANGORADIO (40 s) | MP3, Go + stdin | 0,52 s | 192 000 | 0 | 5,9 % | ja |

- Soll 192 000 Bytes/s (48 kHz × 2 Kanäle × 2 Byte) erreicht; über die ganze Zeit etwas mehr, weil die
  Sender beim Verbinden einen Vorrat schicken, den der Sink als 2-s-Vorlauf annimmt.
- ffmpeg lief mit uid/gid 89 (`techo5-video`), Gruppe 3003 (inet), nice 5, Adressraum-Grenze
  268 435 456 Bytes (256 MiB); Spitzen-Speicher ca. 12 MB.
- Während aller Läufe waren nur die Kerne 0-1 online (einmal kurz 0-2): Radio weckt keine weiteren Kerne.
- Nach jedem Lauf: kein ffmpeg mehr, keine Zombies. `Run` kehrte 0,03 bis 0,4 s nach Ablauf zurück
  (SIGTERM genügte; ein erster Stand ohne Leeren der Ausgabe brauchte bis 1 s, siehe „Beenden“ oben).
- HLS braucht bis zum ersten Ton deutlich länger (Playlist, dann mehrere Segmente) und mehr CPU (eigener
  HTTPS-Abruf in ffmpeg). Wo ein Sender beides anbietet, ist der direkte AAC/MP3-Stream vorzuziehen.
- Ohne Echtzeittempo gelesen (erster Versuch) zeigen HLS und manche Sender in der zweiten Hälfte
  scheinbar zu wenig Bytes/s: sie liefern zu Beginn einen großen Vorrat und danach Echtzeit. Mit dem
  Echtzeit-Sink gab es keine Lücke.
- Radio-Browser antwortete in 0,07 bis 0,7 s; einmal lief eine Suche in die 15-s-Frist (danach wieder
  normal).

### Nachmessung: HLS in Go (2026-12-19)

Gleicher Aufbau, HLS jetzt in Go geholt und per stdin an ffmpeg (nur `pipe` erlaubt):

| Sender (Treffer) | Weg | erstes PCM nach | Bytes/s (2. Hälfte) | Lücken | ffmpeg-CPU |
|---|---|---|---|---|---|
| SWR3 HLS (Audio-Master, AAC, 2 Varianten) | Go-HLS → stdin | 0,82 bis 0,94 s | 192 000 | 0 | 4,2 % |
| SWR3 Visual Radio (nur Video-Varianten, 270p-TS gewählt, Ton daraus) | Go-HLS → stdin | 3,3 s | 178 176 | 1 (0,16 s) | 3,7 % |
| SWR3 MP3 (Gegenprobe) | Go + stdin | 0,37 s | 192 000 | 0 | 3,9 % |
| Deutschlandfunk AAC 192k (Gegenprobe) | Go + stdin | 0,34 s | 192 384 | 0 | 4,3 % |

- HLS in Go ist schneller am ersten Ton (unter 1 s statt 2 bis 7 s) und braucht weniger als die Hälfte
  der CPU (4,2 statt 10,5 bis 12,1 % eines Kerns): ffmpeg macht kein HTTPS mehr.
- Visual Radio hat keine reine Audio-Variante; die kleinste Video-Variante (ca. 1,3 Mbit/s) wird geholt
  und nur ihr Ton dekodiert (`-vn`). Der erste Versuch endete nach 3 s mit 404 auf ein gelistetes, aber
  nicht ausgeliefertes Segment; seitdem werden fehlende Segmente übersprungen (die eine kurze Lücke).
- Danach jeweils kein ffmpeg mehr; ffmpeg lief als uid/gid 89, Gruppe 3003; `Run` kehrte 0,01 bis 0,14 s
  nach Ablauf zurück.
