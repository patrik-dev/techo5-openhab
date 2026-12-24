[English](../en/operation.md) · **Deutsch**

# Betrieb: reloaded startet beim Einschalten

Nach `install.py install` läuft reloaded auf dem Echo Show ohne Rechner: Bei jedem Einschalten startet es
von selbst anstelle des Assistenten von TECHO5. Geht etwas schief, kommt TECHO5 von allein zurück – der
Show steht nie ohne Sprachassistent da und startet nicht endlos neu.

## Was beim Einschalten passiert

1. Der Show startet das Linux von TECHO5 wie immer. Ganz am Ende führt TECHO5 die Datei
   `/data/techo5-linux/rc.local` aus (die schreibt der Installer).
2. `rc.local` prüft zuerst, ob sich reloaded überhaupt starten lässt; ist die Datei kaputt, tut es nichts,
   und TECHO5 startet wie gewohnt. Sonst legt es die „Halte“-Datei `/run/techo5/hold` an – solange es sie
   gibt, startet der Assistent von TECHO5 nicht – und startet den **Aufpasser** (`reloaded -supervise`).
3. Der Aufpasser prüft zuerst, ob reloaded jetzt laufen darf (siehe nächster Abschnitt). Wenn nicht, löscht
   er die Halte-Datei, und TECHO5 startet wie gewohnt.
4. Sonst zählt er den Start mit (Datei `boots`), beendet TECHO5, falls es schon gestartet war, wartet – nur
   wenn TECHO5 nicht lief – bis zu einer Minute auf das WLAN und startet reloaded.
5. Ab da passt er auf: Beendet sich reloaded sauber (etwa nach einem `update`), startet er es sofort neu.
   Stürzt es ab, startet er es nach 2 Sekunden neu. Braucht eine gespeicherte Einstellung einen Neustart,
   startet reloaded sich selbst neu (es lädt sich im selben Vorgang frisch); der Aufpasser merkt davon
   nichts, und es zählt nicht als Absturz.

Bis das Bedienfeld erscheint, dauert es nach dem Einschalten etwa so lange wie bei TECHO5.

**SSH unter dem Aufpasser:** Sonst startet TECHO5 selbst den SSH-Zugang (dropbear); unter dem Aufpasser
läuft der Assistent von TECHO5 aber nicht. Deshalb startet der Aufpasser SSH, gleich nachdem er TECHO5
beendet hat, und zwar genau so, wie TECHO5 es täte: nur wenn SSH in den TECHO5-Einstellungen eingeschaltet
ist, ein SSH-Schlüssel hinterlegt ist und der Show seinen Home-Assistant-Schlüssel hat; nur mit Schlüssel
(kein Passwort), mit TECHO5s Hostschlüsseln, und nie ein zweites Mal. Er schaut jede Minute nach und
startet einen beendeten SSH-Dienst neu – auch wenn reloaded selbst immer wieder abstürzt. Im
Aufpasser-Protokoll (`supervise.log`) steht dazu zum Beispiel `ssh: started` oder
`ssh: off in TECHO5 settings`. Ist SSH in TECHO5 aus, bleibt es aus. Der Installer prüft das vorher
(`reloaded -ssh-check`) und bricht ab, ohne etwas zu ändern, wenn nach einem Neustart kein SSH käme.

## Wann TECHO5 von selbst zurückkommt

Der Aufpasser gibt den Show an TECHO5 zurück (er löscht die Halte-Datei, TECHO5 startet nach wenigen
Sekunden) und schreibt den Grund mit Uhrzeit in die Datei `fallback`, wenn:

- **TECHO5 gerade ein Update prüft** – ein neues System (Slot) oder ein neuer Kernel ist „auf Probe“. Die
  Probe gilt erst als bestanden, wenn TECHO5 selbst eine Weile gelaufen ist; reloaded würde sie verhindern.
  Nach der Probe startet beim nächsten Einschalten wieder reloaded.
- **reloaded fünfmal innerhalb von 10 Minuten abstürzt.** Beim nächsten Einschalten versucht es reloaded
  wieder.
- **sich TECHO5 nicht innerhalb von 15 Sekunden beenden lässt.**
- **der Aufpasser selbst einen Fehler hat und abstürzt** – er beendet vorher reloaded.
- **der Show in einer Startschleife hängt:** reloaded ist dreimal hintereinander gestartet, ohne
  zwischendurch 10 Minuten am Stück zu laufen. Ab dem vierten Einschalten läuft TECHO5 – und zwar so lange,
  bis `install.py install` wieder ausgeführt wird. Läuft reloaded 10 Minuten am Stück, fängt die Zählung
  wieder bei null an. Die Webseite nennt das „bis reloaded neu eingerichtet wird“.

Läuft reloaded danach wieder, steht oben auf der Einstellungsseite „Zuletzt hat TECHO5 übernommen“ mit
Grund und Uhrzeit, bis jemand „Gelesen“ drückt. `install.py status` zeigt den Grund ebenfalls.

Eine TECHO5-Version, mit der reloaded nicht getestet ist, ist **kein** Grund für einen Rückfall: reloaded
läuft weiter, und die Einstellungsseite zeigt einen Hinweis (siehe [Installation](installation.md#andere-techo5-version)).

## Update über die Webseite

„Jetzt aktualisieren“ (Einstellungen, **Updates**) lädt das neueste Release von GitHub in
`/data/techo-reloaded/reloaded.update`. Vor dem Tausch prüft das Gerät die Prüfsumme aus `SHA256SUMS`, die
TECHO5-Version und, ob das neue Programm hier startet und die Konfiguration annimmt. Dann beendet sich reloaded, und der
Aufpasser tauscht das Programm aus. Das alte bleibt als `reloaded.old` liegen.

Zehn Minuten lang ist die neue Version auf Probe. Stürzt sie in dieser Zeit dreimal ab oder startet das Gerät
viermal neu, holt der Aufpasser die alte zurück, und die Webseite sagt es. Danach wird `reloaded.old` gelöscht. Der
Stand steht in `update.json` und übersteht auch einen Stromausfall.

Die Prüfsumme schützt vor einem beschädigten Download, nicht vor einem gefälschten Release: Sie kommt aus derselben Quelle.

## Notweg ohne Rechner

**Den Stecker ziehen und wieder einstecken, jedes Mal erst wenn Uhr und Kacheln von reloaded zu sehen
sind und dann noch 5 Sekunden gewartet wurde. Das fünf- bis sechsmal innerhalb von 10 Minuten – danach
läuft TECHO5. Ein Mal mehr schadet nicht.**

Das ist die Startschleife von oben, absichtlich ausgelöst. Erst wenn das Bedienfeld von reloaded erscheint,
ist der Start mitgezählt – das Logo beim Hochfahren reicht noch nicht. TECHO5 bleibt dann, auch nach
weiteren Neustarts, bis `install.py install` wieder ausgeführt wird. Schon der Start durch den Installer
zählt als erster Start; ein Neustart in den 10 Minuten danach zählt also schon als zweiter.

## Die Befehle

Alle mit `python3 tools/install.py <befehl> --host <show> --key <schlüssel>`; Einzelheiten unter
[Installation](installation.md).

| Befehl | Was er tut |
| --- | --- |
| `install` | Lädt reloaded, kopiert es auf den Show, prüft, ob es jetzt starten darf, schreibt `rc.local` und startet gleich den Aufpasser. Setzt die Startschleifen-Zählung und den letzten Rückfall-Grund zurück. Gibt es schon ein `rc.local`, das nicht vom Installer stammt, bricht er ab. |
| `update` | Neue Version von reloaded; nur reloaded wird ausgetauscht und neu gestartet. |
| `uninstall` | Löscht `rc.local` (nur das des Installers) und beendet Aufpasser und reloaded: TECHO5 läuft wieder, auch nach jedem Neustart. reloaded, Konfiguration und Protokolle bleiben auf dem Show (mit `--purge` nicht). |
| `restore` | TECHO5 sofort zurück – aber nur bis zum nächsten Neustart, dann startet wieder reloaded. |
| `logs --boot` | Was beim Start passiert ist: Protokoll des Aufpassers, der letzte Rückfall-Grund, die Startschleifen-Zählung und das Ende des Absturzprotokolls. |
| `logs` | Das Protokoll von reloaded selbst (`--follow` folgt ihm). |
| `status` | Was gerade läuft, die Versionen und der letzte Rückfall-Grund. |

## Wo die Dateien liegen

Programm und Protokolle liegen auf dem Show im Ordner `/data/techo-reloaded/`:

- `reloaded` – das Programm
- `supervise.log` – was der Aufpasser getan hat (Starts, Abstürze, Rückgabe an TECHO5); über 1 MB wird es
  beim Start des Aufpassers nach `supervise.log.1` kopiert und geleert
- `reloaded.log` – das Protokoll von reloaded; über 5 MB wird es beim nächsten Start zu `reloaded.log.1`,
  und während reloaded läuft, prüft der Aufpasser alle 10 Minuten und kopiert es über 5 MB nach
  `reloaded.log.1` und leert es
- `crash.log` – Bericht, falls reloaded abgestürzt ist (nur Art und Stelle, Modus 0600; über 1 MiB beim
  Start zu `crash.log.1`)
- `fallback` – Uhrzeit und Grund, warum zuletzt TECHO5 übernommen hat
- `boots` – wie oft reloaded hintereinander gestartet ist, ohne 10 Minuten zu laufen

Die Konfiguration liegt in `/data/misc/techo-reloaded/config.json` (Modus 0600). `rc.local` selbst liegt in
`/data/techo5-linux/rc.local`; was es beim Start ausgibt, steht in `/data/techo5-linux/rc.local.log`.

## Am Gerät geprüft (Dezember 2026)

- Der Installer schreibt `rc.local` und startet den Aufpasser; reloaded läuft unter ihm.
- `kill -9` von reloaded: neuer Prozess nach etwa 2 s, der Show startet nicht neu.
- Fünf Abstürze in 10 Minuten: TECHO5 übernimmt, `fallback` nennt den Grund.
- Nach einem Neustart sind nach etwa 30 Sekunden Aufpasser, reloaded und SSH da (`ssh: started`).
- `restore`: TECHO5 sofort, nach dem Neustart wieder reloaded. `uninstall`: TECHO5 auch nach dem Neustart.
  Eine abgeschnittene Programmdatei: nach dem Neustart startet TECHO5, keine Halte-Datei. Danach jeweils
  `install`, und alles lief wieder.
- Nach 10 Minuten Laufzeit steht `boots` wieder auf 0.
- Nachts mit dunkler Uhr braucht der ganze Dienst etwa 11 % eines Kerns, wenn das Weckwort nachts ruht.
