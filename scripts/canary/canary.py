#!/usr/bin/env python3
"""Prepare and describe rolling canary builds."""

import argparse
import base64
import binascii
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
CANARY_PRIVATE_KEY_ENV = "MYGO_CANARY_UPDATER_PRIVATE_KEY"
CANARY_PUBLIC_KEY_ENV = "MYGO_CANARY_UPDATER_PUBLIC_KEY"
MYGO_UPDATER_PRIVATE_KEY_ENV = "MYGO_UPDATER_PRIVATE_KEY"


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


def decode_base64_key(value, expected_len, label):
    cleaned = value.strip()
    try:
        raw = base64.b64decode(cleaned, validate=True)
    except (binascii.Error, ValueError) as exc:
        raise ValueError(f"{label} must be valid base64") from exc
    if len(raw) != expected_len:
        raise ValueError(f"{label} must decode to {expected_len} bytes, got {len(raw)}")
    return raw


def resolve_canary_public_key(explicit_public_key=None):
    pub_value = (explicit_public_key if explicit_public_key is not None else os.environ.get(CANARY_PUBLIC_KEY_ENV, "")).strip()
    priv_value = os.environ.get(CANARY_PRIVATE_KEY_ENV, "").strip()

    derived_pub = ""
    if priv_value:
        priv_raw = decode_base64_key(priv_value, 64, CANARY_PRIVATE_KEY_ENV)
        derived_pub = base64.b64encode(priv_raw[32:]).decode("ascii")

    if pub_value:
        pub_raw = decode_base64_key(pub_value, 32, CANARY_PUBLIC_KEY_ENV)
        canonical_pub = base64.b64encode(pub_raw).decode("ascii")
        if derived_pub and canonical_pub != derived_pub:
            raise ValueError(f"{CANARY_PUBLIC_KEY_ENV} does not match {CANARY_PRIVATE_KEY_ENV}")
        return canonical_pub

    if derived_pub:
        return derived_pub

    raise ValueError(
        f"missing canary updater key: set {CANARY_PUBLIC_KEY_ENV} or {CANARY_PRIVATE_KEY_ENV} (or pass --public-key)"
    )


def commit():
    return git("rev-parse", "HEAD"), git("log", "-1", "--format=%s")


def notes_text(ver, sha, subject):
    short = sha[:12]
    return (
        f"## {ver}\n\n"
        f"- Canary build of [`{short}`](https://github.com/{repo()}/commit/{sha}): {subject}\n"
    )


def prepare(public_key=None):
    ver = version()
    sha, subject = commit()
    canary_public_key = resolve_canary_public_key(public_key)
    path = ROOT / "mygo.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    stable_public_key = str(data.get("updates", {}).get("publicKey", "")).strip()
    if stable_public_key and canary_public_key == stable_public_key:
        raise ValueError("canary updater publicKey must differ from the stable publicKey in mygo.json")
    data["name"] = "See Canary"
    data["identifier"] = "io.github.wibus-wee.see.canary"
    data["icon"] = "resources/icon-canary.png"
    data["version"] = ver
    updates = data.setdefault("updates", {})
    updates.pop("github", None)
    updates.pop("tagPrefix", None)
    updates["publicKey"] = canary_public_key
    updates["url"] = f"https://github.com/{repo()}/releases/download/{CANARY_TAG}"
    updates["changelog"] = "CANARY.md"
    updates["deltas"] = 1
    sign_command = os.environ.get("MACOS_SIGN_COMMAND", "").strip()
    if sign_command:
        data.setdefault("macos", {})["signCommand"] = sign_command
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    (ROOT / "CANARY.md").write_text(notes_text(ver, sha, subject), encoding="utf-8")
    print(ver)


def build(platform):
    private_key = os.environ.get(CANARY_PRIVATE_KEY_ENV, "").strip()
    if not private_key:
        raise ValueError(f"missing {CANARY_PRIVATE_KEY_ENV} secret in canary environment")
    decode_base64_key(private_key, 64, CANARY_PRIVATE_KEY_ENV)
    env = os.environ.copy()
    env[MYGO_UPDATER_PRIVATE_KEY_ENV] = private_key
    subprocess.run(["go", "tool", "mygo", "build", "-platform", platform], cwd=ROOT, env=env, check=True)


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
        "- **Key rotation notice:** Canary builds now use a dedicated canary updater signing key isolated from stable releases. Existing Canary installations that trust the old production public key require a one-time manual reinstall from the downloads above to resume automatic updates.",
        "",
    ]
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("version", help="print the canary version for this build")
    prepare_parser = commands.add_parser("prepare", help="rewrite mygo.json and CANARY.md for this build")
    prepare_parser.add_argument("--public-key", help="base64-encoded Ed25519 canary updater public key")
    build_parser = commands.add_parser("build", help="build canary packages signed with the canary updater key")
    build_parser.add_argument("--platform", required=True, help="comma-separated GOOS/GOARCH platform list")
    body_parser = commands.add_parser("body", help="write the rolling release body")
    body_parser.add_argument("artifacts", help="directory containing the release assets")
    args = parser.parse_args()
    try:
        if args.command == "version":
            print(version())
        elif args.command == "prepare":
            prepare(public_key=args.public_key)
        elif args.command == "build":
            build(args.platform)
        else:
            print(body(args.artifacts), end="")
    except (ValueError, OSError, subprocess.CalledProcessError, json.JSONDecodeError) as exc:
        print(f"canary: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
