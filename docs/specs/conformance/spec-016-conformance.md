# SPEC-016 Conformance Matrix — Modular Subsystems, Themes & Extensions

- **Spec**: [`16-modular-subsystems-themes-and-extensions.md`](../16-modular-subsystems-themes-and-extensions.md)
- **Implementation**: [`internal/config/`](../../../internal/config/), [`internal/datadir/`](../../../internal/datadir/), [`internal/theme/`](../../../internal/theme/), [`internal/extensions/`](../../../internal/extensions/), [`internal/secrets/`](../../../internal/secrets/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test ./internal/config ./internal/datadir ./internal/theme ./internal/extensions ./internal/secrets` & `scripts/verifyapp`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-MOD-010 | implemented | Physical split between shareable `config.json` and machine-local `state.json` (`0600`) with legacy state migration (`internal/config/state.go`, `config_test.go`, `TestNoRawConfigOrStateWritesAndPrefixNormalization`). | — |
| REQ-MOD-020 | implemented | Exact `(line, col)` config JSON error reporting, typo diagnostics & secret-redacted diagnostic summaries (`internal/config`, `internal/app/settings.go`). | — |
| REQ-MOD-030 | implemented | `internal/datadir/datadir.go` adjacent `./data` portable isolation with host config-only non-mutating `ImportFromHost` excluding trust/secrets (`datadir_test.go`). | — |
| REQ-MOD-040 | implemented | Module enable/disable switches tear down and release background resources cleanly (`internal/app/main.go`, `wakatime`, `git`, `lsp`). | — |
| REQ-MOD-050 | implemented | Terminal independent theme palette (light/dark/auto), bounded output ring / flow backpressure & user-consented `SEE_IPC_ENDPOINT`/env integration (`internal/app/terminal*.go`, `terminal_tabs_test.go`). | Interactive ConPTY/PTY throughput soak under full compositor is `partial` in headless tests. |
| REQ-MOD-060 | removed | Custom JSON color theme settings, draft/import UI, and live theme watcher intentionally removed; app uses built-in Light/Dark palettes. | — |
| REQ-MOD-070 | removed | Unwired declarative extension manifest loader and Settings UI intentionally removed. | — |
| REQ-MOD-080 | removed | Extension capability grants and standalone secrets store intentionally removed alongside declarative extensions. | — |
| REQ-MOD-090 | removed | Embedded first-run onboarding walkthrough intentionally removed; app launches directly into the standard welcome window. | — |
