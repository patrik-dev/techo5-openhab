"""The documentation's links work in the PUBLIC tree.

Every relative link in README*.md and the other Markdown files at the top, in docs/** and in the help
the page shows (echod/reloaded/api/web/help/*.md) must lead to a file of the exported tree: files that
tools/export-public.json excludes do not count, so a link to an internal document fails. Anchors are
checked against the target's headings (GitHub's rules for repository files, the page's own rules,
helpSlug in app.js, for the help). Each English page in docs/en has its German twin in docs/de and the
other way round: the first link of a page to the other language's folder names its twin, and the twin
links back. The installer's links to the SSH section of both READMEs resolve.
"""
import json
import re
import subprocess
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
HELP_DIR = "echod/reloaded/api/web/help"

FENCE_RE = re.compile(r"^(```|~~~)")
CODE_SPAN_RE = re.compile(r"`+[^`]*`+")
LINK_RE = re.compile(r"!?\[(?:[^\[\]]|\[[^\]]*\])*\]\(\s*<?([^)\s>]*)>?(?:\s+\"[^\"]*\")?\s*\)")
HEADING_RE = re.compile(r"^(#{1,6})\s+(.+?)\s*#*\s*$")
SCHEME_RE = re.compile(r"^[a-zA-Z][a-zA-Z0-9+.-]*:")


def exclude_rules():
    with open(REPO_ROOT / "tools" / "export-public.json", encoding="utf-8") as f:
        return json.load(f)["exclude"]


def excluded(path, rules):
    for r in rules:
        if r.endswith("/"):
            if path.startswith(r):
                return True
        elif path == r:
            return True
    return False


def repo_files():
    """Tracked and new (not ignored) files, as export-public.py takes them once committed; without git
    (an unpacked archive) every file under the root."""
    try:
        out = subprocess.run(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                             cwd=REPO_ROOT, capture_output=True, check=True).stdout
        files = {p for p in out.decode("utf-8").split("\0") if p}
        # A file deleted in the working tree but still in the index is gone.
        return {p for p in files if (REPO_ROOT / p).is_file()}
    except (OSError, subprocess.CalledProcessError):
        return {p.relative_to(REPO_ROOT).as_posix() for p in REPO_ROOT.rglob("*")
                if p.is_file() and ".git" not in p.parts}


def exported_files():
    rules = exclude_rules()
    return {p for p in repo_files() if not excluded(p, rules)}


def prose_lines(text):
    """The lines outside fenced code blocks, with code spans blanked; (number, line)."""
    fence = None
    for n, line in enumerate(text.splitlines(), 1):
        m = FENCE_RE.match(line.lstrip())
        if m:
            if fence is None:
                fence = m.group(1)
            elif m.group(1) == fence:
                fence = None
            continue
        if fence is None:
            yield n, CODE_SPAN_RE.sub("", line)


def links(text):
    for n, line in prose_lines(text):
        for m in LINK_RE.finditer(line):
            yield n, m.group(1)


def heading_text(raw):
    t = re.sub(r"!?\[([^\]]*)\]\([^)]*\)", r"\1", raw)  # a link in a heading counts with its text
    return t.replace("`", "").replace("*", "")


def github_slug(raw):
    """GitHub's anchor for a heading of a repository Markdown file (github-slugger): lower case,
    everything but letters, digits, '_', '-' and spaces dropped, spaces become '-'."""
    t = heading_text(raw).strip().lower()
    t = re.sub(r"[^\w\- ]", "", t)
    return t.replace(" ", "-")


def help_slug(raw):
    """The page's anchor for a heading of the help (helpSlug in app.js, help_test.go)."""
    s = heading_text(raw).lower()
    for a, b in (("ä", "ae"), ("ö", "oe"), ("ü", "ue"), ("ß", "ss")):
        s = s.replace(a, b)
    s = re.sub(r"[^a-z0-9]+", "-", s)
    return s.strip("-")


def anchors(path, text):
    if path.startswith(HELP_DIR + "/en/"):
        # The page gives an English heading the anchor of the German one in its place (api/lang.go).
        path = path.replace("/en/", "/")
        text = read(path)
    help_page = path.startswith(HELP_DIR + "/")
    out, seen = set(), {}
    for _, line in prose_lines(text):
        m = HEADING_RE.match(line)
        if not m:
            continue
        if help_page:
            out.add(help_slug(m.group(2)))
            continue
        s = github_slug(m.group(2))
        # GitHub numbers repeated headings: x, x-1, x-2 ...
        k = seen.get(s, 0)
        seen[s] = k + 1
        out.add(s if k == 0 else "{}-{}".format(s, k))
    return out


def resolve(src, target):
    """The repository path a relative link of src leads to (None: it leaves the repository)."""
    base = Path(src).parent.as_posix()
    parts = [] if base == "." else base.split("/")
    for p in target.split("/"):
        if p in ("", "."):
            continue
        if p == "..":
            if not parts:
                return None
            parts.pop()
        else:
            parts.append(p)
    return "/".join(parts)


def checked_pages(files):
    """README*.md and the other top-level Markdown, docs/**/*.md and the help, as exported."""
    out = []
    for p in sorted(files):
        if not p.endswith(".md"):
            continue
        if "/" not in p or p.startswith("docs/") or p.startswith(HELP_DIR + "/"):
            out.append(p)
    return out


def read(path):
    return (REPO_ROOT / path).read_text(encoding="utf-8")


class DocsLinksTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.files = exported_files()
        cls.dirs = {"/".join(p.split("/")[:i]) for p in cls.files for i in range(1, p.count("/") + 1)}
        cls.pages = checked_pages(cls.files)

    def test_the_pages_exist(self):
        for p in ("README.md", "README.de.md", "SECURITY.md", HELP_DIR + "/betrieb.md"):
            self.assertIn(p, self.pages)
        self.assertTrue(any(p.startswith("docs/en/") for p in self.pages))
        self.assertTrue(any(p.startswith("docs/de/") for p in self.pages))

    def test_relative_links_resolve_in_the_exported_tree(self):
        bad = []
        for page in self.pages:
            text = read(page)
            for n, target in links(text):
                if not target or SCHEME_RE.match(target) or target.startswith("//"):
                    continue
                path_part, _, anchor = target.partition("#")
                if path_part.startswith("/"):
                    bad.append("{}:{}: {} (absolute path)".format(page, n, target))
                    continue
                dest = resolve(page, path_part) if path_part else page
                if dest is None:
                    bad.append("{}:{}: {} (leaves the repository)".format(page, n, target))
                    continue
                if dest not in self.files and dest.rstrip("/") not in self.dirs:
                    bad.append("{}:{}: {} (not in the exported tree)".format(page, n, target))
                    continue
                if anchor and dest.endswith(".md") and anchor not in anchors(dest, read(dest)):
                    bad.append("{}:{}: {} (no such heading)".format(page, n, target))
        self.assertEqual(bad, [])

    def test_help_links_only_to_help(self):
        # The help is shown by the page, which has no docs/ folder: links stay among its pages.
        for page in (p for p in self.pages if p.startswith(HELP_DIR + "/")):
            for n, target in links(read(page)):
                dest = resolve(page, target.partition("#")[0]) if target.partition("#")[0] else page
                self.assertTrue(dest and dest.startswith(HELP_DIR + "/"), "{}:{}: {}".format(page, n, target))

    def twin(self, page, other):
        for _, target in links(read(page)):
            path_part = target.partition("#")[0]
            dest = resolve(page, path_part) if path_part else None
            if dest and dest.startswith(other + "/") and dest.endswith(".md"):
                return dest
        return None

    def test_every_english_page_has_its_german_twin(self):
        en = sorted(p for p in self.pages if p.startswith("docs/en/"))
        de = sorted(p for p in self.pages if p.startswith("docs/de/"))
        self.assertEqual(len(en), len(de))
        matched = set()
        for p in en:
            t = self.twin(p, "docs/de")
            self.assertIsNotNone(t, "{}: no link to its German twin".format(p))
            self.assertIn(t, self.files, p)
            self.assertEqual(self.twin(t, "docs/en"), p, "{} does not link back to {}".format(t, p))
            matched.add(t)
        self.assertEqual(sorted(matched), de)

    def test_readmes_link_to_each_other(self):
        self.assertIn("](README.de.md)", read("README.md"))
        self.assertIn("](README.md)", read("README.de.md"))

    def test_installer_links_to_the_ssh_sections(self):
        # tools/install.py points at README.md#ssh-key and README.de.md#ssh-schlüssel.
        self.assertIn("ssh-key", anchors("README.md", read("README.md")))
        self.assertIn("ssh-schlüssel", anchors("README.de.md", read("README.de.md")))

    def test_slugs(self):
        self.assertEqual(github_slug("SSH key"), "ssh-key")
        self.assertEqual(github_slug("SSH-Schlüssel"), "ssh-schlüssel")
        self.assertEqual(github_slug("Update, uninstall & back"), "update-uninstall--back")
        self.assertEqual(github_slug("The `install.py` commands"), "the-installpy-commands")
        self.assertEqual(help_slug("Wenn TECHO5 übernimmt"), "wenn-techo5-uebernimmt")
        self.assertEqual(resolve("docs/en/guide.md", "../de/anleitung.md"), "docs/de/anleitung.md")
        self.assertIsNone(resolve("README.md", "../x.md"))

    def test_excluded_documents_are_not_exported(self):
        self.assertNotIn("docs/entscheidungen.md", self.files)
        self.assertNotIn("docs/abnahme.md", self.files)
        self.assertNotIn("docs/messung.md", self.files)


class PictureTest(unittest.TestCase):
    def test_no_camera_data(self):
        """A phone's photo carries where and when it was taken, and a preview of the uncropped picture."""
        found = []
        for p in sorted(exported_files()):
            if p.startswith("docs/") and p.lower().endswith((".jpg", ".jpeg", ".png", ".webp")):
                data = (REPO_ROOT / p).read_bytes()
                if any(m in data for m in (b"Exif\0\0", b"eXIf", b"EXIF", b"http://ns.adobe.com/xap/")):
                    found.append(p)
        self.assertEqual(found, [], "strip the metadata before adding a photo")


if __name__ == "__main__":
    unittest.main()
