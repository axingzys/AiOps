"""Key lifecycle checks for the desktop Gateway installer (no Docker needed)."""
import pathlib
import subprocess
import tempfile
import unittest


HELPER = pathlib.Path(__file__).with_name("ensure-desktop-gateway.sh")


class GatewayBootstrapTests(unittest.TestCase):
    def test_repeated_install_preserves_signing_and_credssp_identity(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = pathlib.Path(temporary) / "gateway-state"
            subprocess.run(["bash", str(HELPER), str(state)], check=True, capture_output=True)
            identity_files = [state / "backend/provisioner.key", state / "gateway/provisioner.pub",
                              state / "gateway/tls.key", state / "gateway/tls.crt"]
            original = {path: path.read_bytes() for path in identity_files}
            subprocess.run(["bash", str(HELPER), str(state)], check=True, capture_output=True)
            for path, content in original.items():
                self.assertEqual(path.read_bytes(), content, "reinstall rotated a live identity")
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertNotIn(b"PRIVATE KEY", (state / "gateway/provisioner.pub").read_bytes())
            # Losing only the private key must fail instead of generating a new
            # signing identity that silently invalidates all active sessions.
            (state / "backend/provisioner.key").unlink()
            result = subprocess.run(["bash", str(HELPER), str(state)], capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse((state / "backend/provisioner.key").exists())

    def test_existing_symlink_is_not_used_as_key_storage(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            outside = root / "outside"
            outside.mkdir()
            state = root / "gateway-state"
            state.symlink_to(outside, target_is_directory=True)
            result = subprocess.run(["bash", str(HELPER), str(state)], capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(list(outside.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
