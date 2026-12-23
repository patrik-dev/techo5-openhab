[English](../en/music-assistant.md) · **Deutsch**

# Music Assistant für den Show einrichten

Ziel: Spotify-Musik läuft über Music Assistant (MA) auf einem kleinen Server im Heimnetz und wird per
AirPlay auf dem Show ausgegeben. Der Show selbst spielt Spotify nicht direkt ab. Music Assistant ist
optional: Radio und AirPlay vom Handy gehen auch ohne; nur die Sprachsuche nach Liedern und Künstlern
braucht es.

Stand: Dezember 2026, Music Assistant 2.11.1 (stabil). Die Angaben folgen der offiziellen Doku unter
music-assistant.io und docs.docker.com. Läuft bei dir schon ein Music Assistant (zum Beispiel als Add-on
oder Container), springe zu [Abschnitt 3](#3-spotify-mit-soloist).

Platzhalter in spitzen Klammern (`<IP-des-Servers>`) ersetzt du durch deine eigenen Werte.

## 1. Server: Debian-VM anlegen

Ein Beispiel mit einer VM (etwa in Proxmox); jeder Linux-Rechner mit Docker im selben Netz geht ebenso.

- Betriebssystem: Debian 12 (Bookworm) oder 13 (Trixie), **64 Bit**.
- Ressourcen: 2 vCPU, 2 bis 3 GB RAM (MA verlangt mindestens 2 GB), ca. 16 GB Disk.
- Netzwerk: Bridge direkt ins Heimnetz, **dasselbe Netz wie der Show**, kein VLAN dazwischen. MA,
  Spotify-App und Player müssen im selben flachen Netz sein, sonst klappt die Erkennung (mDNS) nicht.
- Feste IP: im Router eine DHCP-Reservierung für die MAC-Adresse der VM anlegen.

Alternative LXC-Container (Proxmox): geht, aber Docker braucht dort die Optionen **nesting** und
**keyctl** (Container > Optionen > Features). Ohne diese startet Docker nicht zuverlässig. Eine VM ist
weniger fummelig.

Prüfen: Auf der VM zeigt `ip a` die reservierte Adresse; `ping <IP-des-Show>` funktioniert.

## 2. Docker installieren und Music Assistant starten

Auf der VM (als Benutzer mit sudo):

```bash
sudo apt update
sudo apt install ca-certificates curl
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
sudo chmod a+r /etc/apt/keyrings/docker.asc

sudo tee /etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/debian
Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF

sudo apt update
sudo apt install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo docker run hello-world
```

Prüfen: `hello-world` meldet „Hello from Docker!“.

Ordner und Compose-Datei anlegen:

```bash
mkdir -p ~/music-assistant/data
cd ~/music-assistant
nano docker-compose.yml
```

Inhalt:

```yaml
services:
  music-assistant-server:
    image: ghcr.io/music-assistant/server:latest
    container_name: music-assistant-server
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./data:/data
    environment:
      - LOG_LEVEL=info
```

`latest` ist die stabile Version. `network_mode: host` ist Pflicht (sonst funktionieren Player-Erkennung und
AirPlay nicht). Der Wechsel zwischen `latest` und `beta` per Tag ist nicht vorgesehen; bleib bei `latest`.

Starten:

```bash
sudo docker compose up -d
sudo docker compose logs -f
```

Prüfen: Im Browser `http://<IP-des-Servers>:8095` öffnen und den Admin-Benutzer anlegen (Name und Passwort
selbst wählen, nirgends teilen).

Falls eine Firewall auf der VM läuft, müssen TCP 8095 (Web/API), 8097 (Audio-Stream) und 39831
(AirPlay-Rückkanal, ggf. bis 49830) offen sein. Auf einer frischen Debian-VM ist das normalerweise nicht
nötig.

## 3. Spotify mit Soloist

Voraussetzung: Spotify **Premium** (Duo/Family gehen, Free nicht).

Wichtig: Spotify muss in MA als **Musikanbieter** (Music Provider) eingerichtet sein, mit der Engine
**Soloist**. Das Plugin „Spotify Connect“ allein reicht nicht: Es macht MA nur zum Lautsprecher in der
Spotify-App, kann aber weder suchen noch Titel abspielen, und genau das braucht die Sprachsuche des Show.

1. In MA: Einstellungen > Musikanbieter > Spotify hinzufügen (unter den **Musikanbietern**, nicht unter den
   Plugins).
2. Engine **Soloist** (offiziell von Spotify, Standard) wählen und dem Download zustimmen. MA lädt Soloist
   selbst und aktualisiert es automatisch.
3. API-Key erzeugen: MA verweist auf die Soloist-API-Key-Seite bei developer.spotify.com. Dort anmelden und
   „Generate API Key“ wählen. Das Spotify-Passwort gibst du MA nie.
4. Optional, empfohlen bei großer Bibliothek: Haken bei „Use my own Spotify developer key (advanced,
   optional)“ und die **Client ID** deiner eigenen Spotify-Developer-App eintragen. In dieser App im
   Spotify-Dashboard ist die einzige wichtige Einstellung die **Redirect URI**, exakt:
   `https://music-assistant.io/callback`. (Bis zu 5 Spotify-Konten können eine App nutzen; der App-Besitzer
   braucht Premium.)
5. Koppeln: In der Spotify-App (Handy oder PC, **dasselbe Konto**, **dasselbe Netz**) irgendeinen Titel
   abspielen, auf das Lautsprecher-Symbol tippen und **„Music Assistant Pairing“** wählen. Die Einrichtung
   läuft danach von selbst weiter.

Prüfen: In MA etwas aus Spotify suchen und im Web-Player von MA (Browser, „Dieses Gerät“) abspielen; der
Titel läuft.

Hinweise: Pro Konto läuft gleichzeitig nur ein Stream. In der Spotify-App taucht während der Wiedergabe
„Music Assistant Playback“ auf; dort nicht pausieren oder überspringen, sondern in MA bedienen. Der erste
Titel einer Warteschlange startet etwas langsamer.

## 4. AirPlay-Player

In MA: Einstellungen > Player > Player-Unterstützung. AirPlay ist bei Neuinstallationen schon aktiv; sonst
„Player-Unterstützung hinzufügen“ > AirPlay. AirPlay-Geräte erscheinen automatisch, meist innerhalb einer
Minute.

**Der Show erscheint dort erst, wenn reloaded darauf läuft und AirPlay an ist** (Einstellungsseite, Karte
**AirPlay**). Der Name entspricht dem AirPlay-Namen des Show.

**Doppelter oder alter Eintrag:** Wurde der Show früher schon einmal von MA gefunden, kann dort ein zweiter,
veralteter Player stehen, der nicht mehr antwortet. Lösche ihn in MA unter Einstellungen > Player (Player
öffnen > Zahnrad > Player entfernen). Der aktuelle erscheint von selbst wieder, solange der Show läuft. Ist
der Name nicht eindeutig, trag auf der Einstellungsseite des Show unter Music Assistant > Erweitert die
Player-Kennung ein.

**Mehrere Geräte und Gruppen:** Jedes Gerät mit reloaded (Show, Dot) erscheint als eigener Player; Adresse und
Token (Abschnitt 5) trägst du auf jedem ein. Eine Gruppe legst du auf der Konfigurationsseite unter
**Lautsprecher-Gruppen** an (oder in MA unter Einstellungen > Player mit dem Anbieter „Sync Group Player“).
Ihr Name ist der, den du sprichst.

**In der Spotify-App:** Im Plugin „Spotify Connect“ unter „Connected players“ jeden Player und jede Gruppe
auswählen, die dort erscheinen soll. Sie heißen in der App zum Beispiel „Echo Dot | Music Assistant“.

## 5. Adresse und Token für den Show

1. In MA: Einstellungen > Profil > Sicherheit > langlebiges Zugriffstoken (long-lived access token)
   erstellen. Das Token wird nur einmal angezeigt.
2. Die Einstellungsseite des Show öffnen (Zahnrad am Gerät, Code eingeben) und unter **Music Assistant** die
   Adresse (`http://<IP-des-Servers>:8095`) und das Token eintragen. **Speichern**.
3. Das Token ist wie ein Passwort: nicht im Chat, nicht per Mail, nicht in ein Repository. Ändert sich die
   Adresse, musst du das Token neu eingeben (der Show schickt es nie an eine neue Adresse).

Prüfen: Auf der Einstellungsseite, Karte **Music Assistant**, **Verbindung testen** drücken. Die Antwort sagt
in einem Satz, ob MA erreichbar ist, ob das Token gilt und ob MA den Show als Lautsprecher kennt. Danach
zeigt `/api/status` unter `music_assistant` `reachable` und `player_found` als `true`.

## 6. Pflege und Fehlersuche

**Update** (auf der VM, im Ordner `~/music-assistant`):

```bash
sudo docker compose pull
sudo docker compose up -d
```

**Backup:** Alles Wichtige liegt in `./data`. Container stoppen (`sudo docker compose down`), den Ordner
`data` kopieren (oder die VM-Sicherung nutzen), wieder starten. Die Datenbank nicht zwischen stabiler und
Beta-Version kopieren.

**Fehlersuche**

- Show wird als Player nicht gefunden: gleiches Netz, kein VLAN? Läuft der Container mit
  `network_mode: host`? mDNS im Router/Switch nicht blockiert? Firewall: TCP 39831 offen? Läuft reloaded
  auf dem Show, und ist AirPlay an?
- Lautstärke springt nach ein paar Sekunden zurück: Der Show erreicht den AirPlay-Rückkanal (TCP 39831)
  nicht.
- Kopplung „Music Assistant Pairing“ erscheint nicht oder schlägt fehl: ein anderes Gerät probieren (z. B.
  Handy statt PC), dasselbe Spotify-Konto und Netz sicherstellen. Bei Docker meldet sich MA zum Teil mit
  einer intern nicht erreichbaren Adresse; ein anderes Gerät hilft meist.
- Spotify-Konto läuft schon woanders: Soloist übernimmt je nach Einstellung „Take over playback“ oder
  meldet, wo es läuft.
- Logs ansehen: `sudo docker compose logs --tail 200` (live: `-f`). In MA lässt sich unter Einstellungen >
  Core > Log-Level auf `debug` stellen.
- Allgemein zur Erkennung: die Netzwerk-/Discovery-Checkliste unter music-assistant.io.

Quellen: music-assistant.io/installation, /music-providers/spotify, /player-support/airplay, /api sowie
docs.docker.com/engine/install/debian.
