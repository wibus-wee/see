#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

command -v go >/dev/null 2>&1 || { echo "missing required tool: go" >&2; exit 1; }

export SEE_RG="${SEE_RG:-$(command -v rg || true)}"
export SEE_GOPLS="${SEE_GOPLS:-$(command -v gopls || true)}"
test -n "$SEE_RG" && test -x "$SEE_RG" || { echo "fail-closed: missing required tool rg (SEE_RG)" >&2; exit 1; }
test -n "$SEE_GOPLS" && test -x "$SEE_GOPLS" || { echo "fail-closed: missing required tool gopls (SEE_GOPLS)" >&2; exit 1; }

if [[ "${OS:-}" == "Windows_NT" ]]; then
  export SEE_RG="$(cygpath -m "$SEE_RG")"
  export SEE_GOPLS="$(cygpath -m "$SEE_GOPLS")"
fi

if [[ "${OS:-}" != "Windows_NT" ]]; then
  unformatted="$(gofmt -l app.go internal scripts locales/catalog_test.go)"
  if [[ -n "$unformatted" ]]; then
    echo "fail-closed: unformatted Go files detected:" >&2
    printf '  %s\n' $unformatted >&2
    exit 1
  fi
fi

go tool mygo vet .
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go build -tags dev ./...
CGO_ENABLED=0 go build -tags e2e ./...
CGO_ENABLED=0 go test -tags dev -count=1 ./internal/app -run '^TestDev'
CGO_ENABLED=0 go test -count=1 ./internal/arch ./locales ./scripts/perfbench
CGO_ENABLED=0 go run ./scripts/perfbench -suite quick -json >/dev/null

if [[ "${SEE_SKIP_VERIFYAPP:-0}" != "1" ]]; then
  if [[ "${OS:-}" != "Windows_NT" ]]; then
    CGO_ENABLED=1 go run ./scripts/verifyapp -race -skip=see/internal/arch,see/locales,see/scripts/perfbench
  else
    CGO_ENABLED=0 go run ./scripts/verifyapp -skip=see/internal/arch,see/locales,see/scripts/perfbench
  fi
fi
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...

# Release-body and release-asset fixtures execute POSIX shell scripts directly.
if [[ "${OS:-}" != "Windows_NT" ]]; then
  python3 -m unittest discover -s scripts/changelog -p 'test_*.py'
  if [[ -d scripts/canary ]]; then
    python3 -m unittest discover -s scripts/canary -p 'test_*.py'
  fi
  if [[ -d scripts/release ]]; then
    python3 -m unittest discover -s scripts/release -p 'test_*.py'
  fi
fi
