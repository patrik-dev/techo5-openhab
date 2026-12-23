#!/usr/bin/env python3
"""Build the cleaned public tree of this project in a separate git repository.

    python3 tools/export-public.py --out ../techo5-openhab --email ADDRESS [--tag vX.Y.Z] [--dry-run]

What it does:
  * takes every file tracked at HEAD (not the working tree), minus the exclude
    list of tools/export-public.json;
  * scans every file, every path, the commit message and the author for
    forbidden patterns: the generic ones of tools/export-public.json and the
    owner's private ones of the git-ignored local/export-private.json (house
    words, item names, secret values read from the files it names);
    vendored TECHO5 code (the "vendored" globs) is public upstream code and
    skips the generic patterns, but not the private ones;
  * on any hit prints file:line, the KIND and the pattern's index or key name
    (never the matched text) and stops with exit code 1 without writing;
  * otherwise, first run: git init in --out and ONE commit
    "Initial public release"; later runs: replaces the tree (keeps .git) and
    makes ONE commit "Release <tag>". Author and committer are "patrik-dev"
    with the --email address. It never pushes and never adds a remote.

--dry-run only scans (exit 0 clean, 1 on hits). Exit 2 means a usage or setup
error (missing private config or secret source, bad --out, bad --tag).
Python standard library only, 3.9 or newer.
"""
import argparse
import ipaddress
import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

AUTHOR_NAME = "patrik-dev"
# Every public commit says so in its message.
AI_NOTE = "Created with AI assistance (Claude).\n\nCo-Authored-By: Claude <noreply@anthropic.com>"
FIRST_MESSAGE = "Initial public release"
TAG_RE = re.compile(r"^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?$")
SECRET_KEY_RE = re.compile(r"token|secret|key|password|api_key", re.IGNORECASE)
MIN_SECRET_LEN = 8
# The owner's own openHAB label export may be absent; every other private source fails closed.
OPTIONAL_LINE_SOURCES = {"items.txt"}

IPV4_RE = re.compile(r"(?<![\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(/\d{1,2})?(?!\.?\d)")
PRIVATE_NETS = [ipaddress.ip_network(n) for n in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")]
BLOCK_DEFINITIONS = {"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}


class SetupError(Exception):
    pass


# --- patterns -----------------------------------------------------------------

WS_RE = re.compile(r"\s+")
BYTE_ENCODINGS = ("utf-8", "utf-16-le", "utf-16-be")


class Literal:
    """A forbidden substring, matched without regard to case. Its text is never printed.

    Secrets also match with every whitespace and line break removed on both
    sides, so a value wrapped or split over lines is still found."""

    def __init__(self, kind, label, value):
        self.kind, self.label = kind, label
        self.value = value.casefold()
        compact = WS_RE.sub("", self.value)
        self.compact = compact if kind == "secret" and len(compact) >= MIN_SECRET_LEN else None
        variants = {value, value.lower(), value.upper(), value.casefold()}
        self.needles = {v.encode(enc).lower() for v in variants for enc in BYTE_ENCODINGS}

    def found_in(self, text):
        return self.value in text.casefold()

    def found_in_folded(self, folded, compact_folded=None):
        if self.value in folded:
            return True
        return bool(self.compact and compact_folded is not None and self.compact in compact_folded)

    def found_in_bytes(self, lowered):
        return any(n in lowered for n in self.needles)


def private_ipv4_spans(text):
    for m in IPV4_RE.finditer(text):
        octets = [int(g) for g in m.groups()[:4]]
        if any(o > 255 for o in octets):
            continue
        addr = ipaddress.ip_address(".".join(map(str, octets)))
        if not any(addr in net for net in PRIVATE_NETS):
            continue
        if m.group(5) and m.group(0) in BLOCK_DEFINITIONS:
            continue
        yield m.start()


class Generic:
    def __init__(self, index, spec):
        self.kind = spec["kind"]
        self.label = "patterns[%d]" % index
        builtin = spec.get("builtin")
        if builtin == "private_ipv4":
            self._spans = private_ipv4_spans
        elif builtin:
            raise SetupError("unknown builtin pattern %r" % builtin)
        else:
            rx = re.compile(spec["regex"])
            self._spans = lambda text: (m.start() for m in rx.finditer(text))

    def spans(self, text):
        return self._spans(text)


class AllowRule:
    """Exception for one generic KIND: 'path:regex', the regex must match AT the hit."""

    def __init__(self, index, spec):
        rule = spec.get("rule", "")
        path, sep, regex = rule.partition(":")
        if not sep or not path or not regex:
            raise SetupError("allow[%d] must be 'path:regex'" % index)
        if not spec.get("kind") or not spec.get("why"):
            raise SetupError("allow[%d] needs a 'kind' and a 'why'" % index)
        self.index, self.path, self.kind = index, path, spec["kind"]
        self.rx, self.used = re.compile(regex), False

    def covers(self, path, kind, line, col):
        if path == self.path and kind == self.kind and self.rx.match(line, col):
            self.used = True
            return True
        return False


def glob_regex(pattern):
    """'**' matches across folders, '*' and '?' within one path segment."""
    out, i = [], 0
    while i < len(pattern):
        if pattern.startswith("**", i):
            out.append(".*")
            i += 2
        elif pattern[i] == "*":
            out.append("[^/]*")
            i += 1
        elif pattern[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(pattern[i]))
            i += 1
    return re.compile("".join(out) + r"\Z")


class Vendored:
    """Paths of vendored upstream code: exempt from the generic patterns only."""

    def __init__(self, spec):
        spec = spec or {}
        self.include = [glob_regex(g) for g in spec.get("include", [])]
        self.exclude = [glob_regex(g) for g in spec.get("except", [])]

    def __contains__(self, path):
        return any(r.match(path) for r in self.include) and not any(r.match(path) for r in self.exclude)


def load_public(path):
    try:
        cfg = json.loads(Path(path).read_text(encoding="utf-8"))
    except (OSError, ValueError) as e:
        raise SetupError("cannot read %s: %s" % (path, e))
    excludes = list(cfg.get("exclude", []))
    generics = [Generic(i, s) for i, s in enumerate(cfg.get("patterns", []))]
    allows = [AllowRule(i, s) for i, s in enumerate(cfg.get("allow", []))]
    return excludes, generics, allows, Vendored(cfg.get("vendored"))


def _resolve(repo, name):
    p = Path(name)
    return p if p.is_absolute() else repo / p


def _env_values(path):
    out = []
    for raw in path.read_text(encoding="utf-8-sig").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        key = key.strip()
        if key.startswith("export "):
            key = key[len("export "):].strip()
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
            value = value[1:-1]
        out.append((key, value))
    return out


def _json_values(node, trail=""):
    out = []
    if isinstance(node, dict):
        for key, value in node.items():
            here = "%s.%s" % (trail, key) if trail else str(key)
            if isinstance(value, str) and SECRET_KEY_RE.search(str(key)):
                out.append((here, value))
            else:
                out.extend(_json_values(value, here))
    elif isinstance(node, list):
        for i, value in enumerate(node):
            out.extend(_json_values(value, "%s[%d]" % (trail, i)))
    return out


def load_private(repo, path):
    """Literals from the private config. Missing files are an error (fail closed)."""
    path = Path(path)
    if not path.is_file():
        raise SetupError("private config %s not found; the export does not run without it" % path)
    try:
        cfg = json.loads(path.read_text(encoding="utf-8"))
    except ValueError as e:
        raise SetupError("private config %s is not valid JSON: %s" % (path, e))
    literals = []
    for i, value in enumerate(cfg.get("forbidden_literals", [])):
        if value:
            literals.append(Literal("private-literal", "forbidden_literals[%d]" % i, value))
    for name in cfg.get("forbidden_files_lines", []):
        src = _resolve(repo, name)
        if not src.is_file():
            if Path(name).name in OPTIONAL_LINE_SOURCES:
                print("warning: optional source %s not found; its labels are not checked" % name, file=sys.stderr)
                continue
            raise SetupError("forbidden_files_lines source %s not found" % name)
        for n, raw in enumerate(src.read_text(encoding="utf-8-sig").splitlines(), 1):
            if raw.strip():
                literals.append(Literal("private-item", "%s line %d" % (Path(name).name, n), raw.strip()))
    for name in cfg.get("secret_sources", []):
        src = _resolve(repo, name)
        if not src.is_file():
            raise SetupError("secret source %s not found" % name)
        if src.suffix.lower() == ".json":
            try:
                pairs = _json_values(json.loads(src.read_text(encoding="utf-8-sig")))
            except ValueError:
                raise SetupError("secret source %s is not valid JSON" % name)
        else:
            pairs = _env_values(src)
        for key, value in pairs:
            if len(value) >= MIN_SECRET_LEN:
                literals.append(Literal("secret", "%s:%s" % (Path(name).name, key), value))
    return literals


# --- reading HEAD -------------------------------------------------------------

def git(cwd, *args, env=None, input_bytes=None):
    r = subprocess.run(["git", *args], cwd=str(cwd), env=env, input=input_bytes,
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if r.returncode != 0:
        raise SetupError("git %s failed: %s" % (" ".join(args), r.stderr.decode("utf-8", "replace").strip()))
    return r.stdout


def excluded(path, excludes):
    for e in excludes:
        if e.endswith("/") and path.startswith(e):
            return True
        if path == e:
            return True
    return False


def head_files(repo, excludes):
    """[(path, mode, bytes)] of every file at HEAD that is not excluded."""
    entries = []
    for rec in git(repo, "ls-tree", "-r", "-z", "HEAD").split(b"\0"):
        if not rec:
            continue
        meta, path = rec.split(b"\t", 1)
        mode, kind, sha = meta.decode().split()
        path = path.decode("utf-8")
        if excluded(path, excludes):
            continue
        if kind != "blob":
            raise SetupError("%s is a %s (mode %s); the export handles files only" % (path, kind, mode))
        entries.append((path, mode, sha))
    proc = subprocess.Popen(["git", "cat-file", "--batch"], cwd=str(repo),
                            stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    out = []
    try:
        for path, mode, sha in entries:
            proc.stdin.write(sha.encode() + b"\n")
            proc.stdin.flush()
            header = proc.stdout.readline().split()
            size = int(header[2])
            data = proc.stdout.read(size)
            proc.stdout.read(1)
            out.append((path, mode, data))
    finally:
        proc.stdin.close()
        proc.wait()
    return out


# --- scanning -----------------------------------------------------------------

def scan_text(where, text, generics, literals, allows, hits, allowable=True):
    lines = None
    for g in generics:
        for pos in g.spans(text):
            if lines is None:
                lines = text.split("\n")
            n = text.count("\n", 0, pos) + 1
            col = pos - (text.rfind("\n", 0, pos) + 1)
            if allowable and any(a.covers(where, g.kind, lines[n - 1], col) for a in allows):
                continue
            hits.append((where, n, g.kind, g.label))
    if not literals:
        return
    folded = text.casefold()
    compact = None
    folded_lines = None
    for lit in literals:
        if lit.compact and compact is None:
            compact = WS_RE.sub("", folded)
        if not lit.found_in_folded(folded, compact):
            continue
        if folded_lines is None:
            folded_lines = folded.split("\n")
        found = False
        for n, line in enumerate(folded_lines, 1):
            if lit.value in line:
                hits.append((where, n, lit.kind, lit.label))
                found = True
        if not found:
            # in the file, but on no single line: a wrapped or split value. Fail closed.
            hits.append((where, "multi-line", lit.kind, lit.label))


def decode_text(data):
    """Text of a file, or None for a binary (scanned at byte level then).

    A BOM decides UTF-8 or UTF-16; without one, a NUL byte means binary, else
    UTF-8 and then CP1252 are tried, each strictly."""
    boms = ((b"\xef\xbb\xbf", "utf-8-sig"), (b"\xff\xfe", "utf-16"), (b"\xfe\xff", "utf-16"))
    for bom, codec in boms:
        if data.startswith(bom):
            try:
                return data.decode(codec)
            except UnicodeDecodeError:
                return None
    if b"\0" in data:
        return None
    for codec in ("utf-8", "cp1252"):
        try:
            return data.decode(codec)
        except UnicodeDecodeError:
            pass
    return None


def scan(files, metadata, generics, literals, allows, vendored=()):
    """Hits as (where, line, kind, label); line is a number, "(path)" or "binary"."""
    hits = []
    for path, _mode, data in files:
        path_hits = []
        scan_text(path, path, generics, literals, allows, path_hits, allowable=False)
        hits.extend((p, "(path)", k, l) for p, _n, k, l in path_hits)
        text = decode_text(data)
        if text is None:
            lowered = data.lower()
            for lit in literals:
                if lit.found_in_bytes(lowered):
                    hits.append((path, "binary", lit.kind, lit.label))
            continue
        file_generics = [] if path in vendored else generics
        scan_text(path, text, file_generics, literals, allows, hits)
    for where, text, use_literals in metadata:
        scan_text(where, text, generics, literals if use_literals else [], allows, hits, allowable=False)
    return hits


def mask(text, literals):
    for lit in literals:
        if lit.found_in(text):
            masked = re.sub(re.escape(lit.value), "***", text, flags=re.IGNORECASE)
            if lit.found_in(masked):
                return "<masked path>"
            text = masked
    return text


def report(hits, literals, allows):
    for where, line, kind, label in sorted(hits, key=lambda h: (h[0], str(h[1]).zfill(8), h[2], h[3])):
        print("%s:%s  %s  %s" % (mask(where, literals), line, kind, label))
    counts = {}
    for h in hits:
        counts[h[2]] = counts.get(h[2], 0) + 1
    if hits:
        print("%d hit(s): %s" % (len(hits), ", ".join("%s=%d" % kv for kv in sorted(counts.items()))))
    for a in allows:
        if not a.used:
            print("note: allow[%d] (%s) matched nothing" % (a.index, a.path), file=sys.stderr)


# --- writing the public repository -------------------------------------------

def inside(child, parent):
    try:
        child.relative_to(parent)
        return True
    except ValueError:
        return False


def check_out(out, repo):
    """Returns True for a first run, False for a later one. Raises on a bad --out."""
    if inside(out, repo) or inside(repo, out):
        raise SetupError("--out %s must lie outside the private repository %s" % (out, repo))
    if not out.exists():
        return True
    if not out.is_dir():
        raise SetupError("--out %s is not a folder" % out)
    if not (out / ".git").exists():
        if any(out.iterdir()):
            raise SetupError("--out %s is not empty and not a git repository; refusing to touch it" % out)
        return True
    top = Path(git(out, "rev-parse", "--show-toplevel").decode().strip()).resolve()
    if top != out:
        raise SetupError("--out %s is inside another repository (%s)" % (out, top))
    if git(out, "status", "--porcelain").strip():
        raise SetupError("--out %s has uncommitted changes; commit or discard them first" % out)
    has_head = subprocess.run(["git", "rev-parse", "--verify", "-q", "HEAD"], cwd=str(out),
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
    return not has_head


def _onerror(func, path, _exc):
    os.chmod(path, 0o700)
    func(path)


def write_tree(out, files, first, message, email):
    if first and not (out / ".git").exists():
        out.mkdir(parents=True, exist_ok=True)
        git(out, "init", "-q")
        git(out, "symbolic-ref", "HEAD", "refs/heads/main")
    git(out, "config", "core.autocrlf", "false")
    git(out, "config", "core.safecrlf", "false")
    for child in out.iterdir():
        if child.name == ".git":
            continue
        if child.is_dir() and not child.is_symlink():
            if sys.version_info >= (3, 12):
                shutil.rmtree(child, onexc=_onerror)
            else:
                shutil.rmtree(child, onerror=_onerror)
        else:
            child.unlink()
    for path, _mode, data in files:
        target = out / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    git(out, "add", "-A")
    for path, mode, data in files:
        if mode != "100644":
            sha = git(out, "hash-object", "-w", "--stdin", input_bytes=data).decode().strip()
            git(out, "update-index", "--cacheinfo", "%s,%s,%s" % (mode, sha, path))
    if not first and not git(out, "status", "--porcelain").strip():
        print("no changes against the last public commit; nothing committed")
        return False
    env = dict(os.environ)
    env.update({"GIT_AUTHOR_NAME": AUTHOR_NAME, "GIT_AUTHOR_EMAIL": email,
                "GIT_COMMITTER_NAME": AUTHOR_NAME, "GIT_COMMITTER_EMAIL": email})
    git(out, "commit", "-q", "-m", message, "-m", AI_NOTE, env=env)
    return True


# --- main ---------------------------------------------------------------------

def main(argv=None):
    here = Path(__file__).resolve().parent
    ap = argparse.ArgumentParser(description="Build the cleaned public tree in a separate git repository.")
    ap.add_argument("--out", help="output folder (its own git repository, outside this one)")
    ap.add_argument("--email", help="author/committer e-mail of the public commit (required unless --dry-run)")
    ap.add_argument("--tag", help="release tag vX.Y.Z; required when --out already has a commit")
    ap.add_argument("--dry-run", action="store_true", help="scan only; exit 1 on hits")
    ap.add_argument("--repo", default=str(here.parent), help="private repository (default: this one)")
    ap.add_argument("--config", default=str(here / "export-public.json"), help="public rules")
    ap.add_argument("--private-config", help="private rules (default: <repo>/local/export-private.json)")
    args = ap.parse_args(argv)
    try:
        repo = Path(args.repo).resolve()
        private = args.private_config or str(repo / "local" / "export-private.json")
        if args.tag is not None and not TAG_RE.match(args.tag):
            raise SetupError("--tag must look like vX.Y.Z, got %r" % args.tag)
        first = None
        if not args.dry_run:
            if not args.out:
                raise SetupError("--out is required")
            if not args.email or "@" not in args.email:
                raise SetupError("--email is required")
        if args.out:
            out = Path(args.out).resolve()
            first = check_out(out, repo)
            if not args.dry_run and not first and not args.tag:
                raise SetupError("%s already has a public commit; give --tag vX.Y.Z for the release" % out)
        excludes, generics, allows, vendored = load_public(args.config)
        literals = load_private(repo, private)
        if args.email:
            literals.append(Literal("email", "--email", args.email))
        files = head_files(repo, excludes)
        message = FIRST_MESSAGE if first or first is None and not args.tag else "Release %s" % args.tag
        file_literals = literals
        meta_literals = [l for l in literals if l.kind != "email"]
        metadata = [("(commit message)", message + "\n\n" + AI_NOTE, True), ("(author name)", AUTHOR_NAME, True)]
        if args.tag:
            metadata.append(("(tag)", args.tag, True))
        if args.email:
            metadata.append(("(author email)", args.email, False))
        hits = scan(files, [], generics, file_literals, allows, vendored)
        hits += scan([], metadata, generics, meta_literals, allows)
    except SetupError as e:
        print("error: %s" % e, file=sys.stderr)
        return 2
    report(hits, literals, allows)
    if hits:
        print("export stopped: fix the hits at their source in the private repository", file=sys.stderr)
        return 1
    print("%d files clean" % len(files))
    if args.dry_run:
        return 0
    try:
        if write_tree(out, files, first, message, args.email):
            print("committed %r in %s (not pushed)" % (message, out))
    except SetupError as e:
        print("error: %s" % e, file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
