import base64
import importlib.util
import io
import json
import os
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

CANARY_SCRIPT = Path(__file__).resolve().parent / "canary.py"
SPEC = importlib.util.spec_from_file_location("canary_script", CANARY_SCRIPT)
canary = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(canary)

STABLE_PUB = base64.b64encode(bytes(range(1, 33))).decode("ascii")
CANARY_SEED = bytes(range(100, 132))
CANARY_PUB_BYTES = bytes(range(200, 232))
CANARY_PRIV = base64.b64encode(CANARY_SEED + CANARY_PUB_BYTES).decode("ascii")
CANARY_PUB = base64.b64encode(CANARY_PUB_BYTES).decode("ascii")
OTHER_PUB = base64.b64encode(bytes(range(50, 82))).decode("ascii")


class CanaryScriptTest(unittest.TestCase):
    def _write_mygo(self, root: Path, version: str = "0.4.5", public_key: str = STABLE_PUB) -> Path:
        path = root / "mygo.json"
        path.write_text(
            json.dumps(
                {
                    "name": "See",
                    "identifier": "io.github.wibus-wee.see",
                    "version": version,
                    "updates": {
                        "publicKey": public_key,
                        "github": "wibus-wee/see",
                    },
                },
                indent=2,
            )
            + "\n",
            encoding="utf-8",
        )
        return path

    def test_version_subcommand_appends_canary_build_number(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._write_mygo(root, version="0.4.5")
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.dict(os.environ, {"CANARY_BUILD_NUMBER": "42"}, clear=False),
            ):
                self.assertEqual(canary.version(), "0.4.5-canary.42")

    def test_prepare_derives_canary_public_key_from_private_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mygo_path = self._write_mygo(root, version="0.4.5")
            env = {
                "CANARY_BUILD_NUMBER": "123",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": CANARY_PRIV,
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": "",
            }
            stdout = io.StringIO()
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, env, clear=False),
                redirect_stdout(stdout),
            ):
                canary.prepare()

            self.assertEqual(stdout.getvalue().strip(), "0.4.5-canary.123")
            data = json.loads(mygo_path.read_text(encoding="utf-8"))
            self.assertEqual(data["name"], "See Canary")
            self.assertEqual(data["identifier"], "io.github.wibus-wee.see.canary")
            self.assertEqual(data["version"], "0.4.5-canary.123")
            self.assertEqual(data["updates"]["publicKey"], CANARY_PUB)
            self.assertEqual(data["updates"]["url"], "https://github.com/wibus-wee/see/releases/download/canary")
            self.assertNotIn("github", data["updates"])

    def test_prepare_accepts_explicit_public_key_argument(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mygo_path = self._write_mygo(root, version="0.4.5")
            env = {
                "CANARY_BUILD_NUMBER": "7",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": "",
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": "",
            }
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, env, clear=False),
                redirect_stdout(io.StringIO()),
            ):
                canary.prepare(public_key=CANARY_PUB)

            data = json.loads(mygo_path.read_text(encoding="utf-8"))
            self.assertEqual(data["updates"]["publicKey"], CANARY_PUB)
            self.assertEqual(data["updates"]["url"], "https://github.com/wibus-wee/see/releases/download/canary")

    def test_prepare_rejects_missing_canary_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._write_mygo(root, version="0.4.5")
            env = {
                "CANARY_BUILD_NUMBER": "7",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": "",
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": "",
            }
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, env, clear=False),
            ):
                with self.assertRaisesRegex(ValueError, "missing canary updater key"):
                    canary.prepare()

    def test_prepare_rejects_mismatched_public_and_private_keys(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._write_mygo(root, version="0.4.5")
            env = {
                "CANARY_BUILD_NUMBER": "7",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": CANARY_PRIV,
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": OTHER_PUB,
            }
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, env, clear=False),
            ):
                with self.assertRaisesRegex(ValueError, "does not match"):
                    canary.prepare()

    def test_prepare_rejects_reusing_stable_public_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._write_mygo(root, version="0.4.5", public_key=STABLE_PUB)
            env = {
                "CANARY_BUILD_NUMBER": "7",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": "",
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": STABLE_PUB,
            }
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, env, clear=False),
            ):
                with self.assertRaisesRegex(ValueError, "must differ from the stable publicKey"):
                    canary.prepare()

    def test_build_forwards_canary_private_key_to_mygo_build(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = {"MYGO_CANARY_UPDATER_PRIVATE_KEY": CANARY_PRIV}
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.dict(os.environ, env, clear=False),
                mock.patch.object(canary.subprocess, "run") as run_mock,
            ):
                canary.build("linux/amd64,linux/arm64")

            run_mock.assert_called_once()
            cmd = run_mock.call_args[0][0]
            kwargs = run_mock.call_args[1]
            self.assertEqual(cmd, ["go", "tool", "mygo", "build", "-platform", "linux/amd64,linux/arm64"])
            self.assertEqual(kwargs["cwd"], root)
            self.assertEqual(kwargs["env"]["MYGO_UPDATER_PRIVATE_KEY"], CANARY_PRIV)
            self.assertTrue(kwargs["check"])

    def test_build_rejects_missing_canary_private_key(self):
        with mock.patch.dict(os.environ, {"MYGO_CANARY_UPDATER_PRIVATE_KEY": ""}, clear=False):
            with self.assertRaisesRegex(ValueError, "missing MYGO_CANARY_UPDATER_PRIVATE_KEY"):
                canary.build("linux/amd64")

    def test_body_includes_key_rotation_reinstall_notice(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._write_mygo(root, version="0.4.5")
            artifacts = root / "artifacts"
            artifacts.mkdir()
            (artifacts / "see-canary_0.4.5.canary.99_amd64.deb").write_bytes(b"deb")
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: canary")),
                mock.patch.dict(os.environ, {"CANARY_BUILD_NUMBER": "99"}, clear=False),
            ):
                text = canary.body(artifacts)

            self.assertIn("## 0.4.5-canary.99", text)
            self.assertIn("one-time manual reinstall", text)
            self.assertIn("production public key", text)


if __name__ == "__main__":
    unittest.main()
