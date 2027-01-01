# Veröffentlichen (für Maintainer)

[English](../en/releasing.md)

## Einmal, vor dem ersten Release

1. Das Repository **zuerst öffentlich** machen. Der Release-Workflow signiert `reloaded-arm` mit einer
   Build-Attestation, die GitHub nur für öffentliche Repositorys anbietet: den ersten Tag also erst pushen,
   wenn das Repository öffentlich ist.
2. **Private vulnerability reporting** einschalten: im Repository **Settings**, **Advanced Security** (auf
   älteren Seiten **Code security**), **Private vulnerability reporting**, **Enable**.
   [SECURITY.md](../../SECURITY.md) schickt Meldungen dorthin.

## Bei jedem Release

1. Auf einem Show testen. Ist eine neue TECHO5-Version getestet, sie in `TestedTECHO5` in
   `echod/reloaded/board/board_*.go` des Geräts eintragen (die einzige Liste: `compat.json` und die Release-Notizen
   kommen daraus).
2. Taggen und den Tag pushen: `git tag v1.2.3` und `git push origin v1.2.3`.
3. Der Release-Workflow lässt die Tests laufen, baut `reloaded-arm`, `reloaded-dot-arm`, `reloaded-dot3-arm`, `reloaded-dot4-arm` und `reloaded-dot5-arm` mit Go 1.27.5 und legt ein
   **Entwurfs**-Release an, mit `compat.json`, `SHA256SUMS` und Notizen, die mit den getesteten
   TECHO5-Versionen beginnen.
4. Den Entwurf lesen und veröffentlichen.
