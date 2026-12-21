import importlib.util
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

script = Path(__file__).resolve().parents[2] / "scripts/publish-macos-release.py"
spec = importlib.util.spec_from_file_location("publisher", script)
publisher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publisher)


class PublishTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.files = []
        for name in ["test.dmg", "test.dmg.sha256", "test.delta", "appcast.xml"]:
            path = Path(directory.name) / name
            path.write_text(name)
            self.files.append(path)
        self.remote = {}
        self.sent = []
        self.status = "success"

    def api(self, *args):
        if args[:2] == ("run", "list"):
            self.assertIn("release.yml", args)
            self.assertIn("v1.2.3", args)
            return [dict(status="completed", conclusion=self.status)]
        self.assertEqual(args[:2], ("release", "view"))
        return dict(tagName="v1.2.3", isDraft=False, isPrerelease=False,
                    assets=[dict(name=k, digest=v) for k, v in self.remote.items()])

    def command(self, *args):
        if args[:2] == ("gh", "api"):
            return "123456789"
        self.assertEqual(args[:4], ("gh", "release", "upload", "v1.2.3"))
        path = args[4]
        self.sent.append(path.name)
        self.remote[path.name] = publisher.digest(path)

    def publish(self, enabled=True):
        with patch.object(publisher, "gh", self.api), patch.object(publisher, "run", self.command):
            publisher.upload(self.files, "v1.2.3", "1234567", enabled)

    def test_dry_run_and_idempotent_feed_last(self):
        self.publish(False)
        self.assertFalse(self.sent)
        self.publish()
        self.publish()
        self.assertEqual(self.sent, [path.name for path in self.files])

    def test_failure_blocks_uploads(self):
        self.status = "failure"
        with self.assertRaisesRegex(ValueError, "not succeeded"):
            self.publish()
        self.assertFalse(self.sent)

    def test_conflict_blocks_all_uploads(self):
        self.remote["appcast.xml"] = "different"
        with self.assertRaisesRegex(ValueError, "Conflicting"):
            self.publish()
        self.assertFalse(self.sent)

    def test_resume_after_partial_upload(self):
        self.remote["test.dmg"] = publisher.digest(self.files[0])
        self.publish()
        self.assertEqual(self.sent, [path.name for path in self.files[1:]])


if __name__ == "__main__":
    unittest.main()
