#!/usr/bin/env bash
# Regenerate the Canary icon from the vector app icon. Needs rsvg-convert.
set -euo pipefail
cd "$(dirname "$0")/../.."

python3 - <<'PY'
from pathlib import Path

source = Path("internal/assets/resources/icon.svg").read_text(encoding="utf-8")
badge = '''
  <g transform="translate(724 60)">
    <rect x="7" y="7" width="232" height="68" rx="34" fill="#000000" opacity="0.24"/>
    <rect width="232" height="68" rx="34" fill="#F6C945"/>
    <rect x="1.5" y="1.5" width="229" height="65" rx="32.5" fill="none" stroke="#FFE79A" stroke-width="3" opacity="0.72"/>
    <text x="116" y="44" text-anchor="middle" font-family="sans-serif" font-weight="700" font-size="30" fill="#2F2500">Canary</text>
  </g>
'''
if not source.endswith("</svg>\n"):
    raise SystemExit("icon.svg does not end with </svg>")
Path("internal/assets/resources/icon-canary.svg").write_text(source[: -len("</svg>\n")] + badge + "</svg>\n", encoding="utf-8")
PY

rsvg-convert -w 1024 -h 1024 internal/assets/resources/icon-canary.svg -o resources/icon-canary.png
