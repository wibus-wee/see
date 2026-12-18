#!/usr/bin/env bash
# Print the commit SHA a remote tag resolves to, peeling annotated tags.
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 <ref> [remote]" >&2
  exit 2
fi

ref="$1"
remote="${2:-origin}"

git ls-remote "$remote" "${ref}^{}" "$ref" | awk '
  { last = $1 }
  $2 ~ /\^\{\}$/ { peeled = $1 }
  END { print (peeled ? peeled : last) }
'
