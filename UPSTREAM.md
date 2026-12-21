# Upstream: TECHO5

`echod/` ist eine Kopie des Go-Daemons von TECHO5, die hier als Plattform dient (Mikrofon, Wake Word, Lautsprecher, Watchdog u. a.).

## Quelle

- Repository: https://github.com/HuskerMinion/techo5 (Verzeichnis `echod/`)
- Release: `v1.6.84` (Commit `ef8ee67`, die Version, die auf dem Gerät läuft)
- Commit-Datum: 2026-12-19
- Übernommen am: 2026-12-20 (vorher: Commit `fefb1019`)
- Modulpfad upstream: `github.com/HuskerMinion/techo5/echod`, hier: `github.com/patrik-dev/techo5-openhab/echod`
- Lizenz: MIT, siehe `echod/LICENSE` und `echod/NOTICE`

## Regel

`echod/` außerhalb von `echod/reloaded/` und `echod/cmd/reloaded*/` wird nicht verändert. Muss doch etwas geändert werden, dann als eigener Commit mit Eintrag unter "Lokale Änderungen" (Datei, Grund).

Eigener Code liegt nur unter `echod/reloaded/` und `echod/cmd/reloaded*/`.

## Lokale Änderungen

- Modulpfad: `echod/go.mod` und alle Imports in `echod/` nutzen `github.com/patrik-dev/techo5-openhab/echod`
  statt `github.com/HuskerMinion/techo5/echod` (Grund: eigenes Go-Modul des veröffentlichten Projekts). Sonst
  ist `echod/` außerhalb von `echod/reloaded/` und `echod/cmd/reloaded*/` unverändert.

## Upstream übernehmen

1. Neuen Branch anlegen.
2. Neue Kopie ziehen: `git -C <techo5> archive <commit> echod | tar -x -C <techo-reloaded>` und dabei alles außer `echod/reloaded/` und `echod/cmd/reloaded*/` ersetzen.
3. Diff prüfen (insbesondere die von uns importierten `internal/`-Pakete), bauen und testen.
4. Den Modulpfad in `go.mod` und allen Imports wieder auf `github.com/patrik-dev/techo5-openhab/echod` setzen.
5. Commit und Datum in dieser Datei aktualisieren. `echod/reloaded/` bleibt unberührt.
