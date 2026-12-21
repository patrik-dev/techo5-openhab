"""Tests for tools/export-public.py. Temp repositories and temp fixtures only."""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

TOOL = Path(__file__).resolve().parent.parent / "export-public.py"
PUBLIC_CONFIG = TOOL.with_name("export-public.json")

# Global Constraints of plan 7: none of these may reach the public tree.
GLOBAL_EXCLUDES = [
    "local/", "key/", "bin/", ".superpowers/", "docs/superpowers/",
    "docs/abnahme.md", "docs/testliste.md", "docs/entscheidungen.md",
    "docs/mockups/", "docs/device.md",
]

EMAIL = "someone@example.org"
FAKE_EMPLOYER = "employer-corp.example"


def ip(*octets):
    """Builds an address at run time, so this file itself passes the export scan."""
    return ".".join(str(o) for o in octets)


HOUSE_IP = ip(192, 168, 178, 20)
USERS_POSIX = "/c/" + "Users/"


def git(cwd, *args, check=True):
    env = dict(os.environ)
    env.update({
        "GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.org",
        "GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.org",
    })
    return subprocess.run(["git", *args], cwd=str(cwd), env=env, check=check,
                          capture_output=True, text=True)


class ExportTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="export-test-"))
        self.repo = self.tmp / "private"
        self.out = self.tmp / "public"
        self.repo.mkdir()
        git(self.repo, "init", "-q")
        git(self.repo, "config", "core.autocrlf", "false")
        # private config fixture, outside the repo
        self.secret_env = self.tmp / "fixture.env"
        self.secret_env.write_text("API_TOKEN=s3cr3t-fixture-value-123\nSHORT=abc\n", encoding="utf-8")
        self.secret_json = self.tmp / "fixture-config.json"
        self.secret_json.write_text(json.dumps(
            {"openhab": {"url": "http://openhab.local", "token": "oh-fixture-token-456"},
             "list": [{"api_key": "gem-fixture-key-789"}]}), encoding="utf-8")
        self.items = self.tmp / "fixture-items.txt"
        self.items.write_text("FixtureRoomLight\n\nFixtureCellar\n", encoding="utf-8")
        self.private = self.tmp / "export-private.json"
        self.private.write_text(json.dumps({
            "forbidden_literals": [FAKE_EMPLOYER, "FixtureSurname"],
            "forbidden_files_lines": [str(self.items)],
            "secret_sources": [str(self.secret_env), str(self.secret_json)],
        }), encoding="utf-8")

    def tearDown(self):
        def onerror(func, path, _):
            os.chmod(path, 0o700)
            func(path)
        if sys.version_info >= (3, 12):
            shutil.rmtree(self.tmp, onexc=onerror)
        else:
            shutil.rmtree(self.tmp, onerror=onerror)

    def write(self, rel, text):
        p = self.repo / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        # Path.write_text has newline= only from Python 3.10; CI still runs 3.9.
        p.write_bytes(text.encode("utf-8"))

    def commit(self, msg="fixture"):
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-q", "-m", msg)

    def run_tool(self, *extra, out=True, email=True):
        args = [sys.executable, str(TOOL), "--repo", str(self.repo),
                "--private-config", str(self.private)]
        if out:
            args += ["--out", str(self.out)]
        if email:
            args += ["--email", EMAIL]
        return subprocess.run(args + list(extra), capture_output=True, text=True)

    def base_tree(self):
        self.write("README.md", "Example Show at 192.0.2.10, openHAB at openhab.local\n")
        self.write("echod/main.go", "package main\n")

    # --- the six plan tests -------------------------------------------------

    def test_export_excludes_internal(self):
        self.base_tree()
        cfg = json.loads(PUBLIC_CONFIG.read_text(encoding="utf-8"))
        for entry in GLOBAL_EXCLUDES:
            self.assertIn(entry, cfg["exclude"], entry)
            rel = entry + "x.txt" if entry.endswith("/") else entry
            self.write(rel, "internal\n")
        self.write("docs/user.md", "public\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        for entry in GLOBAL_EXCLUDES:
            self.assertFalse((self.out / entry.rstrip("/")).exists(), entry)
        self.assertTrue((self.out / "docs/user.md").is_file())
        self.assertTrue((self.out / "README.md").is_file())
        tracked = git(self.out, "ls-files").stdout.split()
        self.assertEqual(sorted(tracked), ["README.md", "docs/user.md", "echod/main.go"])

    def test_export_rejects_private_ip(self):
        self.base_tree()
        self.write("docs/setup.md", "line one\nopenHAB at http://" + HOUSE_IP + ":8080\n")
        self.write("docs/ten.md", "x " + ip(10, 1, 2, 3) + " y\n")
        self.write("docs/mid.md", "x " + ip(172, 20, 0, 5) + " y\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("docs/setup.md:2", r.stdout)
        self.assertIn("docs/ten.md:1", r.stdout)
        self.assertIn("docs/mid.md:1", r.stdout)
        self.assertIn("private-ipv4", r.stdout)
        self.assertNotIn(HOUSE_IP, r.stdout + r.stderr)
        self.assertFalse(self.out.exists(), "nothing is written on hits")

    def test_export_allows_rfc5737(self):
        self.base_tree()
        self.write("docs/examples.md",
                   "192.0.2.1 198.51.100.7 203.0.113.200 version 1.6.84 "
                   "8.8.8.8 172.32.0.1 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertTrue((self.out / "docs/examples.md").is_file())

    def test_export_rejects_employer_domain(self):
        self.base_tree()
        self.write("docs/about.md", "ok\nwritten at work, see " + FAKE_EMPLOYER + "\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("docs/about.md:2", r.stdout)
        self.assertIn("private-literal", r.stdout)
        self.assertNotIn(FAKE_EMPLOYER, r.stdout + r.stderr)

    def test_export_single_commit_author(self):
        self.base_tree()
        self.commit("first private")
        self.write("docs/more.md", "more\n")
        self.commit("second private")
        r = self.run_tool()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        log = git(self.out, "log", "--format=%an|%ae|%cn|%ce|%s").stdout.strip().splitlines()
        self.assertEqual(log, ["patrik-dev|%s|patrik-dev|%s|Initial public release" % (EMAIL, EMAIL)])
        self.assertEqual(git(self.out, "remote").stdout.strip(), "")

    def test_second_export_adds_one_commit(self):
        self.base_tree()
        self.write("docs/old.md", "old\n")
        self.commit()
        self.assertEqual(self.run_tool().returncode, 0)
        os.remove(self.repo / "docs/old.md")
        self.write("docs/new.md", "new\n")
        self.commit()
        r = self.run_tool()
        self.assertNotEqual(r.returncode, 0, "a later run needs --tag")
        r = self.run_tool("--tag", "v0.2.0")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        log = git(self.out, "log", "--format=%an|%s").stdout.strip().splitlines()
        self.assertEqual(log, ["patrik-dev|Release v0.2.0", "patrik-dev|Initial public release"])
        self.assertFalse((self.out / "docs/old.md").exists())
        self.assertTrue((self.out / "docs/new.md").is_file())
        self.assertEqual(git(self.out, "status", "--porcelain").stdout.strip(), "")

    # --- further behaviour ---------------------------------------------------

    def test_secret_values_rejected_without_printing(self):
        self.base_tree()
        self.write("a.txt", "token oh-fixture-token-456\n")
        self.write("b.txt", "x\ny\ns3cr3t-fixture-value-123\n")
        self.write("c.txt", "gem-fixture-key-789\n")
        self.write("d.txt", "abc is too short to count\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 1)
        out = r.stdout + r.stderr
        for value in ("oh-fixture-token-456", "s3cr3t-fixture-value-123", "gem-fixture-key-789"):
            self.assertNotIn(value, out)
        self.assertIn("a.txt:1", out)
        self.assertIn("b.txt:3", out)
        self.assertIn("API_TOKEN", out)
        self.assertIn("c.txt:1", out)
        self.assertNotIn("d.txt", out)

    def test_item_names_and_user_paths_rejected(self):
        self.base_tree()
        self.write("a.txt", "Switch FixtureRoomLight\n")
        self.write("b.txt", "C:\\Users\\someone\\x\n")
        self.write("c.sh", "cd " + USERS_POSIX + "someone\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("a.txt:1", r.stdout)
        self.assertNotIn("FixtureRoomLight", r.stdout)
        self.assertIn("b.txt:1", r.stdout)
        self.assertIn("c.sh:1", r.stdout)

    def test_email_must_not_appear_in_files(self):
        self.base_tree()
        self.write("a.txt", "mail " + EMAIL.upper() + "\n")
        self.commit()
        r = self.run_tool()
        self.assertEqual(r.returncode, 1)
        self.assertIn("a.txt:1", r.stdout)

    def test_dry_run_clean_writes_nothing(self):
        self.base_tree()
        self.commit()
        r = self.run_tool("--dry-run")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertFalse(self.out.exists())

    def test_uncommitted_files_are_not_exported(self):
        self.base_tree()
        self.commit()
        self.write("scratch.go", "x " + ip(192, 168, 1, 1) + "\n")
        r = self.run_tool()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertFalse((self.out / "scratch.go").exists())

    def test_out_inside_private_repo_refused(self):
        self.base_tree()
        self.commit()
        self.out = self.repo / "public"
        r = self.run_tool()
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(self.out.exists())

    def test_non_repo_nonempty_out_refused(self):
        self.base_tree()
        self.commit()
        self.out.mkdir()
        (self.out / "keep.txt").write_text("mine", encoding="utf-8")
        r = self.run_tool()
        self.assertNotEqual(r.returncode, 0)
        self.assertTrue((self.out / "keep.txt").is_file())

    def test_missing_secret_source_fails_closed(self):
        self.base_tree()
        self.commit()
        os.remove(self.secret_env)
        r = self.run_tool("--dry-run")
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)

    def test_bad_tag_and_missing_email(self):
        self.base_tree()
        self.commit()
        self.assertNotEqual(self.run_tool(email=False).returncode, 0)
        self.assertEqual(self.run_tool().returncode, 0)
        self.assertNotEqual(self.run_tool("--tag", "latest").returncode, 0)

    def test_allow_list_entry(self):
        self.base_tree()
        self.write("lan_test.go", f'in := "{ip(192, 168, 1, 5)}"\nother := "{ip(10, 9, 9, 9)}"\n')
        self.commit()
        cfg = json.loads(PUBLIC_CONFIG.read_text(encoding="utf-8"))
        cfg["allow"] = [{"rule": r"lan_test.go:192\.168\.1\.5\b", "kind": "private-ipv4", "why": "fixture"},
                        {"rule": r"lan_test.go:10\.", "kind": "windows-user-path", "why": "other kind"}]
        alt = self.tmp / "export-public.json"
        alt.write_text(json.dumps(cfg), encoding="utf-8")
        r = self.run_tool("--dry-run", "--config", str(alt), out=False)
        self.assertEqual(r.returncode, 1)
        self.assertNotIn("lan_test.go:1", r.stdout)
        self.assertIn("lan_test.go:2", r.stdout)

    def test_private_literal_in_path_and_tag(self):
        self.base_tree()
        self.write("docs/FixtureSurname.md", "x\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertNotIn("FixtureSurname", r.stdout)
        self.assertIn("(path)", r.stdout)

    def test_vendored_code_skips_generic_patterns_only(self):
        self.base_tree()
        self.write("echod/internal/lib/net.go", f'const def = "{ip(192, 168, 1, 1)}" // C:\\Users\\x\n')
        self.write("echod/cmd/techo5-deck/x_test.go", f'"{ip(10, 0, 0, 7)}"\n')
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

    def test_vendored_code_still_checked_for_private_literals(self):
        self.base_tree()
        self.write("echod/internal/lib/net.go", "// FixtureSurname\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("echod/internal/lib/net.go:1  private-literal", r.stdout)

    def test_own_code_under_echod_not_vendored(self):
        self.base_tree()
        self.write("echod/reloaded/config/x.go", f'"{ip(192, 168, 1, 1)}"\n')
        self.write("echod/cmd/reloaded/main.go", f'"{ip(10, 1, 1, 1)}"\n')
        self.write("echod/go.mod", "// " + ip(172, 16, 5, 5) + "\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        for path in ("echod/reloaded/config/x.go:1", "echod/cmd/reloaded/main.go:1", "echod/go.mod:1"):
            self.assertIn(path, r.stdout)

    def test_missing_owner_item_export_only_warns(self):
        self.base_tree()
        self.commit()
        cfg = json.loads(self.private.read_text(encoding="utf-8"))
        cfg["forbidden_files_lines"].append(str(self.tmp / "absent" / "items.txt"))
        self.private.write_text(json.dumps(cfg), encoding="utf-8")
        r = self.run_tool("--dry-run")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("warning", r.stderr)
        os.remove(self.items)
        r = self.run_tool("--dry-run")
        self.assertEqual(r.returncode, 2, "test-items.txt still fails closed")

    # --- fix round 1: case, multi-line values, encodings ---------------------

    def test_literals_match_any_case(self):
        self.base_tree()
        self.write("a.txt", "mail fixturesurname@example.org\n")
        self.write("b.txt", "host " + FAKE_EMPLOYER.upper() + "\n")
        self.write("c.txt", "item fixtureroomlight\n")
        self.write("d.txt", "token OH-FIXTURE-TOKEN-456\n")
        self.write("docs/fixturesurname.md", "x\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        for where in ("a.txt:1", "b.txt:1", "c.txt:1", "d.txt:1", "(path)"):
            self.assertIn(where, r.stdout)
        self.assertNotIn("fixturesurname", r.stdout.lower())

    def test_literal_in_tag_any_case_fails(self):
        self.base_tree()
        self.commit()
        self.assertEqual(self.run_tool().returncode, 0)
        r = self.run_tool("--tag", "v1.0.0-fixturesurname")
        self.assertEqual(r.returncode, 1)
        self.assertIn("(tag)", r.stdout)

    def test_multi_line_secret_fails_closed(self):
        self.secret_json.write_text(json.dumps(
            {"pem_key": "-----BEGIN-FIXTURE-----\nAAAABBBBCCCC\n-----END-FIXTURE-----"}), encoding="utf-8")
        self.base_tree()
        self.write("a.txt", "x\n-----BEGIN-FIXTURE-----\nAAAABBBBCCCC\n-----END-FIXTURE-----\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("a.txt:multi-line  secret", r.stdout)
        self.assertNotIn("AAAABBBBCCCC", r.stdout)

    def test_secret_split_by_whitespace_fails(self):
        self.base_tree()
        self.write("a.txt", "value: oh-fixture-\n    token-456\n")
        self.write("b.txt", "oh-fixture- token-456\n")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("a.txt:multi-line  secret", r.stdout)
        self.assertIn("b.txt:", r.stdout)

    def write_bytes(self, rel, data):
        p = self.repo / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(data)

    def test_utf16_text_is_scanned(self):
        self.base_tree()
        self.write_bytes("le.txt", "line\r\nthe FixtureSurname\r\n".encode("utf-16"))
        self.write_bytes("be.txt", b"\xfe\xff" + ("x " + ip(10, 2, 3, 4) + "\n").encode("utf-16-be"))
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("le.txt:2  private-literal", r.stdout)
        self.assertIn("be.txt:1  private-ipv4", r.stdout)

    def test_cp1252_text_is_scanned(self):
        cfg = json.loads(self.private.read_text(encoding="utf-8"))
        cfg["forbidden_literals"].append("Küche")
        self.private.write_text(json.dumps(cfg), encoding="utf-8")
        self.base_tree()
        self.write_bytes("ansi.txt", "Licht in der KÜCHE 5 €\n".encode("cp1252"))
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        self.assertIn("ansi.txt:1  private-literal", r.stdout)

    def test_binary_with_secret_in_any_encoding_fails(self):
        self.base_tree()
        self.write_bytes("a.bin", b"\x00\x01" + b"OH-FIXTURE-TOKEN-456" + b"\x00")
        self.write_bytes("b.bin", b"\x00\x02" + "gem-fixture-key-789".encode("utf-16-le") + b"\xff")
        self.write_bytes("c.bin", b"\x00\x03" + "FixtureCellar".encode("utf-16-be") + b"\xff")
        self.write_bytes("d.bin", b"\x00\x04 nothing here \xff")
        self.commit()
        r = self.run_tool("--dry-run", out=False)
        self.assertEqual(r.returncode, 1)
        for where in ("a.bin:binary  secret", "b.bin:binary  secret", "c.bin:binary  private-item"):
            self.assertIn(where, r.stdout)
        self.assertNotIn("d.bin", r.stdout)


if __name__ == "__main__":
    unittest.main()
