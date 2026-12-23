# Musik

Der Show spielt Radio und, über Music Assistant, Lieder aus deiner Musikzentrale. Es spielt immer nur eine
Quelle: Startest du einen Sender oder ein Lied, endet die bisherige Musik.

## Musik per Sprache

Nach „Alexa“ zum Beispiel:

| Gesagt | Was passiert |
|---|---|
| „Spiel SWR3“ | Der Favorit mit diesem Namen, sonst ein passender Sender aus dem Internet |
| „Spiel Wonderwall von Oasis“ | Das Lied, über Music Assistant (nur wenn es eingerichtet ist) |
| „Pause“ / „Fortsetzen“ | Die Musik anhalten bzw. weiterspielen |
| „Nächstes Lied“ | Bei Musik aus Music Assistant das nächste Lied; beim Radio sagt der Show, dass das nicht geht |
| „Stopp“ | Musik aus |
| „Lauter“ / „Leiser“ | Eine Stufe lauter oder leiser |
| „Lautstärke 3“ | Lautstärke 0 bis 10 |
| „Was läuft gerade?“ | Der Sender und, wenn der Sender ihn meldet, der Titel |

- „**Weiter**“ heißt bei pausierter Musik fortsetzen.
- Klingelt ein **Timer**, beendet „Alexa, stopp“ nur das Klingeln; ein zweites „Alexa, stopp“ beendet die
  Musik.
- Passen mehrere Sender zu einem vagen Wunsch, spielt der Show nichts und fragt nach, welcher gemeint ist.
- Es gibt **eine Lautstärke** für Musik, Antworten und Gerätetöne; Ansagen haben ihre eigene. Timer und Gong
  sind immer mindestens auf Stufe 3 zu hören. Sobald du „Alexa“ sagst, geht die Musik bis zum Ende der
  Antwort auf Stufe 1 (Einstellung „Musik beim Zuhören“), nicht auf Pause; danach spielt sie in ihrer
  eigenen Lautstärke weiter. Bei Ansagen und klingelnden Timern genauso.

## Music Assistant

Music Assistant ist die Musikzentrale in deinem Heimnetz: Dort sind deine Musikquellen
eingerichtet. Der Show ist dort ein Lautsprecher und spielt per AirPlay, was Music Assistant ihm schickt. So
suchst und startest du Lieder per Sprache; Pause, Fortsetzen, Nächstes Lied und Stopp wirken auf diese Musik.

Unter **Music Assistant** auf der Einstellungsseite trägst du die Adresse und den Token ein und prüfst mit
**Verbindung testen**, ob alles zusammenpasst. Ohne Adresse und Token bleibt es beim Radio.

## AirPlay

Über **AirPlay** können auch dein iPhone oder Mac Musik auf den Show schicken. Wer im WLAN ist, darf das,
auch Gäste, ohne Passwort. Der Name, unter dem der Show erscheint, und der Modus stehen unter **AirPlay**.
Die Lautstärke am iPhone und in Music Assistant stellt die Lautstärke des Show.

## Radio

Unter **Musik** legst du **Radio-Favoriten** an: Du suchst den Sender dort einfach nach seinem Namen, die
Adresse des Streams und das Logo kommen vom freien Senderverzeichnis Radio-Browser. Einen Favoriten nimmt
der Show immer zuerst. Beim Vergleich zählen Groß- und Kleinschreibung, Umlaute, Leerzeichen und ein
vorangestelltes „Radio“ nicht: „Radio SWR 3“ findet den Favoriten „SWR3“. Was du anlegen und sortieren
kannst, steht unter [Radio-Favoriten](einstellungen.md#radio-favoriten).

Ohne passenden Favoriten sucht der Show im freien Senderverzeichnis im Internet. Bricht ein Sender ab,
verbindet der Show bis zu dreimal neu; danach sagt er, dass der Sender nicht erreichbar ist.

## Radio-Ansicht

Die Radio-Ansicht ist wie ein Autoradio: sechs große Tasten mit deinen Favoriten, links die Karte mit dem
Sender, der gerade läuft, rechts die Tasten, darunter die zuletzt gehörten Sender. Laufende Timer zählen
oben neben der Uhr herunter, wie auf den Seiten des Bedienfelds.

- **Öffnen:** Auf der ersten Seite des Bedienfelds oder auf dem Musik-Player von links nach rechts wischen
  (also nach rechts). Zurück geht es mit einem Wisch zurück nach links; nach 60 Sekunden ohne Berührung
  schließt sich die Ansicht von selbst.
- **Tippen** auf eine Taste spielt den Sender. Beim laufenden Sender gibt es Stopp bzw. Wiedergabe sowie
  leiser und lauter.
- **Halten** auf einer leeren Taste speichert den Sender, der gerade läuft, auf den ersten freien Platz.
  Läuft nichts, zeigt der Show den Hinweis „Erst einen Sender spielen“; ist der Sender schon Favorit,
  zeigt er „Schon Favorit“. Auf der Karte des laufenden Senders gibt es dafür auch die Taste **Als Favorit
  speichern**.
  Halten auf einer belegten Taste fragt nach: **Ersetzen** durch den laufenden Sender, **Entfernen** oder
  **Abbrechen**.
- **Zuletzt gehört:** Unter den Tasten stehen die letzten vier Sender, die kein Favorit sind. Tippen spielt
  einen, Halten macht ihn zum Favoriten. Die Liste bleibt auch nach einem Neustart erhalten.
- **Mehr als 6 Favoriten:** Auf den Tasten liegen nur die ersten 6. Alle weiteren erreichst du weiterhin
  per Sprache („Alexa, spiel …“).
- **Logos:** Die Bilder der Sender lädt der Show selbst aus dem Internet (Radio-Browser). Das geht nur
  mit Internet, nur für kleine Bilder (PNG, JPEG oder GIF) und kommt erst kurz nach dem Öffnen; ein Sender
  ohne Logo zeigt an dessen Stelle seine Anfangsbuchstaben. Geladene Bilder bleiben gespeichert.

## Wenn etwas nicht klappt

| Der Show sagt / die Seite zeigt | Was hilft |
|---|---|
| „Der Sender ist gerade nicht erreichbar.“ | Der Radiosender antwortet nicht; später noch einmal oder die Adresse des Favoriten prüfen. |
| „Verbunden …“, aber „der Show ist dort noch nicht bekannt“ | AirPlay am Show muss an sein, und in Music Assistant muss der AirPlay-Anbieter laufen; dann den Test wiederholen. |
| „Music Assistant ist unter dieser Adresse nicht erreichbar.“ | Adresse und Port prüfen (meist 8095) und ob der Rechner mit Music Assistant läuft. |
| „Der Token wird abgelehnt.“ | In Music Assistant einen neuen Token anlegen und hier eintragen. |
