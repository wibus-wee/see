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

badge = '''    <path d="M650 104 H924 V290 C826 260 738 196 650 104 Z" fill="#FFD54A"/>
    <path d="M650 104 C738 196 826 260 924 290 L924 268 C812 230 738 170 680 105 Z" fill="#3D3E45" opacity="0.96"/>
    <path d="M680 105 C738 170 812 230 924 268" fill="none" stroke="#000000" stroke-width="8" opacity="0.2"/>
    <path d="M650 104 C738 196 826 260 924 290" fill="none" stroke="#FFF0B8" stroke-width="4" opacity="0.42"/>
'''
insert_at = source.index("    <!-- Liquid glass rim of the tile -->")
Path("internal/assets/resources/icon-canary.svg").write_text(source[:insert_at] + badge + source[insert_at:], encoding="utf-8")
PY

rsvg-convert -w 1024 -h 1024 internal/assets/resources/icon-canary.svg -o resources/icon-canary.png
