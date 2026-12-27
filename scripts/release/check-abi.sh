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
adhoc=0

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
    --adhoc)
      adhoc=1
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
    if [[ -f "$target/Contents/Info.plist" ]]; then
      if [[ -x /usr/libexec/PlistBuddy ]]; then
        executable="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$target/Contents/Info.plist" 2>/dev/null || true)"
      else
        executable="$(python3 - "$target/Contents/Info.plist" <<'PY' 2>/dev/null || true
import plistlib
import sys

with open(sys.argv[1], "rb") as f:
    data = plistlib.load(f)
val = data.get("CFBundleExecutable", "")
if isinstance(val, str):
    print(val)
PY
)"
      fi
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
  elif command -v otool >/dev/null 2>&1; then
    otool_path="$work/otool.txt"
    otool -l "$target" > "$otool_path"
  else
    otool_path="$work/otool.txt"
    python3 - "$target" > "$otool_path" <<'PY'
import struct
import sys

LC_VERSION_MIN_MACOSX = 0x24
LC_CODE_SIGNATURE = 0x1D
LC_BUILD_VERSION = 0x32
PLATFORM_MACOS = 1

def fmt_ver(val):
    major = (val >> 16) & 0xFFFF
    minor = (val >> 8) & 0xFF
    patch = val & 0xFF
    if patch:
        return f"{major}.{minor}.{patch}"
    return f"{major}.{minor}"

def parse_macho(data, offset, size):
    if size < 28:
        raise ValueError("truncated Mach-O header")
    magic = data[offset:offset + 4]
    if magic == b"\xcf\xfa\xed\xfe":
        endian, header_size = "<", 32
    elif magic == b"\xfe\xed\xfa\xcf":
        endian, header_size = ">", 32
    elif magic == b"\xce\xfa\xed\xfe":
        endian, header_size = "<", 28
    elif magic == b"\xfe\xed\xfa\xce":
        endian, header_size = ">", 28
    else:
        raise ValueError(f"unsupported Mach-O magic: {magic!r}")
    if size < header_size:
        raise ValueError("truncated Mach-O header")
    ncmds = struct.unpack_from(endian + "I", data, offset + 16)[0]
    sizeofcmds = struct.unpack_from(endian + "I", data, offset + 20)[0]
    pos = offset + header_size
    end = min(offset + size, pos + sizeofcmds)
    for _ in range(ncmds):
        if pos + 8 > end:
            raise ValueError("truncated Mach-O load command")
        cmd, cmdsize = struct.unpack_from(endian + "II", data, pos)
        if cmdsize < 8 or pos + cmdsize > end:
            raise ValueError("invalid Mach-O load command size")
        if cmd == LC_BUILD_VERSION and cmdsize >= 24:
            platform, minos, sdk = struct.unpack_from(endian + "III", data, pos + 8)
            print(f"      cmd LC_BUILD_VERSION")
            print(f" platform {platform}")
            print(f"    minos {fmt_ver(minos)}")
            print(f"      sdk {fmt_ver(sdk)}")
        elif cmd == LC_VERSION_MIN_MACOSX and cmdsize >= 16:
            version, sdk = struct.unpack_from(endian + "II", data, pos + 8)
            print(f"      cmd LC_VERSION_MIN_MACOSX")
            print(f" platform {PLATFORM_MACOS}")
            print(f"    minos {fmt_ver(version)}")
            print(f"      sdk {fmt_ver(sdk)}")
        elif cmd == LC_CODE_SIGNATURE:
            print(f"      cmd LC_CODE_SIGNATURE")
        pos += cmdsize

with open(sys.argv[1], "rb") as f:
    blob = f.read()

if len(blob) < 8:
    raise SystemExit("Mach-O file too short")

fat_magic = blob[:4]
if fat_magic in (b"\xca\xfe\xba\xbe", b"\xca\xfe\xba\xbf"):
    nfat = struct.unpack_from(">I", blob, 4)[0]
    is_64 = fat_magic == b"\xca\xfe\xba\xbf"
    entry_size = 32 if is_64 else 20
    if 8 + nfat * entry_size > len(blob):
        raise SystemExit("truncated fat Mach-O header")
    for i in range(nfat):
        base = 8 + i * entry_size
        if is_64:
            _, _, off, sz = struct.unpack_from(">IIQQ", blob, base)
        else:
            _, _, off, sz = struct.unpack_from(">IIII", blob, base)
        if off + sz > len(blob):
            raise SystemExit("truncated fat Mach-O slice")
        parse_macho(blob, off, sz)
else:
    parse_macho(blob, 0, len(blob))
PY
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
    if command -v codesign >/dev/null 2>&1; then
      codesign --verify --deep --strict "$bundle"
    elif [[ "$adhoc" -eq 1 ]]; then
      if [[ -d "$bundle" && ! -s "$bundle/Contents/_CodeSignature/CodeResources" ]]; then
        echo "missing or empty Contents/_CodeSignature/CodeResources in bundle: $bundle" >&2
        exit 1
      fi
      if ! grep -q "LC_CODE_SIGNATURE" "$otool_path"; then
        echo "missing LC_CODE_SIGNATURE load command in executable: $target" >&2
        exit 1
      fi
      command -v rcodesign >/dev/null 2>&1 || { echo "missing codesign and rcodesign" >&2; exit 1; }
      rcodesign print-signature-info "$bundle" >/dev/null
    elif command -v rcodesign >/dev/null 2>&1; then
      rcodesign verify "$bundle"
    else
      echo "missing codesign" >&2
      exit 1
    fi
  fi
fi
