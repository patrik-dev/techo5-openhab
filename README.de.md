[English](README.md) · **Deutsch**

# techo5-openhab

techo5-openhab macht aus einem Echo Show 5 (2. Generation) mit [TECHO5](https://github.com/HuskerMinion/techo5)
einen Sprachassistenten und ein Bedienfeld für **openHAB**. Du sagst „Alexa“ und dann deinen Wunsch;
Google Gemini versteht ihn und antwortet mit Sprache, und geschaltet wird direkt in openHAB, nur bei
den Items, die openHAB für die Sprache freigibt. Der Bildschirm zeigt ein Bedienfeld mit openHAB-Kacheln
(Schalter, Dimmer, Rollläden, Sollwerte, Szenen), Strom-Anzeigen, Wetter, Timer und einen Musik-Player.
Der Show spielt Internetradio, Spotify über Music Assistant und AirPlay vom Handy, spricht Ansagen aus
openHAB-Regeln und zeigt das Bild einer Türstation, wenn es klingelt. Eingerichtet wird alles auf einer
Einstellungsseite, die auf dem Show selbst läuft (Port 8181, ohne Cloud). Auf dem Show läuft das als
Programm **reloaded** anstelle des Assistenten von TECHO5, und geht etwas schief, gibt es den Show von
selbst an TECHO5 zurück.

Als Vorschau läuft es auch auf vier **Echo Dots** (2. bis 5. Generation), dort ohne Bedienfeld. Mehrere Geräte im
selben Heimnetz finden sich von selbst, nur das antwortet, das dich am besten gehört hat, und als Gruppe spielen sie
gemeinsam Musik.

Dein openHAB kann auch **Nachrichten hinterlassen**: Schreib einen Text in ein String-Item, und die Geräte leuchten
orange, bis jemand ihn anhört. Mehrere Geräte **teilen ihre Einstellungen**: Schlüssel, Items und Kacheln trägst du nur
einmal ein.

**Deutsch und Englisch sind eingebaut**, für Stimme, Bedienfeld, Einstellungsseite und Hilfe. Sechzehn weitere Sprachen
übersetzt dein Gemini-Schlüssel, sobald du eine davon auswählst. Diese Dokumentation gibt es auf Deutsch und Englisch.

![Das Bedienfeld: Kacheln, eine Nachricht, ein Timer, Wetter und Strom](docs/bilder/bedienfeld-de.png)

| | |
|---|---|
| ![Eine Nachricht aus openHAB](docs/bilder/meldung-de.png) | ![Der Kalender](docs/bilder/kalender-de.png) |

![Die Einstellungsseite](docs/bilder/webseite-de.jpg)

Die Bilder zeigen erfundene Daten.

## Kompatibilität

| Gerät | TECHO5 | Stand |
|---|---|---|
| Echo Show 5, 2. Generation (2021, `cronos`, Modell C76N8S) | v1.6.84 | getestet |
| Echo Show 5, 2. Generation | jede andere Version | nicht getestet: der Installer hält an und nennt sie (siehe [Aktualisieren](#aktualisieren)) |
| Echo Dot, 2. Generation (2016, `biscuit`, Modell RS03QR) | TECHO5 Dot v1.0.113 | Vorschau, siehe [Echo Dot](docs/de/installation.md#echo-dot) |
| Echo Dot, 3. Generation (2019, `crumpet`, Modell C78MP8) | TECHO5 Dot v1.0.121 | Vorschau, siehe [Echo Dot](docs/de/installation.md#echo-dot) |
| Echo Dot, 3. Generation (2018, `donut`, Modell D9N29T) | TECHO5 Dot v1.0.121 | dasselbe Programm, auf diesem Modell noch nicht erprobt |
| Echo Dot, 4. Generation ohne Uhr (2020, `brownie`, Modell B7W64E) | TECHO5 Dot v1.0.121 | Vorschau, siehe [Echo Dot](docs/de/installation.md#echo-dot) |
| Echo Dot, 5. Generation (2022, `cannoli`, Modell C2N6L4) | TECHO5 Dot v1.0.113 | Vorschau, siehe [Echo Dot](docs/de/installation.md#echo-dot) |
| alle anderen Geräte, die TECHO5 oder TECHO5 Dot unterstützt (Show 5 1. Gen., Show 8, Spot, andere Dots, …) | alle | nicht unterstützt |

Bilder der USB-Anschlüsse je Gerät: [docs/de/geraete.md](docs/de/geraete.md).

Jedes Release nennt die TECHO5-Versionen, mit denen es getestet ist (`compat.json` im Release und die
Release-Notizen).

## Was du brauchst

- Einen Echo Show 5 (2. Generation) mit installiertem **TECHO5**, mit **deinem SSH-Schlüssel** und
  **eingeschaltetem SSH-Schalter von TECHO5**. Home Assistant ist nicht nötig, siehe
  [SSH-Schlüssel](#ssh-schlüssel).
- **openHAB 5.2** im selben Netz und einen openHAB-**API-Token** (in openHAB: dein Profil, API Tokens,
  Create new token).
- Einen **Google-Gemini-API-Schlüssel** aus [Google AI Studio](https://aistudio.google.com/apikey). Die
  kostenlose Stufe reicht, mit Tageslimits. Deine Stimme geht an Google, siehe
  [Kosten und Datenschutz](#kosten-und-datenschutz).
- Einen Rechner mit **Python 3.9** oder neuer und **OpenSSH** (`ssh`, `scp`; in Windows 10/11, macOS und
  Linux schon enthalten) und git (oder das Repository als Zip herunterladen).
- Optional: **Music Assistant** mit Spotify (Engine Soloist, Spotify Premium), um Lieder und Künstler per
  Sprache zu spielen. Radio und AirPlay gehen auch ohne. Siehe [docs/de/music-assistant.md](docs/de/music-assistant.md).
- Optional: ein **TimeTree**-Konto (E-Mail und Passwort), um euren gemeinsamen Kalender zu zeigen und Fragen zu
  Terminen per Sprache zu beantworten. Inoffiziell und nur lesend, es kann jederzeit brechen. Siehe
  [docs/de/timetree.md](docs/de/timetree.md).
- Optional: eine **Dahua-Türstation** (oder eine andere Dahua-Kamera) mit HTTP-Schnappschuss-URL, für das
  Bild, wenn es klingelt. Siehe [docs/de/kamera.md](docs/de/kamera.md).

### SSH-Schlüssel

Der Installer arbeitet über SSH, als `root`, mit einem Schlüssel. TECHO5 nimmt SSH-Schlüssel nur von
seinem eigenen Installer oder von Home Assistant an und startet SSH nur, solange sein SSH-Schalter an ist.

1. Hast du noch keinen Schlüssel, erzeuge einen: `ssh-keygen -t ed25519`. Das schreibt `~/.ssh/id_ed25519`
   (den privaten Schlüssel, für `--key`) und `~/.ssh/id_ed25519.pub` (den öffentlichen, für TECHO5).
2. TECHO5 mit diesem öffentlichen Schlüssel installieren, wie es die
   [Installationsanleitung von TECHO5](https://github.com/HuskerMinion/techo5/blob/main/docs/install.md)
   beschreibt: `python3 tools/install-show.py --ssh-key ~/.ssh/id_ed25519.pub`. `--ssh-key` hinterlegt den
   Schlüssel und schaltet SSH ein. Home Assistant braucht es dafür nicht, aber TECHO5 startet SSH erst,
   wenn der Show seinen Home-Assistant-Schlüssel hat: eine normale Installation schreibt einen (abgelegt in
   `backups/<serial>/home-assistant.key`). Mit `--let-home-assistant-add` bleibt SSH aus, bis ein Home
   Assistant den Show hinzugefügt hat.
3. TECHO5 ist schon ohne deinen Schlüssel installiert: ihn aus Home Assistant schicken (Aktion
   `esphome.<device>_ssh_keys`) oder TECHO5 noch einmal mit `--ssh-key` installieren (eine komplette
   TECHO5-Installation des Geräts, siehe TECHO5-Anleitung; nichts für nebenbei).
4. Prüfen, dass **SSH an** ist: am Show in den Einstellungen unter **Datenschutz & Sicherheit** oder in Home Assistant. Danach muss
   `ssh -i ~/.ssh/id_ed25519 root@show.local` eine Eingabezeile öffnen (verlassen mit `exit`).

Ein Schlüssel mit Passphrase muss vorher in den `ssh-agent` geladen sein: Der Installer fragt nie danach.
Hält der Installer mit „After a reboot there would be no SSH“ („Nach einem Neustart gäbe es kein SSH“) an,
fehlt einer dieser Schritte; auf dem Show wurde nichts geändert.

## Installieren

```sh
git clone https://github.com/patrik-dev/techo5-openhab
cd techo5-openhab
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519
```

`--host` ist die Adresse des Show (`192.0.2.10` oder ein Name wie `show.local`), `--key` der private
Schlüssel aus [SSH-Schlüssel](#ssh-schlüssel). Unter Windows `python` (oder `py -3`) statt `python3`
tippen und den Befehl in **PowerShell oder der Eingabeaufforderung starten, nicht in Git Bash**: dort
hängen die verdeckten Fragen.

Der Installer lädt das neueste Release und prüft es gegen seine SHA-256-Summen, prüft die TECHO5-Version
auf dem Show, stellt bis zu drei Fragen (openHAB-Adresse, openHAB-Token, Gemini-Schlüssel; Enter überspringt eine,
die Einstellungsseite fragt später danach), richtet reloaded so ein, dass es bei jedem Einschalten startet,
und startet es. TECHO5 bleibt auf dem Show und kommt von selbst zurück, wenn reloaded nicht laufen kann.
Alle Schritte und Optionen: [docs/de/installation.md](docs/de/installation.md).

Unter macOS mit Python von python.org einmal **Install Certificates.command** ausführen (im Python-Ordner
unter Programme), sonst scheitert der Download mit einem Zertifikatsfehler.

## Erste Einrichtung auf der Seite

1. Am Show oben in der Seitenleiste das **Zahnrad** antippen. Dort stehen die Adresse der Seite
   (`http://<show>:8181/`), ein QR-Code und ein Anmeldecode.
2. Die Adresse in einem Browser im eigenen Netz öffnen und mit dem Code anmelden (gilt 5 Minuten, einmal).
3. Unter **openHAB** und **Gemini** eintragen, was der Installer nicht bekommen hat: Adresse und Token,
   Gemini-Schlüssel. **Speichern**; der Show startet in etwa 15 Sekunden neu.
4. Unter **Kacheln** Kacheln anlegen, unter **Was die Sprache schalten darf** wählen, welche Items die Stimme schalten darf,
   unter **Nacht** die Nachtzeit einstellen. Der Knopf **Hilfe** und das **?** neben jedem Abschnitt
   erklären alles.
5. Für Ansagen und das Klingelbild aus openHAB unter **API-Token** einen API-Token erzeugen und in den
   Regeln verwenden: [docs/de/openhab-regeln.md](docs/de/openhab-regeln.md).

Mehr: [docs/de/anleitung.md](docs/de/anleitung.md) (Alltag), [docs/de/einstellungen.md](docs/de/einstellungen.md)
(die Seite), [docs/de/bedienfeld.md](docs/de/bedienfeld.md) (Bedienfeld und Nacht). Für Maintainer:
[docs/de/veroeffentlichen.md](docs/de/veroeffentlichen.md) (ein Release machen).

## Aktualisieren

Auf der Einstellungsseite unter **Updates** mit „Jetzt aktualisieren“, auf Wunsch auf allen Geräten mit gemeinsamen
Einstellungen. Läuft die neue Version nicht stabil, kommt die vorige von selbst zurück. Oder am Rechner:

```sh
git pull            # oder das neue Zip des Repositorys herunterladen
python3 tools/install.py update --host show.local --key ~/.ssh/id_ed25519
```

`update` installiert das neueste Release (oder das mit `--version v1.2.3` genannte) und behält die
Konfiguration.

**Wenn sich TECHO5 selbst aktualisiert hat.** TECHO5 aktualisiert sich nur, während es läuft (etwa
nachdem es übernommen hat). Solange es eine neue Version ausprobiert, tritt reloaded zur Seite; danach
startet reloaded wieder wie vorher. Ist diese TECHO5-Version keine, mit der dieses Release getestet ist,
zeigt die Einstellungsseite einen Hinweis („TECHO5 vX ist mit dieser Version nicht getestet“), und
reloaded läuft weiter. `install` und `update` halten bei so einer Version an und nennen sie. Dann:

- nach einem neueren Release von techo5-openhab sehen, das diese TECHO5-Version nennt, und `update`
  ausführen;
- oder alles lassen, wie es ist, wenn alles funktioniert;
- oder mit `--force` trotzdem installieren, **auf eigenes Risiko**;
- oder zurück zu TECHO5 (unten), bis ein getestetes Release da ist.

Bitte melde in einem Issue, wenn eine TECHO5-Version funktioniert oder etwas kaputt macht.

## Deinstallieren und zurück zu TECHO5

| Befehl | Was er tut |
|---|---|
| `python3 tools/install.py restore --host ... --key ...` | Sofort TECHO5, bis zum nächsten Neustart; danach startet wieder reloaded. |
| `python3 tools/install.py uninstall --host ... --key ...` | Dauerhaft TECHO5, auch nach jedem Neustart. Dateien und Konfiguration von reloaded bleiben auf dem Show; `install` holt es zurück. |
| `python3 tools/install.py uninstall --purge --host ... --key ...` | Wie `uninstall` und löscht zusätzlich reloaded, seine Konfiguration (mit deinen Tokens und deinem Schlüssel) und seine Protokolle. Fragt vorher; lässt sich nicht rückgängig machen. |

Ohne Rechner: den Stecker ziehen und wieder einstecken, jedes Mal erst, wenn Uhr und Kacheln von reloaded
zu sehen sind und noch 5 Sekunden vergangen sind, und das fünf- bis sechsmal innerhalb von 10 Minuten.
Danach bleibt TECHO5, bis reloaded wieder installiert wird. Einzelheiten: [docs/de/betrieb.md](docs/de/betrieb.md).

`status` zeigt, was läuft; `logs` (mit `--follow` oder `--boot`) zeigt die Protokolle.

## Kosten und Datenschutz

- **Gemini:** Jede Sprachanfrage (der Ton, der nach „Alexa“ aufgenommen wird) und die Antwort laufen über
  Google, ebenso die Namen und Bezeichnungen der openHAB-Items, die die Stimme nutzen darf, die Ergebnisse
  dessen, was der Assistent im Gespräch nachschlägt (Zustände gelesener openHAB-Items, Treffer der
  Musiksuche, was gerade läuft, laufende Timer), und Ansagetexte, die noch nicht zwischengespeichert sind. Die kostenlose Stufe kostet nichts, hat aber
  Tageslimits (sind sie aufgebraucht, sagt der Show das, und das Bedienfeld geht weiter); nach Googles
  Bedingungen für die kostenlose Stufe darf Google das Gesendete zur Verbesserung seiner Produkte nutzen.
  Ein bezahlter Schlüssel wird von Google abgerechnet. Prüfe die aktuellen
  [Gemini-API-Bedingungen](https://ai.google.dev/gemini-api/terms) und deine Limits in AI Studio. Mehr:
  [docs/de/gemini.md](docs/de/gemini.md).
- **openHAB, Music Assistant, Türstation:** nur im eigenen Netz. Tokens und Passwörter bleiben auf dem
  Show (Dateimodus 0600), und die Seite zeigt sie nie wieder an.
- **Sonstiges Internet:** die Sendersuche (radio-browser.info) und die Sender selbst, das Wetter
  (Open-Meteo, mit den Koordinaten, die du einträgst), Spotify über dein Music Assistant, die Server von
  TimeTree, wenn du den Kalender einschaltest (E-Mail und Passwort gehen nur dorthin), und GitHub beim
  Installieren und Aktualisieren sowie höchstens zweimal am Tag, solange die Einstellungsseite offen ist, um nach einer
  neuen Version zu sehen (abschaltbar). An den Autor dieses Projekts geht nichts; es gibt keine Telemetrie.
- Die Einstellungsseite nutzt einfaches `http` im eigenen Netz; siehe
  [docs/de/einstellungen.md](docs/de/einstellungen.md).

## Dank

techo5-openhab baut auf [TECHO5](https://github.com/HuskerMinion/techo5) und dessen Mitwirkenden auf: das
Linux-System auf dem Show, der Geräte-Daemon, von dem `echod/` in diesem Projekt eine Kopie ist (Release
v1.6.84, fast unverändert außerhalb von `echod/reloaded/` und `echod/cmd/reloaded*/` bis auf den Modulpfad in
den Imports, `github.com/patrik-dev/techo5-openhab/echod`; siehe [UPSTREAM.md](UPSTREAM.md)), das
Weckwort, der Ton
und die Installer. TECHO5 wiederum ist aus [EchoLocal](https://github.com/ygelfand/echolocal) von Yuri
Gelfand entstanden und enthält Code aus echo-dot-assist und anderen Projekten. Deren Lizenzen und Hinweise
stehen in [NOTICE](NOTICE). Danke!

## Haftungsausschluss

Dies ist ein Hobbyprojekt. Es steht **in keiner Verbindung zu Amazon, TECHO5 oder openHAB** und wird von
ihnen nicht unterstützt. techo5-openhab ist eine inoffizielle Ergänzung zu TECHO5: **Fehler bitte hier in
den Issues dieses Repositorys melden, nicht bei TECHO5.** „Amazon“, „Echo“, „Echo Show“ und „Alexa“ sind
Marken der Amazon.com, Inc. oder verbundener Unternehmen; „Alexa“ dient hier nur als Name des Weckworts. TECHO5 braucht einen entsperrten
Echo; das Entsperren beendet die Garantie und kann das Gerät unbrauchbar machen. Andere Namen (Google, Gemini,
Spotify, Dahua, …) sind Marken ihrer Inhaber. Die Nutzung dieser
Software geschieht auf eigenes Risiko und ohne jede Gewährleistung (siehe Lizenz). Sicherheitsprobleme:
[SECURITY.md](SECURITY.md).

## Lizenz

MIT, siehe [LICENSE](LICENSE). Der aus TECHO5 und EchoLocal übernommene Code behält deren MIT-Lizenzen und
Urheberrechtsvermerke ([NOTICE](NOTICE)).
