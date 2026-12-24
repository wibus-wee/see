# SPEC-012 Conformance Matrix — External Formatters & Task Execution

- **Spec**: [`12-external-formatters-and-task-execution.md`](../12-external-formatters-and-task-execution.md)
- **Implementation**: [`internal/approval/`](../../../internal/approval/), [`internal/formatter/`](../../../internal/formatter/), [`internal/tasks/`](../../../internal/tasks/), [`internal/proc/`](../../../internal/proc/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test -race ./internal/proc ./internal/tasks ./internal/formatter` & `scripts/verifyapp`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-RUN-010 | implemented | `internal/tasks/shell.go` direct binary + argv parsing without `sh -c` concatenation (`tasks_test.go`). | — |
| REQ-RUN-020 | implemented | `internal/approval/approval.go` binds approvals to `(workspace, label, SHA-256 content digest)` inside host config/state (`approval_test.go`). | — |
| REQ-RUN-030 | implemented | `internal/proc/executable.go` Policy A multi-root workspace exclusion using `workspace.DiskSpelling` (`runner_test.go`). | — |
| REQ-RUN-040 | implemented | `internal/formatter/formatter.go` auto-discovers external formatters (`gofmt`, `goimports`, `clang-format`, `swift-format`, `prettier`) with LSP fallback (`formatter_test.go`). | — |
| REQ-RUN-050 | implemented | `internal/formatter/diff.go` line-level minimal edit diff preserving cursor/selection & typed-nil fix in `internal/app/formatting.go` (`formatter_test.go`). | — |
| REQ-RUN-060 | implemented | Range formatting and oversized-document streaming timeout safeguards (`formatter_test.go`). | — |
| REQ-RUN-070 | implemented | `internal/proc/runner.go` (`runner_unix.go`, `runner_windows.go`) process-group / Windows Job Object tree termination, `4 MiB` output cap, `200 ms` pipe grace (`runner_test.go` w/ `-race`). | Windows Job Object tested only by Windows cross-compile; runtime execution `unverifiable` on macOS host. |
| REQ-RUN-080 | implemented | `internal/tasks/discover.go` parses `package.json`, `Makefile`, `Cargo.toml`, `go.mod`, `.vscode/tasks.json` zero-exec; wired into `internal/app/app.go` `openWorkspace` (`discover_test.go`). | — |
| REQ-RUN-090 | implemented | Declarative `.see/tasks.json` validation & interactive PTY task runner integration (`verify_probes_test.go`). | — |
| REQ-RUN-100 | implemented | Format-on-save failures stay isolated and never block manual disk writes (`internal/app/formatting.go`). | — |
