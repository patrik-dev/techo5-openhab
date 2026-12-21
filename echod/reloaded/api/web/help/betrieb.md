# Betrieb & Notweg

Auf dem Echo Show laufen zwei Programme: **reloaded** (dieses hier, mit Bedienfeld und dieser Seite) und
das ursprüngliche **TECHO5**. Beim Einschalten startet reloaded von selbst. Geht etwas schief, übernimmt
TECHO5 von allein. Der Show steht also nie ohne Sprachassistent da und startet nicht endlos neu.

## Neustart

- **Stecker ziehen und wieder einstecken** startet den Show neu. Bis das Bedienfeld erscheint, dauert es
  etwa so lange wie früher mit TECHO5. Das Logo beim Hochfahren gehört noch zum Start.
- Speicherst du hier eine Einstellung, die einen Neustart braucht, startet reloaded sich selbst neu (ca.
  15 Sekunden, laufende Musik stoppt). Das zählt nicht als Fehler.

## Der Show reagiert nicht

1. **Eine Minute warten.** Stürzt reloaded ab, startet ein Aufpasser es nach wenigen Sekunden neu.
2. Hilft das nicht: **Stecker ziehen**, kurz warten, wieder einstecken.
3. Kommt der Show danach immer noch nicht richtig hoch, nimmst du den **Notweg** (unten) und sagst Bescheid,
   wer den Show betreut.

## Wenn TECHO5 übernimmt

TECHO5 übernimmt von selbst, wenn reloaded nicht laufen kann oder soll. Solange TECHO5 läuft, gibt es dieses
Bedienfeld und diese Webseite nicht; der Show sieht dann aus und verhält sich wie früher.

Läuft reloaded wieder, steht oben auf dieser Seite **„Zuletzt hat TECHO5 übernommen“** mit dem Grund und der
Zeit („heute 16:17 Uhr“). Hast du ihn gelesen, klickst du auf **Gelesen**: Dann verschwindet er, auch beim
nächsten Öffnen der Seite. Er verschwindet ebenfalls, wenn reloaded neu eingerichtet wird. Übernimmt TECHO5
später noch einmal, steht er wieder da. Die Gründe und was sie bedeuten:

| Grund (Anfang des Satzes) | Was es heißt | Was zu tun ist |
|---|---|---|
| „TECHO5 prüft gerade ein neues System …“ oder „… einen neuen Kernel …“ | TECHO5 hat ein Update bekommen und muss es eine Weile selbst testen. | Nichts. Nach der Probe startet beim nächsten Einschalten wieder reloaded. |
| „reloaded ist …-mal in 10 Minuten abgestürzt …“ oder „… hat sich …-mal in 10 Minuten beendet …“ | reloaded ist wiederholt ausgefallen. | Beim nächsten Einschalten versucht es reloaded wieder. Passiert es öfter: Bescheid sagen. |
| „reloaded ist …-mal hintereinander gestartet worden, ohne 10 Minuten zu laufen (Startschleife) …“ | Der Show wurde mehrmals kurz nacheinander neu gestartet, zum Beispiel über den Notweg. | TECHO5 bleibt, auch nach weiteren Neustarts, bis reloaded neu eingerichtet wird. Das macht, wer den Show betreut. |
| „TECHO5 ließ sich nicht innerhalb von 15 Sekunden beenden …“ | reloaded konnte TECHO5 beim Start nicht ablösen. | Den Show einmal neu starten (Stecker). |
| „Der Aufpasser ist abgestürzt …“ | Der Teil, der reloaded überwacht, hatte einen Fehler. | Den Show neu starten; passiert es wieder: Bescheid sagen. |
| „Welches System gestartet wurde, ist nicht bekannt …“ | Zur Sicherheit startet dann TECHO5. | Den Show neu starten; bleibt es so: Bescheid sagen. |

## TECHO5 mit neuer Version

Steht oben auf dieser Seite „TECHO5 vX ist mit dieser Version nicht getestet“, hat der Show ein anderes
TECHO5 als die, mit denen reloaded geprüft wurde (die getesteten Versionen stehen im Hinweis). reloaded läuft
trotzdem weiter und TECHO5 übernimmt deshalb nicht. Meist geht alles; fällt etwas auf: Bescheid sagen. Wer
den Show betreut, prüft es vor einem Update mit `reloaded -compat-check`.

## Notweg ohne PC

Willst du dauerhaft zurück zu TECHO5, etwa weil reloaded nicht richtig läuft, geht das ohne PC, nur mit dem
Stecker:

**Den Stecker ziehen und wieder einstecken, jedes Mal erst wenn Uhr und Kacheln von reloaded zu sehen sind
und dann noch 5 Sekunden gewartet wurde. Das fünf- bis sechsmal innerhalb von 10 Minuten – danach läuft
TECHO5. Ein Mal mehr schadet nicht.**

- Erst wenn das **Bedienfeld von reloaded** (Uhr und Kacheln) erscheint, ist ein Start mitgezählt. Das Logo
  beim Hochfahren reicht noch nicht.
- Danach bleibt TECHO5, auch nach weiteren Neustarts, bis reloaded wieder eingerichtet wird. Kommt reloaded
  zurück, steht auf dieser Seite „Zuletzt hat TECHO5 übernommen“ mit dem Grund „Startschleife“ (siehe oben).

## Die Seite ist nicht erreichbar

- Läuft gerade **TECHO5** (der Show sieht aus wie früher, kein Bedienfeld)? Dann gibt es diese Seite nicht.
- Sind Show und Handy oder PC im **selben WLAN**?
- Die richtige Adresse zeigt das **Zahnrad** am Show unter „Webseite“, auch als QR-Code.
- Startet der Show gerade neu, eine halbe Minute warten und die Seite neu laden.
