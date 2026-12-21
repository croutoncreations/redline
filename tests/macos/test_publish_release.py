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

    def test_stage_only_referenced_delta(self):
        folder = self.files[0].parent
        dmg = folder / "Redline-1.2.3-universal.dmg"
        dmg.write_bytes(b"test")
        checksum = folder / (dmg.name + ".sha256")
        checksum.write_text(publisher.digest(dmg)[7:] + "  " + dmg.name)
        delta = folder / "Redline16-15.delta"
        delta.write_bytes(b"delta")
        prefix = publisher.ROOT + "/download/v1.2.3/"
        self.files[-1].write_text(f"""<rss xmlns:sparkle="{publisher.SPARKLE[1:-1]}">
        <channel><item><sparkle:version>16</sparkle:version>
        <sparkle:shortVersionString>1.2.3</sparkle:shortVersionString>
        <enclosure url="{prefix}{dmg.name}" length="4"/>
        <sparkle:deltas><enclosure url="{prefix}{delta.name}" length="5"
        sparkle:deltaFrom="15"/></sparkle:deltas></item></channel></rss>""")
        staged = folder / "stage"
        staged.mkdir()
        with patch.object(publisher, "run"), patch.object(
            publisher, "verify_bundle", return_value="redline 1.2.3 (1234567, date)"
        ):
            files, commit = publisher.assets(folder, staged, "v1.2.3")
        self.assertEqual(commit, "1234567")
        self.assertEqual([f.name for f in files], [dmg.name, checksum.name, delta.name, "appcast.xml"])
        delta.write_bytes(b"rebuilt")
        self.assertEqual(files[2].read_bytes(), b"delta")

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

    def test_conflict_during_upload_blocks_feed(self):
        original = self.command

        def concurrent_upload(*args):
            result = original(*args)
            if self.sent:
                self.remote["test.delta"] = "unexpected"
            return result

        self.command = concurrent_upload
        with self.assertRaisesRegex(ValueError, "Conflicting"):
            self.publish()
        self.assertNotIn("appcast.xml", self.sent)

    def test_resume_after_partial_upload(self):
        self.remote["test.dmg"] = publisher.digest(self.files[0])
        self.publish()
        self.assertEqual(self.sent, [path.name for path in self.files[1:]])


if __name__ == "__main__":
    unittest.main()
