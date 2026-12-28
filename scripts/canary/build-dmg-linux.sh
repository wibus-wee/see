#!/usr/bin/env bash
set -euo pipefail

app=""
out=""
volname=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --app)
      app="$2"
      shift 2
      ;;
    --out)
      out="$2"
      shift 2
      ;;
    --volname)
      volname="$2"
      shift 2
      ;;
    *)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [[ -z "$app" || -z "$out" || -z "$volname" ]]; then
  echo "usage: $0 --app <path-to-.app> --out <output.dmg> --volname <name>" >&2
  exit 2
fi

if [[ ! -d "$app" ]]; then
  echo "build-dmg-linux: app bundle not found: $app" >&2
  exit 1
fi

command -v genisoimage >/dev/null 2>&1 || {
  echo "build-dmg-linux: missing required tool genisoimage" >&2
  exit 1
}
command -v dmg >/dev/null 2>&1 || {
  echo "build-dmg-linux: missing required tool dmg (libdmg-hfsplus)" >&2
  exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

staging="$work/staging"
mkdir -p "$staging"
app_name="$(basename "$app")"
cp -a "$app" "$staging/$app_name"
ln -s /Applications "$staging/Applications"

icon="$app/Contents/Resources/icon.icns"
if [[ -f "$icon" ]]; then
  cp "$icon" "$staging/.VolumeIcon.icns"
fi

raw_img="$work/raw.img"
genisoimage -D -V "$volname" -no-pad -r -apple -o "$raw_img" "$staging"

mkdir -p "$(dirname "$out")"
# libdmg-hfsplus's dmg converter takes the ISO and DMG paths positionally.
dmg "$raw_img" "$out"

if [[ ! -s "$out" ]]; then
  echo "build-dmg-linux: generated DMG is missing or empty: $out" >&2
  exit 1
fi
