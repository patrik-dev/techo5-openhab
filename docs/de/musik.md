[English](../en/music.md) · **Deutsch**

# Musik

Die Musik läuft über einen Musikspieler: Es spielt immer nur eine Quelle (Radio, Music Assistant oder
AirPlay); startet eine neue, endet die bisherige. Spotify spielt der Show nicht selbst, sondern über Music
Assistant (Einrichtung: [Music Assistant](music-assistant.md)). Die Musik-Befehle wirken nur auf dem Gerät und
lassen sich rückgängig machen, deshalb brauchen sie keine Freigabe in openHAB.

## Musik per Sprache

Nach „Alexa“ zum Beispiel:

| Gesagt | Werkzeug | Was passiert |
|---|---|---|
| „Spiel SWR3“ | `radio_play{name}` | Favorit mit diesem Namen, sonst Sendersuche bei Radio-Browser |
| „Spiel Yesterday von den Beatles“ / „Spiel die Beatles“ (auch „auf Spotify“) | `song_play{track, artist}` | Music Assistant (MA) sucht und spielt es auf dem Show, siehe unten |
| „Pause“ / „Fortsetzen“ | `music_pause` / `music_resume` | Die Musik anhalten bzw. fortsetzen; läuft nichts, antwortet der Show nur, dass es nichts zu pausieren gibt |
| „Nächstes Lied“ | `music_next` | Beim Radio sagt der Show, dass das nicht geht; bei einem Handy als Absender „Nächstes Lied geht hier nur am Handy.“ |
| „Stopp“ | `music_stop` | Musik aus |
| „Lauter“ / „Leiser“ | `volume_set{delta: +1/-1}` | Eine Stufe; nie auf 10 ohne genannten Wert |
| „Lautstärke 3“ | `volume_set{level: 3}` | Lautstärke 0 bis 10 |
| „Was läuft gerade?“ | `music_now` | Sender und Titel (Radio) bzw. Titel und Künstler |

„Weiter“ heißt bei pausierter Musik fortsetzen.

Jede Antwort sagt, was tatsächlich passiert ist: „spielt jetzt: …“, oder bei einem Fehler, was weiter
läuft bzw. „nichts wird abgespielt“. Ein Sender gilt erst als spielend, wenn sein erster Ton da ist: Der
Show wartet darauf höchstens 1,5 s; fällt der Sender vorher aus, kommt der Fehlersatz, dauert es länger,
heißt es „startet: …“.

**„Stopp“ und Timer:** Klingelt ein Timer, beendet „Alexa, stopp“ nur das Klingeln, die Musik läuft weiter;
ein zweites „Alexa, stopp“ beendet die Musik. Ein offenes Rückfragefenster (Antwort ohne Weckwort) wird
geschlossen, sobald ein Timer zu klingeln beginnt, damit ein „Stopp“ darin nicht die Musik statt des Timers
trifft.

**Mehrdeutig:** Passen mehrere Sender (kein Favorit, kein Sender genau dieses Namens), spielt der Show
nichts. Bis zu drei Kandidaten gehen an das Sprachmodell zurück, und es fragt nach, welcher gemeint ist.

**Lautstärke:** Eine Lautstärke für Musik, Antworten und Gerätetöne; Ansagen haben ihre eigene. Lautstärke 0
schaltet nur Musik und Antworten stumm: Timer-Klingeln und Weckwort-Gong spielen immer mindestens auf
Stufe 3. Während einer Sprachrunde, einer Ansage oder eines Timer-Klingelns wird die Musik leiser gestellt,
nicht pausiert.

## Spotify über Music Assistant

Music Assistant (MA) auf einem Server im Heimnetz holt die Musik von Spotify (oder aus deiner Mediathek) und
schickt sie per AirPlay an den Show. Einrichten: [Music Assistant](music-assistant.md).

- **Suchen:** „Spiel <Lied> von <Künstler>“ sucht in MA. Mit Titel und Künstler zählt der erste Treffer
  dieses Künstlers (Groß-/Kleinschreibung und Akzente egal); gibt es keinen, nennt der Show bis zu drei
  Treffer und fragt nach, statt zu raten. Nur ein Künstler: MA spielt ihn und wählt die Lieder selbst.
- **Erst suchen, dann umschalten:** Das Radio läuft weiter, bis der Ton von MA wirklich ankommt. Findet MA
  nichts oder ist es nicht erreichbar, spielt das Radio einfach weiter. „Spielt jetzt: …“ sagt der Show,
  wenn der Ton binnen weniger Sekunden da ist, sonst „startet: …“.
- **Wer ist Absender:** Meldet MA, dass sein Show-Player spielt oder pausiert, gehen Pause, Fortsetzen,
  Nächstes und Stopp an MA; der Show wartet bis 1 s auf die Bestätigung („Pause angefordert.“, wenn sie noch
  fehlt). Spielt dagegen ein anderer Absender (zum Beispiel ein iPhone), gelten Pause und Fortsetzen nur
  lokal (der Ton wird stumm, der Absender sendet weiter), „Nächstes“ geht nicht, und Stopp verwirft den Ton
  dieses Absenders bis zum Ende seiner Verbindung.
- **Stopp bei MA:** MA wird gestoppt, und der Show verwirft den Rest-Ton nur kurz (bis MA „steht“ meldet,
  höchstens 5 s). So bleibt ein späterer Start aus der MA-App nicht stumm, auch wenn MA die
  AirPlay-Verbindung offen lässt.
- **Radio während MA spielt:** Das Radio übernimmt, MA wird im Hintergrund angehalten.

Sätze, wenn etwas fehlt:

| Ursache | Satz |
|---|---|
| Adresse oder Token fehlt | „Music Assistant ist noch nicht eingerichtet.“ |
| MA antwortet nicht | „Music Assistant ist gerade nicht erreichbar.“ |
| Token abgelehnt | „Music Assistant lehnt den Zugang ab – trag den Token auf der Webseite neu ein.“ |
| Show nicht als Lautsprecher in MA | „Music Assistant findet den Show nicht als Lautsprecher.“ |
| AirPlay am Show aus | „AirPlay ist auf dem Show ausgeschaltet.“ |
| Nichts gefunden | „Dazu habe ich nichts gefunden.“ |
| MA meldet einen Fehler | „Music Assistant hat einen Fehler gemeldet.“ |
| Fremder Absender, „Nächstes“ | „Nächstes Lied geht hier nur am Handy.“ |

## AirPlay vom Handy

iPhone, Mac und jedes andere AirPlay-Gerät im WLAN sehen den Show unter seinem AirPlay-Namen (Einstellungen,
Karte „AirPlay“) und können Musik darauf abspielen, **ohne Passwort und auch Gäste im WLAN**. Die Musik läuft
nachts wie das Radio. Der Show nimmt immer nur eine Quelle: Startet das Handy, endet das Radio; startet das
Radio, endet die AirPlay-Wiedergabe.

AirPlay 2 läuft mit shairport-sync und nqptp als eigener Benutzer (nicht als root). Dafür öffnet reloaded
eine Tür in der Firewall von TECHO5, nur solange AirPlay 2 läuft; mit AirPlay aus, im klassischen Modus und
beim Zurückgeben an TECHO5 ist sie zu. Nach einem Absturz schließt der nächste Start sie zuerst.

**Lautstärke:** Es gibt weiter eine Lautstärke (0 bis 10). Der Schieber am Handy oder in MA stellt sie
(−30 bis 0 dB gleichmäßig auf 0 bis 10). Den ersten Wert einer neuen Verbindung übernimmt der Show nicht,
denn das ist nur der alte Stand des Absenders (alles in der ersten Sekunde und danach derselbe Wert noch
einmal wird übergangen). Ändert man die Lautstärke am Show (Tasten, Sprache, Player), bleibt der Schieber
beim Absender stehen; AirPlay kann ihn nicht nachführen.

**Player-Quelle:** Oben im Player steht „Music Assistant“, wenn MA sendet, sonst „AirPlay · <Name des
Absenders>“. Titel, Künstler und Albumbild kommen aus dem AirPlay-Datenstrom (Bild nur JPEG oder PNG bis
1 MiB, nie aus dem Netz geladen). Fehlen Titel und Künstler, während MA spielt, holt der Show sie aus MAs
Warteschlange (ohne Bild).

## Favoriten

Auf der Einstellungsseite unter **Musik** (in der Konfiguration `radio.favorites`):

```json
"radio": {
  "favorites": [
    {"name": "SWR3", "url": "https://example.invalid/swr3.mp3"}
  ]
}
```

Ein Favorit, dessen Name passt (ohne Groß/Klein, Umlautschreibung, Leerzeichen, Satzzeichen und ein
führendes „Radio“), wird immer genommen, ohne Radio-Browser zu fragen. Die Adresse muss http oder https sein
und ins Internet zeigen (nicht ins Heimnetz). Einzelheiten zur Suche und Wiedergabe: [Radio](radio.md).

## Fehlersätze

| Ursache | Satz |
|---|---|
| Radiosender nicht erreichbar oder fällt beim Start aus | „Der Sender ist gerade nicht erreichbar.“ |
| Radio-Browser nicht erreichbar | „Die Sendersuche ist gerade nicht erreichbar.“ |
| Sender beim Start abgelöst (z. B. durch AirPlay) | „Inzwischen wurde die Wiedergabe geändert.“ |
| Zeit der Sprachrunde abgelaufen (z. B. bei der Sendersuche) | „Die Zeit ist abgelaufen.“ |

Ein Befehl, dessen Wirkung die Quelle noch nicht gemeldet hat, wird mit dem beantwortet, was angefordert
wurde („Pause angefordert.“, „Fortsetzen angefordert.“, „Nächster Titel angefordert.“); derselbe Satz
erscheint in der Statuszeile des Players.

## Player auf dem Bildschirm

Sobald Musik läuft (auch pausiert), zeigt der Show den Player über dem Bedienfeld:

- links das Albumbild (aus dem AirPlay-Datenstrom; ohne Bild das Quellen-Zeichen auf Glas),
- rechts die Quelle („Radio · SWR3“), der Titel (höchstens zwei Zeilen), der Künstler und eine gelbe
  Statuszeile, die 4 s lang sagt, was angefordert wurde oder was nicht geklappt hat (dieselben Sätze wie bei
  der Sprache),
- darunter Stopp, Wiedergabe/Pause und Nächster Titel (beim Radio blass, ein Tipp tut dort nichts),
- ganz unten die Lautstärke: „−“, zehn Stufen zum Antippen (Stufe 7 antippen = Lautstärke 7), die Zahl und
  „+“.

Titel, Künstler und Sender werden vor dem Zeichnen bereinigt (keine Steuer- oder Richtungszeichen, keine
Zeilenumbrüche); was nicht passt, endet mit „…“.

Der Pfeil oben links legt den Player ab: Das Bedienfeld kommt zurück, die Musik läuft weiter und steht als
Pille links im Bedienfeld. Ein Tipp auf die Pille holt den Player wieder. Abgelegt bleibt er, bis eine
andere Quelle oder ein anderer Sender startet (ein neuer Titel zählt nicht) oder die Musik endet. Endet die
Musik (Stopp), verschwindet der Player. Eine Durchsage, eine Sprachantwort und die Kamera liegen über dem
Player.

## Status

`GET /api/status` (siehe [HTTP-Schnittstelle](api.md#status)) zeigt unter `music`, was läuft: `playing`,
`source` (`radio`, `airplay` oder leer), `station`, `title`, `artist`, `sender` (Name des AirPlay-Absenders),
`from_ma` (MA sendet), `volume` und `error` (warum die Musik zuletzt von selbst endete, als deutscher Satz).
Dazu kommen die Blöcke `airplay` und `music_assistant`.

## Am Gerät gemessen (Dezember 2026)

Mit Music Assistant als Absender:

- Der Show erscheint in MA als AirPlay-Player; der Status zeigt `airplay.running=true`, `mode=airplay2`.
- Vom Befehl an MA bis zum ersten Ton 1,15 bis 1,19 s.
- „Stopp“ in MA beendet die Verbindung, der Player verschwindet sofort.
- Der Regler in MA stellt die Lautstärke des Show; eine neue Verbindung verstellt sie nicht.
- Bei einer Ansage wird die Musik leiser und danach wieder lauter.
- Stürzt shairport-sync ab, startet reloaded es nach etwa 2 s neu; MA spielt dann nicht von selbst weiter.
- Sprachbefehle (Was läuft, Pause, Weiter, Nächstes, Stopp) gehen an MA; „Spiel SWR3“ während MA spielt
  startet das Radio und hält MA an; ein unbekanntes Lied lässt das Radio weiterlaufen; ein falscher Token
  wird auf der Seite und im Status gemeldet, nichts hängt.
- Die Lied- und Künstlersuche braucht Spotify als **Musikanbieter** in MA; das Plugin „Spotify Connect“
  allein findet nichts (siehe [Music Assistant](music-assistant.md#3-spotify-mit-soloist)).
- AirPlay braucht insgesamt nicht mehr Rechenzeit als Radio (die Interpolation ist fest auf `basic`
  gestellt, weil `soxr` fast einen ganzen Kern brauchte).
