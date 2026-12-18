# SPEC-013 Conformance Matrix — Workspace Search & Replace

- **Spec**: [`13-workspace-search-and-replace.md`](../13-workspace-search-and-replace.md)
- **Implementation**: [`internal/search/`](../../../internal/search/), [`internal/treefilter/`](../../../internal/treefilter/), [`internal/workspace/`](../../../internal/workspace/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test ./internal/search ./internal/treefilter ./internal/workspace` & `scripts/verifyapp`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-SRCH-010 | implemented | Unified nested `.gitignore`, `.ignore`, global excludes & `.vscode` settings across tree and search (`internal/workspace/exclude_test.go`, `internal/search/walk_test.go`). | — |
| REQ-SRCH-020 | implemented | `internal/search/matcher.go` 4-tier adaptive matcher (`ModeLiteral`, `ModeLinearRegex`, `ModeBacktrackingPrefiltered`) w/ ReDoS step budget (`matcher_test.go`). | — |
| REQ-SRCH-030 | implemented | Bounded chunk streaming & explicit I/O / limit error propagation (`search_test.go`). | — |
| REQ-SRCH-040 | implemented | Unsaved dirty-buffer overlay merges live editor edits over on-disk results (`internal/app` search tests). | — |
| REQ-SRCH-050 | implemented | Time-sliced in-file find with bounded visible match windows (`internal/app/find.go`). | — |
| REQ-SRCH-060 | implemented | `ExpandReplacement` / `ExpandReplacementWithGroups` capture-group replacement & literal escape semantics (`matcher_test.go`, `replace_test.go`). | — |
| REQ-SRCH-070 | implemented | `internal/search/replace.go` SHA-256 TOCTOU file conflict check before atomic replace (`replace_test.go`). | — |
| REQ-SRCH-080 | implemented | `internal/treefilter/treefilter.go` flat vs file tree rendering with persistent per-file expand/collapse state (`search_test.go`). | — |
| REQ-SRCH-090 | implemented | `IsMultilineQuery` multiline search & persistent saved workspace query presets (`matcher_test.go`, `internal/app`). | — |
| REQ-SRCH-100 | implemented | Pure-Go `RunWalk` in-process fallback when `rg` binary is absent (`walk_test.go`, `process_test.go`). | — |
