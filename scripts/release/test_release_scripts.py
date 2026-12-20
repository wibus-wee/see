import hashlib
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

RELEASE_DIR = Path(__file__).resolve().parent
ATTEST_ACTION_RE = re.compile(r"uses:\s+actions/attest-build-provenance@[0-9a-f]{40}\s+#\s+v2(?:\.\d+)*\b")


def make_full_matrix(root: Path, version: str = "0.4.3", *, prefix: str = "See", deb_prefix: str = "see", deb_version: str | None = None) -> None:
    deb_ver = deb_version if deb_version is not None else version
    targets = [
        ("darwin", "amd64", f"{prefix}-{version}-darwin-amd64.dmg"),
        ("darwin", "arm64", f"{prefix}-{version}-darwin-arm64.dmg"),
        ("windows", "amd64", f"{prefix}-{version}-setup-amd64.exe"),
        ("windows", "arm64", f"{prefix}-{version}-setup-arm64.exe"),
        ("linux", "amd64", f"{deb_prefix}_{deb_ver}_amd64.deb"),
        ("linux", "arm64", f"{deb_prefix}_{deb_ver}_arm64.deb"),
    ]
    for os_name, arch, installer in targets:
        d = root / f"{os_name}-{arch}"
        d.mkdir(parents=True, exist_ok=True)
        (d / installer).write_bytes(f"inst-{os_name}-{arch}".encode())
        (d / f"{prefix}-{version}-{os_name}-{arch}.tar.gz").write_bytes(f"tgz-{os_name}-{arch}".encode())
        (d / f"update-{os_name}-{arch}.json").write_text(f'{{"version":"{version}"}}\n', encoding="utf-8")


class VerifyAssetsTest(unittest.TestCase):
    def test_valid_matrix_and_sha256sums(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            make_full_matrix(root, "0.4.3")
            (root / "darwin-arm64" / "See-0.4.3-darwin-arm64.delta").write_bytes(b"delta")
            sums = Path(tmp) / "SHA256SUMS"
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), "0.4.3", "--out-sums", str(sums)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            lines = sums.read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(len(lines), 19)

    def test_sums_use_flat_release_asset_names(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            make_full_matrix(root, "0.4.3")
            sums = Path(tmp) / "SHA256SUMS"
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), "0.4.3", "--out-sums", str(sums)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            files = {}
            for p in root.rglob("*"):
                if p.is_file():
                    files.setdefault(p.name, []).append(p)
            lines = sums.read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(len(lines), 18)
            for line in lines:
                digest, name = line.split("  ", 1)
                self.assertNotIn("/", name)
                self.assertEqual(len(files[name]), 1, name)
                self.assertEqual(hashlib.sha256(files[name][0].read_bytes()).hexdigest(), digest, name)

    def test_rejects_duplicate_flat_asset_names(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            make_full_matrix(root, "0.4.3")
            src = root / "darwin-amd64" / "See-0.4.3-darwin-amd64.dmg"
            extra = root / "extra"
            extra.mkdir()
            (extra / src.name).write_bytes(src.read_bytes())
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), "0.4.3"],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("duplicate release asset name", res.stderr)

    def test_rejects_missing_asset(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            make_full_matrix(root, "0.4.3")
            (root / "linux-arm64" / "see_0.4.3_arm64.deb").unlink()
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), "0.4.3"],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("linux/arm64 installer", res.stderr)

    def test_rejects_unknown_extra_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            make_full_matrix(root, "0.4.3")
            (root / "darwin-arm64" / "surprise.zip").write_bytes(b"bad")
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), "0.4.3"],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("unexpected unknown release artifact", res.stderr)

    def test_valid_canary_matrix_with_normalized_deb_filenames(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            version = "0.4.5-canary.123"
            make_full_matrix(
                root,
                version,
                prefix="see-canary",
                deb_prefix="see-canary",
                deb_version="0.4.5.canary.123",
            )
            (root / "linux-amd64" / f"see-canary-{version}-linux-amd64.delta").write_bytes(b"delta")
            sums = Path(tmp) / "SHA256SUMS"
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), version, "--out-sums", str(sums)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            lines = sums.read_text(encoding="utf-8").strip().splitlines()
            self.assertEqual(len(lines), 19)
            names = [line.split("  ", 1)[1] for line in lines]
            for name in names:
                self.assertFalse(name.startswith("./"), name)
                self.assertNotIn("/", name)
            self.assertIn("see-canary_0.4.5.canary.123_amd64.deb", names)
            self.assertIn("see-canary_0.4.5.canary.123_arm64.deb", names)

    def test_rejects_canary_deb_with_debian_tilde(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            version = "0.4.5-canary.123"
            make_full_matrix(
                root,
                version,
                prefix="see-canary",
                deb_prefix="see-canary",
                deb_version="0.4.5~canary.123",
            )
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), version],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("tilde", res.stderr)

    def test_rejects_canary_deb_with_mismatched_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "artifacts"
            version = "0.4.5-canary.123"
            make_full_matrix(
                root,
                version,
                prefix="see-canary",
                deb_prefix="see-canary",
                deb_version="0.4.5.canary.999",
            )
            res = subprocess.run(
                [str(RELEASE_DIR / "verify-assets.sh"), str(root), version],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("linux/amd64 installer", res.stderr)


class CheckABITest(unittest.TestCase):
    def test_linux_glibc_and_bundled_display_lib_guards(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            syms_ok = p / "syms_ok.txt"
            syms_ok.write_text("00010 FUNC GLOBAL DEFAULT UND memcpy@GLIBC_2.14\n00020 FUNC GLOBAL DEFAULT UND pthread_create@GLIBC_2.2.5\n")
            libs_ok = p / "libs_ok.txt"
            libs_ok.write_text("")
            res = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--linux", "see", "--max-glibc", "2.31", "--symbols-file", str(syms_ok), "--bundle-libs-file", str(libs_ok)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)

            syms_bad = p / "syms_bad.txt"
            syms_bad.write_text("00010 FUNC GLOBAL DEFAULT UND arc4random@GLIBC_2.36\n")
            res_bad = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--linux", "see", "--max-glibc", "2.31", "--symbols-file", str(syms_bad), "--bundle-libs-file", str(libs_ok)],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res_bad.returncode, 0)
            self.assertIn("GLIBC_2.36", res_bad.stderr)

            libs_bad = p / "libs_bad.txt"
            libs_bad.write_text("/bundle/lib/libwayland-client.so.0\n")
            res_lib = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--linux", "see", "--max-glibc", "2.31", "--symbols-file", str(syms_ok), "--bundle-libs-file", str(libs_bad)],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res_lib.returncode, 0)
            self.assertIn("libwayland-client.so", res_lib.stderr)

    def test_large_symbols_input_avoids_argv_limit(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            syms_large = p / "syms_large.txt"
            padding = "0000000000000000 FUNC GLOBAL DEFAULT UND filler_symbol@GLIBC_2.14\n" * 40000
            syms_large.write_text("00010 FUNC GLOBAL DEFAULT UND memcpy@GLIBC_2.14\n" + padding, encoding="utf-8")
            self.assertGreater(syms_large.stat().st_size, 2 * 1024 * 1024)
            libs_ok = p / "libs_ok.txt"
            libs_ok.write_text("")
            res = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--linux", "see", "--max-glibc", "2.31", "--symbols-file", str(syms_large), "--bundle-libs-file", str(libs_ok)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn("Linux ABI check passed", res.stdout)

    def test_large_otool_input_avoids_argv_limit(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            otool_large = p / "otool_large.txt"
            padding = "00000000 00000000 filler load command\n" * 50000
            otool_large.write_text("      cmd LC_BUILD_VERSION\n    minos 13.0\n" + padding, encoding="utf-8")
            self.assertGreater(otool_large.stat().st_size, 1024 * 1024)
            res = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--macos", "See.app", "--max-minos", "13.0", "--otool-file", str(otool_large), "--skip-codesign"],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn("macOS minos check passed", res.stdout)

    def test_macos_minos_check(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            ot_ok = p / "ot_ok.txt"
            ot_ok.write_text("Load command 8\n      cmd LC_BUILD_VERSION\n platform 1\n    minos 13.0\n      sdk 15.0\n")
            res = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--macos", "See.app", "--max-minos", "13.0", "--otool-file", str(ot_ok), "--skip-codesign"],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)

            ot_bad = p / "ot_bad.txt"
            ot_bad.write_text("    minos 15.2\n")
            res_bad = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--macos", "See.app", "--max-minos", "13.0", "--otool-file", str(ot_bad), "--skip-codesign"],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res_bad.returncode, 0)
            self.assertIn("15.2", res_bad.stderr)

    def test_macos_bundle_resolves_main_executable(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            app = p / "See.app"
            exe = app / "Contents" / "MacOS" / "See"
            exe.parent.mkdir(parents=True)
            exe.write_bytes(b"binary")
            exe.chmod(0o755)
            ot_ok = p / "ot_ok.txt"
            ot_ok.write_text("      cmd LC_BUILD_VERSION\n    minos 13.0\n")
            res = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--macos", str(app), "--max-minos", "13.0", "--otool-file", str(ot_ok), "--skip-codesign"],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)

            empty = p / "Empty.app"
            (empty / "Contents" / "MacOS").mkdir(parents=True)
            res_empty = subprocess.run(
                [str(RELEASE_DIR / "check-abi.sh"), "--macos", str(empty), "--max-minos", "13.0", "--otool-file", str(ot_ok), "--skip-codesign"],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res_empty.returncode, 0)
            self.assertIn("missing app executable in bundle", res_empty.stderr)


class ReleaseWorkflowTest(unittest.TestCase):
    @staticmethod
    def workflow() -> str:
        return (RELEASE_DIR.parents[1] / ".github" / "workflows" / "release.yml").read_text(encoding="utf-8")

    def test_workflow_uses_peeled_tag_helper_and_skips_linux_install_script(self):
        workflow = self.workflow()
        self.assertNotIn("git ls-remote origin", workflow)
        self.assertEqual(workflow.count("./scripts/release/remote-tag-sha.sh"), 3)
        self.assertIn('for f in build/linux-*/*', workflow)
        self.assertIn('"$f" != */install.sh', workflow)

    def test_workflow_publishes_verified_release_automatically(self):
        workflow = self.workflow()
        self.assertEqual(workflow.count("environment: release"), 2)
        attest_match = ATTEST_ACTION_RE.search(workflow)
        self.assertIsNotNone(attest_match, "missing SHA-pinned actions/attest-build-provenance v2 step")
        self.assertIn("--draft=false", workflow)
        self.assertNotIn("--draft=true", workflow)
        self.assertIn('if [[ "$GITHUB_REF_NAME" == *-* ]]; then args+=(--prerelease); fi', workflow)

        verify_pos = workflow.index("./scripts/release/verify-assets.sh artifacts")
        attest_pos = attest_match.start()
        upload_pos = workflow.index('gh release upload "$GITHUB_REF_NAME"')
        notes_pos = workflow.index('--notes-file "$RUNNER_TEMP/body.md"')
        publish_pos = workflow.index("--draft=false")
        self.assertLess(verify_pos, attest_pos)
        self.assertLess(attest_pos, upload_pos)
        self.assertLess(upload_pos, notes_pos)
        self.assertLess(notes_pos, publish_pos)

    def test_workflow_refuses_to_mutate_an_already_published_release(self):
        workflow = self.workflow()
        guard_pos = workflow.index("Release already published; refusing to replace assets")
        upload_pos = workflow.index('gh release upload "$GITHUB_REF_NAME"')
        notes_pos = workflow.index('--notes-file "$RUNNER_TEMP/body.md"')
        publish_guard_pos = workflow.index("Release is no longer a draft; refusing to overwrite published assets")
        publish_pos = workflow.index("--draft=false")
        self.assertLess(guard_pos, upload_pos)
        self.assertLess(guard_pos, notes_pos)
        self.assertLess(guard_pos, publish_guard_pos)
        self.assertLess(publish_guard_pos, publish_pos)
        self.assertGreaterEqual(workflow.count("--json isDraft"), 2)
        self.assertIn('gh release upload "$GITHUB_REF_NAME" --repo "$GITHUB_REPOSITORY" "${files[@]}" --clobber', workflow)


class CanaryWorkflowTest(unittest.TestCase):
    @staticmethod
    def workflow() -> str:
        return (RELEASE_DIR.parents[1] / ".github" / "workflows" / "canary.yml").read_text(encoding="utf-8")

    def test_canary_workflow_pins_ubuntu_22_04_and_runs_abi_checks(self):
        workflow = self.workflow()
        self.assertIn("os: ubuntu-22.04", workflow)
        self.assertNotIn("os: ubuntu-24.04", workflow)
        self.assertIn('./scripts/release/check-abi.sh --linux "$f" --max-glibc 2.35', workflow)
        self.assertIn('./scripts/release/check-abi.sh --macos "$app" --max-minos 13.0', workflow)

    def test_canary_workflow_isolates_signing_key_and_permissions(self):
        workflow = self.workflow()
        self.assertIn("environment: canary", workflow)
        self.assertIn("secrets.MYGO_CANARY_UPDATER_PRIVATE_KEY", workflow)
        self.assertNotIn("MYGO_UPDATER_PRIVATE_KEY", workflow)
        self.assertNotIn("environment: release", workflow)
        top_permissions = workflow.split("jobs:", 1)[0]
        self.assertIn("permissions:\n  contents: read", top_permissions)
        self.assertNotIn("write", top_permissions)

    def test_canary_workflow_verifies_assets_and_attests_provenance(self):
        workflow = self.workflow()
        self.assertNotIn("-execdir shasum", workflow)
        self.assertIn("id-token: write", workflow)
        self.assertIn("attestations: write", workflow)
        self.assertIn('./scripts/release/verify-assets.sh artifacts "$canary_version" --out-sums artifacts/SHA256SUMS', workflow)
        attest_match = ATTEST_ACTION_RE.search(workflow)
        self.assertIsNotNone(attest_match, "missing SHA-pinned actions/attest-build-provenance v2 step")
        self.assertIn("subject-path: 'artifacts/**/*'", workflow)
        verify_pos = workflow.index("./scripts/release/verify-assets.sh artifacts")
        attest_pos = attest_match.start()
        upload_pos = workflow.index("gh release upload canary")
        self.assertLess(verify_pos, attest_pos)
        self.assertLess(attest_pos, upload_pos)


class RemoteTagShaTest(unittest.TestCase):
    def test_resolves_annotated_and_lightweight_tags_to_commit(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            remote = root / "remote.git"
            work = root / "work"
            subprocess.run(["git", "init", "-q", "--bare", str(remote)], check=True)
            subprocess.run(["git", "init", "-q", str(work)], check=True)
            (work / "file.txt").write_text("hello\n", encoding="utf-8")
            subprocess.run(["git", "-C", str(work), "add", "file.txt"], check=True)
            subprocess.run(
                ["git", "-C", str(work), "-c", "user.name=Test", "-c", "user.email=test@example.com",
                 "commit", "-q", "-m", "initial"],
                check=True,
            )
            commit = subprocess.check_output(["git", "-C", str(work), "rev-parse", "HEAD"], text=True).strip()
            subprocess.run(
                ["git", "-C", str(work), "-c", "user.name=Test", "-c", "user.email=test@example.com",
                 "tag", "-a", "v0.4.4", "-m", "v0.4.4"],
                check=True,
            )
            subprocess.run(["git", "-C", str(work), "tag", "v0.4.5"], check=True)
            subprocess.run(["git", "-C", str(work), "push", "-q", str(remote), "v0.4.4", "v0.4.5"], check=True)

            for ref in ("refs/tags/v0.4.4", "refs/tags/v0.4.5"):
                res = subprocess.run(
                    [str(RELEASE_DIR / "remote-tag-sha.sh"), ref, str(remote)],
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(res.stdout.strip(), commit, ref)


if __name__ == "__main__":
    unittest.main()
