#!/usr/bin/env bash
# Regenerate the Canary icon from the vector app icon. Needs rsvg-convert.
set -euo pipefail
cd "$(dirname "$0")/../.."

python3 - <<'PY'
from pathlib import Path

source = Path("internal/assets/resources/icon.svg").read_text(encoding="utf-8")
replacements = {
    '#3B7BFF" stop-opacity="0.55': '#FFD54A" stop-opacity="0.62',
    '#3B7BFF" stop-opacity="0.18': '#FFD54A" stop-opacity="0.24',
    "#5B9BFF": "#FFD54A",
    "#CFE0FF": "#FFF3C4",
}
for old, new in replacements.items():
    if old not in source:
        raise SystemExit(f"icon.svg no longer contains {old}")
    source = source.replace(old, new)

Path("internal/assets/resources/icon-canary.svg").write_text(source, encoding="utf-8")
PY

rsvg-convert -w 1024 -h 1024 internal/assets/resources/icon-canary.svg -o resources/icon-canary.png
