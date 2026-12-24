[English](../en/guide.md) · **Deutsch**

# Anleitung

**Die Anleitung für den Alltag steht auf der Webseite des Show unter Hilfe.** Dort sind Bedienung,
Einstellungen, Musik sowie Betrieb und Notweg beschrieben, und das **?** neben jedem Abschnitt der Seite
öffnet die passende Erklärung. So öffnest du die Seite: am Show oben in der Seitenleiste das **Zahnrad**
antippen, die Adresse unter „Webseite“ im Browser eingeben (oder den QR-Code scannen) und mit dem
angezeigten Code anmelden. Die Hilfe lässt sich auch ohne Anmeldung lesen.

Hier steht, was die Webseite nicht zeigen kann: was am Rechner zu tun ist. Die Befehle gibst du im Ordner
des Repositorys ein; `--host` und `--key` wie bei der [Installation](installation.md).

## Kurz: so bedienst du den Show

- **Sprechen:** „Alexa“, dann der Wunsch, etwa „Mach das Licht im Flur an“, „Stell einen Timer auf zehn
  Minuten“, „Spiel SWR3“. Endet die Antwort mit einer Frage, antwortest du ohne neues „Alexa“.
- **Wetter:** „Wie wird das Wetter morgen?“ – heute und die nächsten sechs Tage, nur am eingestellten Ort.
- **Bedienfeld:** Kacheln antippen schaltet, Halten öffnet das Detailblatt, Wischen blättert. Siehe
  [Bedienfeld](bedienfeld.md).
- **Zahnrad:** Helligkeit, Lautstärke, Nachtmodus und die Anmeldung zur Webseite. Siehe
  [Einstellungen](einstellungen.md).
- **Musik:** Radio, Spotify über Music Assistant, AirPlay vom Handy. Siehe [Musik](musik.md).
- **Kalender:** Mit TimeTree (inoffiziell, nur lesend) zeigt der Show eure Termine auf der Kalender-Seite ganz
  hinten im Bedienfeld und beantwortet Fragen wie „Was steht morgen an?“. Siehe [TimeTree](timetree.md).

## Wenn die Webseite nicht aufgeht

Die Seite gibt es nur, solange reloaded läuft (nicht, wenn TECHO5 übernommen hat). Am Rechner im Browser
`http://<Adresse des Show>:8181/` öffnen. Geht der Touchscreen nicht und kommst du nicht an den Code,
meldest du dich mit dem **API-Token** an („Mit API-Token anmelden“).

Läuft gerade TECHO5, zeigt dir `install.py status`, warum (Zeile `fallback`).

## Wenn etwas hakt (am Rechner)

Was beim Start passiert ist (Aufpasser, Rückfall-Grund, Startschleifen-Zählung, Absturzprotokoll):

```sh
python3 tools/install.py logs --boot --host show.local --key ~/.ssh/id_ed25519
```

Das normale Protokoll von reloaded (`--follow` folgt ihm):

```sh
python3 tools/install.py logs --host show.local --key ~/.ssh/id_ed25519
```

Für einen Fehlerbericht reicht meist ein Ausschnitt dieser beiden Ausgaben. Lies ihn vorher durch:
Item-Namen können darin vorkommen, Tokens und Schlüssel nicht.

### reloaded zurückholen, nachdem TECHO5 übernommen hat

Nach einer Absturzserie oder einem TECHO5-Update versucht es reloaded beim nächsten Einschalten von selbst
wieder. Nach einer Startschleife (auch nach dem Notweg mit dem Stecker) bleibt TECHO5, bis du reloaded
erneut einrichtest:

```sh
python3 tools/install.py install --host show.local --key ~/.ssh/id_ed25519
```

Die Konfiguration bleibt dabei erhalten.

### Zurück zu TECHO5, bis zum nächsten Neustart

```sh
python3 tools/install.py restore --host show.local --key ~/.ssh/id_ed25519
```

### Dauerhaft zurück zu TECHO5

```sh
python3 tools/install.py uninstall --host show.local --key ~/.ssh/id_ed25519
```

Danach läuft TECHO5 auch nach jedem Neustart. Konfiguration und Protokolle bleiben auf dem Show; mit
`--purge` werden sie gelöscht.

### Neue Version aufspielen

Auf der Einstellungsseite unter **Updates** mit „Jetzt aktualisieren“, oder am Rechner:

```sh
git pull
python3 tools/install.py update --host show.local --key ~/.ssh/id_ed25519
```

## Weiterführend

- [Installation](installation.md): alle Befehle und Optionen des Installers
- [Betrieb](betrieb.md): Start beim Einschalten, Rückfall auf TECHO5, Notweg, Protokolle
- [Einstellungen](einstellungen.md): Webseite und Zahnrad
- [Bedienfeld](bedienfeld.md): Kacheln, Gesten, Nacht
- [Musik](musik.md), [Radio](radio.md), [Music Assistant](music-assistant.md), [TimeTree](timetree.md)
- [HTTP-Schnittstelle](api.md), [openHAB-Regeln](openhab-regeln.md), [Kamera](kamera.md)
- [Gemini](gemini.md): Schlüssel, Modelle, Limits
