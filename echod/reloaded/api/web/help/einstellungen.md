# Einstellungen

Diese Seite läuft auf dem Echo Show selbst. Sie braucht kein Internet und lädt nichts von fremden Servern.
Das **?** neben einem Abschnitt öffnet die passende Erklärung von hier.
Am PC führt die Leiste links zu den Abschnitten, am Handy das Menü **Bereiche** oben.

## Anmelden

1. Am Show oben in der Seitenleiste das **Zahnrad** antippen.
2. Unter „Webseite“ stehen die Adresse dieser Seite und ein QR-Code (für das Handy).
3. Daneben steht „Code 123 456 · noch 4 min“. Diesen Code hier eingeben und **Anmelden** drücken.

Ein Code gilt **5 Minuten** und **nur einmal**. Nach fünf falschen Versuchen verfällt er; ein neues Öffnen des
Zahnrads zeigt einen neuen. Die Anmeldung bleibt **7 Tage** bestehen, auch wenn der Show neu startet.
**Abmelden** beendet sie sofort.

Geht der Touchscreen nicht, meldest du dich mit dem **API-Token** an („Mit API-Token anmelden“).

## Erste Einrichtung

Ein neuer Show startet ohne Zugänge: Er läuft, zeigt das Bedienfeld und diese Seite, fragt aber weder openHAB
noch Gemini. Wer ihn anspricht, liest auf dem Bildschirm „Ich bin noch nicht eingerichtet. Öffne die
Einstellungsseite.“ (sprechen kann er erst mit Gemini). Oben auf dieser Seite steht dann „Dieser Show ist noch
nicht eingerichtet“.

1. Anmelden wie oben beschrieben (der Code steht am Show unter dem Zahnrad).
2. Unter **openHAB** Adresse und Token eintragen, unter **Gemini** den Schlüssel.
3. **Speichern.** Der Show startet neu und verbindet sich.

Läuft schon ein anderes Gerät mit reloaded, geht es schneller: Hol dir dort einen Code und gib ihn hier unter
**Gemeinsame Einstellungen** ein. Dann übernimmt der Show alle Zugänge auf einmal.

Beides geht auch einzeln: ohne Gemini schaltet das Bedienfeld schon openHAB, ohne openHAB antwortet die
Stimme schon auf Fragen. Ein API-Token für openHAB (Ansagen, Kamera) ist erst danach nötig.

## Speichern und Neustart

Unten steht immer die Leiste mit **Speichern**. Sie zeigt auch, ob noch Änderungen offen sind.

Sofort, ohne Neustart, wirken:

- **Nacht** (alle Felder außer „Türgong in der Ruhezeit“),
- **Helligkeit** und **Ruhe-Helligkeit**,
- die **Startlautstärke** der Musik,
- die **Radio-Favoriten** (Suchen, Hinzufügen, Sortieren, Entfernen),
- **TimeTree** (Ein/Aus, E-Mail, Passwort).

Alles andere braucht einen **Neustart**. Die Seite zeigt dann „Wird übernommen – der Show startet neu (ca.
15 s), Musik stoppt.“ und lädt von selbst neu, sobald der Show wieder da ist.

## Aufbau der Seite

Die Abschnitte sind nach Thema sortiert:

- **Bedienfeld:** Kacheln, Strom-Anzeigen, Bildschirm, Kameras
- **Wetter & Kalender:** Wetter, TimeTree
- **Sprache:** Weckwort und Empfindlichkeit, was die Sprache schalten darf
- **Musik:** Radio-Favoriten, Music Assistant, AirPlay
- **Ton & Ruhe:** Lautstärke, Ansagen, Benachrichtigungen, Nacht
- **Verbindungen:** openHAB, Gemini, mehrere Geräte im Haus, gemeinsame Einstellungen, API-Token
- **Gerät:** Sprache, Sichern und Wiederherstellen, Updates, Diagnose

## Schlüssel und Passwörter

Gespeicherte Schlüssel, Token und Passwörter zeigt die Seite **nie** an; bei einem gespeicherten Wert steht nur
„gesetzt ✓“. Ein **leeres Feld** behält den gespeicherten Wert. Wer etwas einträgt, ersetzt ihn.

## Kacheln

Hier legst du fest, welche Geräte auf dem Bedienfeld stehen.

- **Hinzufügen:** Im Suchfeld einen Teil des Namens eingeben (etwa „Küche“) und bei einem Treffer
  **+ Kachel** drücken. Erreicht die Seite openHAB nicht, trägst du den Item-Namen von Hand ein.
- **Reihenfolge:** am Griff ☰ ziehen (am PC) oder ↑ und ↓ antippen (am Handy). ✕ entfernt die Kachel.
- **Name:** Leer lassen zeigt die Bezeichnung aus openHAB. Ist sie zu lang, trägst du hier einen kürzeren
  Namen ein; er steht auf dem Bedienfeld auf bis zu zwei Zeilen und gilt nur dort.
- **Art:** „automatisch“ wählt der Show nach dem openHAB-Typ. Sonst Schalter, Dimmer, Rollladen, Zahl,
  Sollwert, Kontakt, Text oder Szene.
- **Symbol:** „automatisch“ oder eines aus der Liste.
- **Raster:** Spalten (3 bis 5) und Zeilen (2 oder 3) pro Seite; 4 × 3 passt für die meisten Namen gut.

Höchstens 40 Kacheln sind möglich; was nicht auf eine Seite passt, kommt auf die nächste.

## Strom-Anzeigen

Bis zu drei kleine Anzeigen links im Bedienfeld, zum Beispiel Solar, Hausverbrauch und Netz. Das Item muss
eine Leistung in W oder kW liefern. Name und Symbol sind frei wählbar.

## Bildschirm

- **Helligkeit:** 30 Sekunden nach einer Berührung und bei Banner, Antwort oder Kamera.
- **Ruhe-Helligkeit:** so hell bleibt der Schirm danach.

## Kameras

- **Kameras:** Name, Adresse (nur Rechnername oder IP), Benutzer, Passwort, Bild (Haupt- oder Unterstream)
  und Anzeigedauer. Ändert sich die Adresse, musst du das Passwort neu eingeben.
- **Auslöse-Item** (je Kamera, optional): ein Schalter (Switch) aus openHAB, über die Suche nach Name oder
  Bezeichnung gewählt, oder keins. Schaltet das Item auf AN, zeigt der Show das Bild dieser Kamera. Beim
  Speichern prüft die Seite, ob es das Item gibt und ob es ein Schalter ist; ist openHAB gerade nicht
  erreichbar, wird es ungeprüft gespeichert. Jedes Item kann nur eine Kamera auslösen.

## Wetter

Zwei Wege, die du auch mischen kannst:

- **Breite und Länge** deines Orts: Das Wetter kommt dann alle 15 Minuten aus dem Internet. Beide Felder
  gehören zusammen; Komma oder Punkt sind beide erlaubt.
- **Eigene Items** für Temperatur, Höchst- und Tiefstwert, etwa von einer Wetterstation in openHAB. Sie haben
  Vorrang vor dem Wert aus dem Internet.

## TimeTree (inoffiziell)

Der Show kann den gemeinsamen Kalender aus TimeTree **nur lesen**: Er zeigt ihn auf der Kalender-Seite
(siehe [Kalender-Seite](bedienung.md#kalender-seite)) und beantwortet Fragen zu Terminen. **Inoffiziell**
heißt: Die Anbindung nutzt die Web-Schnittstelle von TimeTree, ist nicht von TimeTree und kann jederzeit
brechen, wenn TimeTree etwas ändert. Termine eintragen kann der Show noch nicht.

- **Kalender von TimeTree lesen:** Ein oder aus. Aus heißt: Der Show meldet sich nicht an, die Kalender-Seite
  und die Sprachsuche nach Terminen entfallen.
- **E-Mail** und **Passwort** des TimeTree-Kontos; es geht nur ein Konto mit E-Mail und Passwort, keine
  Anmeldung über Apple, Google oder Ähnliches. Das Passwort wird nie angezeigt; „gesetzt ✓“ heißt, dass eines
  gespeichert ist, ein leeres Feld behält es. Ändert sich die E-Mail-Adresse, musst du das Passwort neu eingeben.
- Unter dem Abschnitt steht, wie es läuft: „verbunden, 2 Kalender, zuletzt abgeglichen 13:10“ oder der Grund,
  warum es nicht geht. Die Zeile wird beim Laden der Seite gelesen.

Gelesen werden alle Kalender des Kontos mit Terminen, Wiederholungen und Geburtstagen, etwa ein Jahr zurück und
ein Jahr voraus; Notizen, Orte und Teilnehmer nicht. Alle 15 Minuten gleicht der Show ab, und nach jedem Start
einmal ganz. Die Änderung gilt ohne Neustart.

Bei Fragen an die Stimme geht nur das an Google, was zur Frage passt: Titel, Datum, Uhrzeit, Ende und ob es ein
Geburtstag ist, höchstens 8 Treffer.

**Wenn es nicht klappt**, steht der Grund unter dem Abschnitt und auf der Kalender-Seite:

- „E-Mail oder Passwort falsch – bitte in den Einstellungen prüfen.“ Der Show meldet sich dann nicht mehr an,
  bis du E-Mail oder Passwort änderst. So sperrt er dein Konto nicht aus Versehen.
- „TimeTree hat zu viele Anmeldungen gemeldet; nächster Versuch um HH:MM.“ Warten genügt; nach einer Stunde
  versucht der Show es selbst wieder.
- „Die Anmeldung bei TimeTree ging nicht (vielleicht verlangt TimeTree eine Bestätigung); bitte in den
  Einstellungen neu eintragen.“ Prüfe, ob du dich bei TimeTree selbst noch anmelden kannst, und trage E-Mail und
  Passwort neu ein. Bis dahin versucht der Show es nicht mehr.
- „TimeTree ist gerade nicht erreichbar.“ Meist das Netz; der Show versucht es nach 15 Minuten wieder, bei
  weiteren Fehlern mit wachsenden Pausen bis zu 2 Stunden.
- „TimeTree antwortet anders als erwartet (die inoffizielle Schnittstelle hat sich vielleicht geändert).“ Dann
  hilft nur ein neues Update des Show.

Bei einem Fehler bleiben die zuletzt abgeglichenen Termine zu sehen, mit „Stand“ und der Uhrzeit.

## Weckwort

- **Weckwort:** das Wort, auf das der Show hört.
- **Empfindlichkeit:** „Normal“ passt meistens. Empfindlicher hört auch leise Rufe, reagiert aber öfter
  versehentlich; strenger reagiert nur auf deutlich Gesprochenes.
- **Eigener Wert:** Ganz unten in der Auswahl steht „Eigener Wert …“; dann erscheint ein Regler von 0,4 bis
  0,99. Kleinere Zahlen hören auch leise und ferne Rufe, lösen aber öfter versehentlich aus; größere sind
  strenger. „Normal“ entspricht 0,85. Ändere in kleinen Schritten und probiere es einen Tag lang aus.

- **Alexa – zusammen mit Amazons Erkennung:** gibt es auf dem Echo Dot, wenn sein altes Fire OS noch da ist.
  Dann hören zwei Erkennungen gleichzeitig zu, die übliche und die von Amazon, und eine von beiden genügt. So
  bleiben weniger leise und ferne Rufe ungehört. Dafür kann ein ähnlicher Name wie „Alexander“ öfter auslösen.
  Beim ersten Mal kopiert das Gerät Amazons Erkennung aus seinem eigenen Speicher; das dauert bis zu einer
  Minute. Klappt es nicht, hört die übliche allein weiter. Unter der Auswahl steht, ob beide laufen.

## Sprach-Freigaben

Hier legst du fest, was die Sprache schalten darf. Leer heißt: alles, was openHAB freigibt. Wählst du Items aus,
darf die Stimme nur noch diese schalten. Das Bedienfeld hält sich an dieselben Freigaben (Schloss auf der Kachel).

## Radio-Favoriten

Diese Sender spielt der Show zuerst, wenn du ihren Namen sagst.
Die ersten 6 liegen auf den Radio-Tasten des Show. Änderungen wirken sofort. Mehr unter [Radio](musik.md#radio) und [Radio-Ansicht](musik.md#radio-ansicht).

- **Suchen:** Gib im Feld „Sender suchen“ mindestens 2 Zeichen ein (zum Beispiel „SWR3“). Die Treffer
  (höchstens 8) kommen von Radio-Browser; bei einem Treffer drückst du **Hinzufügen**. Name, Stream-Adresse und Logo
  trägt die Seite selbst ein.
- **Reihenfolge:** ↑ und ↓ antippen (immer da) oder am PC den Sender am Griff ziehen (nur mit Maus). Die oberen 6 stehen auf den
  Tasten, die übrigen erreichst du nur per Sprache. ✕ entfernt einen Sender.
- **Von Hand eintragen:** Unter „Eigenen Sender von Hand eintragen“ (eingeklappt) gibst du Name und
  Adresse des Streams selbst ein, für Sender, die Radio-Browser nicht kennt.

## Music Assistant

Über Music Assistant spielt der Show Lieder per Sprache. Mehr unter [Music Assistant](musik.md#music-assistant).

- **Adresse:** so, wie Music Assistant im Browser aufgeht, mit http am Anfang und dem Port (meist 8095). Nur
  Adressen im eigenen Netz sind erlaubt.
- **Token:** wird nie angezeigt. „gesetzt ✓“ heißt, dass einer gespeichert ist; ein leeres Feld behält ihn. Ändert
  sich die Adresse, musst du den Token neu eingeben, denn der gespeicherte geht nicht an einen anderen Server.
- **Erweitert, Player-Kennung:** nur nötig, wenn Music Assistant den Show unter einem anderen Namen führt.
- **Verbindung testen:** prüft mit dem, was im Formular steht, ob Music Assistant antwortet, der Token passt
  und der Show dort als Lautsprecher bekannt ist. Der Test speichert nichts.

Eine Änderung braucht einen Neustart des Show.

## Lautsprecher-Gruppen

Eine Gruppe spielt auf mehreren Lautsprechern gleichzeitig dieselbe Musik. Den Namen der Gruppe kannst du auch
sagen: „Spiel SWR3 im Erdgeschoss“.

- **Neue Gruppe:** Name eingeben, mindestens zwei Lautsprecher einschalten, „Anlegen“.
- **Ändern:** Name und Lautsprecher einer Gruppe. Läuft dort gerade Musik, kann sie kurz aussetzen.
- **Löschen:** entfernt nur die Gruppe, die Lautsprecher bleiben.
- **Ausgegraut:** Dieser Lautsprecher kann mit den gewählten nicht im Takt spielen.

Die Gruppen liegen in Music Assistant, nicht im Gerät. Änderungen gelten deshalb sofort und für alle Geräte, ohne
„Speichern“. Dafür müssen oben Adresse und Token gespeichert sein, und der Token muss von einem Administrator
stammen.

## AirPlay

Mit AirPlay spielen iPhone, Mac und Music Assistant Musik auf dem Show. Mehr unter [AirPlay](musik.md#airplay).

- **AirPlay einschalten:** Wer im WLAN ist, darf dann ohne Passwort auf den Show spielen, auch Gäste.
- **Name:** so erscheint der Show auf dem iPhone und in Music Assistant (höchstens 40 Zeichen).
- **Modus:** „AirPlay 2“ ist empfohlen. „Klassisches AirPlay“ ist nur wählbar, wenn der Show es eingerichtet hat.
- Darunter steht, ob AirPlay gerade läuft.

Eine Änderung braucht einen Neustart des Show.

## Lautstärke

- **Startlautstärke** (0 bis 10): so laut beginnt die Musik.
- **Musik beim Zuhören** (0 bis 10, Standard 1): auf diese Lautstärke geht die Musik, sobald du „Alexa“
  sagst, bis die Antwort fertig ist, damit der Show dich gut versteht; genauso bei Ansagen und klingelnden
  Timern. Ist die Musik schon leiser, bleibt sie so. Danach spielt sie wieder in ihrer eigenen Lautstärke
  weiter, auch wenn du die zwischendurch geändert hast. 0 schaltet die Musik so lange stumm. Antworten,
  Gong und Ansagen werden dabei nicht leiser.
- **Ansage-Lautstärke** (0 bis 10) für Ansagen aus openHAB.

## Ansagen

- **Banner-Dauer:** wie lange ein Banner stehen bleibt, in Sekunden.
- **Feste Ansagesätze:** Diese Sätze legt der Show vorab als Ton ab, damit sie auch ohne Internet sofort
  klingen, etwa „Es hat an der Haustür geklingelt.“

## Benachrichtigungen

Damit meldet sich dein Haus: Waschmaschine fertig, morgen wird es kalt, ein Fenster steht offen. Was gemeldet
wird, bestimmst du in openHAB. Das Gerät braucht nur ein Item vom Typ **String**.

- **Text-Item:** Schreibt eine Regel einen Text in dieses Item, leuchtet das Gerät **orange**, bis jemand die
  Benachrichtigung anhört oder als erledigt markiert. Danach leert das Gerät das Item. Nutzen mehrere Geräte
  dasselbe Item, verschwindet sie auf allen.
- **Sofort vorlesen:** Dieses Gerät spricht neue Texte gleich. Orange bleibt es trotzdem, bis jemand sie
  bestätigt. Nachts spricht es nicht von selbst.
- Leert openHAB das Item selbst, ist die Benachrichtigung ebenfalls weg. Kommt ein neuer Text, ersetzt er den
  alten. Gezeigt werden höchstens 500 Zeichen.

Wie du sie anhörst, steht unter [Benachrichtigungen](bedienung.md#benachrichtigungen).

## Nacht

- **Nachtmodus** an oder aus, **von** und **bis**.
- **Bildschirm in der Nacht:** dunkle Uhr, gedimmtes Bedienfeld oder aus.
- **Nacht-Helligkeit:** wie hell die dunkle Uhr oder das gedimmte Bedienfeld leuchtet.
- **Sprachsteuerung nachts:** Ist sie aus, hört „Alexa“ nachts nicht (so weckt eine Fehlauslösung niemanden).
- **Türgong in der Ruhezeit:** Klingelt es nachts, ertönt der Gong trotzdem. Ansagen erscheinen nachts immer
  nur als Banner.

Wie sich der Show nachts verhält, steht unter [Nacht](bedienung.md#nacht).

## openHAB

Adresse so, wie openHAB im Browser aufgeht (mit http oder https am Anfang, meist mit Port 8080), und der
Token. Zeigt die Adresse auf einen **anderen Server**, musst du den Token neu eingeben. So landet er nie bei
einem fremden Server.

## Gemini

Der API-Schlüssel für das Sprachmodell. Ohne ihn antwortet die Stimme nicht.

## Mehrere Geräte

Hören mehrere Geräte das Weckwort, antwortet nur das, das dich am besten hört. Ein klingelnder Timer wird immer
an dem Gerät beendet, das klingelt.

- **Andere Geräte automatisch finden:** Geräte im selben Heimnetz finden sich von selbst; du musst nichts
  eintragen. Darunter steht, welche gefunden wurden. Ist ein Gerät aus, antworten die anderen ohne es.
- **Weitere Geräte von Hand:** nur für Geräte, die nicht gefunden werden, etwa in einem anderen Netz. Trage die
  Adressen dann auf **beiden** Seiten ein.
- **Vorrang dieses Geräts:** Antwortet öfter das falsche Gerät, stellst du hier das bevorzugte etwas höher oder
  das andere niedriger.

## Gemeinsame Einstellungen

Hast du mehrere Geräte, trägst du das meiste nur einmal ein. Verbundene Geräte gleichen sich von selbst ab: Was
du auf einem änderst, übernehmen die anderen kurz danach. Wer dafür einen Neustart braucht, startet neu.

**Gemeinsam** sind: openHAB, Gemini, Music Assistant und TimeTree mit ihren Zugängen, Sprach-Freigaben, Wetter,
Kacheln und Strom-Anzeigen, Kameras, Radio-Favoriten, Ansagesätze, das Text-Item der Benachrichtigungen und die
Sprache.

**Je Gerät** bleiben: Name, Lautstärken, Helligkeit, Nacht, Weckwort und Empfindlichkeit, AirPlay, Vorrang,
„Sofort vorlesen“ und der API-Token.

So verbindest du zwei Geräte:

1. Auf dem Gerät, das schon eingerichtet ist: **Code für ein weiteres Gerät**.
2. Auf der Seite des anderen Geräts den Code eintragen und **Verbinden** drücken. Es übernimmt die gemeinsamen
   Einstellungen; was nur dort eingetragen war, bekommen die anderen.

Der Code gilt 10 Minuten und nur einmal. Die Geräte müssen eingeschaltet sein und sich unter **Mehrere Geräte im
Haus** sehen. Übertragen wird direkt von Gerät zu Gerät und verschlüsselt, nichts geht ins Internet.

- **Eigene Kacheln auf diesem Gerät:** Kacheln und Strom-Anzeigen werden dann nicht geteilt.
- **Dieses Gerät trennen:** Seine Einstellungen bleiben, wie sie sind, werden aber nicht mehr abgeglichen.
- Ändert jemand dasselbe auf zwei Geräten, während sie sich nicht sehen, gilt danach der Stand mit den meisten
  Änderungen.

## API-Token

Damit meldet sich openHAB beim Show (Ansagen, Kamera). **API-Token neu erzeugen** zeigt den
neuen Token **genau einmal**. Kopieren und in openHAB eintragen. Danach gilt der alte nicht mehr, andere
angemeldete Browser werden abgemeldet, und der Show startet neu.

## Anzeige- und Antwortsprache

Die Sprache gilt für die Antworten der Stimme, die Anzeige, diese Seite und die Hilfe. **Deutsch** und
**Englisch** sind eingebaut. Jede andere übersetzt Gemini einmal, wenn du sie zum ersten Mal wählst; dafür muss
der Gemini-Schlüssel eingetragen sein. Das dauert einige Minuten und geht im Hintergrund, bis dahin ist der Rest
englisch. Reicht das kostenlose Kontingent nicht, geht es später von selbst weiter.

Das Weckwort und die Namen deiner Items ändern sich nicht. Feste Ansagesätze werden so gesprochen, wie du sie
eingetragen hast. Eine Änderung braucht einen Neustart.

## Sichern und Wiederherstellen

- **Sicherung herunterladen** speichert alle Einstellungen dieses Geräts in einer Datei. Schlüssel, Tokens und
  Passwörter sind **nicht** darin.
- **Sicherung laden** füllt das Formular mit den Werten aus der Datei. Gespeichert ist damit noch nichts: Sieh
  sie durch und drücke **Speichern**.

Stammt die Datei von einem anderen Gerät, bleiben Name, Player-Kennung und Vorrang dieses Geräts erhalten. Die
gespeicherten Schlüssel und Passwörter bleiben, wo die Adresse dieselbe ist; sonst trägst du sie neu ein.

## Updates

Steht oben auf dieser Seite „Version … ist da“, gibt es eine neuere Version von reloaded. Installiert wird nichts
von selbst. **Jetzt aktualisieren** lädt sie von GitHub, prüft sie und startet das Gerät neu, sobald nichts spricht oder
klingelt. Musik stoppt dabei, deine Einstellungen und Timer bleiben. Passt etwas nicht, bleibt alles, wie es war.

Zehn Minuten lang wird die neue Version beobachtet. Stürzt sie immer wieder ab, kommt die vorige von selbst zurück, und
hier steht, dass das Update nicht stabil lief.

**Alle Geräte aktualisieren** erscheint, wenn Geräte ihre Einstellungen teilen. Sie kommen nacheinander dran, das Gerät,
an dem du gerade bist, zuletzt. Scheitert eines, bleiben die übrigen auf ihrer Version.

**Jetzt nachsehen** fragt sofort bei GitHub nach.

**Nach neuen Versionen sehen** fragt höchstens zweimal am Tag bei GitHub nach, und nur, wenn jemand diese Seite
öffnet. Über das Gerät wird dabei nichts mitgeschickt. Ausgeschaltet fragt das Gerät gar nicht.

## Diagnose

Klappt etwas nicht und jemand soll dir helfen, erstellt **Bericht erstellen** einen Text mit Versionen, Zustand
und den letzten 300 Zeilen des Protokolls. Schlüssel, Passwörter, Adressen, E-Mail, Namen und Items sind darin
durch Platzhalter ersetzt. Der Bericht verlässt das Gerät nicht von selbst: Du siehst ihn, kannst ihn **kopieren**
oder **herunterladen** und entscheidest, wem du ihn gibst. Sieh ihn vorher kurz durch.

## Wenn beim Speichern etwas nicht stimmt

- **Feld rot:** Der Wert ist ungültig, etwa eine Breite über 90. Die Erklärung steht unter dem Feld, der
  Abschnitt klappt von selbst auf. Gespeichert wurde **nichts**.
- **„Die Einstellungen wurden inzwischen geändert …“:** Jemand hat in der Zwischenzeit am Zahnrad oder in einem
  anderen Fenster gespeichert. Die Seite überschreibt das nicht. **Neu laden** holt den aktuellen Stand;
  deine Eingaben trägst du danach noch einmal ein.
- **„Die Anmeldung ist abgelaufen“:** Neuen Code am Zahnrad holen und anmelden. Deine Eingaben bleiben
  erhalten; danach noch einmal **Speichern**.
- **„Zuletzt hat TECHO5 übernommen“:** Was das heißt, steht unter
  [Wenn TECHO5 übernimmt](betrieb.md#wenn-techo5-uebernimmt).
  Mit **Gelesen** blendest du den Hinweis aus; er verschwindet auch, wenn reloaded neu eingerichtet wird.

## Sicherheit

- Die Seite läuft ohne Verschlüsselung im Heimnetz. Wer im Heimnetz mitlesen kann, könnte deine Anmeldung
  mitlesen. Nutze die Seite nur im eigenen Netz und melde dich danach ab.
- Sie lässt sich nur über die Adresse oder den Namen des Geräts öffnen; andere Webseiten können darüber
  nichts ändern.
- Wer absichtlich falsche Codes probiert, kann die Anmeldung für kurze Zeit sperren, aber nicht einbrechen.
  Einige Minuten warten und neu versuchen.
