# SPEC-011 Conformance Matrix — Static Code Navigation & Runtime Grammars

- **Spec**: [`11-static-code-navigation-and-lsp-fallback.md`](../11-static-code-navigation-and-lsp-fallback.md)
- **Implementation**: [`internal/staticnav/`](../../../internal/staticnav/), [`internal/grammar/`](../../../internal/grammar/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test ./internal/staticnav ./internal/grammar` & `scripts/verifyapp`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-NAV-010 | implemented | LSP-first navigation with automatic fallback to `internal/staticnav` when LSP is unavailable or unindexed (`internal/app/nav*`, `staticnav_test.go`). | — |
| REQ-NAV-020 | implemented | Zero subprocess execution invariant enforced by `TestChildCommandsUseProc` (`internal/arch/arch_test.go`) and verified static index build (`internal/staticnav/workspace.go`). | — |
| REQ-NAV-030 | implemented | Definition-site reverse reference lookup & filtering in `internal/staticnav/workspace.go` and app navigation handlers (`staticnav_test.go`). | — |
| REQ-NAV-040 | implemented | `internal/staticnav/lexer.go` language-aware identifier boundaries stripping comments and string literals (`staticnav_test.go`). | — |
| REQ-NAV-050 | implemented | Two-phase parallel workspace indexing with dirty unsaved buffer overlay (`staticnav_test.go`). | — |
| REQ-NAV-060 | implemented | `internal/staticnav/scope.go` local block/parameter lexical scoping & dependency fallback resolution (`staticnav_test.go`). | — |
| REQ-NAV-070 | implemented | `internal/staticnav/symbols.go` stateful pure lexical outline/symbol extractor across strings/comments (`staticnav_test.go`). | — |
| REQ-NAV-080 | implemented | Asynchronous generation/version stale discard wired across navigator/outline/jumpbar handlers in `internal/app`. | — |
| REQ-NAV-090 | implemented | `internal/grammar/grammar.go` declarative TextMate-style runtime grammars with step budgets blocking catastrophic backtracking (`grammar_test.go`). | — |
