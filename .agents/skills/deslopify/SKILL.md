---
name: deslopify
description: Run a read-only simplification survey of See's Go packages, native MyGo UI, tests, benchmarks, and scripts, or implement findings a maintainer selected from a previous round.
---

# Deslopify

## Survey

Default to a read-only survey for simplification requests (including "look for another round") without modifying the working tree or creating report files. Default scope covers `app.go`, `internal/`, `scripts/`, `locales/`, tests, and `scripts/perfbench`, excluding `docs/specs/` and `website/` unless the caller asks to include them. Inspect the latest upstream `main` commit (fetching when remote access is available) or the caller-specified target, reading the target tree via `git` without switching branches when it differs from the current checkout, and record the exact inspected short SHA. Check recent merges, relevant open PRs, open issues, and any review decisions the user supplied before reviving or reporting a proposal that is already tracked or intentionally deferred. Look beyond the last round's modules when the evidence points elsewhere.

Step back from the local history that produced the code and read the codebase as a whole against See's architectural contracts: `README.md`, `SECURITY-THREAT-MODEL.md`, `internal/arch/` (`arch_test.go`, `guards_test.go`), `docs/testing.md`, and `.agents/skills/mygo-maintenance/SKILL.md`. Incremental changes often leave behind patchwork state, redundant glue, shortsighted abstractions, and bloated bolt-on tests that only look awkward from a global view. Aim for a cleaner mental model and less accidental complexity, matching what "simpler" means to each file's role:

- `internal/app` views and window/workspace orchestration favor cohesive state ownership, reactive MyGo lifecycles, non-blocking UI paths, and explicit async cancellation over shadow flags or scattered dispatch.
- Core `internal/*` packages favor tight state machines, clear single-owner boundaries along the `allowedInternalDeps` DAG, atomic persistence, and explicit error/epoch semantics.
- Tests are first-class engineering assets: they exist to expose real risks early at minimal maintenance cost with high-determinism protection for core use cases—not to inflate coverage or mirror implementation details. Favor one clear goal per test, minimal shared fixtures, direct behavioral oracles, and deletion or consolidation over accumulation.
- `scripts/perfbench`, `scripts/verifyapp`, and repo tooling favor faithful timed workloads against real hot paths, fail-closed checks, and direct delegation a reader can trust at a glance.

Both targeted cleanups (including deleting or consolidating redundant code and tests) and deeper redesigns are in scope when they remove real friction or reveal a stronger underlying invariant. Unify code around shared intent rather than superficial likeness, trace each candidate through real callers and observable tests, and skip purely cosmetic churn.

Useful starting lenses (not an exhaustive checklist):

- **State, ownership, isolation, and dependency edges**: Look for cleaner state representations or cross-module abstractions that dissolve whole classes of glue code or edge cases—duplicated mode dispatch, parallel shadow maps or flags across `App`/documents/tabs/editor groups, oversized files pressing `TestGoFileSizeBudget` (`legacyFileLineCaps`), stale `allowedInternalDeps` edges in `internal/arch/guards_test.go`, unnecessary cross-package or `go.mod` coupling, and package-level mutable singletons or implicit OS-home/env/cwd reads that should derive from explicit config or workspace roots so multi-window, portable mode, and tests stay isolated.
- **Async lifecycles, lock boundaries, and UI thread**: Trace ownership across workspace switches, tab or document closes, config reloads, window closes, and shutdown—background goroutines (`internal/safego`), timers, watchers, LSP/search/git/task requests, stale-result or epoch rejection, `Window.Update` vs. `Invalidate`, and UI-thread non-blocking invariants (`internal/uiguard`). Hold internal mutexes only across short, deterministic state transitions; never invoke callbacks, `Window.Update`, disk/process I/O, or reentrant subsystem calls while holding locks.
- **MyGo UI lifetime, reactivity, and hot paths**: Check `.agents/skills/mygo-maintenance/SKILL.md` and `internal/arch/guards_test.go` for persistent handles (`.Bind`, `.FocusBind`), stable `c.Key`, `c.Services()` capture, reactive mount boundaries (`TestReactiveViewMounts`), remaining `TODO(mygo 1.0)` debt (`legacyMyGoReactivityTODOCaps`), and view builds that trigger unconditional side effects. Reject work early and avoid per-frame allocations, re-sorting, or recomputed derived data in view-build, scroll, highlight, and search hot paths when inputs have not changed.
- **Security, persistence, and platform guardrails**: Before simplifying code touching these boundaries, inspect its commit and PR history and `SECURITY-THREAT-MODEL.md` so guardrails are not removed as boilerplate—workspace trust gates, Policy A workspace executable exclusion (`workspace.DiskSpelling`, `proc.ValidateExecutable`), SHA-256 approvals (`internal/approval`), untrusted git config isolation, remote Markdown image SSRF checks, locked atomic `config.json` vs. `state.json` persistence, `internal/proc` child execution, Windows path/console handling (`StripWindowsExtendedPrefix`), and `dev`/`e2e`/`ios`/`darwin`/`windows` build-tag splits.
- **Caller-facing contracts and error integrity**: Read internal helpers and user-facing boundaries (config and state schemas, CLI/IPC handoff, shortcuts, and `locales/` catalogs) from the caller's perspective. Watch for hidden state transitions, swallowed errors (`_ = ...`), silent fallbacks, behavior drift, or half-mutated state left behind on failure; prefer validate-then-commit transitions that preserve prior state when an operation fails or panics.
- **Dead code, compat debt, and comment hygiene**: Remove unused commands, obsolete config/CLI paths, retired compatibility shims, and unreferenced `locales/` keys once callers have moved on. Keep inline comments strictly for non-obvious invariants, lock/lifetime constraints, and platform quirks rather than narrating code or leaving stale notes.
- **Test quality, consolidation, and abstraction signals**:
  - Exercise real user or caller use cases at the right scope (pure lower-level function, component boundary, or end-to-end flow). Keep white-box unit tests strictly for private state machines or invariants that black-box tests cannot reach cleanly.
  - Treat awkward testability (test-only production hooks, private field poking, elaborate mocks) as a signal to improve the production abstraction rather than normalizing backdoors.
  - Keep one well-defined goal per test: split or trim kitchen-sink "all-in-one" tests and tests whose names diverge from what they assert; avoid test-side logic that computes expected results, and favor straight-line or table-driven cases that guard realistic regressions rather than mirroring literals, trivial control flow, or static type guarantees.
  - Consolidate fragmented PR/wave bolt-on files (`*_spec_test.go`, `audit_fixes_test.go`, `*_regression_test.go`) into the owning feature suite; unify duplicated fakes, stubs, and setup helpers into minimal shared test support (`harness_test.go`, `internal/testutil`); delete cross-layer duplicate assertions and dead test code while proving real regression coverage stays intact per `docs/testing.md`.
  - Replace `time.Sleep` and non-deterministic polling with explicit completion barriers, verify what fixtures keep alive, keep `scripts/perfbench` timed workloads faithful to the paths they claim to measure, and keep OS-window/native checks honest about what unit/headless tests do not prove.

Open the report in the conversation with the inspected short SHA, scope, and any round-specific focus or constraints. Rank the worthwhile findings, separating straightforward internal simplifications and test consolidations from broader design or contract proposals. For each finding, give:

1. Current code and call sites (exact file paths, line ranges, symbols, and relevant PRs or commits).
2. Why the change helps given that code's role.
3. Proposed simplification, consolidation, or redesign.
4. Any user-visible, config/state, localization, security, cross-platform, or `internal/arch` guard impact.
5. The behavior or test that distinguishes a correct change (for test deletions or merges, identify which remaining test still catches the underlying fault).

Surface suspected correctness bugs separately and label what has been verified. An empty or short list is a valid result. End the survey after reporting it.

## Implement selected findings

When the maintainer selects items for implementation, carry those items and their review constraints forward. Use one coherent, reviewable commit per selected item in one PR by default, keeping iterative trial-and-error out of commit history, or split into separate PRs when requested or for isolated bug fixes. For any bug fix, follow TDD: first reproduce the bug with a minimal automated test that fails for that exact fault, then fix the root cause and keep the focused regression test. Leave `CHANGELOG.md` to the release workflow unless the maintainer asks to update it.

Keep repository invariants green: `gofmt`, `go tool mygo vet .`, `internal/arch` DAG and guard tests (pruning stale `allowedInternalDeps` edges and tightening `legacyFileLineCaps` or `legacyMyGoReactivityTODOCaps` when a cleanup reduces them), `locales` catalog parity (`go tool mygo generate` when UI strings change), and `SECURITY-THREAT-MODEL.md` updates if an external or trust surface changes.

Use `./scripts/changed-test.sh` for fast iteration and run `./scripts/verify.sh` before finishing. Choose extra verification for the claim at hand:

- `CGO_ENABLED=1 go test -race` on affected packages (or `verifyapp -race`) for concurrency, watcher, LSP, task, or lifecycle changes.
- `SEE_UI_GUARD=strict` when verifying UI-thread non-blocking claims.
- `scripts/perfbench` (`-suite quick` or `-suite full`, and `-binary` when measuring startup) or `go test -bench` in alternating before/after runs immediately around the relevant commit on the same machine, toolchain, and workload for performance claims; report medians and ranges, and state plainly when deltas sit within noise rather than overclaiming speedups.
- `go tool mygo build -platform ios/simulator` or `GOOS`/`GOARCH` cross-builds when changing mobile or OS-tagged code.
- Native app smoke checks when layout, OS windows or dialogs, filesystem watchers, terminal rendering, or single-instance IPC sit outside `ui.NewTester` coverage.

Record measurements, verification limits, and any skipped checks in the PR. Return the PR, commit list, and validation results for review.
