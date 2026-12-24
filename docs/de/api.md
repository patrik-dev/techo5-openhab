[English](../en/api.md) · **Deutsch**

# HTTP-Schnittstelle

Das Gerät nimmt auf **Port 8181** Anfragen von openHAB (oder `curl`) entgegen. Die Schnittstelle ist
nur aktiv, wenn in der Gerätekonfiguration (`api.token`) ein Token steht; ohne Token ist sie aus.
Beispielregeln für openHAB stehen unter [openHAB-Regeln](openhab-regeln.md).

## Anmeldung

Jede Anfrage braucht den Header `Authorization: Bearer <TOKEN>`. Den Token erzeugt die Einstellungsseite
(**API-Token**, „API-Token neu erzeugen“); er hat mindestens 32 Zeichen und steht auf dem Show nur in
`config.json` (Modus 0600). Ohne oder mit falschem Token
antwortet das Gerät mit `401` und `WWW-Authenticate: Bearer`.

Grenzen: Body höchstens 8 KiB, höchstens 10 Anfragen pro Sekunde (darüber `429`). Anfragen ohne oder
mit falschem Token haben eine eigene Grenze von ebenfalls 10 pro Sekunde: eine Flut von Fehlversuchen
bremst die Anfragen von openHAB nicht aus. Abgelehnte Anfragen (`401`, `429`) stehen nur im
Debug-Log.

## Ansage

`POST /api/announce`

```sh
curl -X POST http://show.local:8181/api/announce \
  -H "Authorization: Bearer <TOKEN>" -H "Content-Type: application/json" \
  -d '{"text":"Die Waschmaschine ist fertig.","volume":5,"banner":true,"doorbell":false}'
```

| Feld | Bedeutung |
|---|---|
| `text` | Pflicht, nach dem Kürzen von Leerraum höchstens 500 Zeichen |
| `volume` | 0 bis 10; 0 oder weggelassen = Lautstärke aus der Konfiguration |
| `banner` | `true`: zusätzlich als Banner einblenden |
| `doorbell` | `true`: Einzige Wirkung: in der Ruhezeit ertönt der Gong trotzdem, wenn `announce.ring_in_quiet` an ist (sonst nur Banner). Sonst ändert das Feld nichts. |

Antwort `202`: die Ansage ist eingereiht. Unbekannte Felder führen zu `400`.

Eine Ansage, die nicht gesprochen wird (Ruhezeit, Sprachrunde läuft zu lange, Kontingent aufgebraucht, keine Sprache), zeigt immer ihr Banner, auch bei `"banner":false`.

Sprechen darf der Text bis 500 Zeichen lang sein; das Banner zeigt höchstens ca. 5 Zeilen (ca. 130 Zeichen) und schneidet längeren Text mit „…“ ab.

## Kamera (Klingelbild)

`POST /api/camera` zeigt die Kamera aus der Konfiguration; `seconds` ist optional (0 oder
weggelassen = `view_seconds` der Kamera, höchstens 600).

```sh
curl -X POST http://show.local:8181/api/camera \
  -H "Authorization: Bearer <TOKEN>" -H "Content-Type: application/json" \
  -d '{"name":"haustuer","seconds":60}'
```

Antwort `202`, sofort (das Bild baut sich danach auf). Unbekannter Name: `404`. Ohne Bildschirm (Anzeige ließ sich nicht öffnen): `503`. Nur wenn dabei eine *andere* geöffnete Kamera ersetzt wird, kann die Antwort bis zu 2 Sekunden dauern.

`POST /api/camera/close` schließt das Bild, Antwort `204`.

```sh
curl -X POST http://show.local:8181/api/camera/close -H "Authorization: Bearer <TOKEN>"
```

### Alternative: Auslöse-Item (ohne Regel in openHAB)

Statt einer Regel, die `POST /api/camera` aufruft, kann jede Kamera ein optionales **Auslöse-Item** haben
(`cameras.<name>.trigger_item`, auf der Konfigurationsseite unter **Kameras** wählbar). Erlaubt sind
nur Items vom Typ **Switch**. Wechselt das Item auf `ON` (von `OFF`, `NULL` oder `UNDEF`), zeigt der Show
diese Kamera für ihre `view_seconds`, genau wie `POST /api/camera` ohne `seconds`: gleiche Priorität, gleiches
Verhalten nachts und in der Ruhezeit, ein erneutes Auslösen während das Bild läuft verlängert es nur.

- Nur der Wechsel auf `ON` löst aus. Bleibt das Item `ON`, kommt das Bild nicht erneut. Der Zustand beim Start
  von reloaded und nach einer Wiederverbindung zu openHAB löst nie aus.
- Der Show liest das Item nur über den Ereignis-Stream, den das Bedienfeld ohnehin offen hält (keine zweite
  Verbindung). Er sendet dem Item **nie** einen Befehl, setzt es also auch nicht auf `OFF` zurück; das
  übernimmt openHAB (z. B. ein Item mit `expire`).
- Beim Speichern prüft die Seite, ob openHAB das Item kennt und ob es ein Switch ist („Das Item gibt es
  nicht“, „Nur Schalter (Switch) sind erlaubt“), und zwar nur neue oder geänderte Auslöse-Items: Ein Item, das
  in openHAB inzwischen fehlt, blockiert keine andere Änderung. Ist openHAB dabei nicht erreichbar, wird es
  ungeprüft gespeichert; reloaded prüft es beim Start und schreibt einen Fehlbefund ins Log (nur den Kameranamen).
- Mehrere Kameras haben je ihr eigenes Auslöse-Item. Zwei Kameras mit demselben Item lehnt die Seite ab („Dieses
  Item löst schon die Kamera „…“ aus“). `POST /api/camera` funktioniert unverändert weiter.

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

`speaking` ist `true`, solange eine Sprachrunde läuft (vom Weckwort bis zum Ende der Antwort und des
Rückfragefensters) oder eine Ansage gesprochen wird. `camera_open` ist `true`, solange das Kamerabild
offen ist.

`music` zeigt den Musikspieler: `source` ist `radio`, `airplay` oder leer (nichts aktiv); `playing` ist
`false`, wenn nichts läuft oder die Musik pausiert ist (Titel bleiben dann stehen); `station` gibt es nur
beim Radio; `title`/`artist` sind beim Radio der ICY-Titel (bei HLS leer), bei AirPlay Titel und Künstler;
`sender` (nur bei AirPlay) ist der Name, den der Absender sich selbst gibt, bereinigt zum Anzeigen; `from_ma` ist
`true`, wenn Music Assistant der Absender ist (fehlt, wenn nicht);
`volume` ist die Lautstärke 0 bis 10 (Musik und Antworten, siehe [Musik](musik.md)); `error` sagt als
deutscher Satz ohne Adressen, warum die Musik zuletzt von selbst endete (z. B. „Der Sender ist gerade nicht
erreichbar.“), und ist leer nach „Stopp“, bei einem neuen Start und solange Musik läuft.

`airplay` zeigt den AirPlay-Empfänger: `enabled` (in der Konfiguration an), `running` (läuft gerade), `mode`
(`airplay2` oder `classic`, der laufende bzw. zuletzt gestartete Empfänger), `classic_available` (das klassische
Programm gibt es auf diesem Show) und `error` (deutscher Satz ohne Namen und Adressen, leer wenn alles gut ist).
Der Block fehlt, wo der Dienst keinen Empfänger hat.

`music_assistant` zeigt die Verbindung zu Music Assistant: `configured` (Adresse und Token stehen in der
Konfiguration), `reachable` (die letzte Frage wurde beantwortet), `player_found` (MA kennt den Show als
Lautsprecher) und `error` (deutscher Satz zum letzten Fehler, nie Adresse, Token oder Text von MA). Der Block
fehlt, wo der Dienst keinen hat. Adresse und Token stehen nie im Status.

`techo5` nennt die TECHO5-Version auf dem Show (`version`, leer, wenn sie sich nicht lesen ließ) und ob
reloaded mit ihr getestet ist (`supported`). `openhab` steht nur da, solange keine openHAB-Adresse eingetragen
ist, und hat dann den Wert `"not_configured"`.

## Fehlercodes

| Code | Ursache |
|---|---|
| 400 | kaputtes JSON, unbekanntes Feld, leerer oder zu langer Text, `volume` außerhalb 0 bis 10 |
| 401 | Token fehlt oder falsch |
| 404 | unbekannte Kamera oder unbekannter Pfad |
| 405 | falsche Methode |
| 413 | Body größer als 8 KiB |
| 429 | mehr als 10 Anfragen pro Sekunde (mit bzw. ohne gültigen Token getrennt gezählt) |
| 500 | interner Fehler (ohne Details) |
| 503 | Ansage-Warteschlange voll |

Die Fehlerantworten enthalten nur einen kurzen Text in der eingestellten Sprache (hier deutsch), nie Zugangsdaten.

## Webseite (Einstellungen)

Auf demselben Port 8181 liefert das Gerät die Einstellungsseite aus (`GET /`, ausgeschaltet mit
`web.enabled: false`). Sie hat eigene Routen unter `/web/` und wird mit einem Anmeldecode oder dem API-Token
bedient, nicht mit dem `Authorization`-Header. Die Routen von `/api` oben bleiben unverändert. Eine Anleitung für
Menschen steht unter [Einstellungen](einstellungen.md); hier nur die Übersicht für Entwickler.

| Route | Zweck |
|---|---|
| `GET /help/bedienung.md`, `einstellungen.md`, `musik.md`, `betrieb.md` | Hilfetexte (Markdown, ohne Anmeldung, wie die Seite selbst) |
| `POST /web/login` | Anmelden mit Code oder API-Token, setzt den Sitzungs-Cookie |
| `POST /web/logout` | Abmelden |
| `GET /web/session` | Prüft die Sitzung, liefert das Kontroll-Token gegen Fremdaufrufe (CSRF) |
| `GET /web/config`, `PUT /web/config` | Konfiguration lesen und speichern (Geheimnisse nie im Klartext) |
| `POST /web/api-token` | Neuen API-Token erzeugen (wird nur einmal gezeigt) |
| `GET /web/items`, `/web/models`, `/web/icons` | Hilfslisten für die Seite (Items, Modelle, Symbole) |
| `GET /lang.js` | Texte der Seite in der eingestellten Sprache |
| `GET /web/share`, `POST /web/share/code`, `/join`, `/leave` | gemeinsame Einstellungen: Stand, Code erzeugen, mit `{"code":"…"}` verbinden, trennen |
| `GET /web/update`, `/web/diagnose`, `/web/translation` | neue Version, Diagnosebericht, Stand der Übersetzung |
| `POST /web/update/look`, `/start`, `/all`, `GET /web/update/house` | sofort nachsehen, mit `{"version":"v1.2.3"}` installieren (nur die neueste), alle Geräte der Gruppe, deren Stand |
| `POST /web/restart` | Neustart des Dienstes anfordern |
| `POST /web/fallback/clear` | Den Hinweis „Zuletzt hat TECHO5 übernommen“ löschen („Gelesen“): entfernt nur die Fallback-Datei der Show (fehlt sie, gilt das als erledigt); Antwort `{"cleared":true}`, `500` bei einem Fehler, `503` ohne Daemon-Anbindung. Kein Body, kein Pfad aus der Anfrage |
| `POST /web/ma/test` | Verbindung zu Music Assistant testen (siehe unten) |
| `GET /web/ma/groups` | Lautsprecher und feste Gruppen des gespeicherten Music Assistant: `{"speakers":[{"id","name","available","fits"}],"groups":[{"id","name","members","playing"}]}`; `404` ohne Einrichtung |
| `POST /web/ma/group` | Eine Gruppe ändern: `{"action":"create"\|"change"\|"remove","id","name","members"}`; Antwort wie `GET /web/ma/groups`. `400` bei ungültigem Namen oder unter zwei Lautsprechern, `409`, wenn Gruppe oder Lautsprecher nicht passen, `502`, wenn Music Assistant ablehnt oder nicht antwortet |

**`POST /web/ma/test`** (Sitzung, Origin und CSRF-Kopfzeile wie jede Änderung, Body höchstens 4 KiB, ein Test je
Sitzung alle 2 s, sonst `429`): Body `{"url":"…","token":"…","player":"…"}`, jedes Feld darf leer sein und
bedeutet dann den gespeicherten Wert. Der gespeicherte Token geht nur an denselben Server; bei einer neuen Adresse
ohne neuen Token antwortet die Route mit `400` am Feld `music_assistant.token`, bei einer ungültigen oder
öffentlichen Adresse mit `400` am Feld `music_assistant.url` (der eingegebene Wert wird nie wiederholt). Die
Antwort ist `{"ok":bool,"sentence":"…","version":"…","player_found":bool}`: `sentence` ist ein fester deutscher
Satz („Verbunden mit Music Assistant …“, „… nicht erreichbar.“, „Der Token wird abgelehnt.“), nie Adresse, Token
oder Text von MA. Das ganze Testen hat 6 s Zeit. Es speichert nichts.

Schutz: Die Seite lehnt fremde Herkunft (`Origin`) und fremde Rechnernamen (`Host`, gegen DNS-Rebinding) ab; jede
Änderung braucht zusätzlich die CSRF-Kopfzeile. Falsche Anmeldungen und Fehlversuche werden gemeinsam begrenzt
(`429`). Fehlermeldungen enthalten nur kurze Texte in der eingestellten Sprache, nie Zugangsdaten.

`POST /share` ist nur für verbundene Geräte untereinander: Anfrage und Antwort sind verschlüsselt, alles andere bekommt `403`.
