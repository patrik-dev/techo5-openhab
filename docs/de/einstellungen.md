[English](../en/settings.md) · **Deutsch**

# Einstellungen im Browser

Der Echo Show hat eine eigene Einstellungsseite. Sie läuft auf dem Gerät selbst, braucht kein
Internet und lädt nichts von fremden Servern. Sie funktioniert am Rechner und am Handy.
Deutsch und Englisch sind eingebaut, siehe [Sprache der Geräte](#sprache-der-geräte).

## Seite öffnen

1. Am Echo Show im Bedienfeld oben das **Zahnrad** antippen.
2. Unter „Webseite“ stehen die Adresse (zum Beispiel `http://192.0.2.10:8181/`) und ein QR-Code.
   Die Adresse im Browser eingeben oder den QR-Code mit dem Handy scannen.
3. Daneben steht „Code 123 456 · noch 4 min“. Diesen Code auf der Seite eingeben und „Anmelden“.
   Ein Code gilt **5 Minuten** und **nur einmal**. Nach fünf falschen Versuchen verfällt er. Wenn
   du das Zahnrad erneut öffnest, erscheint ein neuer Code.

Die Anmeldung bleibt 7 Tage bestehen, auch wenn der Show neu startet. „Abmelden“ oben rechts beendet
sie sofort. Alternativ kannst du dich mit dem API-Token anmelden („Mit API-Token anmelden“).

Die Seite lässt sich nur im eigenen Netz öffnen, und zwar über die IP-Adresse oder den Namen des Geräts.
Andere Webseiten können darüber nichts ändern.

## Erste Einrichtung

Ein frisch installierter Show ohne Zugänge läuft schon: Er zeigt das Bedienfeld und diese Seite, fragt
aber weder openHAB noch Gemini. Wer ihn anspricht, liest auf dem Bildschirm „Ich bin noch nicht
eingerichtet. Öffne die Einstellungsseite.“ Oben auf der Seite steht „Dieser Show ist noch nicht
eingerichtet“.

1. Anmelden wie oben beschrieben.
2. Unter **openHAB** die Adresse (etwa `http://openhab.local:8080`) und den Token eintragen,
   unter **Gemini** den Schlüssel.
3. **Speichern.** Der Show startet neu und verbindet sich.

Beides geht auch einzeln: ohne Gemini schaltet das Bedienfeld schon openHAB, ohne openHAB antwortet die
Stimme schon auf Fragen. Den API-Token des Show (für Ansagen und Kamera aus openHAB) erzeugst du danach
unter **API-Token**.

## Was es auf der Seite gibt

Am Rechner steht links eine Leiste mit den Abschnitten und „Hilfe“; ein Klick öffnet den Abschnitt und
springt hin. Ab etwa 1000 Punkten Breite nutzt die Seite die Breite: Kacheln, Sender, Strom-Anzeigen und
Kameras stehen nebeneinander, kurze Felder in zwei Spalten. Am Handy (bis 700 Punkte) bleibt alles in einer
Spalte, und die Abschnitte stehen oben unter „Bereiche“.

Die Karten stehen in Gruppen: **Bedienfeld** (Kacheln bis Kameras), **Wetter & Kalender**, **Sprache**,
**Musik**, **Ton & Ruhe** (Lautstärke, Ansagen, Benachrichtigungen, Nacht), **Verbindungen** (openHAB, Gemini, mehrere
Geräte, gemeinsame Einstellungen, API-Token) und **Gerät** (Sprache, Sichern, Updates, Diagnose). Auf einem Gerät ohne Bildschirm fehlt die Gruppe Bedienfeld.

| Karte | Inhalt |
|---|---|
| **Kacheln** | Ein Item suchen und hinzufügen, für jede Kachel Name, Symbol und Art wählen. Die Reihenfolge änderst du, indem du eine Kachel am Griff ☰ ziehst oder ↑ und ↓ antippst (am Handy). Dazu das Raster: Spalten (3–5), Zeilen (2–3). Ist ein Name aus openHAB zu lang für die Kachel, trag hier einen kürzeren ein; er gilt nur auf dem Bedienfeld. |
| **Strom-Anzeigen** | bis zu drei Strom-Items mit Name und Symbol |
| **Bildschirm** | Helligkeit, Ruhe-Helligkeit |
| **Kameras** | je Kamera Adresse, Zugang, Stream und Anzeigedauer, optional ein Auslöse-Item |
| **Wetter** | Breite/Länge (Open-Meteo) oder eigene Items |
| **TimeTree (inoffiziell)** | Ein/Aus, E-Mail und Passwort (nur schreibbar) des TimeTree-Kontos, aus dem der Kalender gelesen wird, und eine Zeile mit dem Stand des Abgleichs; siehe [TimeTree](timetree.md) |
| **Weckwort** | Weckwort und Empfindlichkeit: feste Stufen oder „Eigener Wert …“ mit einem Regler von 0,4 bis 0,99 (kleiner = hört mehr, löst öfter versehentlich aus; „Normal“ entspricht 0,85). Auf den Dots zusätzlich „Alexa – zusammen mit Amazons Erkennung“: Die Erkennung aus dem eigenen Fire OS des Geräts hört mit, eine von beiden genügt |
| **Was die Sprache schalten darf** | Freigaben: welche Items die Sprache schalten darf (leer = alle, die openHAB freigibt) |
| **Radio-Favoriten** | Sender suchen (ab 2 Zeichen, höchstens 8 Treffer, Radio-Browser) und hinzufügen, Reihenfolge ändern (↑ ↓ immer, Ziehen nur mit Maus; die ersten 6 liegen auf den Tasten der Radio-Ansicht), Eintrag von Hand eingeklappt |
| **Music Assistant** | Serveradresse (zum Beispiel `http://192.0.2.20:8095`), Token (nur schreibbar), unter „Erweitert“ die Player-Kennung, und der Knopf **Verbindung testen** |
| **Lautsprecher-Gruppen** | Gruppen in Music Assistant anlegen, umbenennen, Lautsprecher zuordnen, löschen. Gilt sofort, ohne „Speichern“; der Token muss von einem Administrator stammen |
| **AirPlay** | AirPlay ein/aus, Name, Modus (AirPlay 2 empfohlen oder klassisch) und eine Zeile mit dem Zustand |
| **Lautstärke** | Startlautstärke, Musik beim Zuhören, Ansage-Lautstärke (je 0 bis 10) |
| **Ansagen** | Banner-Dauer, feste Ansagesätze |
| **Benachrichtigungen** | Text-Item, dazu „Sofort vorlesen“; siehe [Benachrichtigungen](#benachrichtigungen) |
| **Nacht** | Nachtmodus an/aus, von/bis, Bildschirm (dunkle Uhr, gedimmt, aus), Nacht-Helligkeit, Sprachsteuerung nachts, Türgong in der Ruhezeit |
| **openHAB** | Adresse und Token |
| **Gemini** | API-Schlüssel |
| **Mehrere Geräte im Haus** | automatische Suche mit den gefundenen Geräten, Adressen von Hand, Vorrang dieses Geräts |
| **Gemeinsame Einstellungen** | Geräte verbinden, eigene Kacheln, trennen; siehe [Gemeinsame Einstellungen](#gemeinsame-einstellungen) |
| **API-Token** | neuen Token für openHAB erzeugen |
| **Anzeige- und Antwortsprache** | Sprache von Stimme, Anzeige, Seite und Hilfe |
| **Sichern und Wiederherstellen**, **Updates**, **Diagnose** | siehe [unten](#sichern-updates-diagnose) |

**Music Assistant:** Trag die Adresse so ein, wie Music Assistant im Browser aufgeht (mit `http` und Port,
nur im eigenen Netz), und den langlebigen Token aus MA (Einrichtung: [Music Assistant](music-assistant.md)).
**Verbindung testen** fragt MA mit den Werten auf der Seite (leere Felder = die gespeicherten) und antwortet
in einem Satz: erreichbar und welche Version, Token abgelehnt, nicht erreichbar, und ob MA den Show als
Lautsprecher kennt. Der Test speichert nichts. Die Player-Kennung brauchst du nur, wenn MA den Show unter
einem anderen Namen führt. Ohne Adresse und Token geht nur die Sprachsuche nach Liedern nicht; Radio und
AirPlay laufen weiter.

**AirPlay:** Wer im WLAN ist, darf ohne Passwort auf dem Show abspielen (auch Gäste). AirPlay 2 öffnet dafür
eine Tür in der Firewall des Geräts, solange es läuft; „klassisch“ lässt sich nur wählen, wenn das Programm
dafür auf dem Show vorhanden ist. Der Zustand steht auf der Karte („läuft als AirPlay 2“, „läuft klassisch“
oder ein Fehler). Der Name erscheint auf dem iPhone und in MA (höchstens 40 Zeichen). Änderungen an beiden
Karten starten den Show neu.

**Kameras:** Name, Adresse, Benutzer und Passwort einer Dahua-Türstation, Stream (main oder
sub) und Anzeigedauer; Einrichtung unter [Kamera](kamera.md). **Auslöse-Item einer Kamera** (optional): ein
Schalter (Switch) aus openHAB, über die Suche nach Name oder Bezeichnung gewählt (die Liste zeigt nur
Switch-Items), oder „keins“. Schaltet das Item auf AN, zeigt der Show das Bild dieser Kamera – so, als hätte
openHAB `POST /api/camera` gerufen, aber ohne Regel in openHAB. Der Show schaltet das Item nie selbst. Beim
Speichern prüft die Seite das Item („Das Item gibt es nicht“, „Nur Schalter (Switch) sind erlaubt“); ist
openHAB gerade nicht erreichbar, wird es ungeprüft gespeichert. Einzelheiten:
[HTTP-Schnittstelle](api.md#alternative-auslöse-item-ohne-regel-in-openhab).

Unten steht immer die Leiste mit **Speichern**. Sie zeigt auch, ob noch Änderungen offen sind.

**Hilfe:** Der Knopf „Hilfe“ oben (auch vor der Anmeldung) zeigt die Anleitung für den Alltag: Bedienung,
Einstellungen, Musik, Betrieb und Notweg. Das **?** neben jedem Abschnitt öffnet die passende Stelle direkt
dort. Die Texte liegen als Markdown in `echod/reloaded/api/web/help/` und werden mit dem Programm
ausgeliefert (`GET /help/<seite>.md`, ohne Anmeldung); die Seite zeichnet sie selbst, ohne HTML aus den
Texten zu übernehmen.

### Schlüssel und Passwörter

Gespeicherte Schlüssel, Token und Passwörter zeigt die Seite **nie** an. Bei einem gespeicherten
Wert steht nur „gesetzt ✓“.

- Wenn du das Feld leer lässt, bleibt der gespeicherte Wert erhalten.
- Wenn du etwas einträgst, ersetzt das den gespeicherten Wert.
- Zeigt die **openHAB-Adresse** auf einen anderen Server, musst du den openHAB-Token neu eingeben.
  Das gilt ebenso für das Passwort einer Kamera, deren **Adresse** sich ändert, und für den
  **Music-Assistant-Token**, wenn du die Adresse von Music Assistant änderst (ohne neuen Token wird der alte
  gelöscht, nie an den neuen Server geschickt), und für das **TimeTree-Passwort**, wenn du die E-Mail-Adresse
  änderst. So landet ein Token nie bei einem fremden Server. Die Seite
  weist an der Stelle darauf hin.

**API-Token neu erzeugen**: Der neue Token erscheint **genau einmal**. Kopiere ihn mit
„Kopieren“ und trag ihn in openHAB ein. Bei manchen Browsern klappt das Kopieren über eine
einfache http-Adresse nicht. Dann ist der Token markiert, und du kopierst ihn von Hand. Nach dem
neuen Token gilt Folgendes:
- Der alte Token gilt nicht mehr.
- Andere angemeldete Browser werden abgemeldet.
- Der Show startet neu.

## Gemeinsame Einstellungen

Mehrere Geräte gleichen sich von selbst ab, sobald sie verbunden sind. Auf dem eingerichteten Gerät unter
**Verbindungen → Gemeinsame Einstellungen** „Code für ein weiteres Gerät“ drücken, auf der Seite des anderen den Code
eintragen und „Verbinden“. Der Code hat 20 Zeichen, gilt 10 Minuten und nur einmal; startet das Gerät inzwischen neu,
braucht es einen neuen.

| Gemeinsam | Je Gerät |
|---|---|
| openHAB, Gemini, Music Assistant und TimeTree mit Zugängen, Sprach-Freigaben, Wetter, Kacheln und Strom-Anzeigen (abschaltbar: „Eigene Kacheln auf diesem Gerät“), Kameras, Radio-Favoriten, Ansagesätze, Text-Item, Sprache | Name, Player-Kennung, Lautstärken, Helligkeit, Nacht, Weckwort, AirPlay, Vorrang, „Sofort vorlesen“, API-Token |

- **Beim Verbinden** gilt der Stand der anderen. Was nur das neue Gerät kennt, bekommen die anderen.
- **Danach** gilt die jüngste Änderung, je Abschnitt der Tabelle. Ändern zwei Geräte dasselbe, während sie sich nicht
  sehen, gewinnt das mit mehr Änderungen.
- **Übertragen** wird direkt zwischen den Geräten (`POST /share`, Port 8181), verschlüsselt mit einem Schlüssel, den nur
  verbundene Geräte haben (AES-256-GCM). Er liegt in `/data/misc/techo-reloaded/share.json` (Modus 0600).
- **Wer den Code hat, bekommt alle geteilten Zugänge.** Gib ihn nur am eigenen Gerät ein.
- „Dieses Gerät trennen“ löscht den Schlüssel auf diesem Gerät. Die übrigen gleichen sich weiter ab.

## Benachrichtigungen

Unter **Ton & Ruhe → Benachrichtigungen** steht ein Item vom Typ String. Solange ein Text darin steht, leuchten die
Geräte orange; der Show zeigt ihn dazu im Bedienfeld. Anhören: am Show auf die Nachricht tippen und „Vorlesen“, am Dot
die Aktionstaste drücken oder „Alexa, was gibt es Neues?“ fragen. Danach leert das Gerät das Item, und die Nachricht
ist überall weg. Beispiele: [openHAB-Regeln](openhab-regeln.md#nachrichten-über-ein-text-item).

## Sprache der Geräte

Deutsch und Englisch sind eingebaut. Alle anderen übersetzt Gemini einmal, das dauert je nach Kontingent einige Minuten; die
Übersetzung liegt danach auf dem Gerät (`/data/techo-reloaded/lang/`). Bis dahin und wo etwas fehlt, steht Englisch.
Namen von Items, Kacheln und Sendern werden nicht übersetzt.

## Sichern, Updates, Diagnose

- **Sicherung herunterladen** speichert alle Einstellungen als Datei, aber **ohne** Schlüssel, Tokens und Passwörter.
  **Sicherung laden** trägt sie auf der Seite ein; gespeichert wird erst mit „Speichern“. Was an Zugängen schon auf dem
  Gerät ist, bleibt; auf einem neuen Gerät trägst du sie von Hand ein.
- **Updates** nennt eine neue Version und installiert sie auf Knopfdruck, auf Wunsch auf allen Geräten mit gemeinsamen
  Einstellungen. Läuft sie nicht stabil, kommt die vorige zurück (siehe [Betrieb](betrieb.md#update-über-die-webseite)).
- **Diagnose** erstellt einen Bericht mit Versionen, Zustand und den letzten Zeilen des Protokolls. Schlüssel, Adressen,
  Namen und Items sind darin unkenntlich. Sieh ihn trotzdem kurz durch, bevor du ihn in ein Issue stellst.

## Was sofort wirkt und was einen Neustart braucht

Diese Einstellungen wirken **sofort**, ohne Neustart:
- Nacht (alle Felder außer „Türgong in der Ruhezeit“)
- Helligkeit und Ruhe-Helligkeit
- Startlautstärke der Musik
- Radio-Favoriten (Suchen, Hinzufügen, Sortieren, Entfernen)
- TimeTree (Ein/Aus, E-Mail, Passwort)
- „Nach neuen Versionen sehen“ und „Eigene Kacheln auf diesem Gerät“

Alle anderen Änderungen (Kacheln, Ansagen, Sprache, openHAB, Gemini, Kameras, Music Assistant, AirPlay)
brauchen einen **Neustart**. Die Seite zeigt dann:

> Wird übernommen – der Show startet neu (ca. 15 s), Musik stoppt.

Danach lädt die Seite von selbst neu, sobald der Show wieder da ist. Kommt er nach 90 Sekunden nicht
zurück, steht das auf der Seite. Startet reloaded mehrmals hintereinander nicht, übernimmt TECHO5.
Oben auf der Seite steht dann „Zuletzt hat TECHO5 übernommen“ mit dem Grund (siehe [Betrieb](betrieb.md)).

## Wenn beim Speichern etwas nicht stimmt

- **Feld rot**: Der Wert ist ungültig, zum Beispiel eine Breite über 90. Die Erklärung steht unter
  dem Feld, und die Karte klappt von selbst auf. Gespeichert wurde **nichts**, die Datei auf dem
  Gerät bleibt unverändert.
- **„Die Einstellungen wurden inzwischen geändert …“**: Jemand hat in der Zwischenzeit am Gerät
  (Zahnrad) oder in einem anderen Browserfenster gespeichert. Die Seite überschreibt das nicht.
  Mit „Neu laden“ holst du den aktuellen Stand. Deine Eingaben auf der Seite gehen dabei verloren,
  trag sie danach noch einmal ein.
- **„Die Anmeldung ist abgelaufen“**: Neuen Code am Zahnrad holen und anmelden. Die Eingaben auf
  der Seite bleiben erhalten, danach noch einmal „Speichern“ drücken.

## Wo die Konfiguration liegt

Seite und Zahnrad schreiben die Konfiguration **auf dem Gerät**, in `/data/misc/techo-reloaded/config.json`
(Modus 0600). Der Installer schreibt sie nur bei der ersten Installation und nur, wenn es noch keine gibt;
`update` und eine erneute Installation lassen sie, wie sie ist. `uninstall --purge` löscht sie. Den Aufbau
mit Platzhaltern zeigt [config.example.json](../config.example.json).

## Das Zahnrad am Gerät

Das Zahnrad oben in der Seitenleiste öffnet ein Blatt mit Helligkeit, Lautstärke (je ein Streifen aus
Segmenten), dem Nachtmodus (an/aus) sowie Adresse, QR-Code und Anmeldecode der Webseite. Ohne Antippen
schließt es sich nach 30 Sekunden. Kacheln und WLAN lassen sich hier nicht ändern: Kacheln stellst du auf
der Webseite ein, das WLAN bleibt Sache von TECHO5.

Jedes Öffnen des Blatts erzeugt einen **neuen Code**. Der Code gilt 5 Minuten, danach steht dort
„Code abgelaufen“. Dann das Blatt schließen und neu öffnen.

## Grenzen und Sicherheit

- **Kein HTTPS.** Die Seite läuft mit einfachem `http` im Heimnetz. Wer im Heimnetz den Datenverkehr
  mitlesen kann, sieht den Sitzungs-Cookie und könnte die Seite dann nutzen. Der Cookie gilt nicht nur für
  den Port der Seite, weil Cookies keine Ports kennen. Nutze die Seite nur im eigenen Netz und melde dich
  danach ab.
- **Falsche Adresse im Netz.** Wer dem Browser eine falsche Adresse für den Show vortäuschen will (mDNS),
  muss dazu schon im Heimnetz sein.
- **Anmeldung sperren.** Jemand im Heimnetz kann durch absichtlich falsche Versuche die Anmeldung für kurze
  Zeit sperren (die Begrenzung gilt für alle gemeinsam). Einbrechen kann er so nicht. Einige Minuten warten
  und neu versuchen.
- **Touch kaputt.** Ohne funktionierenden Touchscreen gibt es keinen Anmeldecode. Dann meldest du dich auf
  der Seite mit dem **API-Token** an („Mit API-Token anmelden“).
- **IPv6-Zonenangaben** (zum Beispiel `fe80::1%eth0`) lehnt die Seite ab. Nutze den Gerätenamen oder die
  IPv4-Adresse.
