# SPEC-014 Conformance Matrix — CLI Handoff, IPC & Modal Engine

- **Spec**: [`14-cli-handoff-and-modal-navigation.md`](../14-cli-handoff-and-modal-navigation.md)
- **Implementation**: [`internal/cli/`](../../../internal/cli/), [`internal/ipc/`](../../../internal/ipc/), [`internal/modal/`](../../../internal/modal/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test -race ./internal/ipc`, `./internal/cli`, `./internal/modal`, and `Test*Modal*`/`TestCLI*` in `internal/app`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-CLI-010 | implemented | `internal/cli/location.go` stat-first path vs `:line[:col]` / `(line[,col])` / `#L10C5` parsing (`cli_test.go`). | — |
| REQ-CLI-020 | implemented | `internal/cli/cli.go` multi-target, creatable new files, `-a` add folder, `--diff`, `--merge`, `-n` new window (`cli_test.go`, `cli_modal_spec_test.go`). | — |
| REQ-CLI-030 | implemented | `internal/ipc/{ipc,ipc_unix,ipc_windows}.go` `0700`/`0600` UDS (macOS 96-byte `sun_path` hash fallback) + `Flock` + Windows loopback HMAC/token auth + upfront validation (`ipc_test.go` w/ `-race`). | Windows named-mutex/loopback runtime path cross-compiled (`GOOS=windows go build`), execution `unverifiable` on macOS host. |
| REQ-CLI-040 | implemented | `--wait` session tracking with tab-close notification and `ErrHostDisconnected` host-crash unblock (`ipc_test.go`, `cli_modal_spec_test.go`). | — |
| REQ-CLI-050 | implemented | `internal/ipc/stdin_stream.go` per-invocation bounded (`64 MiB`) streaming stdin with `CompleteUTF8Prefix` & `SignalStdinCancel` (`ipc_test.go`). | — |
| REQ-CLI-060 | implemented | `internal/modal/modal.go` pure-Go headless Vim state machine (`Normal`, `Insert`, `Visual*`, `Command`, `Replace`, `OpPending`) with zero-cost disabled bypass (`modal_test.go`). | — |
| REQ-CLI-070 | implemented | `internal/app/modal_panels.go` (`PanelModalNavigator`) + `editor_area.go` wiring across navigator, quick open, find, diff, hex & terminal (`cli_modal_spec_test.go`). | Live interactive keyboard focus transitions require manual GUI QA (`unverifiable` in headless test). |
| REQ-CLI-080 | implemented | `MaxMacroSteps=10000`, `MaxMacroDepth=16`, buffer-local vs global marks & `SnapshotState`/`RestoreState` (`modal_test.go`). | — |
| REQ-CLI-090 | implemented | `internal/modal/conflict.go` OS-aware `CtrlPolicy` (`IDE`/`Vim`/`Auto`, macOS `Cmd` pass-through, `modal_test.go`). | — |
| REQ-CLI-100 | implemented | `PhysicalHIDToRune` non-Latin IME physical keycode fallback in `internal/modal/conflict.go` (`modal_test.go`). | Hardware non-Latin IME physical event loop untested live (`unverifiable` without IME desktop). |
