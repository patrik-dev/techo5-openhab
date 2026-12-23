# Bedienung

So bedienst du den Echo Show im Alltag: mit der Stimme, am Bildschirm und über das Zahnrad.

## Sprechen

1. „Alexa“ sagen. Ein Gong und „Ich höre …“ zeigen, dass der Show zuhört.
2. Den Wunsch sagen, zum Beispiel „Mach das Licht im Flur an“, „Stell einen Timer auf zehn Minuten“,
   „Spiel SWR3“, „Wie wird das Wetter morgen?“ (heute bis sechs Tage voraus, am Ort unter **Wetter**).
3. Endet die Antwort mit einer Frage, antwortest du einfach, ohne noch einmal „Alexa“ zu sagen.
4. Klingelt ein Timer, sagst du „Alexa, stopp“ oder tippst auf „Stopp“.

Was die Stimme schalten darf, legt openHAB fest (und auf dieser Seite der Abschnitt **Was die Sprache schalten darf**).
Die Befehle für Musik stehen unter [Musik](musik.md#musik-per-sprache). Mit TimeTree beantwortet der Show
auch Fragen zu euren Terminen, etwa „Was steht morgen an?“ oder „Wann ist der Zahnarzt?“.

## Das Bedienfeld

Links steht die **Seitenleiste**: Uhr und Datum, darunter laufende Timer, die Musik-Pille (wenn der Player
abgelegt ist), das Wetter und bis zu drei **Strom-Anzeigen** (Watt, ab 1000 W in kW). Oben in der
Seitenleiste ist das **Zahnrad**.

Rechts stehen die **Kacheln**, 4 × 3 pro Seite (je nach Einstellung auch 3, 4 oder 5 Spalten und 2 oder 3
Zeilen). Punkte unten in der Mitte zeigen, wo man ist: der erste steht für die Radio-Ansicht, die weiteren
für die Kachelseiten, der weiße ist die Seite, die gerade zu sehen ist. Eine eingeschaltete Kachel ist hell,
eine ausgeschaltete Milchglas.

**Namen auf den Kacheln:** Ein langer Name steht auf **zwei Zeilen**. Getrennt wird an Leerzeichen, nach
einem Bindestrich oder nach deutscher Silbentrennung (zuerst zwischen den Teilen eines zusammengesetzten
Worts, etwa „Außen-temperatur“). Was auch dann nicht passt, endet mit „…“. Einen **kürzeren Namen** trägst du
auf dieser Seite bei der Kachel im Feld **Name** ein; er gilt nur auf dem Bedienfeld, openHAB bleibt
unverändert. Siehe [Kacheln](einstellungen.md#kacheln).

## Kacheln bedienen

- **Tippen:** Schalter gehen an oder aus, eine Szene wird ausgelöst. Bis openHAB den neuen
  Zustand meldet, steht „…“ auf der Kachel. Kommt nach 3 Sekunden keine Rückmeldung, erscheint „Keine
  Rückmeldung von openHAB“.
- **Dimmer:** Ein Tipp öffnet das Detailblatt. Dort schaltet **Aus** aus, und **An** stellt die Helligkeit
  wieder her, die der Dimmer zuletzt hatte.
- **Rollladen:** Unten auf der Kachel sind drei Felder ▲ ■ ▼ (hoch, Stopp, runter). Ein Tipp auf den Rest
  der Kachel öffnet das Detailblatt.
- **Halten** (etwa eine halbe Sekunde) öffnet das **Detailblatt**: Dimmer mit Aus, An, −10, +10 und festen Stufen,
  Rollladen mit Richtungen und Stufen, Sollwerte (etwa die Heizung) in Schritten von 0,5 °C. Das Blatt
  schließt mit dem Kreuz, mit einem Tipp daneben oder nach 20 Sekunden ohne Berührung.
- **Wischen** nach links oder rechts blättert die Seiten. Nach einer Minute ohne Berührung kommt Seite 1
  zurück. Auf Seite 1 öffnet ein Wisch nach rechts die Radio-Ansicht (siehe [Radio-Ansicht](musik.md#radio-ansicht)).
  Ist TimeTree eingerichtet, kommt hinter der letzten Kachelseite noch die Kalender-Seite (siehe unten).
- Zahlen, Kontakte und Texte zeigen nur an.
- Kurze Hinweise wie „Nicht freigegeben“ oder „openHAB nicht erreichbar“ erscheinen unten über den Kacheln.
  Ist openHAB länger weg, steht statt der Strom-Anzeigen „openHAB getrennt“.

### Das Schloss auf einer Kachel

Ein **Schloss** heißt: Dieses Gerät darf die Sprachsteuerung nicht schalten, also schaltet es auch das
Bedienfeld nicht. Das legt die Freigabe in openHAB fest (und, falls gesetzt, die Auswahl unter
**Was die Sprache schalten darf**). Änderungen in openHAB wirken nach spätestens 10 Minuten.

## Kalender-Seite

Ist **TimeTree** eingerichtet (siehe [TimeTree (inoffiziell)](einstellungen.md#timetree-inoffiziell)), liegt die
Kalender-Seite ganz hinten: Auf der letzten Kachelseite wischst du nach links, ein Punkt mehr unten zeigt sie an.
Links steht groß der nächste Termin, der noch nicht begonnen hat, unter **Als Nächstes**, mit Tag und Uhrzeit
und darunter, wie bald er kommt, etwa „in 3 Std.“ oder „morgen“. Rechts steht die Liste: zuerst die Termine, die
gerade laufen („läuft bis 18:00“), danach die folgenden, jeweils mit Uhrzeit, Farbpunkt des Kalenders (bei einem
Geburtstag eine Torte) und Titel. Ist der Kalender gerade nicht erreichbar, steht unten „Stand 13:10“ mit dem
Grund, und die zuletzt abgeglichenen Termine bleiben zu sehen.

Auf der Seite zählt nur der Wisch nach rechts: Er führt zurück auf die letzte Kachelseite. Nach einer Minute
ohne Berührung kommt Seite 1 zurück. Termine eintragen kann der Show noch nicht; er liest nur.

## Musik-Player

Läuft Musik, erscheint der Player: Sender oder Titel und Künstler, darunter Stopp,
Wiedergabe/Pause und nächster Titel (nicht beim Radio), ganz unten die Lautstärke in zehn Stufen zum Antippen.
Der Pfeil oben links legt den Player ab: Die Musik läuft weiter und steht als kleine Pille links im
Bedienfeld. Ein Tipp auf die Pille holt den Player zurück.

## Das Zahnrad

Ein Tipp auf das **Zahnrad** oben in der Seitenleiste öffnet das Einstellungsblatt:

- **Helligkeit** und **Lautstärke** (je ein Streifen aus Segmenten),
- **Nachtmodus** an oder aus,
- die **Adresse dieser Webseite** mit QR-Code und dem **Anmeldecode** („Code 123 456 · noch 4 min“).

Ohne Berührung schließt sich das Blatt nach 30 Sekunden. Jedes Öffnen zeigt einen neuen Code; wie die
Anmeldung geht, steht unter [Anmelden](einstellungen.md#anmelden).

## Benachrichtigungen

Hat dein Haus etwas zu melden, steht der Text als **orange Pille** links im Bedienfeld, und tagsüber erscheint er
kurz groß. Dort gibt es zwei Tasten:

- **Vorlesen:** Das Gerät spricht den Text, danach ist die Benachrichtigung weg.
- **Erledigt:** Sie ist ohne Vorlesen weg.

Das Kreuz schließt nur das Bild; die Pille bleibt, und ein Tipp darauf öffnet es wieder. Mit der Stimme geht es
auch: „Alexa, gibt es Benachrichtigungen?“ oder „Alexa, lösche die Benachrichtigung“. Bestätigt jemand sie an
einem Gerät, ist sie auf allen weg. Was gemeldet wird, legst du in openHAB fest, siehe
[Benachrichtigungen](einstellungen.md#benachrichtigungen).

## Nacht

In der Nachtzeit (Standard 23:00 bis 07:00, einstellbar unter **Nacht**):

- Der Schirm zeigt eine **dunkle Uhr** (oder je nach Einstellung das gedimmte Bedienfeld oder nichts).
- Der **erste Tipp weckt nur** den Schirm und schaltet nichts. Erst der nächste Tipp wirkt. Nach 30 Sekunden
  ohne Berührung kommt die dunkle Uhr zurück.
- „**Alexa**“ hört nachts nur, wenn „Sprachsteuerung nachts“ an ist.
- **Ansagen** erscheinen nachts nur als Banner, ohne Sprache. Der **Türgong** ertönt nach der Einstellung
  „Türgong in der Ruhezeit“.
- **Timer** klingeln trotzdem, mit Mindestlautstärke. Ein Tipp auf „Stopp“ beendet sie auch nachts.

## Helligkeit am Tag

Nach jeder Berührung leuchtet der Schirm 30 Sekunden hell, danach mit der Ruhe-Helligkeit. Voll hell sind
außerdem Banner, Sprachantworten und das Kamerabild. Beides stellst du unter **Anzeige & Ansagen** oder am
Zahnrad ein.

## Klingel und Kamera

Meldet openHAB eine Ansage, etwa „Es hat an der Haustür geklingelt“, spricht der Show sie (nachts nur als
Banner). Ist eine Kamera eingerichtet, zeigt er dazu das Bild der Türkamera, so lange wie bei der Kamera unter
**Kameras** eingestellt.

Eine Kamera kann auch ein **Auslöse-Item** haben, einen Schalter (Switch) aus openHAB, zum Beispiel die
Klingel oder einen Bewegungsmelder. Schaltet das Item auf AN, zeigt der Show das Bild dieser Kamera. Eine Regel
in openHAB brauchst du dafür nicht. Bleibt das Item an, kommt das Bild nicht erneut; erst nach AUS und wieder AN.
Der Show schaltet das Item nie selbst zurück.
