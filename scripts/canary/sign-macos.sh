#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 || -z "$1" ]]; then
  echo "usage: $0 <app-bundle-path>" >&2
  exit 2
fi

target="$1"
if [[ ! -e "$target" ]]; then
  echo "sign-macos: target does not exist: $target" >&2
  exit 1
fi

command -v rcodesign >/dev/null 2>&1 || {
  echo "sign-macos: missing required tool rcodesign" >&2
  exit 1
}

# Ad-hoc sign recursively (nested dylibs/helpers before outer bundle).
exec rcodesign sign "$target"
