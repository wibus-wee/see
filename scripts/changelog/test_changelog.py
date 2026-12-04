import unittest
import os
import subprocess
import tempfile
from pathlib import Path
from unittest.mock import patch

from changelog import context, notes


FAKE_GH = r'''#!/usr/bin/env python3
import json
import sys

args = sys.argv[1:]
if args[0] == "release":
    print("See-arm64.dmg\nSee_amd64.deb")
elif args[0] == "api":
    endpoint = args[1]
    if endpoint == "repos/wibus-wee/see/pulls/123":
        print("feature-opener")
    elif endpoint == "repos/wibus-wee/see/pulls/42":
        print("merge-pr-opener")
    elif endpoint == "repos/wibus-wee/see/pulls/72":
        raise SystemExit(1)
    elif endpoint == "repos/owner/repo/releases?per_page=100":
        print(json.dumps([
            {"tag_name": "v1.2.0", "draft": True},
            {"tag_name": "v1.1.0", "draft": False},
        ]))
    elif endpoint == "repos/owner/repo/compare/v1.1.0...v1.2.0":
        print(json.dumps({"commits": [
            {"author": {"login": "wibus-wee", "type": "User"}},
            {"author": {"login": "QuentinHsu", "type": "User"}},
            {"author": {"login": "QuentinHsu", "type": "User"}},
            {"author": {"login": "devin-ai-integration[bot]", "type": "Bot"}},
        ]}))
    elif endpoint.startswith("repos/owner/repo/collaborators/"):
        login = endpoint.split("/")[-2]
        grants = {"wibus-wee": {"admin": True}, "QuentinHsu": {"pull": True}}
        print(json.dumps({"user": {"permissions": grants[login]}}))
    else:
        raise SystemExit(f"unexpected endpoint: {endpoint}")
else:
    raise SystemExit(f"unexpected command: {args}")
'''


class ContextTest(unittest.TestCase):
    def test_collects_authors_pr_links_and_change_details(self):
        with tempfile.TemporaryDirectory() as tmp:
            def git(*args):
                return subprocess.check_output(["git", *args], cwd=tmp, text=True).strip()

            git("init", "-q")
            git("config", "user.name", "Release Maintainer")
            git("config", "user.email", "maintainer@example.com")
            git("commit", "-qm", "Base", "--allow-empty")
            git("tag", "v1.0.0")
            Path(tmp, "changed.txt").write_text("change\n")
            git("add", "changed.txt")
            git("commit", "-qm", "Add file (#123)", "--author", "Feature Author <feature@example.com>")
            git("commit", "-qm", "Mention #321 in a direct commit", "-m", "Fixes #456", "--allow-empty")
            git("switch", "-q", "-c", "topic")
            git("commit", "-qm", "Feature", "--author", "Feature Author <feature@example.com>", "--allow-empty")
            git("switch", "-q", "-")
            git("merge", "-q", "--no-ff", "topic", "-m", "Merge pull request #42 from someone/topic")
            git("commit", "-qm", "Unavailable PR (#72)", "--author", "Offline Author <offline@example.com>", "--allow-empty")
            git("commit", "-qm", "", "--allow-empty", "--allow-empty-message")

            gh = Path(tmp, "gh")
            gh.write_text(FAKE_GH)
            gh.chmod(0o755)
            path = f"{tmp}{os.pathsep}{os.environ['PATH']}"
            with patch("changelog.ROOT", Path(tmp)), patch.dict(os.environ, PATH=path):
                output = context(None, "HEAD")
                offline_output = context(None, "HEAD", offline=True)
                empty_range = context("v1.0.0", "v1.0.0")

            self.assertIn(
                "Add file (#123)\nAuthor: Feature Author\nPull request: https://github.com/wibus-wee/see/pull/123\n"
                "PR author: @feature-opener",
                output,
            )
            self.assertIn("changed.txt", output)
            self.assertIn("Mention #321 in a direct commit\nAuthor: Release Maintainer\n\nFixes #456", output)
            self.assertIn("Feature\nAuthor: Feature Author", output)
            self.assertIn(
                "Merge pull request #42 from someone/topic\nAuthor: Release Maintainer\n"
                "Pull request: https://github.com/wibus-wee/see/pull/42\nPR author: @merge-pr-opener",
                output,
            )
            self.assertIn(
                "Unavailable PR (#72)\nAuthor: Offline Author\nPull request: https://github.com/wibus-wee/see/pull/72\n\n",
                output,
            )
            self.assertEqual(output.count("Pull request:"), 3)
            self.assertEqual(output.count("PR author:"), 2)
            self.assertNotIn("PR author:", offline_output)
            self.assertIn("Author: Feature Author\nPull request: https://github.com/wibus-wee/see/pull/123", offline_output)
            self.assertIn("(No commits in this range.)", empty_range)


class ReleaseNotesTest(unittest.TestCase):
    def test_extracts_one_version_without_neighboring_sections(self):
        text = "# Changelog\n## Unreleased\n- Next\n## [1.2.0] - 2026-01-01\n### Fixed\n- One\n## 1.1.0\n- Old\n"
        self.assertEqual(notes(text, "v1.2.0"), "### Fixed\n- One")

    def test_rejects_missing_empty_and_duplicate_sections(self):
        for text in ("## 1.1.0\n- Old", "## 1.2.0\n### Fixed\n", "## 1.2.0\n- A\n## 1.2.0\n- B"):
            with self.subTest(text=text), self.assertRaises(ValueError):
                notes(text, "1.2.0")

    def test_release_body_uses_reviewed_notes_and_external_contributors_on_each_run(self):
        root = Path(__file__).resolve().parents[2]
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            gh = path / "gh"
            gh.write_text(FAKE_GH)
            gh.chmod(0o755)
            source = path / "notes.md"
            reviewed = (
                "### Fixed\n\n"
                "- Reviewed fix. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#42](https://github.com/owner/repo/pull/42)\n"
                "- Direct fix. — by Wibus Wu"
            )
            text = f"# Changelog\n\n## 1.2.0\n\n{reviewed}\n"
            source.write_text(notes(text, "v1.2.0") + "\n", encoding="utf-8")
            env = dict(os.environ, PATH=f"{tmp}{os.pathsep}{os.environ['PATH']}")
            cmd = [str(root / ".github/release-body.sh"), "v1.2.0", "owner/repo", str(source)]
            first = subprocess.check_output(cmd, text=True, env=env)
            self.assertEqual(first, subprocess.check_output(cmd, text=True, env=env))
            self.assertEqual(first.count("### Download"), 1)
            self.assertIn("[Apple silicon](https://github.com/owner/repo/releases/download/v1.2.0/See-arm64.dmg)", first)
            self.assertIn(f"{reviewed}\n\n---\n\n### External contributors", first)
            self.assertIn("Thanks to [@QuentinHsu](https://github.com/QuentinHsu) for contributing to this release.", first)
            self.assertNotIn("wibus-wee](https://github.com/wibus-wee)", first)


if __name__ == "__main__":
    unittest.main()
