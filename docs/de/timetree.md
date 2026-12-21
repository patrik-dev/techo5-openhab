[English](../en/timetree.md) · **Deutsch**

# TimeTree (inoffiziell, nur lesend)

> **Warnung: inoffiziell.** Diese Anbindung nutzt die Web-Schnittstelle von TimeTree, die TimeTree nicht
> für Dritte vorgesehen hat. Sie ist **nicht von TimeTree**, kann **jederzeit brechen** (wenn TimeTree etwas
> ändert) und kann von TimeTree abgeschaltet werden. Fehler dazu gehören in dieses Projekt, nicht zu TimeTree.

Der Show liest den gemeinsamen Kalender aus TimeTree, zeigt ihn auf einer **Kalender-Seite** im Bedienfeld und
beantwortet Fragen zu Terminen per Sprache. Er **liest nur**: Termine eintragen, ändern oder löschen kann er
nicht. Eintragen per Sprache kommt später.

## Einrichtung

1. Auf der Einstellungsseite die Karte **TimeTree (inoffiziell)** öffnen (siehe [Einstellungen](einstellungen.md)).
2. **Kalender von TimeTree lesen** einschalten, die **E-Mail** des TimeTree-Kontos und sein **Passwort**
   eintragen, **Speichern**. Die Änderung wirkt ohne Neustart.

Es geht nur ein Konto mit E-Mail und Passwort (keine Anmeldung über einen anderen Dienst). Das Passwort trägst du
nur ein: Die Seite zeigt es nie wieder an („gesetzt ✓“), und ein leeres Feld behält das gespeicherte. Ändert
sich die E-Mail-Adresse, musst du das Passwort neu eingeben; die Termine des alten Kontos verwirft der Show dann.
Ausschalten stoppt alles; die gespeicherte Sitzung
und der Zwischenspeicher bleiben liegen (siehe unten) und werden beim Wiedereinschalten weiterverwendet, wenn
das Konto dasselbe ist.

Unter der Karte steht, wie es läuft: „verbunden, 2 Kalender, zuletzt abgeglichen 13:10“, vor dem ersten Abgleich
„wartet auf ersten Abgleich“, oder der Grund, warum es nicht geht. Die Zeile wird beim Laden der Seite gelesen.

## Was gelesen wird

- **Alle Kalender** des Kontos, mit ihren Terminen, **Wiederholungen** (der Show rechnet sie selbst aus) und
  **Geburtstagen**, im Suchfenster von etwa einem Jahr zurück bis etwa einem Jahr voraus.
- **Nicht gelesen** werden Notizen, Orte und Teilnehmer.

## Was Gemini sieht

Nur bei einer Frage zu Terminen und nur, was zur Frage passt: je Treffer **Titel, Datum, Uhrzeit, Ende** und ob
es ein **Geburtstag** ist, höchstens **8 Treffer**. Der Kalender, seine Farbe, Notizen, Orte und Personen gehen
nicht hinaus, ebenso wenig die E-Mail und das Passwort. Mehr zu allem, was an Google geht, unter
[Gemini](gemini.md#was-an-google-geht). Ohne Frage zu Terminen geht nichts aus dem Kalender an Google.

## Abgleich, Wartezeiten und Sperre

- Der Show gleicht **alle 15 Minuten** ab und **nach jedem Start einmal ganz**.
- Nach **Fehlern** wartet er **15 Minuten**, bei jedem weiteren Fehler doppelt so lang, **höchstens 2 Stunden**.
  Ein gelungener Abgleich setzt das zurück.
- Meldet TimeTree **zu viele Anmeldungen** (Fehlercode −495), meldet sich der Show **60 Minuten** lang nicht
  an.
- Sind **E-Mail oder Passwort falsch**, oder gibt TimeTree bei der Anmeldung eine Antwort, die der Show nicht
  kennt (etwa eine Bestätigung), versucht er es **nicht erneut, bis du E-Mail oder Passwort änderst**. So sperrt
  er dein Konto nicht aus Versehen. Dieser Zustand und die 60-Minuten-Sperre **überleben einen Neustart**.

## Dateien auf dem Show

Beide liegen unter `/data/misc/techo-reloaded/`, nur für den Dienst lesbar (Modus 0600):

| Datei | Inhalt |
|---|---|
| `timetree-session.json` | die angemeldete Sitzung (nie dein Passwort), dazu ein etwaiger Sperrzustand |
| `timetree-cache.json` | die ausgerechneten Termine des Suchfensters (Titel, Zeiten, Farbe, Geburtstag); wird nur geschrieben, wenn sich etwas geändert hat |

Der Zwischenspeicher sorgt dafür, dass die Kalender-Seite und die Sprachsuche nach einem Neustart sofort Termine
haben, auch wenn TimeTree gerade nicht antwortet. Beide Dateien kannst du löschen; dann meldet sich der Show neu an
und lädt alles neu. Mit `install.py uninstall --purge` verschwinden sie mit der übrigen Konfiguration.

## Die Kalender-Seite

Ganz hinten im Bedienfeld: Auf der letzten Kachelseite nach links wischen (ein Punkt mehr unten). Links steht
groß der **nächste Termin, der noch nicht begonnen hat**, mit Tag, Uhrzeit und dazu, wie bald er kommt („in 3
Std.“, „morgen“). Rechts die Liste: zuerst, was **läuft** („läuft bis 18:00“), danach die folgenden, mit Uhrzeit,
Farbpunkt (bei Geburtstagen eine Torte) und Titel. Nach rechts wischen schließt sie, nach **60 Sekunden** ohne
Berührung kommt Seite 1 zurück. Mehr dazu unter [Bedienfeld](bedienfeld.md#die-kalender-seite).

## Per Sprache fragen

Gemini hat dafür das Werkzeug `calendar_search`, das **nur angeboten wird, solange TimeTree eingerichtet ist**.
Beispiele:

- „Was steht morgen an?“
- „Wann ist der nächste Zahnarzttermin?“
- „Was haben wir am Samstag vor?“
- „Wann hat Oma Geburtstag?“
- „Wann war der letzte Elternabend?“

Die Antwort kommt aus dem Zwischenspeicher, kostet also keinen Netzzugriff. Ist der Stand älter als eine Stunde,
nennt der Show ihn. Termine eintragen oder ändern kann er noch nicht und sagt das auch.

## Fehlermeldungen

Diese Texte erscheinen unter der Karte, auf der Kalender-Seite und in der Antwort der Stimme:

| Text | Was tun |
|---|---|
| E-Mail oder Passwort falsch – bitte in den Einstellungen prüfen. | In TimeTree selbst anmelden, um zu prüfen, dass die Angaben stimmen, dann E-Mail und Passwort auf der Karte neu eintragen. Bis dahin meldet sich der Show nicht mehr an. |
| TimeTree hat zu viele Anmeldungen gemeldet; nächster Versuch um HH:MM. | Warten; der Show versucht es zur genannten Zeit (nach 60 Minuten) von selbst. Nichts ändern, das hilft nicht. |
| Die Anmeldung bei TimeTree ging nicht (vielleicht verlangt TimeTree eine Bestätigung); bitte in den Einstellungen neu eintragen. | In TimeTree selbst anmelden und eine etwaige Bestätigung erledigen, dann E-Mail und Passwort neu eintragen. |
| TimeTree ist gerade nicht erreichbar. | Meist das Netz oder TimeTree selbst; der Show versucht es mit wachsenden Pausen (15 Minuten bis 2 Stunden) wieder. Die zuletzt abgeglichenen Termine bleiben sichtbar. |
| TimeTree antwortet anders als erwartet (die inoffizielle Schnittstelle hat sich vielleicht geändert). | TimeTree hat vermutlich etwas geändert. Ein Update dieses Projekts abwarten; ein Fehlerbericht hilft. |

Das Protokoll von reloaded nennt den Abgleich nur, wenn sich sein Zustand ändert (der erste Erfolg, ein neuer Fehler, die
Erholung danach: „timetree: synced“, „timetree: sync failed“), also nicht alle 15 Minuten, und ohne E-Mail, Passwort
oder Antworten von TimeTree (siehe [Anleitung](anleitung.md#wenn-etwas-hakt-am-rechner)).

## Datenschutz

Der Show spricht mit den Servern von TimeTree, sonst mit niemandem, und schickt an TimeTree nur die Anmeldung und die
Abfrage deiner Kalender. Nichts geht an den Autor dieses Projekts. Was bei einer Sprachfrage an Google geht, steht
oben.
