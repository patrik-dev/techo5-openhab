# Security / Sicherheit

**English** · [Deutsch](#deutsch)

## Reporting a vulnerability

Please do **not** open a public issue for a security problem. Report it privately through GitHub: on the
repository page, **Security**, **Report a vulnerability**. Describe what is affected, how to reproduce it
and which versions you used (techo5-openhab release, TECHO5 version). Do not include your tokens, keys,
passwords, addresses or item names.

This is a hobby project maintained in spare time: expect an answer within a few weeks, not hours. Fixes go
into the next release; there are no backports to older releases.

## Scope

In scope: the code of this repository that is its own, `echod/reloaded/`, `echod/cmd/reloaded*/` and
`tools/` (the installer), and how it runs on the Show (the settings page and HTTP API on port 8181, the boot
supervisor, the AirPlay firewall door, the handling of tokens and keys).

Out of scope here, please report to the project concerned:

- TECHO5 itself (the Linux system, its daemon in `echod/internal/`, SSH, its firewall, its installers):
  [TECHO5](https://github.com/HuskerMinion/techo5).
- openHAB, Music Assistant, Google Gemini, Spotify, the door station's firmware.

Known limits that are documented and not treated as vulnerabilities: the settings page uses plain `http`
inside the home network; anyone on the Wi-Fi may play over AirPlay; someone in the home network can lock
the login for a few minutes with wrong tries. See [docs/en/settings.md](docs/en/settings.md).

## Supported versions

Only the latest release, on the TECHO5 versions its release notes list.

---

## Deutsch

### Eine Sicherheitslücke melden

Bitte **kein** öffentliches Issue für ein Sicherheitsproblem eröffnen. Melde es vertraulich über GitHub: auf
der Seite des Repositorys **Security**, **Report a vulnerability**. Beschreibe, was betroffen ist, wie es sich
nachstellen lässt und welche Versionen du nutzt (Release von techo5-openhab, TECHO5-Version). Keine Tokens,
Schlüssel, Passwörter, Adressen oder Item-Namen mitschicken.

Das ist ein Hobbyprojekt, gepflegt in der Freizeit: Rechne mit einer Antwort innerhalb einiger Wochen, nicht
Stunden. Korrekturen kommen ins nächste Release; ältere Releases werden nicht nachgebessert.

### Was dazugehört

Dazu gehört der eigene Code dieses Repositorys, `echod/reloaded/`, `echod/cmd/reloaded*/` und `tools/` (der
Installer), und wie er auf dem Show läuft (Einstellungsseite und HTTP-Schnittstelle auf Port 8181, der
Aufpasser beim Start, die Firewall-Tür für AirPlay, der Umgang mit Tokens und Schlüsseln).

Nicht hier, sondern beim jeweiligen Projekt melden:

- TECHO5 selbst (das Linux-System, sein Daemon in `echod/internal/`, SSH, seine Firewall, seine Installer):
  [TECHO5](https://github.com/HuskerMinion/techo5).
- openHAB, Music Assistant, Google Gemini, Spotify, die Firmware der Türstation.

Bekannte, beschriebene Grenzen, die nicht als Lücke gelten: Die Einstellungsseite nutzt einfaches `http` im
Heimnetz; jeder im WLAN darf per AirPlay abspielen; jemand im Heimnetz kann die Anmeldung mit falschen
Versuchen für einige Minuten sperren. Siehe [docs/de/einstellungen.md](docs/de/einstellungen.md).

### Unterstützte Versionen

Nur das neueste Release, auf den TECHO5-Versionen, die seine Release-Notizen nennen.
