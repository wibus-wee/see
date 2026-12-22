#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

base_ref="HEAD~1"
list_only=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --base)
      base_ref="$2"
      shift 2
      ;;
    --list-only)
      list_only=1
      shift
      ;;
    *)
      echo "usage: $0 [--base <ref>] [--list-only]" >&2
      exit 2
      ;;
  esac
done

changed=""
if git rev-parse --verify "$base_ref" >/dev/null 2>&1; then
  changed="$(git diff --name-only "$base_ref"...HEAD; git diff --name-only; git diff --name-only --cached; git ls-files --others --exclude-standard)"
else
  changed="$(git diff --name-only; git diff --name-only --cached; git ls-files --others --exclude-standard)"
fi

changed_unique="$(printf '%s\n' "$changed" | sed '/^$/d' | sort -u)"
if [[ -z "$changed_unique" ]]; then
  echo "# No changed files detected; 0 tests needed."
  exit 0
fi

# Classify docs-only vs code/config changes.
code_changes="$({
  printf '%s\n' "$changed_unique" | grep -Fx 'CHANGELOG.md' || true
  printf '%s\n' "$changed_unique" | grep -Ev '^(docs/|website/|\.github/ISSUE_TEMPLATE/|LICENSE$|SECURITY\.md$|README.*\.md$|.*\.md$)' || true
} | sed '/^$/d' | sort -u)"
if [[ -z "$code_changes" ]]; then
  echo "# Docs-only change detected; 0 Go test targets selected."
  exit 0
fi

targets="$(python3 - "$code_changes" <<'PY'
import subprocess, sys

files = [line.strip() for line in sys.argv[1].splitlines() if line.strip()]
full_triggers = ("go.mod", "go.sum", "scripts/verifyapp/", ".github/workflows/")
if any(f == t or f.startswith(t) for f in files for t in full_triggers):
    print("./...")
    sys.exit(0)

out = subprocess.check_output(
    ["go", "list", "-f", '{{.ImportPath}} {{join .Imports " "}}', "./..."],
    text=True,
)
mod = "see"
all_pkgs = set()
rev = {}
for line in out.splitlines():
    parts = line.strip().split()
    if not parts:
        continue
    pkg, imps = parts[0], parts[1:]
    all_pkgs.add(pkg)
    for imp in imps:
        if imp.startswith(mod):
            rev.setdefault(imp, set()).add(pkg)

seeds = set()
has_go = False
for f in files:
    if f.endswith(".go"):
        has_go = True
    if f == "app.go":
        seeds.add(mod)
    elif f == "CHANGELOG.md":
        for pkg in (mod, f"{mod}/internal/app", f"{mod}/internal/updater"):
            if pkg in all_pkgs:
                seeds.add(pkg)
    elif f.startswith("locales/"):
        seeds.add(f"{mod}/locales")
    elif f.startswith("internal/") or f.startswith("scripts/"):
        d = f.rsplit("/", 1)[0]
        pkg = f"{mod}/{d}"
        if pkg in all_pkgs:
            seeds.add(pkg)

if has_go and f"{mod}/internal/arch" in all_pkgs:
    seeds.add(f"{mod}/internal/arch")

closure = set()
stack = list(seeds)
while stack:
    cur = stack.pop()
    if cur in closure:
        continue
    closure.add(cur)
    for dep in rev.get(cur, ()):
        if dep not in closure:
            stack.append(dep)

if not closure:
    sys.exit(0)

for pkg in sorted(closure):
    print("./" + pkg[len(mod)+1:] if pkg != mod else ".")
PY
)"

if [[ -z "$targets" ]]; then
  echo "# No Go test packages affected; 0 tests selected."
  exit 0
fi

if [[ "$list_only" -eq 1 ]]; then
  printf '%s\n' "$targets"
  exit 0
fi

echo "Running reverse-closure tests:"
printf '  %s\n' $targets
CGO_ENABLED=0 go test -count=1 $targets
