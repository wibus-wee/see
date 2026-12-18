# SPEC-010..018 Verification & Conformance Report

- **Verification Host**: macOS `darwin/arm64`, Go `1.27.4`, `CGO_ENABLED=0`
- **Method**: Per [`00-verification-framework.md`](../00-verification-framework.md) (`SPEC-000`), all 89 normative requirements across `SPEC-010` through `SPEC-018` are tracked in per-spec ledgers backed by direct repository code, unit/race/adversarial tests, and cross-compilation builds.
- **Stack Structure**: 10-layer stacked branch chain rooted on `main`:
  `main` ← `specs/round2-docs` ← `specs/016-config-state-modular` ← `specs/010-largedoc-encoding` ← `specs/013-search-and-replace` ← `specs/011-static-nav-grammars` ← `specs/012-formatters-tasks` ← `specs/014-cli-ipc-modal` ← `specs/015-diff-blame-previews` ← `specs/017-arch-guards-perf` ← `specs/018-release-updater-report`.

## 1. Per-Spec Ledger

| Spec | Title | Matrix | Reqs | Implemented | Partial | Missing |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| SPEC-010 | Large Documents & Encoding | [spec-010](spec-010-conformance.md) | 11 | 10 | 1 | 0 |
| SPEC-011 | Static Navigation & Runtime Grammars | [spec-011](spec-011-conformance.md) | 9 | 9 | 0 | 0 |
| SPEC-012 | External Formatters & Task Execution | [spec-012](spec-012-conformance.md) | 10 | 10 | 0 | 0 |
| SPEC-013 | Workspace Search & Replace | [spec-013](spec-013-conformance.md) | 10 | 10 | 0 | 0 |
| SPEC-014 | CLI Handoff, IPC & Modal Engine | [spec-014](spec-014-conformance.md) | 10 | 10 | 0 | 0 |
| SPEC-015 | Interactive Diff, Blame & Previews | [spec-015](spec-015-conformance.md) | 11 | 11 | 0 | 0 |
| SPEC-016 | Modular Subsystems, Themes & Extensions | [spec-016](spec-016-conformance.md) | 9 | 9 | 0 | 0 |
| SPEC-017 | Architecture Guards & Perf Budgets | [spec-017](spec-017-conformance.md) | 9 | 8 | 1 | 0 |
| SPEC-018 | Release Distribution & Update Lifecycle | [spec-018](spec-018-conformance.md) | 10 | 9 | 1 | 0 |
| **Total** | | | **89** | **86** | **3** | **0** |

## 2. Executed Verification Evidence

1. **Mandatory Gate (`task-2056`, exit 0, `2m15s`)**:
   - `go tool mygo vet .` — PASS
   - `CGO_ENABLED=0 go build ./...` — PASS
   - `CGO_ENABLED=0 go run ./scripts/verifyapp` — PASS across all tested `internal/*`, `locales`, `scripts/perfbench`, and `scripts/verifyapp` packages, plus `see/internal/app`: **`14 shards, 990 passed, 18 skipped`**
   - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...` — PASS
   - `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` — PASS
2. **Concurrent Race Suite (`task-2052`, exit 0)**:
   - `CGO_ENABLED=0 go test -race -count=1 ./internal/ipc ./internal/proc ./internal/tasks ./internal/formatter ./internal/preview ./internal/uiguard ./internal/atomicfile ./internal/updater ./internal/langserver ./internal/lsp ./internal/logs ./internal/avatar` — ALL 12 packages PASS.
3. **Architecture, Localization & Formatting Guards (`task-2052` + `task-2056`)**:
   - `gofmt -l app.go internal scripts locales/catalog_test.go` — empty (all formatted)
   - `see/internal/arch` (package DAG across all 50 `internal/*` packages, raw config/state write guard, `<=1200`-line budget, CI sync guard) — PASS
   - `see/locales` (strict duplicate-free JSON & ARB metadata check, 1475-key parity, ICU placeholder & plural matrix, zero BiDi control characters, `catalog_gen.go` codegen freshness) — PASS
4. **Release Verification Scripts (`task-2052`, exit 0)**:
   - `python3 -m unittest discover -s scripts/release -p 'test_*.py' -v` — `Ran 5 tests in 0.253s — OK`.
   - Note: pre-existing `scripts/changelog/test_changelog.py::test_release_body_uses_reviewed_notes_and_external_contributors_on_each_run` (`test_changelog.py` line 131) errored in the Lody agent sandbox because `.github/release-body.sh` resolves `gh` via `/Users/wibus/.lody/gh-session-bin/.../gh` rather than the test's `FAKE_GH` mock script on `PATH`; the other 8 tests in `scripts/changelog` passed, and GitHub Actions runs without the Lody credential proxy.
5. **Deterministic Perf Benchmark (`scripts/perfbench -suite quick -json`, exit 0)**:
   - `fixture_gen`: `11.257ms` (budget `10000ms`)
   - `largedoc_viewport_p95` (`26878` lines): `0.067ms` (budget `25ms`)
   - `syntaxhl_window_p95`: `0.020ms` (budget `15ms`)
   - `diffview_compute_p95`: `0.356ms` (budget `100ms`)
   - `search_match_p95`: `0.737ms` (budget `50ms`)
   - `preview_markdown_p95`: `0.011ms` (budget `25ms`)

## 3. Unverifiable On Current Host & Reproduction Plan

Per `SPEC-000`, checks requiring hardware, OS kernels, display servers, or protected CI secrets absent on a single `darwin/arm64` host are recorded explicitly rather than overclaimed:

| Scope | Reason Unverifiable Locally | Reproduction / CI Plan |
| --- | --- | --- |
| Live Windows runtime (`atomicfile` `ERROR_SHARING_VIOLATION` retry, Job Objects, named loopback IPC, NSIS spaces/locked-file install & uninstall) | `darwin/arm64` host (only `GOOS=windows` compilation verified) | Run `.github/workflows/test.yml` (`windows-latest`) & NSIS smoke test on Windows runner |
| Live Linux low-glibc `.deb` install/uninstall & Wayland/X11 GTK4 compositor runtime | `darwin/arm64` host (only `GOOS=linux` compilation & fixture `check-abi.sh` verified) | Run `.github/workflows/test.yml` (`ubuntu-latest`) & `release.yml` (`ubuntu-22.04` + container test) |
| Protected `release` environment secrets, Apple Developer ID notarization, `actions/attest-build-provenance@v2`, live `v*` tag push | Offline workspace lacks signing keys & tag trigger | Push `v<version>` tag in GitHub with `release` environment approval & `MYGO_UPDATER_PRIVATE_KEY` |
| Live GUI GPU compositor memory `footprint`, `SEE_COLOR_PREVIEW_SHOTS`, non-Latin IME HID events, and macOS Quarantine relaunch UX | Headless Go test harness runs without interactive display window session | Launch release build manually with `SEE_FRAME_DIAG=1` and run `.dmg` relocation & IME QA checklist |
