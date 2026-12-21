"""Release files from GitHub, their checksums, and the TECHO5 versions a release was tested on."""
import hashlib
import json
import os
import re
import urllib.error
import urllib.request

# The repository slug lives here and only here (plan 7); --repo overrides it.
REPO = "patrik-dev/techo5-openhab"

ASSETS = ("reloaded-arm", "compat.json", "SHA256SUMS")


class ReleaseError(Exception):
    """A download failed or a file does not match its checksum: nothing is uploaded."""


def asset_url(repo, tag, name):
    if tag:
        return "https://github.com/{}/releases/download/{}/{}".format(repo, tag, name)
    return "https://github.com/{}/releases/latest/download/{}".format(repo, name)


class HttpsOnlyRedirect(urllib.request.HTTPRedirectHandler):
    """Follows redirects (GitHub sends release files on to its storage) only to HTTPS addresses."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if not newurl.lower().startswith("https://"):
            raise urllib.error.URLError("redirect to a non-HTTPS address refused: " + newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def fetch_url(url):
    """Downloads url over HTTPS (urllib checks the certificate); redirects only to HTTPS."""
    if not url.lower().startswith("https://"):
        raise ReleaseError("not an HTTPS address: " + url)
    req = urllib.request.Request(url, headers={"User-Agent": "techo5-openhab-installer"})
    opener = urllib.request.build_opener(HttpsOnlyRedirect())
    try:
        with opener.open(req, timeout=60) as r:
            if not r.geturl().lower().startswith("https://"):
                raise ReleaseError("download ended at a non-HTTPS address: " + r.geturl())
            return r.read()
    except ReleaseError:
        raise
    except Exception as e:  # noqa: BLE001 - every failure is a failed download
        raise ReleaseError("download failed: {} ({})".format(url, e))


def parse_sums(text):
    """SHA256SUMS ("<hex>  <name>" or "<hex> *<name>") as {name: hex}."""
    sums = {}
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        parts = line.split(None, 1)
        if len(parts) != 2 or not re.fullmatch(r"[0-9a-fA-F]{64}", parts[0]):
            raise ReleaseError("SHA256SUMS: unreadable line: " + line[:80])
        name = parts[1].strip()
        if name.startswith("*"):
            name = name[1:]
        sums[os.path.basename(name)] = parts[0].lower()
    return sums


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def check(name, data, sums):
    want = sums.get(name)
    if want is None:
        raise ReleaseError("SHA256SUMS has no line for " + name)
    got = sha256(data)
    if got != want:
        raise ReleaseError("checksum mismatch for {}: expected {}, got {}. Nothing was uploaded.\n"
                           "Prüfsumme stimmt nicht: es wurde nichts hochgeladen.".format(name, want, got))


def download(repo, tag, dest, fetch=fetch_url):
    """Downloads the release's files into dest and checks them. Returns (binary path, compat list)."""
    sums = parse_sums(fetch(asset_url(repo, tag, "SHA256SUMS")).decode("utf-8", errors="replace"))
    files = {}
    for name in ("reloaded-arm", "compat.json"):
        data = fetch(asset_url(repo, tag, name))
        check(name, data, sums)
        files[name] = data
    binary = os.path.join(dest, "reloaded-arm")
    with open(binary, "wb") as f:
        f.write(files["reloaded-arm"])
    return binary, parse_compat(files["compat.json"])


def check_local(path, sums_path):
    """--file/--sums: the file must match its line in the sums file (by its own name, else the
    line for reloaded-arm)."""
    with open(path, "rb") as f:
        data = f.read()
    with open(sums_path, "rb") as f:
        sums = parse_sums(f.read().decode("utf-8", errors="replace"))
    name = os.path.basename(path)
    if name not in sums and "reloaded-arm" in sums:
        name = "reloaded-arm"
    check(name, data, sums)


def parse_compat(data):
    """compat.json ({"techo5": [...], "board": "cronos"}) as the list of tested TECHO5 versions."""
    try:
        v = json.loads(data.decode("utf-8") if isinstance(data, bytes) else data)
        versions = v["techo5"]
        if not isinstance(versions, list) or not all(isinstance(x, str) for x in versions):
            raise ValueError("techo5 is not a list of strings")
        return versions
    except (ValueError, KeyError, TypeError) as e:
        raise ReleaseError("compat.json unreadable: {}".format(e))


# The same match as compat.ReadTECHO5 in Go (echod/reloaded/compat/compat.go): Go's \d and \s are
# ASCII, and its $ without (?m) is the end of the text only.
_DAEMON_VERSION = re.compile(rb"daemon echod version (v[0-9]+\.[0-9]+\.[0-9]+)(?:[\t\n\f\r ]|\Z|\()")


def parse_techo5_release(data):
    """The TECHO5 daemon version in /etc/techo5-release ("daemon echod version vX.Y.Z"), or None."""
    if isinstance(data, str):
        data = data.encode("utf-8")
    m = _DAEMON_VERSION.search(data)
    return m.group(1).decode("ascii") if m else None
