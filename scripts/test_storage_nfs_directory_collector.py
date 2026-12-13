import importlib.util
import os
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("collector", Path(__file__).with_name("storage-nfs-directory-collector.py"))
collector = importlib.util.module_from_spec(spec)
spec.loader.exec_module(collector)


class DirectoryCollectorTests(unittest.TestCase):
    def test_allocated_blocks_sparse_hardlinks_and_no_child_symlink_following(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "volume"
            root.mkdir()
            data = root / "data"
            data.write_bytes(b"data" * 4096)
            os.link(data, root / "hardlink")
            with (root / "sparse").open("wb") as stream:
                stream.truncate(64 * 1024 * 1024)
            outside = Path(tmp) / "outside"
            outside.write_bytes(b"x" * 2 * 1024 * 1024)
            (root / "symlink").symlink_to(outside)
            used, identity, status = collector.measure(str(root), 5)
            self.assertEqual(status, "ok")
            self.assertEqual(identity, collector.directory_identity(root.stat()))
            self.assertGreaterEqual(used, data.stat().st_blocks * 512)
            self.assertLess(used, 1024 * 1024)
            self.assertNotEqual(collector.measure(str(root / "symlink"), 5)[2], "ok")

    def test_failed_scan_preserves_only_same_directory_last_success(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "volume").mkdir()
            (root / "escape").symlink_to("/tmp", target_is_directory=True)
            config = {"exports": [{"server": "nfs", "export_path": "/export", "local_path": tmp}]}
            key = "nfs\n/export/volume"
            identity = collector.directory_identity((root / "volume").stat())
            previous = {key: {"identity": identity, "used": 123, "last_success": 100}}
            result = collector.collect(config, previous, measure_fn=lambda p, t: (None, identity, "permission_denied"))
            self.assertEqual(len(result), 1)
            self.assertEqual(result[key]["used"], 123)
            self.assertEqual(result[key]["last_success"], 100)
            self.assertEqual(result[key]["status"], 2)
            previous[key]["identity"] = "different-inode"
            result = collector.collect(config, previous, measure_fn=lambda p, t: (None, identity, "timeout"))
            self.assertNotIn("used", result[key])
            self.assertNotIn("last_success", result[key])

    def test_cycle_budget_and_replaced_directory_never_produce_zero(self):
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / "volume").mkdir()
            config = {"cycle_timeout_seconds": 0, "exports": [{"server": "nfs", "export_path": "/export", "local_path": tmp}]}
            result = collector.collect(config, {}, measure_fn=lambda *args: self.fail("budget exhausted"))
            entry = next(iter(result.values()))
            self.assertEqual(entry["status"], 6)
            self.assertNotIn("used", entry)
            config["cycle_timeout_seconds"] = 10
            result = collector.collect(config, {}, measure_fn=lambda *args: (9, "replaced-inode", "ok"))
            self.assertNotIn("used", next(iter(result.values())))

    def test_atomic_metrics_keep_zero_and_timestamp_as_separate_gauges(self):
        entry = {"server": "nfs", "path": '/export/a"b', "used": 0, "last_success": 100, "status": 0}
        rendered = collector.render({"x": entry})
        self.assertIn('nfs_path="/export/a\\"b"} 0\n', rendered)
        self.assertIn('opshub_nfs_directory_last_success_timestamp_seconds', rendered)
        with tempfile.TemporaryDirectory() as tmp:
            target = Path(tmp) / "usage.prom"
            collector.atomic_write(target, rendered)
            self.assertEqual(target.read_text(), rendered)
            self.assertEqual(list(Path(tmp).iterdir()), [target])


if __name__ == "__main__":
    unittest.main()
