"""--device dot: other release files, another TECHO5 version line, and an upload without scp."""
import unittest

from fakeshow import BINARY, Env, FakeShow, run, sums_for
from installer import device

DOT_RELEASE = b"techo5-dot v1.0.113 (ff8bd2f)\n"


class DotTest(unittest.TestCase):
    def setUp(self):
        self.env = Env()
        self.addCleanup(self.env.close)
        files = {"reloaded-dot-arm": BINARY, "compat-dot.json": b'{"techo5":["v1.0.113"],"board":"biscuit"}'}
        self.env.assets.update(files)
        self.env.assets["SHA256SUMS"] = sums_for(files)

    def test_install(self):
        dot = FakeShow(release=DOT_RELEASE, has_config=True)
        code, out, err = run(self.env, dot, "install", "--device", "dot")
        self.assertEqual(code, 0, err)
        self.assertEqual([u.rsplit("/", 1)[1] for u in self.env.fetched],
                         ["SHA256SUMS", "reloaded-dot-arm", "compat-dot.json"])
        self.assertEqual(dot.uploads, [])  # no scp
        sent = [(stdin, t) for (argv, stdin), t in zip(dot.calls, dot.timeouts) if argv[-1] == "cat > " + device.NEW_BINARY]
        self.assertEqual(sent, [(BINARY, 120)])
        self.assertIn(device.LOGIN_CODE, out)

    def test_show_without_device_option(self):
        """A Dot taken for a Show: its version line is unknown, nothing is uploaded."""
        self.env.assets["SHA256SUMS"] = sums_for({k: v for k, v in self.env.assets.items() if k != "SHA256SUMS"})
        dot = FakeShow(release=DOT_RELEASE)
        code, _, _ = run(self.env, dot, "install")
        self.assertEqual(code, 3)
        self.assertEqual(dot.uploads, [])

    def test_failed_upload_stops(self):
        dot = FakeShow(release=DOT_RELEASE, has_config=True, fail="other")
        code, _, err = run(self.env, dot, "install", "--device", "dot")
        self.assertEqual(code, 1)
        self.assertIn("upload failed", err)
        self.assertIn("drop-new", dot.labels)
        self.assertNotIn("swap", dot.labels)


class Dot5Test(unittest.TestCase):
    """--device dot5: the 5th gen Dot's own files; neither Dot takes the other's."""

    def setUp(self):
        self.env = Env()
        self.addCleanup(self.env.close)
        files = {"reloaded-dot5-arm": BINARY, "compat-dot5.json": b'{"techo5":["v1.0.113"],"board":"cannoli"}'}
        self.env.assets.update(files)
        self.env.assets["SHA256SUMS"] = sums_for(files)

    def test_install(self):
        dot = FakeShow(release=b"techo5-cannoli v1.0.113 (ff8bd2f)\n", has_config=True)
        code, out, err = run(self.env, dot, "install", "--device", "dot5")
        self.assertEqual(code, 0, err)
        self.assertEqual([u.rsplit("/", 1)[1] for u in self.env.fetched],
                         ["SHA256SUMS", "reloaded-dot5-arm", "compat-dot5.json"])
        self.assertEqual(dot.uploads, [])  # no scp
        self.assertIn(device.LOGIN_CODE, out)

    def test_other_dot(self):
        dot = FakeShow(release=DOT_RELEASE, has_config=True)
        code, _, _ = run(self.env, dot, "install", "--device", "dot5")
        self.assertEqual(code, 3)
        self.assertNotIn("swap", dot.labels)


class Dot3Test(unittest.TestCase):
    """--device dot3: the 3rd gen Dot's own files; no other Dot takes them."""

    def setUp(self):
        self.env = Env()
        self.addCleanup(self.env.close)
        files = {"reloaded-dot3-arm": BINARY, "compat-dot3.json": b'{"techo5":["v1.0.121"],"board":"donut"}'}
        self.env.assets.update(files)
        self.env.assets["SHA256SUMS"] = sums_for(files)

    def test_install(self):
        dot = FakeShow(release=b"techo5-donut v1.0.121 (ec7e97e)\n", has_config=True)
        code, out, err = run(self.env, dot, "install", "--device", "dot3")
        self.assertEqual(code, 0, err)
        self.assertEqual([u.rsplit("/", 1)[1] for u in self.env.fetched],
                         ["SHA256SUMS", "reloaded-dot3-arm", "compat-dot3.json"])
        self.assertIn(device.LOGIN_CODE, out)

    def test_other_dot(self):
        dot = FakeShow(release=DOT_RELEASE, has_config=True)
        code, _, _ = run(self.env, dot, "install", "--device", "dot3")
        self.assertEqual(code, 3)
        self.assertNotIn("swap", dot.labels)


class Dot4Test(unittest.TestCase):
    """--device dot4: the 4th gen Dot's own files; no other Dot takes them."""

    def setUp(self):
        self.env = Env()
        self.addCleanup(self.env.close)
        files = {"reloaded-dot4-arm": BINARY, "compat-dot4.json": b'{"techo5":["v1.0.121"],"board":"brownie"}'}
        self.env.assets.update(files)
        self.env.assets["SHA256SUMS"] = sums_for(files)

    def test_install(self):
        dot = FakeShow(release=b"techo5-brownie v1.0.121 (ec7e97e)\n", has_config=True)
        code, out, err = run(self.env, dot, "install", "--device", "dot4")
        self.assertEqual(code, 0, err)
        self.assertEqual([u.rsplit("/", 1)[1] for u in self.env.fetched],
                         ["SHA256SUMS", "reloaded-dot4-arm", "compat-dot4.json"])
        self.assertIn(device.LOGIN_CODE, out)

    def test_other_dot(self):
        dot = FakeShow(release=DOT_RELEASE, has_config=True)
        code, _, _ = run(self.env, dot, "install", "--device", "dot4")
        self.assertEqual(code, 3)
        self.assertNotIn("swap", dot.labels)


if __name__ == "__main__":
    unittest.main()
