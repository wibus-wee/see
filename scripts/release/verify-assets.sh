#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 2 ]]; then
  echo "usage: $0 <artifacts-dir> <version> [--out-sums <path>]" >&2
  exit 2
fi

artifacts_dir="$1"
version="$2"
shift 2

out_sums="$artifacts_dir/SHA256SUMS"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out-sums)
      out_sums="$2"
      shift 2
      ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
done

python3 - "$artifacts_dir" "$version" "$out_sums" <<'PY'
import hashlib
import json
import os
import re
import sys
from pathlib import Path

artifacts_dir = Path(sys.argv[1]).resolve()
version = sys.argv[2]
out_sums = Path(sys.argv[3]).resolve()

if not artifacts_dir.is_dir():
    print(f"artifacts dir does not exist: {artifacts_dir}", file=sys.stderr)
    sys.exit(1)

all_files = []
for p in sorted(artifacts_dir.rglob("*")):
    if not p.is_file():
        continue
    if p.resolve() == out_sums or p.name == "SHA256SUMS":
        continue
    rel = p.relative_to(artifacts_dir).as_posix()
    all_files.append((rel, p))

if not all_files:
    print("no release artifacts found", file=sys.stderr)
    sys.exit(1)

seen_names = {}
for rel, p in all_files:
    if p.name in seen_names:
        print(f"duplicate release asset name {p.name}: {seen_names[p.name]} and {rel}", file=sys.stderr)
        sys.exit(1)
    if p.name.endswith(".deb") and "~" in p.name:
        print(f"Linux .deb filename must not contain Debian tilde (~): {rel}", file=sys.stderr)
        sys.exit(1)
    seen_names[p.name] = rel

def normalized_deb_version(ver: str) -> str:
    v = ver[1:] if ver.startswith("v") else ver
    if "-" in v:
        head, tail = v.split("-", 1)
        v = f"{head}~{tail.replace('-', '.')}"
    v = v.replace("+", "~")
    return v.replace("~", ".")

deb_versions = {version, normalized_deb_version(version)}

consumed = set()

def take_exact(desc, pred):
    matches = [(rel, p) for rel, p in all_files if pred(rel, p.name)]
    if len(matches) != 1:
        print(f"expected exactly 1 {desc} for version {version}, got {len(matches)}: {[m[0] for m in matches]}", file=sys.stderr)
        sys.exit(1)
    rel, p = matches[0]
    if rel in consumed:
        print(f"duplicate asset classification for {rel}", file=sys.stderr)
        sys.exit(1)
    consumed.add(rel)
    return rel, p

targets = [
    ("darwin", "amd64", lambda rel, name: name.endswith(".dmg") and "-amd64" in name and version in name),
    ("darwin", "arm64", lambda rel, name: name.endswith(".dmg") and "-arm64" in name and version in name),
    ("windows", "amd64", lambda rel, name: "-setup-" in name and name.endswith(".exe") and "-amd64" in name and version in name),
    ("windows", "arm64", lambda rel, name: "-setup-" in name and name.endswith(".exe") and "-arm64" in name and version in name),
    ("linux", "amd64", lambda rel, name: name.endswith("_amd64.deb") and "~" not in name and any(f"_{v}_amd64.deb" in name for v in deb_versions)),
    ("linux", "arm64", lambda rel, name: name.endswith("_arm64.deb") and "~" not in name and any(f"_{v}_arm64.deb" in name for v in deb_versions)),
]

for os_name, arch, inst_pred in targets:
    take_exact(f"{os_name}/{arch} installer", inst_pred)
    take_exact(
        f"{os_name}/{arch} archive",
        lambda rel, name, o=os_name, a=arch: name.endswith(f"-{o}-{a}.tar.gz") and version in name,
    )
    m_rel, m_path = take_exact(
        f"{os_name}/{arch} update manifest",
        lambda rel, name, o=os_name, a=arch: name == f"update-{o}-{a}.json",
    )
    try:
        manifest = json.loads(m_path.read_text(encoding="utf-8"))
    except Exception as exc:
        print(f"invalid JSON in {m_rel}: {exc}", file=sys.stderr)
        sys.exit(1)
    mver = manifest.get("version", "")
    if mver != version:
        print(f"manifest {m_rel} version {mver!r} != {version!r}", file=sys.stderr)
        sys.exit(1)

delta_re = re.compile(r"^.*-(darwin|windows|linux)-(amd64|arm64)\.delta$")
for rel, p in all_files:
    if rel in consumed:
        continue
    if delta_re.match(p.name) and version in p.name:
        consumed.add(rel)
        continue
    print(f"unexpected unknown release artifact: {rel}", file=sys.stderr)
    sys.exit(1)

entries = []
for rel, p in sorted(all_files, key=lambda item: item[1].name):
    digest = hashlib.sha256(p.read_bytes()).hexdigest()
    entries.append((digest, p.name, rel))

out_sums.parent.mkdir(parents=True, exist_ok=True)
out_sums.write_text("\n".join(f"{digest}  {name}" for digest, name, _ in entries) + "\n", encoding="utf-8")

for digest, name, rel in entries:
    actual = hashlib.sha256((artifacts_dir / rel).read_bytes()).hexdigest()
    if actual != digest:
        print(f"checksum mismatch verifying {name}", file=sys.stderr)
        sys.exit(1)

print(f"Verified exact asset matrix ({len(all_files)} files) and wrote {out_sums.name}")
PY
