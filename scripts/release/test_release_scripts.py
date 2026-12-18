import subprocess
import tempfile
import unittest
from pathlib import Path

RELEASE_DIR = Path(__file__).resolve().parent


def make_full_matrix(root: Path, version: str = "0.4.3") -> None:
    targets = [
        ("darwin", "amd64", f"See-{version}-darwin-amd64.dmg"),
        ("darwin", "arm64", f"See-{version}-darwin-arm64.dmg"),
        ("windows", "amd64", f"See-{version}-setup-amd64.exe"),
        ("windows", "arm64", f"See-{version}-setup-arm64.exe"),
        ("linux", "amd64", f"see_{version}_amd64.deb"),
        ("linux", "arm64", f"see_{version}_arm64.deb"),
    ]
    for os_name, arch, installer in targets:
        d = root / f"{os_name}-{arch}"
        d.mkdir(parents=True, exist_ok=True)
        (d / installer).write_bytes(f"inst-{os_name}-{arch}".encode())
        (d / f"See-{version}-{os_name}-{arch}.tar.gz").write_bytes(f"tgz-{os_name}-{arch}".encode())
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


if __name__ == "__main__":
    unittest.main()
