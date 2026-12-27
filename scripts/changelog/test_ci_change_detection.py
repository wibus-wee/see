import os
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[2]
TEST_WORKFLOW = REPO_ROOT / ".github/workflows/test.yml"
CHANGED_TEST_SCRIPT = REPO_ROOT / "scripts/changed-test.sh"


def extract_filter_script(workflow_text: str) -> str:
    """Extract the bash body of the `id: filter` step in .github/workflows/test.yml."""
    lines = workflow_text.splitlines()
    in_filter = False
    run_indent = None
    body_lines = []

    for line in lines:
        if not in_filter:
            if line.strip() == "- id: filter":
                in_filter = True
            continue

        if run_indent is None:
            if line.strip() == "run: |":
                run_indent = len(line) - len(line.lstrip())
            continue

        if line.strip() == "":
            body_lines.append("")
            continue

        indent = len(line) - len(line.lstrip())
        if indent <= run_indent:
            break
        body_lines.append(line)

    if not body_lines:
        raise AssertionError("Could not extract `id: filter` run script from .github/workflows/test.yml")
    return textwrap.dedent("\n".join(body_lines)) + "\n"


def init_git_repo(tmp: Path) -> None:
    def git(*args: str) -> None:
        subprocess.check_call(["git", *args], cwd=tmp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    git("init", "-q", "-b", "main")
    git("config", "user.name", "Test User")
    git("config", "user.email", "test@example.com")


def commit_files(tmp: Path, files: dict[str, str], message: str) -> None:
    for rel, content in files.items():
        target = tmp / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding="utf-8")
    subprocess.check_call(["git", "add", "-A"], cwd=tmp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.check_call(["git", "commit", "-qm", message], cwd=tmp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def run_workflow_filter(changed_files: dict[str, str]) -> dict[str, str]:
    script = extract_filter_script(TEST_WORKFLOW.read_text(encoding="utf-8"))
    script = script.replace("${{ github.event_name }}", "pull_request").replace("${{ github.base_ref }}", "main")

    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = Path(tmpdir)
        init_git_repo(tmp)
        commit_files(tmp, {"README.md": "base\n", "CHANGELOG.md": "# Changelog\n"}, "Base")
        subprocess.check_call(
            ["git", "update-ref", "refs/remotes/origin/main", "HEAD"],
            cwd=tmp,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        subprocess.check_call(["git", "checkout", "-qb", "feature"], cwd=tmp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        commit_files(tmp, changed_files, "Feature change")

        gh_output = tmp / "github_output.txt"
        gh_output.write_text("", encoding="utf-8")
        env = dict(os.environ, GITHUB_OUTPUT=str(gh_output))
        subprocess.check_call(["bash", "-eo", "pipefail", "-c", script], cwd=tmp, env=env)

        outputs = {}
        for line in gh_output.read_text(encoding="utf-8").splitlines():
            if "=" in line:
                k, v = line.split("=", 1)
                outputs[k] = v
        return outputs


def run_changed_test(changed_files: dict[str, str], go_list_lines: list[str] | None = None) -> str:
    if go_list_lines is None:
        go_list_lines = [
            "see see/internal/app",
            "see/internal/app see/internal/updater",
            "see/internal/updater",
            "see/internal/arch",
            "see/internal/other",
        ]

    fake_go = (
        "#!/usr/bin/env python3\n"
        "import sys\n"
        "if sys.argv[1:2] == ['list']:\n"
        f"    print({chr(10).join(go_list_lines)!r})\n"
        "else:\n"
        "    raise SystemExit(f'unexpected go invocation: {sys.argv[1:]}')\n"
    )

    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = Path(tmpdir)
        bin_dir = tmp / ".fakebin"
        bin_dir.mkdir()
        go_bin = bin_dir / "go"
        go_bin.write_text(fake_go, encoding="utf-8")
        go_bin.chmod(0o755)

        repo = tmp / "repo"
        repo.mkdir()
        init_git_repo(repo)
        script_dest = repo / "scripts/changed-test.sh"
        script_dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(CHANGED_TEST_SCRIPT, script_dest)
        script_dest.chmod(0o755)
        commit_files(
            repo,
            {"README.md": "base\n", "SECURITY.md": "base\n", "CHANGELOG.md": "# Changelog\n"},
            "Base",
        )
        subprocess.check_call(["git", "checkout", "-qb", "feature"], cwd=repo, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        commit_files(repo, changed_files, "Feature change")

        env = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
        return subprocess.check_output(
            [str(script_dest), "--base", "main", "--list-only"],
            cwd=repo,
            env=env,
            text=True,
        ).strip()


class TestWorkflowChangeDetectionTest(unittest.TestCase):
    def test_changelog_only_diff_sets_code_changed_true(self):
        outputs = run_workflow_filter({"CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n"})
        self.assertEqual(outputs.get("code_changed"), "true")

    def test_changelog_with_docs_sets_code_changed_true(self):
        outputs = run_workflow_filter({
            "CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n",
            "README.md": "updated readme\n",
        })
        self.assertEqual(outputs.get("code_changed"), "true")

    def test_docs_only_diffs_set_code_changed_false(self):
        docs_cases = [
            {"README.md": "updated readme\n"},
            {"SECURITY.md": "updated security\n"},
            {"docs/guide.md": "# Guide\n"},
            {"docs/CHANGELOG.md": "# Docs changelog\n"},
            {"LICENSE": "MIT\n"},
            {"website/index.md": "# Home\n"},
        ]
        for files in docs_cases:
            with self.subTest(files=list(files)):
                outputs = run_workflow_filter(files)
                self.assertEqual(outputs.get("code_changed"), "false")
                self.assertEqual(outputs.get("macos_needed"), "false")

    def test_macos_needed_only_for_darwin_or_boundary_changes(self):
        skip_cases = [
            {"internal/search/files.go": "package search\n"},
            {"internal/ui/button.go": "package ui\n"},
            {"CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n"},
        ]
        for files in skip_cases:
            with self.subTest(expect_macos=False, files=list(files)):
                outputs = run_workflow_filter(files)
                self.assertEqual(outputs.get("code_changed"), "true")
                self.assertEqual(outputs.get("macos_needed"), "false")

        need_cases = [
            {"internal/app/symbols_darwin.go": "package app\n"},
            {"internal/app/window_tabs_other.go": "package app\n"},
            {"internal/platform/helper.go": "package platform\n"},
            {"internal/atomicfile/save.go": "package atomicfile\n"},
            {"go.mod": "module see\n"},
            {"mygo.json": "{}\n"},
            {"scripts/verify.sh": "#!/usr/bin/env bash\n"},
            {".github/workflows/test.yml": "name: Tests\n"},
        ]
        for files in need_cases:
            with self.subTest(expect_macos=True, files=list(files)):
                outputs = run_workflow_filter(files)
                self.assertEqual(outputs.get("code_changed"), "true")
                self.assertEqual(outputs.get("macos_needed"), "true")


class ChangedTestSelectionTest(unittest.TestCase):
    def test_changelog_only_diff_selects_expected_go_targets(self):
        out = run_changed_test({"CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n"})
        self.assertEqual(out.splitlines(), [".", "./internal/app", "./internal/updater"])

    def test_changelog_with_code_preserves_all_targets(self):
        out = run_changed_test({
            "CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n",
            "internal/other/other.go": "package other\n",
        })
        self.assertEqual(
            out.splitlines(),
            [".", "./internal/app", "./internal/arch", "./internal/other", "./internal/updater"],
        )

    def test_changelog_skips_missing_optional_packages(self):
        out = run_changed_test(
            {"CHANGELOG.md": "# Changelog\n\n## 1.2.3\n- Fix\n"},
            go_list_lines=["see", "see/internal/app"],
        )
        self.assertEqual(out.splitlines(), [".", "./internal/app"])

    def test_docs_only_diffs_select_no_go_targets(self):
        docs_cases = [
            {"README.md": "updated readme\n"},
            {"SECURITY.md": "updated security\n"},
            {"docs/guide.md": "# Guide\n"},
        ]
        for files in docs_cases:
            with self.subTest(files=list(files)):
                out = run_changed_test(files)
                self.assertEqual(out, "# Docs-only change detected; 0 Go test targets selected.")


if __name__ == "__main__":
    unittest.main()
