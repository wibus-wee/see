# AGENTS.md — See Repository Guide

See is a single-user native Go desktop code reader and editor built on `github.com/egoist/mygo`. Follow the contracts below; many are machine-enforced in `internal/arch` and `scripts/verify.sh`.

## 1. Architecture & Boundaries

- **Layout**: Repository root holds only `app.go` (`TestRootHoldsOnlyTheEntryPoint` in `internal/arch/arch_test.go`); all application packages live under `internal/`.
- **Layer DAG**: Every package under `internal/` must declare its allowed downward imports in `allowedInternalDeps` (`internal/arch/guards_test.go`, `TestPackageLayerDAG`). `internal/app` sits strictly at the top (`TestNobodyImportsApp`); only `internal/app` and `internal/platform` may import `github.com/egoist/mygo` (`TestOnlyAppImportsTheWindowAPI`). Prune stale DAG edges when removing imports.
- **Child processes**: Launch all subprocesses through `internal/proc`—never call `os/exec.Command` or `os/exec.CommandContext` directly (`TestChildCommandsUseProc`).
- **Goroutines**: Launch background goroutines via `internal/safego` (`safego.Go` / `a.safeGo`) or an inline deferred `recover()`—never raw unrecovered `go` statements (`TestNoUnrecoveredGoroutines`).
- **UI-thread hygiene**: Keep disk/process I/O and blocking waits off the UI thread (`internal/uiguard`); never hold internal mutexes across callbacks, `Window.Update`, I/O, or reentrant calls.
- **Config vs. state**: Keep user settings (`config.json`, `internal/config/config.go`) separate from machine/session state (`state.json`, `internal/config/state.go`). Never write config or state files via raw `os.WriteFile`/`Create`/`OpenFile`; use `internal/config` atomic locked saves (`TestNoRawConfigOrStateWritesAndPrefixNormalization`).
- **File size budget**: Non-generated `.go` files are capped at 1,200 lines (`TestGoFileSizeBudget` in `internal/arch/guards_test.go`). Split modules instead of growing files, and tighten `legacyFileLineCaps` when shrinking grandfathered files.

## 2. MyGo Native UI

Read `.agents/skills/mygo-maintenance/SKILL.md` before changing `ui` code or upgrading MyGo. Three non-negotiable rules:

1. **No stored build values**: Never store `ui.Element` or custom parts across build passes or frames. Store app data, widget state, `ui.Handle` (`.Bind` / `.FocusBind`), and `c.Services()`; assign stable `c.Key` values before construction.
2. **Off-thread work & safe publishing**: Keep slow I/O and heavy computation off the UI thread. Publish state updates via `Window.Update` or `a.post.Post` (never while holding locks) and cancel or reject stale async results across workspace, tab, or window changes.
3. **Reactive mounts**: Mount overlays, panels, dialogs, banners, and preview surfaces inside `ui.Dynamic`, `ui.DynamicOn`, `ui.Show`, or `ui.For` (`TestReactiveViewMounts`). Do not introduce new `TODO(mygo 1.0)` markers (`TestMyGoReactivityTODOBudget`, `legacyMyGoReactivityTODOCaps`).

## 3. Security Invariants

`SECURITY-THREAT-MODEL.md` is the authoritative boundary specification. Updating it is a required deliverable whenever adding or changing an external or trust surface (protocol, installer, child process, or network fetch).

- **Workspace trust gate**: Workspaces start untrusted (`config.Trusted` in `internal/config/config.go`). Untrusted workspaces allow passive reading, search, local history, and isolated git inspection only; LSP servers, remote git/auto-fetch, tasks, remote Markdown images, PR review, and WakaTime require explicit trust.
- **Policy A (workspace executable exclusion)**: Never execute LSP servers, `rg`, formatters, `git`, or task binaries located inside any open workspace root, regardless of trust. All resolvers validate containment via disk spelling (`workspace.DiskSpelling` + `proc.ValidateExecutable` in `internal/proc/executable.go`), defeating case/Unicode/symlink evasions.
- **Task manifest approvals**: Declarative repository task manifests (e.g., `.see/run.json`) require SHA-256 content-digest approval via `internal/approval`, bound to exact command/arg/cwd/env/option bytes.
- **Untrusted git & credentials**: Isolate repo-controlled executable git config (`core.fsmonitor`, `core.hooksPath`, `core.sshCommand`, `credential.helper`, `diff.external`, `filter.*`, etc.) when untrusted. Never log secrets; pipe server stderr through `proc.Tail` redaction.

## 4. Testing & Verification

See `docs/testing.md` for boundary coverage and test philosophy. Key commands (verbatim from `Makefile` and `scripts/verify.sh`):

| Command | Purpose |
| --- | --- |
| `./scripts/changed-test.sh` | Run reverse-closure Go tests for changed packages (`--list-only` to inspect). |
| `CGO_ENABLED=0 go test ./...` | Run full Go test suite (`make test`; use `CGO_ENABLED=0 go test -tags dev ./...` / `make test-dev` for `dev` tag). |
| `go tool mygo vet .` | Static check for stored MyGo build values and goroutine captures (`make vet`). |
| `./scripts/verify.sh` | Full fail-closed pre-release check (`make verify`; requires `rg`, `gopls`, `python3`). |
| `CGO_ENABLED=1 go test -race <pkg>` | Race detection for concurrency, watcher, LSP, task, or lifecycle changes. |
| `SEE_UI_GUARD=strict` | Env opt-in for strict UI-thread non-blocking runtime enforcement (`internal/uiguard`). |
| `go tool mygo generate` | Regenerate `locales/catalog_gen.go` after editing `locales/en.json` or `locales/zh-Hans.json`; verify with `CGO_ENABLED=0 go test -count=1 ./locales`. |

`./scripts/verify.sh` checks `gofmt`, `go tool mygo vet .`, default/`dev`/`e2e` builds, `TestDev`, `./internal/arch`, `./locales`, `./scripts/perfbench`, sharded `scripts/verifyapp` (`-race` on Unix), Linux/Windows cross-builds, and Python release tests.

**Testing rules**:
- Test observable user/caller behavior at the right boundary with one clear goal per test.
- Use TDD for bug fixes: reproduce the failing fault with a minimal test before fixing the root cause.
- Fold regressions into the owning feature test file instead of creating bolt-on `*_spec_test.go` or `*_regression_test.go` files.
- Share fakes and setup helpers in `internal/app/harness_test.go` and `internal/testutil`.
- Synchronize async work with deterministic completion barriers rather than `time.Sleep` or polling.

## 5. Commits, PRs, & Releases

- Use **Conventional Commits** (`feat`, `fix`, `refactor`, `perf`, `docs`, `ci`, `chore`, etc.) with cohesive, reviewable commits; keep trial-and-error out of history.
- Leave `CHANGELOG.md` to `.agents/skills/release/SKILL.md` unless explicitly asked to update it.
- Use `.agents/skills/deslopify/SKILL.md` for read-only simplification surveys or implementing selected cleanup rounds.
