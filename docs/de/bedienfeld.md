[English](../en/panel.md) · **Deutsch**

# Bedienfeld

Das Bedienfeld ist das Ruhebild des Echo Show: dunkler Glas-Hintergrund mit weichen Farbflecken, darauf
Milchglas-Kacheln für openHAB.

## Was man sieht

Links die Seitenleiste: Uhr und Datum, darunter laufende Timer, die Musik-Pille (wenn der Player abgelegt
ist), die Wetterzeile und bis zu drei Strom-Pillen (Watt, ab 1000 W in kW). Oben rechts in der Seitenleiste
das Zahnrad. Rechts die Kacheln, 4 × 2 pro Seite (mit drei Zeilen 4 × 3, mit drei bis fünf Spalten
entsprechend). Punkte unten in der Mitte zeigen, wo man ist: der erste steht für die Radio-Ansicht, die
weiteren für die Kachelseiten, der weiße ist die Seite, die gerade zu sehen ist.

Eine eingeschaltete Kachel ist hell, eine ausgeschaltete Milchglas. Ein langer Name steht auf zwei Zeilen:
getrennt an Leerzeichen, nach einem Bindestrich, sonst nach deutscher Silbentrennung (zuerst zwischen den
Teilen eines zusammengesetzten Worts, etwa „Außen-temperatur“), notfalls mitten im Wort; was auch dann nicht
passt, endet mit „…“. In drei Reihen steht der Zustand neben dem Symbol und der Name darunter (bei
Rollläden eine Zeile). Wer einen kürzeren Namen möchte, trägt ihn auf der Einstellungsseite als Name der
Kachel ein.

Kurze Hinweise („Nicht freigegeben“, „Keine Rückmeldung von openHAB“, „openHAB nicht erreichbar“) erscheinen
unten über den Kacheln. Ist openHAB länger nicht erreichbar, steht statt der Strom-Pillen „openHAB getrennt“.

## Bedienen

- **Tippen** auf eine Kachel: Schalter gehen an oder aus, eine Szene wird ausgelöst. Bis openHAB den
  neuen Zustand meldet, steht „…“ auf der Kachel; kommt nach 3 s keine Rückmeldung, erscheint „Keine
  Rückmeldung von openHAB“.
- **Dimmer:** Ein Tipp auf die Kachel öffnet das Detailblatt (ein Dimmer wird nicht per Tipp geschaltet).
  Die erste Zeile des Blatts hat **Aus** und **An**: Aus schaltet aus, An stellt die Helligkeit wieder her,
  die der Dimmer zuletzt über 0 hatte (das merkt sich der Show, bis er neu startet); kennt er keine,
  schaltet An einfach ein. Darunter −10, +10 und feste Stufen (25, 50, 75, 100 %); der aktuelle Wert steht
  groß im Blatt und folgt Änderungen, solange es offen ist.
- **Rollladen:** unten auf der Kachel drei Felder ▲ ■ ▼ (hoch, Stopp, runter); ein Tipp auf den Rest der
  Kachel öffnet das Detailblatt.
- **Halten** (etwa eine halbe Sekunde) auf einer Kachel öffnet das Detailblatt: Dimmer mit Aus, An, −10,
  +10 und festen Stufen, Rollladen mit Richtungen und Stufen, Sollwerte mit kleinen Schritten. Das Blatt
  schließt mit dem Kreuz, mit einem Tipp daneben oder nach 20 s ohne Berührung.
- **Wischen** nach links oder rechts blättert die Seiten; nach einer Minute ohne Berührung kommt Seite 1
  zurück. Auf Seite 1 öffnet ein Wisch von links nach rechts die **Radio-Ansicht** (Favoriten wie bei einem
  Autoradio, siehe [Musik](musik.md#radio-ansicht)); ein Wisch nach links oder eine Minute ohne Berührung
  bringt das Bedienfeld zurück. Ist TimeTree eingerichtet, öffnet ein Wisch nach links auf der letzten
  Kachelseite die **Kalender-Seite** (siehe unten).
- Zahlen, Kontakte und Texte zeigen nur an.
- Ein **fester Druck** (Halten) auf ein Banner oder den „Stopp“-Knopf eines Timers wirkt wie ein Tipp.

## Die Kalender-Seite

Nur wenn [TimeTree](timetree.md) eingerichtet ist, liegt hinter der letzten Kachelseite, **ganz hinten** in der
Reihenfolge des Wischens, die Kalender-Seite (ein Punkt mehr unten; wie die Radio-Ansicht ein Zustand des
Bedienfelds, nicht eine eigene Szene: Banner, Timer, Kamera und Nacht gehen vor). Links, groß, der **nächste
Termin, der noch nicht begonnen hat**, unter „Als Nächstes“ mit Tag, Uhrzeit und einer Pille, wie bald er
kommt („in 25 Min.“, „in 3 Std.“, „morgen“, „in 2 Wochen“). Rechts die Liste (bis zu 7 Zeilen): zuerst, was
**läuft** („läuft bis 18:00“, „läuft bis morgen“, bei ganztägigen „heute“), danach die folgenden („Heute 19:00“,
„Morgen“, „Fr 08.01. 10:00“), jeweils mit Farbpunkt des Kalenders (bei Geburtstagen eine Torte) und Titel.
Fehlt noch alles, steht „Kalender wird geladen …“, ist nichts im nächsten Jahr, „Keine Termine im nächsten
Jahr“. Ging der letzte Abgleich schief, stehen unten die zuletzt abgeglichenen Termine mit „Stand 13:10 –“ und
dem Grund (die Fehlertexte stehen in [TimeTree](timetree.md#fehlermeldungen)).

Auf der Seite zählt nur der Wisch nach rechts: Er schließt sie, zurück auf die letzte Kachelseite. Tippen tut
nichts. Nach **60 Sekunden** ohne Berührung kommt Seite 1 zurück. Verschwindet TimeTree aus der Einrichtung,
schließt sich die Seite von selbst.

## Tasten

Die Tasten **Lauter** und **Leiser** oben am Gerät ändern die Musiklautstärke um eine Stufe, wie
„lauter“/„leiser“ per Sprache und − und + im Player; gehalten wird alle 0,2 s eine weitere Stufe verstellt,
bei 0 und 10 ist Schluss. Danach zeigt der Schirm 1,5 s die Stufe als zehn Balken (nachts gedimmt; nicht
über einem Banner, Timer, einer Sprachantwort oder dem Kamerabild). Klingelt ein Timer, beendet ein Druck
auf eine der beiden Tasten das Klingeln und lässt die Lautstärke, wie sie ist (wie unter TECHO5). Die
Stummtaste schaltet die Mikrofone wie bisher selbst ab; reloaded wertet sie nicht aus.

## Warum eine Kachel ein Schloss zeigt

Das Bedienfeld schaltet nur, was auch die Sprachsteuerung schalten dürfte. Maßgeblich ist die
openHAB-Metadaten-Freigabe `voiceSystem` des Items: READ_WRITE ist schaltbar, READ_ONLY und NO_ACCESS nicht;
ohne eigenen Eintrag gilt der Eintrag seiner Gruppen bzw. openHABs Standard. Zusätzlich gilt, falls gesetzt,
die Liste der Freigaben auf der Einstellungsseite (**Was die Sprache schalten darf**, in der Konfiguration `openhab.voice_items`).
Ist eine Kachel nicht freigegeben, erscheint beim Tippen „Nicht freigegeben“ und von da an ein Schloss oben
rechts auf der Kachel; es wird nichts gesendet. Änderungen der Freigabe in openHAB wirken nach spätestens
10 Minuten (dann liest der Show die Freigaben neu) oder sofort nach einem Neustart.

## Kacheln, Strom und Wetter eintragen

Auf der Einstellungsseite, Karten **Kacheln**, **Strom-Anzeigen** und **Wetter** (siehe
[Einstellungen](einstellungen.md)). In der Konfiguration ist es der Abschnitt `panel`
([config.example.json](../config.example.json) zeigt ihn mit Platzhaltern):

- `tiles`: höchstens 40 Kacheln. `item` ist der openHAB-Name; `label`, `icon` und `kind` sind freiwillig.
  `kind` ist `switch`, `dimmer`, `rollershutter`, `number`, `setpoint`, `contact`, `string` oder `scene`,
  sonst entscheidet der openHAB-Typ.
- `columns` 3 bis 5 (Standard 4), `rows` 2 bis 3 (Standard 2).
- `power`: höchstens drei Strom-Items (Anzeige in W oder kW).
- `weather`: `latitude` und `longitude` nur zusammen (Open-Meteo, alle 15 Minuten), dazu freiwillig
  `temp_item`, `high_item`, `low_item`, die den Wert aus dem Netz ersetzen.

## Helligkeit

Nach jeder Berührung leuchtet der Schirm 30 s mit `display.brightness` (Standard 160), danach mit
`display.idle_brightness` (Standard 40). Voll hell sind außerdem Banner, Sprachantwort und Kamera. Nachts
gilt der Nachtmodus (unten). Am Gerät lässt sich die Helligkeit über das Zahnrad ändern.

## Zahnrad und Nacht

- **Zahnrad:** Oben in der Seitenleiste öffnet es das Einstellungsblatt: Helligkeit, Lautstärke,
  Nachtmodus an/aus sowie Adresse, QR-Code und Anmeldecode der Webseite (siehe
  [Einstellungen](einstellungen.md)). Solange das Zahnrad zu sehen ist, ist die Uhr etwas kleiner (88 statt
  96 Punkte), damit keine Uhrzeit das Zahnrad berührt.
- **Nacht:** Von `night.from` bis `night.to` (Standard 23:00 bis 07:00) zeigt der Schirm statt des
  Bedienfelds eine dunkle Uhr (oder, je nach `night.screen`, das gedimmte Bedienfeld oder nichts). Der erste
  Tipp weckt nur und schaltet nichts; erst der nächste Tipp wirkt. Nach 30 Sekunden ohne Berührung kommt die
  dunkle Uhr zurück. „Alexa“ hört nachts nur, wenn `night.wake` an ist (sonst ruht das Weckwort-Modell und spart
  Rechenzeit). Ansagen erscheinen nachts nur als Banner. Ein klingelnder Timer lässt sich auch nachts mit einem
  Tipp auf „Stopp“ beenden.
- **Tagsüber** leuchtet der Schirm voll nur bei Banner, Sprachantwort, Kamera oder 30 Sekunden nach einem
  Tipp.

## Für Entwickler

**Gesten ohne Finger:** auf dem Gerät eine Zeile in die Datei `/run/techo-reloaded/gesture` schreiben, zum
Beispiel `echo 'tap 480 240' > /run/techo-reloaded/gesture`. Erlaubt sind `tap X Y`, `hold X Y`,
`release X Y`, `swipe_left`, `swipe_right` (höchstens 8 Zeilen). reloaded liest die Datei viermal pro
Sekunde, löscht sie und schreibt jede Geste ins Protokoll („display: injected gesture“).

**Bildschirmfoto:** `echod/cmd/reloaded/fbshot` liest den Bildschirmspeicher und schreibt ihn richtig herum
als PNG (960×480). Es ist lautlos und funktioniert neben TECHO5 genauso wie neben reloaded.

**panelcheck:** `echod/cmd/reloaded/panelcheck` liest openHAB nur (GET, nie ein Befehl), folgt dem
Ereignisstrom und druckt nur Zahlen und formatierte Werte, keine Item-Namen, Adressen oder Koordinaten:
`panelcheck -seconds 120` (Kacheln aus der Konfiguration), `-items A,B -power X,Y` (eigene Namen) oder
`-auto` (wählt selbst bis zu 6 vorhandene Items und bis zu 2 Strom-Items). Gebaut wird beides wie reloaded
(siehe [Installation](installation.md#selbst-bauen)), mit `./cmd/reloaded/fbshot` bzw.
`./cmd/reloaded/panelcheck`.

## Am Gerät gemessen (Dezember 2026)

- **Tippen auf eine Kachel:** erstes Bild nach 70 bis 140 ms, das Bild mit dem von openHAB bestätigten
  Zustand nach 330 bis 450 ms (gemessen ab dem Schreiben der Testgeste, darin bis zu 250 ms, bis reloaded die
  Datei liest). Ziel: 1 s.
- **Zeichenzeit** im Betrieb (Protokollzeile `display: draws`, je 10 Minuten): in Ruhe Mittel etwa 22 ms,
  längstes Bild etwa 26 ms. Länger als 40 ms (Zeile `display: slow draw`) sind nur das erste Bild nach dem
  Start (etwa 87 ms mit 4 × 3) sowie Öffnen und Schließen des Detailblatts (etwa 45 ms). Im Betrieb steht
  der Prozessor meist auf 600 statt 1300 MHz.
- **Zustände:** openHAB lieferte 284 Items in 0,04 s; alle Zustände der Kacheln standen nach unter 0,1 s da
  (Ziel: unter 2 s). Der Ereignisstrom brachte auf den Kacheln etwa 0,5 bis 6 Ereignisse pro Minute.
- **Prozessor:** Der ganze Dienst braucht in Ruhe etwa 22 % eines Kerns, davon etwa 60 % das Weckwort,
  gut 10 % das Mikrofon und das Bedienfeld unter 3 % (also unter 1 % eines Kerns). Nachts mit dunkler Uhr
  und ruhendem Weckwort sind es etwa 11 %.
- **Kamera offen:** Das Bedienfeld zeichnet darunter nicht; das erste Bild danach zeigt sofort die aktuellen
  Werte.
- **Speicher:** Die deutschen Trennmuster werden beim Start einmal eingelesen (am Gerät 190 ms); der Dienst
  belegt danach etwa 64 MB Arbeitsspeicher.
