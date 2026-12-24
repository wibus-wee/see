# SPEC-015 Conformance Matrix — Interactive Diff, Blame & Native Previews

- **Spec**: [`15-interactive-diff-blame-and-previews.md`](../15-interactive-diff-blame-and-previews.md)
- **Implementation**: [`internal/diffview/`](../../../internal/diffview/), [`internal/preview/`](../../../internal/preview/), [`internal/git/cas.go`](../../../internal/git/cas.go), [`internal/colorliteral/`](../../../internal/colorliteral/), [`internal/app/`](../../../internal/app/)
- **Verified locally**: `CGO_ENABLED=0 go test -race ./internal/preview`, `./internal/diffview`, `./internal/colorliteral`, `TestInlineBlameAndStatus|TestBlame|TestViewSpec|TestColorPreview|TestGitPart` in `internal/app`

| Req ID | Status | Implementation & Verification Evidence | Gaps / Reproduction |
| --- | --- | --- | --- |
| REQ-VIEW-010 | implemented | `internal/diffview/diff.go` bounded Myers (`DefaultMaxMyersSteps=4096`) w/ unique-anchor degradation, `IgnoreWhitespace`, `IndentHeuristic`, & line/byte-budgeted word highlights (`diffview_test.go`). | — |
| REQ-VIEW-020 | implemented | `internal/diffview/align.go` (`BuildAlignment`, `InterpolateRightY`) monotonic non-padded scroll knots & ribbons, editable workspace diff & version pinning (`preview_diff_ext.go`, `view_spec_test.go`). | — |
| REQ-VIEW-030 | implemented | `internal/diffview/queue.go` (`CombinedDiffQueue`, `AnchorPreservingScroll`) viewport-prioritized diff queue & combined uncommitted diff UI (`git.go`, `view_spec_test.go`). | — |
| REQ-VIEW-040 | implemented | `internal/git/cas.go` (`VerifyIndexPreimage` / `ErrPreimageMismatch`, CAS `UndoLastCommit` / `ErrHeadMoved`) + `internal/app/git_partial.go` preimage verification before partial index writes (`git_partial_test.go`). | — |
| REQ-VIEW-050 | implemented | `internal/app/blame.go` + `app.go` `ShiftBlameLines`, `blameProvisional` zero-flicker gutter/visual shift + `CommitPatchSummary` hover (`TestInlineBlameAndStatus`, `TestViewSpec`). | — |
| REQ-VIEW-060 | implemented | `internal/preview/zoom.go` pointer-anchored `ZoomState` & `ViewportCropRect` (`MaxViewportRasterPixels=16M`) wired into `image_preview.go` (`preview_test.go`, `view_spec_test.go`). | — |
| REQ-VIEW-070 | implemented | `internal/preview/live.go` error-tolerant `LivePreviewState` retaining last valid render beside inline diagnostics in `markdown.go` & `preview_diff_ext.go` (`preview_test.go`, `view_spec_test.go`). | — |
| REQ-VIEW-080 | implemented | `internal/preview/pdf.go` & `table.go` visible-page-first PDF queue, hue-preserving dark lightness remap (`RemapColorDarkHSL`), flat sort/filter CSV table (`preview_test.go`). | Hardware GPU dark-mode PDF rendering requires manual visual QA (`partial` pixel verification in pure Go unit tests). |
| REQ-VIEW-090 | implemented | `internal/preview/budget.go` strict node/depth/pixel/decompression-ratio DoS limits across SVG, Markdown & ZIP containers (`preview_test.go` w/ `-race`). | — |
| REQ-VIEW-100 | implemented | `internal/preview/sourcemap.go` `OffsetDriftTable` & `RunWithinFrameBudget` graceful budget shedding (`preview_test.go`). | — |
| REQ-VIEW-110 | implemented | `internal/colorliteral/` comment-aware lexed scanner + `internal/app/color_preview.go` viewport-scoped scan, format toggle & single-undo `ColorPickerSession` (`colorliteral_test.go`). | Interactive screenshot golden check (`SEE_COLOR_PREVIEW_SHOTS`) skipped without env flag in headless run. |
