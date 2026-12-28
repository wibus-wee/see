import base64
import importlib.util
import io
import json
import os
import subprocess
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

    def test_prepare_sets_macos_sign_command_only_when_requested(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mygo_path = self._write_mygo(root, version="0.4.5")
            base_env = {
                "CANARY_BUILD_NUMBER": "12",
                "MYGO_CANARY_UPDATER_PRIVATE_KEY": CANARY_PRIV,
                "MYGO_CANARY_UPDATER_PUBLIC_KEY": "",
                "MACOS_SIGN_COMMAND": "",
            }
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, base_env, clear=False),
                redirect_stdout(io.StringIO()),
            ):
                canary.prepare()
            data = json.loads(mygo_path.read_text(encoding="utf-8"))
            self.assertNotIn("macos", data)

            self._write_mygo(root, version="0.4.5")
            with (
                mock.patch.object(canary, "ROOT", root),
                mock.patch.object(canary, "commit", return_value=("deadbeef1234567890", "feat: test")),
                mock.patch.dict(os.environ, {**base_env, "MACOS_SIGN_COMMAND": "./scripts/canary/sign-macos.sh %1"}, clear=False),
                redirect_stdout(io.StringIO()),
            ):
                canary.prepare()
            data = json.loads(mygo_path.read_text(encoding="utf-8"))
            self.assertEqual(data["macos"]["signCommand"], "./scripts/canary/sign-macos.sh %1")

    def test_sign_macos_invokes_rcodesign_adhoc_and_fails_without_tool(self):
        script = Path(__file__).resolve().parent / "sign-macos.sh"
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            app = root / "See Canary.app"
            app.mkdir()
            log = root / "calls.txt"
            bin_dir = root / "bin"
            bin_dir.mkdir()
            fake = bin_dir / "rcodesign"
            fake.write_text(f"#!/usr/bin/env bash\nprintf '%s\\n' \"$*\" >> {log}\n", encoding="utf-8")
            fake.chmod(0o755)

            env = {**os.environ, "PATH": f"{bin_dir}:{os.environ.get('PATH', '')}"}
            res = subprocess.run([str(script), str(app)], env=env, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(log.read_text(encoding="utf-8").strip(), f"sign {app}")

            res_missing = subprocess.run(["/bin/bash", str(script), str(app)], env={**os.environ, "PATH": ""}, capture_output=True, text=True)
            self.assertNotEqual(res_missing.returncode, 0)
            self.assertIn("rcodesign", res_missing.stderr)

    def test_build_dmg_linux_stages_bundle_and_builds_dmg(self):
        script = Path(__file__).resolve().parent / "build-dmg-linux.sh"
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            app = root / "See Canary.app"
            res_dir = app / "Contents" / "Resources"
            res_dir.mkdir(parents=True)
            (res_dir / "icon.icns").write_bytes(b"icnsdata")
            exe = app / "Contents" / "MacOS" / "See Canary"
            exe.parent.mkdir(parents=True)
            exe.write_bytes(b"bin")
            exe.chmod(0o755)

            bin_dir = root / "bin"
            bin_dir.mkdir()
            stage_log = root / "stage.txt"
            dmg_log = root / "dmg.txt"

            fake_geniso = bin_dir / "genisoimage"
            fake_geniso.write_text(
                f"""#!/usr/bin/env bash
out=""
src=""
while [[ $# -gt 0 ]]; do
  if [[ "$1" == "-o" ]]; then
    out="$2"
    shift 2
  else
    src="$1"
    shift
  fi
done
ls -la "$src" > "{stage_log}"
test -L "$src/Applications"
test "$(readlink "$src/Applications")" = "/Applications"
test -f "$src/.VolumeIcon.icns"
test -x "$src/See Canary.app/Contents/MacOS/See Canary"
printf 'rawiso' > "$out"
""",
                encoding="utf-8",
            )
            fake_geniso.chmod(0o755)

            fake_dmg = bin_dir / "dmg"
            fake_dmg.write_text(
                f"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\\n' "$@" > "{dmg_log}"
if [[ $# -lt 2 ]]; then
  echo "usage: $0 path/to/.iso path/to/.dmg" >&2
  exit 1
fi
source="$1"
out="$2"
if [[ -d "$source" ]]; then
  echo "error: mRead" >&2
  echo "error: Is a directory" >&2
  exit 1
fi
test -s "$source"
printf 'udzo-dmg' > "$out"
""",
                encoding="utf-8",
            )
            fake_dmg.chmod(0o755)

            cwd = root / "work"
            cwd.mkdir()
            (cwd / "build").mkdir()

            out_dmg = root / "out" / "see-canary-0.4.6-canary.1-arm64.dmg"
            env = {**os.environ, "PATH": f"{bin_dir}:{os.environ.get('PATH', '')}"}
            res = subprocess.run(
                [str(script), "--app", str(app), "--out", str(out_dmg), "--volname", "See Canary"],
                cwd=cwd,
                env=env,
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertTrue(out_dmg.exists())
            self.assertEqual(out_dmg.read_bytes(), b"udzo-dmg")
            self.assertIn("See Canary.app", stage_log.read_text(encoding="utf-8"))
            dmg_args = dmg_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(dmg_args), 2)
            self.assertEqual(Path(dmg_args[0]).name, "raw.img")
            self.assertEqual(dmg_args[1], str(out_dmg))


class CanaryPackagingWorkflowTest(unittest.TestCase):
    def test_macos_dmg_toolchain_is_pinned_to_iso_converter_revision(self):
        workflow = Path(__file__).resolve().parents[2] / ".github" / "workflows" / "canary.yml"
        text = workflow.read_text(encoding="utf-8")
        self.assertRegex(text, r'libdmg_commit="[0-9a-f]{40}"')
        self.assertIn('https://github.com/fanquake/libdmg-hfsplus/archive/${libdmg_commit}.tar.gz', text)
        self.assertNotIn("git clone --depth 1 https://github.com/fanquake/libdmg-hfsplus.git", text)


if __name__ == "__main__":
    unittest.main()
