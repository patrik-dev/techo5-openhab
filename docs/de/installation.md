[English](../en/installation.md) · **Deutsch**

# Installation

Der Installer `tools/install.py` bringt techo5-openhab auf einen Echo Show mit TECHO5, aktualisiert es,
nimmt es wieder herunter und zeigt Zustand und Protokolle. Er ist ein Python-Skript ohne Zusatzpakete und
läuft unter Windows, macOS und Linux. Was du vorher brauchst (TECHO5 mit SSH-Schlüssel, openHAB-Token,
Gemini-Schlüssel), steht in der [README](../../README.de.md#was-du-brauchst).

## Rechner vorbereiten

- **Python 3.9** oder neuer. Unter Windows heißt der Befehl `python` oder `py -3` statt `python3`.
- **OpenSSH** (`ssh` und `scp`). In Windows 10/11, macOS und Linux ist es schon enthalten.
- Das Repository: `git clone https://github.com/patrik-dev/techo5-openhab` oder als Zip von GitHub. Der
  Installer braucht den ganzen Ordner `tools/`, nicht nur `install.py`.
- **Windows:** den Installer in **PowerShell oder der Eingabeaufforderung** starten, **nicht in Git Bash**:
  Dort hängen die verdeckten Fragen nach Token und Schlüssel.
- **macOS mit Python von python.org:** einmal **Install Certificates.command** im Python-Ordner unter
  Programme ausführen, sonst scheitert der Download von GitHub mit einem Zertifikatsfehler.
- Der SSH-Schlüssel muss ohne Rückfrage nutzbar sein: Ein Schlüssel mit Passphrase gehört vorher in den
  `ssh-agent`. Beim ersten Verbinden merkt sich `ssh` den Hostschlüssel des Show.

## Die Befehle

Jeder Befehl braucht `--host` (Adresse des Show, etwa `192.0.2.10` oder `show.local`) und `--key` (der
private SSH-Schlüssel, dessen öffentlicher Teil in TECHO5 hinterlegt ist).

```sh
python3 tools/install.py install   --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py update    --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py status    --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py logs      --host show.local --key ~/.ssh/id_ed25519 [--follow] [--lines 300] [--boot]
python3 tools/install.py restore   --host show.local --key ~/.ssh/id_ed25519
python3 tools/install.py uninstall --host show.local --key ~/.ssh/id_ed25519 [--purge]
```

| Befehl | Was er tut |
|---|---|
| `install` | Installiert reloaded dauerhaft: Es startet bei jedem Einschalten unter seinem Aufpasser anstelle des Assistenten von TECHO5. Fragt bei einem Show ohne Konfiguration nach openHAB-Adresse, openHAB-Token und Gemini-Schlüssel. Holt reloaded auch zurück, nachdem TECHO5 wegen einer Startschleife übernommen hat. |
| `update` | Ersetzt reloaded durch ein anderes Release; Konfiguration und `rc.local` bleiben. Nur, wenn reloaded schon installiert ist. |
| `status` | Zeigt, ob `rc.local`, Aufpasser und reloaded da sind, die Version von reloaded, ob es eine Konfiguration gibt, die TECHO5-Version und den letzten Grund, warum TECHO5 übernommen hat. |
| `logs` | Das Protokoll von reloaded (`--lines`, Standard 100; `--follow` folgt ihm). Mit `--boot`: was beim Start passiert ist (Aufpasser, Rückfall-Grund, Startschleifen-Zählung, Absturzprotokoll). |
| `restore` | Beendet reloaded; TECHO5 startet in wenigen Sekunden, aber nur bis zum nächsten Neustart. |
| `uninstall` | Entfernt das `rc.local` des Installers und beendet reloaded: TECHO5 läuft wieder, auch nach jedem Neustart. reloaded und seine Konfiguration bleiben auf dem Show; `install` holt es zurück. |
| `uninstall --purge` | Wie `uninstall` und löscht zusätzlich `/data/techo-reloaded` und `/data/misc/techo-reloaded` (Programm, Konfiguration mit Tokens und Schlüsseln, Protokolle). Fragt vorher (`yes` eintippen); lässt sich nicht rückgängig machen. |

Optionen für `install` und `update`:

| Option | Bedeutung |
|---|---|
| `--device dot`, `--device dot3`, `--device dot4`, `--device dot5` | Für einen Echo Dot der 2. (`dot`), 3. (`dot3`), 4. (`dot4`) oder 5. Generation (`dot5`), siehe [Echo Dot](#echo-dot). Standard ist `show`. |
| `--version v1.2.3` | Dieses Release statt des neuesten. |
| `--file reloaded-arm --sums SHA256SUMS` | Eine eigene Datei statt eines Downloads, zum Beispiel selbst gebaut (unten). Beide zusammen; nicht mit `--version`. |
| `--force` | Auch auf einer TECHO5-Version installieren, mit der dieses Release nicht getestet ist (oder deren Version unbekannt ist). Auf eigenes Risiko. |
| `--repo besitzer/name` | Ein anderes GitHub-Repository, etwa ein eigener Fork (Standard `patrik-dev/techo5-openhab`). |

Rückgabewerte: 0 geklappt, 1 fehlgeschlagen, 2 falscher Aufruf (auch: Schlüsseldatei oder `ssh`/`scp`
fehlt), 3 TECHO5-Version nicht getestet oder unbekannt (ohne `--force`).

## Echo Dot

reloaded läuft auch auf einem Echo Dot der 2. Generation (`biscuit`), der 3. Generation (`crumpet` von 2019,
`donut` von 2018 noch nicht erprobt), der 4. Generation ohne Uhr (`brownie`) und der 5. Generation (`cannoli`) mit TECHO5 Dot. Alle Befehle bekommen dort
`--device dot`, `--device dot3`, `--device dot4` beziehungsweise `--device dot5`. Das ist eine Vorschau; anders als
auf dem Show gilt:

- Es gibt keinen Bildschirm: Der **Ring** zeigt Zuhören, Nachdenken, Timer und Lautstärke. Atmet er orange,
  fehlt der Gemini-Schlüssel, oder statt reloaded läuft TECHO5. Das passiert nach drei Starts hintereinander, zwischen
  denen reloaded keine zehn Minuten lief, zum Beispiel beim Ausprobieren mit gezogenem Netzteil. Dann hilft
  `install.py install`; die Konfiguration bleibt.
- Die **Aktionstaste** (Punkt) startet das Zuhören ohne Weckwort, beendet einen laufenden Timer-Alarm oder
  bricht ab. Lange gedrückt erzeugt sie einen neuen Anmeldecode für die Einstellungsseite (5 Minuten gültig,
  der Ring leuchtet kurz auf). Den Code liest man über SSH:
  `ssh -i KEY root@HOST cat /run/techo-reloaded/login-code`
- **Internetradio** spielt nur MP3-Sender; Sender mit AAC oder HLS erscheinen nicht in der Suche.
- Bedienfeld, Türbild und alles andere, was einen Bildschirm braucht, entfällt.

**Amazons Weckwort-Erkennung (wahlweise):** Auf der Einstellungsseite unter **Weckwort** gibt es „Alexa – zusammen mit
Amazons Erkennung“. Dann hört zusätzlich die Erkennung aus Amazons Fire OS mit, das noch auf dem Dot liegt. Das Gerät
kopiert sie beim ersten Mal nach `/data/techo-reloaded/amazon` (24 bis 33 MB, 45 MB müssen frei sein). reloaded liefert
sie nicht mit und lädt nichts herunter; ist das Fire OS überschrieben, fehlt die Auswahl. Sie braucht dauerhaft etwa
40 % eines Prozessorkerns. Läuft sie nicht, hört die übliche Erkennung allein weiter.

Wo die USB-Kontakte sitzen, zeigt [Geräte und ihr USB-Anschluss](geraete.md).

Selbst bauen: wie unten, mit `go build -tags dot … -o ../dist/reloaded-dot-arm ./cmd/reloaded`,
für die 3. Generation mit `-tags dot,donut … -o ../dist/reloaded-dot3-arm`,
für die 4. Generation mit `-tags dot,cannoli,brownie … -o ../dist/reloaded-dot4-arm`,
für die 5. Generation mit `-tags dot,cannoli … -o ../dist/reloaded-dot5-arm`.

## Mehrere Geräte

Hören mehrere Geräte „Alexa“, antwortet nur das, das dich am besten gehört hat. Einzurichten ist dafür nichts:
Geräte mit reloaded im selben Heimnetz finden sich von selbst, meist innerhalb einer halben Minute. Die
Einstellungsseite zeigt unter **Mehrere Geräte im Haus**, welche gefunden wurden. Antwortet ein Gerät zu oft oder zu selten,
verschiebt **Vorrang dieses Geräts** das um einige dB.

- Findet sich ein Gerät nicht (anderes Netz, manche Gast-WLANs), trage dort und hier gegenseitig die Adresse ein
  (bis zu 8, durch Komma getrennt).
- Wer im WLAN ist, könnte ein Gerät vortäuschen und die anderen am Antworten hindern, mehr nicht. Ohne das: **Andere
  Geräte automatisch finden** ausschalten und die Adressen von Hand eintragen.
- Der Gong kommt bis zu 0,3 s später als bei einem einzelnen Gerät.
- Musik auf einem bestimmten Gerät oder in einer Gruppe: siehe [Musik](musik.md).

## Was `install` macht

1. Lädt `reloaded-arm`, `compat.json` und `SHA256SUMS` des Releases von GitHub und prüft beide Dateien
   gegen die Summen. Erst dann spricht er mit dem Show.
2. Liegt auf dem Show ein `rc.local`, das nicht von diesem Installer stammt, hält er an und ändert nichts.
3. Liest die TECHO5-Version aus `/etc/techo5-release` und vergleicht sie mit `compat.json` (Abschnitt
   [Andere TECHO5-Version](#andere-techo5-version)).
4. Lädt reloaded als `reloaded.new` hoch. Das neue Programm prüft dann selbst: die TECHO5-Version, ob es
   jetzt starten darf (zum Beispiel nicht, während TECHO5 ein Update ausprobiert) und ob es nach einem
   Neustart SSH gäbe. Fällt eine Prüfung durch, wird `reloaded.new` wieder gelöscht und nichts geändert.
5. Hat der Show noch keine Konfiguration, stellt er ein paar Fragen (Enter überspringt eine; nach dem Token fragt er nur mit Adresse). Die Antworten
   gehen nur über SSH auf den Show (`config.json`, Modus 0600), nie in eine Datei auf dem Rechner. reloaded
   prüft die Datei, bevor sie gilt. Eine vorhandene Konfiguration bleibt, wie sie ist.
6. Schreibt `/data/techo5-linux/rc.local` (TECHO5 führt es am Ende jedes Starts aus) und tauscht das Programm
   in einem eigenen Vorgang auf dem Show aus, der auch bei abreißender Verbindung zu Ende läuft: TECHO5
   endet, reloaded startet unter seinem Aufpasser.
7. Wartet bis zu 45 Sekunden, dass Aufpasser und reloaded laufen, und nennt die Adresse der
   Einstellungsseite. Startet reloaded nicht, zeigt er das Ende des Aufpasser-Protokolls; TECHO5
   übernimmt dann von selbst.

Wie es danach beim Einschalten weitergeht und wann TECHO5 von selbst zurückkommt: [Betrieb](betrieb.md).

## Andere TECHO5-Version

Jedes Release ist mit bestimmten TECHO5-Versionen getestet (`compat.json`). Läuft auf dem Show eine andere,
hält `install` bzw. `update` mit Rückgabewert 3 an, nennt die Version und ändert nichts. Was du tun kannst:

- ein neueres Release von techo5-openhab suchen, das diese Version nennt;
- mit `--force` trotzdem installieren, auf eigenes Risiko;
- bei TECHO5 bleiben, bis es ein passendes Release gibt.

Ist reloaded schon installiert und aktualisiert sich TECHO5 (das geht nur, während TECHO5 läuft), läuft
reloaded danach weiter; die Einstellungsseite zeigt dann „TECHO5 vX ist mit dieser Version nicht getestet“.
Ein Rückfall auf TECHO5 wird dadurch nicht ausgelöst.

## Wenn der Installer anhält

| Meldung | Bedeutung und Abhilfe |
|---|---|
| „After a reboot there would be no SSH: …“ | Nach einem Neustart könnte nur der Aufpasser SSH starten, und das ginge hier nicht (SSH-Schalter aus, kein Schlüssel, kein Home-Assistant-Schlüssel). Siehe [SSH-Schlüssel](../../README.de.md#ssh-schlüssel). |
| „There is an rc.local on the Show … that this installer did not write“ | Ein fremdes `rc.local`. Der Installer fasst es nie an; selbst wegräumen, wenn es nicht mehr gebraucht wird. |
| „TECHO5 vX on this Show is not tested with this release“ | Siehe oben. |
| „Another install or update is still running on the Show“ | Ein früherer Lauf tauscht noch aus. Eine Minute warten. |
| „reloaded may not start now: …“ | Zum Beispiel probiert TECHO5 gerade ein Update aus. Später noch einmal. |
| „reloaded refuses this configuration: …“ | Eine Antwort ist ungültig. `install` erneut starten, die Antwort korrigieren oder mit Enter überspringen und später auf der Seite eintragen. |
| „SSH key not found“ / „ssh not found“ | Pfad bei `--key` prüfen bzw. OpenSSH installieren. |

## Selbst bauen

Mit Go (die Version steht in `echod/go.mod`):

```sh
cd echod
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../dist/reloaded-arm ./cmd/reloaded
cd ../dist
sha256sum reloaded-arm > SHA256SUMS
cd ..
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519 --file dist/reloaded-arm --sums dist/SHA256SUMS
```

In PowerShell setzt du die Umgebungsvariablen mit `$env:GOOS="linux"` usw. und erzeugst die Summe mit
`(Get-FileHash dist/reloaded-arm).Hash.ToLower() + "  reloaded-arm" | Set-Content -Encoding ascii dist/SHA256SUMS`.
Mit `--file` prüft der Installer die TECHO5-Version nur über das hochgeladene Programm selbst.

Die Releases baut GitHub Actions (`.github/workflows/release.yml`) und belegt die Herkunft von
`reloaded-arm` mit einer Attestierung: `gh attestation verify reloaded-arm --repo patrik-dev/techo5-openhab`.
