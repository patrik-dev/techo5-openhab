"""tools/installer/release.py: checksums, compat.json, and /etc/techo5-release parsed as Go does."""
import hashlib
import unittest

from fakeshow import RELEASE_TESTDATA, REPO_ROOT
from installer import release


class ReleaseTest(unittest.TestCase):
    def test_parse_techo5_release_matches_go(self):
        # The same testdata as compat.TestReadTECHO5 (echod/reloaded/compat/compat_test.go).
        good = (RELEASE_TESTDATA / "techo5-release-v1.6.84.txt").read_bytes()
        self.assertEqual(release.parse_techo5_release(good), "v1.6.84")
        garbled = (RELEASE_TESTDATA / "techo5-release-garbled.txt").read_bytes()
        self.assertIsNone(release.parse_techo5_release(garbled))
        # As Go's regexp: the version ends at a blank, "(" or the end of the text, nowhere else.
        self.assertEqual(release.parse_techo5_release(b"daemon echod version v1.2.3"), "v1.2.3")
        self.assertIsNone(release.parse_techo5_release(b"daemon echod version v1.2.3-rc1"))
        self.assertIsNone(release.parse_techo5_release(b"daemon echod version v1.2.3\xc2\xa0"))

    def test_go_regex_is_the_same(self):
        for name, want in (("board_show.go", r"`daemon echod version (v\d+\.\d+\.\d+)(?:\s|$|\()`"),
                           ("board_dot.go", r"`^techo5-dot (v\d+\.\d+\.\d+)(?:\s|$|\()`")):
            go = (REPO_ROOT / "echod" / "reloaded" / "board" / name).read_text(encoding="utf-8")
            self.assertIn(want, go, "ReleaseVersion changed: update release.parse_techo5_release to match")

    def test_dot_release(self):
        dot = (RELEASE_TESTDATA / "techo5-release-dot-v1.0.113.txt").read_bytes()
        self.assertEqual(release.parse_techo5_release(dot, "dot"), "v1.0.113")
        self.assertIsNone(release.parse_techo5_release(dot))
        show = (RELEASE_TESTDATA / "techo5-release-v1.6.84.txt").read_bytes()
        self.assertIsNone(release.parse_techo5_release(show, "dot"))

    def test_compat_of_another_board_refused(self):
        with self.assertRaises(release.ReleaseError):
            release.parse_compat(b'{"techo5":["v1.6.84"],"board":"cronos"}', "biscuit")

    def test_parse_sums(self):
        h = "a" * 64
        self.assertEqual(release.parse_sums("{}  reloaded-arm\n{} *dist/compat.json\n".format(h, "B" * 64)),
                         {"reloaded-arm": h, "compat.json": "b" * 64})
        with self.assertRaises(release.ReleaseError):
            release.parse_sums("not a sums line\n")

    def test_check(self):
        data = b"x"
        sums = {"reloaded-arm": hashlib.sha256(data).hexdigest()}
        release.check("reloaded-arm", data, sums)
        with self.assertRaises(release.ReleaseError):
            release.check("reloaded-arm", b"y", sums)
        with self.assertRaises(release.ReleaseError):
            release.check("compat.json", data, sums)

    def test_parse_compat(self):
        self.assertEqual(release.parse_compat(b'{"techo5":["v1.6.84"],"board":"cronos"}'), ["v1.6.84"])
        for bad in (b"{}", b"[", b'{"techo5":"v1"}'):
            with self.assertRaises(release.ReleaseError):
                release.parse_compat(bad)

    def test_https_only(self):
        with self.assertRaises(release.ReleaseError):
            release.fetch_url("http://github.com/x")

    def test_redirect_to_http_refused(self):
        import io
        import urllib.error
        import urllib.request
        h = release.HttpsOnlyRedirect()
        req = urllib.request.Request("https://github.com/a/b/releases/download/v1/reloaded-arm")
        with self.assertRaises(urllib.error.URLError):
            h.redirect_request(req, io.BytesIO(), 302, "Found", {}, "http://objects.example/reloaded-arm")
        ok = h.redirect_request(req, io.BytesIO(), 302, "Found", {}, "https://objects.example/reloaded-arm")
        self.assertEqual(ok.full_url, "https://objects.example/reloaded-arm")

    def test_repo_constant(self):
        self.assertEqual(release.REPO, "patrik-dev/techo5-openhab")
        self.assertEqual(release.asset_url("a/b", "v1.0.0", "SHA256SUMS"),
                         "https://github.com/a/b/releases/download/v1.0.0/SHA256SUMS")


if __name__ == "__main__":
    unittest.main()
