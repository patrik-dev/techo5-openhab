# Releasing (maintainers)

[Deutsch](../de/veroeffentlichen.md)

## Once, before the first release

1. Make the repository **public first**. The release workflow signs `reloaded-arm` with a build
   attestation, which GitHub only offers for public repositories: push the first tag only after the
   repository is public.
2. Switch on **Private vulnerability reporting**: repository **Settings**, **Advanced Security** (on
   older pages **Code security**), **Private vulnerability reporting**, **Enable**.
   [SECURITY.md](../../SECURITY.md) sends reports there.

## Each release

1. Test on a Show. If a new TECHO5 version was tested, add it to `TestedTECHO5` in
   `echod/reloaded/board/board_*.go` (the only list: `compat.json` and the release notes come from it).
2. Tag and push the tag: `git tag v1.2.3` and `git push origin v1.2.3`.
3. The release workflow runs the tests, builds `reloaded-arm`, `reloaded-dot-arm`, `reloaded-dot3-arm`, `reloaded-dot4-arm` and `reloaded-dot5-arm` with Go 1.27.5 and creates a **draft**
   release with `compat.json`, `SHA256SUMS` and notes that start with the tested TECHO5 versions.
4. Read the draft and publish it.
