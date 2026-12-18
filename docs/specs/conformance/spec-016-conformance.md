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
| REQ-MOD-060 | implemented | `internal/theme/` (`json.go`, `import.go`, `theme.go`) live hot-reload JSON themes + validated safe import preserving user schema (`theme_test.go`, `json_test.go`). | — |
| REQ-MOD-070 | implemented | `internal/extensions/` declarative zero-VM extension manifest loading for themes, grammars, commands, and language configs (`extensions_test.go`). | — |
| REQ-MOD-080 | implemented | `internal/extensions/grants.go` & `internal/secrets/secrets.go` per-(version, normalized digest) capability grants, version bump re-consent & encrypted/restricted secret store (`extensions_test.go`, `secrets_test.go`). | Native OS Keychain UI prompt tested via fallback/secret store harness; OS Keychain ACL modal `unverifiable` in headless test. |
| REQ-MOD-090 | implemented | Embedded interactive onboarding walkthrough in empty main window persisted in `state.OnboardingDone` (`internal/app/onboarding.go`, `main.go`). | — |
