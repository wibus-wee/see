# SPEC-010 Conformance Matrix — Large Documents, Multi-Encoding & Viewport Highlighting

- **Spec**: [`10-large-document-and-encoding.md`](../10-large-document-and-encoding.md)
- **Implementation**: [`internal/largedoc/`](../../../internal/largedoc/), [`internal/encoding/`](../../../internal/encoding/), [`internal/syntaxhl/`](../../../internal/syntaxhl/), [`internal/hexview/`](../../../internal/hexview/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go run ./scripts/verifyapp` on `darwin/arm64`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-DOC-010 | implemented | `internal/largedoc/largedoc.go` (`TierInMemory` / `TierDiskBacked`, unified `(byte, line, rune)` coordinates) verified by `largedoc_test.go`. | — |
| REQ-DOC-020 | implemented | `largedoc.Open` + `Viewport` use `internal/rangeio` pinned sessions (`ErrChanged` on external overwrite/truncation) without full linear read on UI thread (`largedoc_test.go`). | — |
| REQ-DOC-030 | implemented | `largedoc.go` adaptive sparse checkpoints with memory budget caps (`largedoc_test.go`). | — |
| REQ-DOC-040 | implemented | Piece-table edit coalescing, `BatchEdit`, and `RefreshAppended` tail incremental indexing (`largedoc_test.go`). | — |
| REQ-DOC-050 | implemented | `internal/largedoc/transform.go` (`TransformFileStream`) streams conversions through `atomicfile` (`largedoc_test.go`). | — |
| REQ-DOC-060 | implemented | `internal/encoding/encoding.go` BOM -> UTF-8 -> locale fallback -> ISO/Windows -> binary sniff chain (`encoding_test.go`). | — |
| REQ-DOC-070 | implemented | `internal/largedoc/mirror.go` decodes non-UTF-8 disk files to temp UTF-8 mirror with fingerprint validation before `SaveTo` (`largedoc_test.go`). | — |
| REQ-DOC-080 | implemented | `Binary()`, `LongLineProtected()` read-only guards and lossy fallback (`encoding_test.go`, `largedoc_test.go`). | — |
| REQ-DOC-090 | implemented | `internal/syntaxhl/syntaxhl.go` exact early-convergence rescan (`EditLine`) & LRU windowed highlight (`HighlightWindow`, `syntaxhl_test.go`). | — |
| REQ-DOC-100 | implemented | Unified LF/CRLF/CR normalization in `internal/largedoc/transform.go` and app document helpers. | — |
| REQ-DOC-110 | partial | Buffer eviction / offline cache cleanup primitives verified (`largedoc_test.go`, `ClearWindows`); long-soak OS `footprint` reclamation awaits release GUI profiling (`unverifiable` in headless harness). | Run `SEE_FRAME_DIAG=1` + release GUI stress on macOS/Linux/Windows. |
