#!/usr/bin/env bash
set -euo pipefail

mode=""
target=""
max_glibc="2.31"
max_minos="13.0"
symbols_file=""
otool_file=""
bundle_libs_file=""
skip_codesign=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --linux)
      mode="linux"
      target="$2"
      shift 2
      ;;
    --macos)
      mode="macos"
      target="$2"
      shift 2
      ;;
    --max-glibc)
      max_glibc="$2"
      shift 2
      ;;
    --max-minos)
      max_minos="$2"
      shift 2
      ;;
    --symbols-file)
      symbols_file="$2"
      shift 2
      ;;
    --bundle-libs-file)
      bundle_libs_file="$2"
      shift 2
      ;;
    --otool-file)
      otool_file="$2"
      shift 2
      ;;
    --skip-codesign)
      skip_codesign=1
      shift
      ;;
    *)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [[ -z "$mode" || -z "$target" ]]; then
  echo "usage: $0 (--linux <bin> | --macos <bin-or-app>) [options]" >&2
  exit 2
fi

if [[ "$mode" == "linux" ]]; then
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
  if [[ -n "$symbols_file" ]]; then
    syms_path="$symbols_file"
  else
    command -v readelf >/dev/null 2>&1 || { echo "missing readelf" >&2; exit 1; }
    syms_path="$work/syms.txt"
    readelf -Ws --dyn-syms "$target" > "$syms_path"
    readelf -d "$target" >> "$syms_path"
  fi
  if [[ -n "$bundle_libs_file" ]]; then
    bundled_path="$bundle_libs_file"
  else
    bundled_path="$work/bundled.txt"
    find "$(dirname "$target")" -maxdepth 2 -type f -name '*.so*' > "$bundled_path" 2>/dev/null || true
  fi

  python3 - "$max_glibc" "$syms_path" "$bundled_path" <<'PY'
import re
import sys

def parse_ver(v):
    parts = [int(x) for x in v.split(".")]
    while len(parts) < 3:
        parts.append(0)
    return tuple(parts[:3])

max_v = parse_ver(sys.argv[1])
with open(sys.argv[2], encoding="utf-8", errors="replace") as f:
    syms = f.read()
with open(sys.argv[3], encoding="utf-8", errors="replace") as f:
    bundled = f.read()

bad_syms = []
for m in re.finditer(r"GLIBC_([0-9]+(?:\.[0-9]+)+)", syms):
    ver_str = m.group(1)
    if parse_ver(ver_str) > max_v:
        bad_syms.append(f"GLIBC_{ver_str}")

if bad_syms:
    uniq = sorted(set(bad_syms))
    print(f"Linux ABI baseline exceeded (max GLIBC_{sys.argv[1]}): {uniq}", file=sys.stderr)
    sys.exit(1)

forbidden_libs = ("libX11.so", "libwayland-client.so", "libGL.so", "libc.so")
bad_libs = []
for line in bundled.splitlines():
    name = line.strip()
    for forb in forbidden_libs:
        if forb in name:
            bad_libs.append(name)

if bad_libs:
    print(f"Conflicting host system/display libraries bundled: {bad_libs}", file=sys.stderr)
    sys.exit(1)

print(f"Linux ABI check passed (max GLIBC_{sys.argv[1]})")
PY
elif [[ "$mode" == "macos" ]]; then
  bundle="$target"
  if [[ -d "$target" ]]; then
    executable=""
    if [[ -f "$target/Contents/Info.plist" && -x /usr/libexec/PlistBuddy ]]; then
      executable="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$target/Contents/Info.plist" 2>/dev/null || true)"
    fi
    if [[ -z "$executable" ]]; then
      for candidate in "$target/Contents/MacOS"/*; do
        if [[ -f "$candidate" && -x "$candidate" ]]; then
          executable="$(basename "$candidate")"
          break
        fi
      done
    fi
    [[ -n "$executable" && -f "$target/Contents/MacOS/$executable" ]] || { echo "missing app executable in bundle: $target" >&2; exit 1; }
    target="$target/Contents/MacOS/$executable"
  fi
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
  if [[ -n "$otool_file" ]]; then
    otool_path="$otool_file"
  else
    command -v otool >/dev/null 2>&1 || { echo "missing otool" >&2; exit 1; }
    otool_path="$work/otool.txt"
    otool -l "$target" > "$otool_path"
  fi

  python3 - "$max_minos" "$otool_path" <<'PY'
import re
import sys

def parse_ver(v):
    parts = [int(x) for x in v.split(".")]
    while len(parts) < 3:
        parts.append(0)
    return tuple(parts[:3])

max_v = parse_ver(sys.argv[1])
with open(sys.argv[2], encoding="utf-8", errors="replace") as f:
    txt = f.read()
found = re.findall(r"minos\s+([0-9]+(?:\.[0-9]+)+)", txt)
if not found:
    print("Could not find minos load command in otool output", file=sys.stderr)
    sys.exit(1)
for ver in found:
    if parse_ver(ver) > max_v:
        print(f"macOS minos {ver} exceeds declared baseline {sys.argv[1]}", file=sys.stderr)
        sys.exit(1)
print(f"macOS minos check passed ({found}, max {sys.argv[1]})")
PY

  if [[ "$skip_codesign" -eq 0 ]]; then
    command -v codesign >/dev/null 2>&1 || { echo "missing codesign" >&2; exit 1; }
    codesign --verify --deep --strict "$bundle"
  fi
fi
