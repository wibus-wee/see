#!/usr/bin/env python3
"""Prepare and describe rolling canary builds."""

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[2]
DEFAULT_REPO = "wibus-wee/see"
CANARY_TAG = "canary"


def repo():
    return os.environ.get("GITHUB_REPOSITORY", DEFAULT_REPO)


def git(*args):
    return subprocess.run(["git", *args], cwd=ROOT, check=True, text=True, stdout=subprocess.PIPE).stdout.strip()


def version():
    number = os.environ.get("CANARY_BUILD_NUMBER", "")
    if not number.isdecimal():
        raise ValueError("CANARY_BUILD_NUMBER must be the decimal GitHub Actions run number")
    data = json.loads((ROOT / "mygo.json").read_text(encoding="utf-8"))
    base = re.sub(r"-canary\.\d+$", "", data["version"])
    return f"{base}-canary.{number}"


def commit():
    return git("rev-parse", "HEAD"), git("log", "-1", "--format=%s")


def notes_text(ver, sha, subject):
    short = sha[:12]
    return (
        f"## {ver}\n\n"
        f"- Canary build of [`{short}`](https://github.com/{repo()}/commit/{sha}): {subject}\n"
    )


def prepare():
    ver = version()
    sha, subject = commit()
    path = ROOT / "mygo.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    data["name"] = "See Canary"
    data["identifier"] = "io.github.wibus-wee.see.canary"
    data["icon"] = "resources/icon-canary.png"
    data["version"] = ver
    updates = data.setdefault("updates", {})
    updates.pop("github", None)
    updates.pop("tagPrefix", None)
    updates["url"] = f"https://github.com/{repo()}/releases/download/{CANARY_TAG}"
    updates["changelog"] = "CANARY.md"
    updates["deltas"] = 1
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    (ROOT / "CANARY.md").write_text(notes_text(ver, sha, subject), encoding="utf-8")
    print(ver)


def asset_link(files, pattern, label):
    match = next((name for name in files if re.search(pattern, name)), None)
    if match is None:
        return ""
    return f"[{label}](https://github.com/{repo()}/releases/download/{CANARY_TAG}/{quote(match)})"


def row(heading, links):
    links = [link for link in links if link]
    if not links:
        return []
    return [f"**{heading}** — {' · '.join(links)}", ""]


def body(artifacts):
    files = sorted(path.name for path in Path(artifacts).rglob("*") if path.is_file())
    if not files:
        raise ValueError(f"no release assets in {artifacts}")
    ver = version()
    sha, subject = commit()
    short = sha[:12]

    lines = ["### Download", ""]
    lines += row("macOS", [
        asset_link(files, r"-arm64\.dmg$", "Apple silicon"),
        asset_link(files, r"-amd64\.dmg$", "Intel"),
    ])
    lines += row("Windows", [
        asset_link(files, r"setup-.*-amd64\.exe$", "x64 installer"),
        asset_link(files, r"setup-.*-arm64\.exe$", "arm64 installer"),
    ])
    lines += row("Linux", [
        asset_link(files, r"_amd64\.deb$", "x64 .deb"),
        asset_link(files, r"_arm64\.deb$", "arm64 .deb"),
    ])
    portable = [
        asset_link(files, r"darwin-arm64\.tar\.gz$", "macOS arm64"),
        asset_link(files, r"darwin-amd64\.tar\.gz$", "macOS x64"),
        asset_link(files, r"linux-arm64\.tar\.gz$", "Linux arm64"),
        asset_link(files, r"linux-amd64\.tar\.gz$", "Linux x64"),
        asset_link(files, r"windows-arm64\.tar\.gz$", "Windows arm64"),
        asset_link(files, r"windows-amd64\.tar\.gz$", "Windows x64"),
    ]
    portable = [link for link in portable if link]
    if portable:
        lines += [f"<sub>Portable archives: {' · '.join(portable)}</sub>", ""]
    lines += [
        "<sub>This rolling prerelease is replaced on every main commit. Installed Canary builds update themselves; the delta files in the asset list are for that, not for installing.</sub>",
        "",
        "---",
        "",
        f"## {ver}",
        "",
        f"- Built from [`{short}`](https://github.com/{repo()}/commit/{sha}): {subject}",
        "- Installs alongside stable See as `See Canary`; it is an unstable development build, so use stable for normal use.",
        "",
    ]
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("prepare", help="rewrite mygo.json and CANARY.md for this build")
    body_parser = commands.add_parser("body", help="write the rolling release body")
    body_parser.add_argument("artifacts", help="directory containing the release assets")
    args = parser.parse_args()
    try:
        if args.command == "prepare":
            prepare()
        else:
            print(body(args.artifacts), end="")
    except (ValueError, OSError, subprocess.CalledProcessError, json.JSONDecodeError) as exc:
        print(f"canary: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
