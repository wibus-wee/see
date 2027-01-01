# Changelog

User-facing changes are grouped by release. Earlier releases are documented on the [Releases page](https://github.com/wibus-wee/see/releases).

## Unreleased

## 0.4.9

### Changed

- Refine loading, refresh, and error states across Pull Requests and Stack previews: an in-progress load shows a titled progress bar, spinner, and **Cancel** action, a failed load explains what went wrong and offers **Retry**, the stack approve sheet reports progress and can be cancelled while approving, and **Refresh** and **Approve Stack** disable while their request is running. — by [@wibus-wee](https://github.com/wibus-wee) in [#433](https://github.com/wibus-wee/see/pull/433)
- Keep the project navigator's filter bar pinned to the sidebar footer when the tree has no matching rows. — by [@wibus-wee](https://github.com/wibus-wee) in [#433](https://github.com/wibus-wee/see/pull/433)

### Fixed

- Fall back to the next valid `gopls` candidate when an auto-discovered one exits during startup (for example an inactive version-manager shim), so Go language features start instead of failing; an explicit `$SEE_GOPLS` or installed copy that exits still reports its own failure. — by [@tsukisic](https://github.com/tsukisic) in [#430](https://github.com/wibus-wee/see/pull/430)
- Restore the inline Pull Requests list in the Pull Requests sidebar, grouping stacked PRs under collapsible headers with their own counts and actions, tracking the selected row and current branch, and offering **Load More** for paginated results. — by [@wibus-wee](https://github.com/wibus-wee) in [#432](https://github.com/wibus-wee/see/pull/432)
- Keep the jump bar's folder menu open while its folder rows load and across redraws, instead of closing it and leaving the menu empty. — by [@wibus-wee](https://github.com/wibus-wee) in [#435](https://github.com/wibus-wee/see/pull/435)

## 0.4.8

### Added

- Add a dedicated **Pull Requests** navigator and full-width **Pull Requests** tab for trusted workspaces, backed by the GitHub CLI (`gh`) sign-in: smart filter views (Open, Review requested, Mine, Draft, Closed), a current-branch quick jump, repository and author avatars, and grouped stacked-PR cards with branch ranges and status, diff, and discussion metadata; untrusted workspaces and hosts without `gh auth login` get an explanatory empty state instead of a failed load. — by [@wibus-wee](https://github.com/wibus-wee) in [#427](https://github.com/wibus-wee/see/pull/427)
- Group stacked pull requests automatically and preview a stack as a whole: **All Stack** shows the net combined diff with per-file PR attribution, a layer filter and instant layer switching keep per-PR drafts and viewed state separate, a stale-stack callout warns when heads have moved, and **Approve Stack** approves the exact head SHAs with partial-failure reporting. — by [@wibus-wee](https://github.com/wibus-wee) in [#427](https://github.com/wibus-wee/see/pull/427)
- Pin the creator's handwritten signature and a `© 2026 wibus-wee · MIT License · Built with MyGo` attribution to the bottom of **Settings → About**, adapting to light and dark themes. — by [@wibus-wee](https://github.com/wibus-wee) in [#428](https://github.com/wibus-wee/see/pull/428)

### Fixed

- Keep the working-tree diff scrollable when WakaTime activity tracking wraps the diff view, instead of the diff losing its scroll handling under the activity wrapper. — by [@wibus-wee](https://github.com/wibus-wee) in [#427](https://github.com/wibus-wee/see/pull/427)
- Preserve language-server startup failure diagnostics: when a server exits during startup, the status surface and log now show the redacted server-stderr reason instead of only a bare initialize error, while structured errors such as permission, missing-server, and timeout keep their existing form. — by [@tsukisic](https://github.com/tsukisic) in [#429](https://github.com/wibus-wee/see/pull/429)
- Fix two escaped backticks in the 0.4.7 release notes embedded in the app, so `.editorconfig` and `N cursors` / `N selections` render as code spans instead of showing literal backslashes. — by [@wibus-wee](https://github.com/wibus-wee) in [#426](https://github.com/wibus-wee/see/pull/426)
## 0.4.7

### Added

- Give the project tree a keyboard and context menu model: row menus are grouped into new, open, copies, edit, and Git sections with each action's shortcut shown, and the tree's actions become commands you can bind in Settings → Shortcuts (focus project navigator, copy path, copy relative path, copy file name, reveal in Finder, open with default app, new file, new folder, rename, move to Trash, collapse all, refresh) alongside navigator shortcuts for Git, Outline, and Bookmarks; in the tree, F2 renames, Space Quick Looks, Cmd+Backspace moves to Trash, Cmd+Shift+C opens the row's folder in the external terminal, and Escape returns the keyboard to the document. — by [@wibus-wee](https://github.com/wibus-wee) in [#410](https://github.com/wibus-wee/see/pull/410)
- Add **Git: Review Uncommitted Changes**, a workbench with an All-in-One view and a single-file focus mode in one tab; working-tree diffs bind live buffers, so you can edit and save in place and discard a hunk or the selected lines as one undo step next to staging. — by [@wibus-wee](https://github.com/wibus-wee) in [#417](https://github.com/wibus-wee/see/pull/417)
- Track review progress with `Viewed X / Y` counters, unviewed-only filtering, and advancing to the next unviewed file across uncommitted changes, branch diffs, and PR review; add review keyboard navigation (modifier shortcuts everywhere, plus single-key `j`/`k`/`n`/`p`/`v`/`c`/`o`/`s`/`w`/`?` on read-only diff tabs with a `?` shortcut sheet) and local review notes you can copy as Markdown or JSON or paste into a terminal. — by [@wibus-wee](https://github.com/wibus-wee) in [#417](https://github.com/wibus-wee/see/pull/417)
- Select several commits in Git Log to diff them together, step through a branch diff or a paginated PR review commit by commit, swap comparison sides, compare a file with its previous version, show the selection's history, hover blame cards, and reply to PR threads inline with multi-line range drafts. — by [@wibus-wee](https://github.com/wibus-wee) in [#417](https://github.com/wibus-wee/see/pull/417)
- Read indentation from `.editorconfig` files and the file's own text before falling back to the language default or a new **Default Indentation** and **Tab Size** in Settings → Editor; the status bar shows the current indent and where it came from, and its menu switches between spaces and tabs and 2/4/8 widths. — by [@wibus-wee](https://github.com/wibus-wee) in [#423](https://github.com/wibus-wee/see/pull/423)
- Show a multi-cursor status chip (`N cursors` / `N selections`) with Escape to fold back to a single cursor, add the multi-cursor actions to the command palette and Selection menu with a one-line description each, and rename **Select All Occurrences** to **Select All Occurrences in File** and **Split into Lines** to **Split Selection into Lines**. — by [@wibus-wee](https://github.com/wibus-wee) in [#424](https://github.com/wibus-wee/see/pull/424)
- Put editor actions in the command table: multi-cursor, find, folding, line editing, indentation, comment toggle, and case transforms now appear in the command palette and in Settings → Shortcuts, where each command can be recorded to a key, cleared, or reset, imported from a VS Code keymap, and checked for conflicts with other commands, window shortcuts, system keys, and editor built-ins. — by [@wibus-wee](https://github.com/wibus-wee) in [#425](https://github.com/wibus-wee/see/pull/425)

### Changed

- Move PR Review onto the native diff view, with inline annotations, a gutter comment button, split and inline switching, whitespace filtering, and in-view search. — by [@wibus-wee](https://github.com/wibus-wee) in [#417](https://github.com/wibus-wee/see/pull/417)
- Draw split diffs with connecting bands instead of filler rows by default (toggleable), size diff layout per pane, and jump from a diff line to its source. — by [@wibus-wee](https://github.com/wibus-wee) in [#417](https://github.com/wibus-wee/see/pull/417)
- Resolve shortcuts that used to collide silently: See Default keeps Cmd+D for splitting the editor, Cmd+Shift+L for **Git: Show Log**, and Alt+Shift+Up/Down for expanding and shrinking the selection, while the VS Code preset hands those keys back to Select Next Occurrence, Select All Occurrences, and Duplicate Lines Up/Down; menus, tooltips, and open editors follow the shortcut you set as soon as you set it. — by [@wibus-wee](https://github.com/wibus-wee) in [#425](https://github.com/wibus-wee/see/pull/425)

### Fixed

- Disclose that removing a locked worktree also deletes its modified and untracked files, instead of only noting that the branch is kept. — by [@wibus-wee](https://github.com/wibus-wee) in [#406](https://github.com/wibus-wee/see/pull/406)
- Show the code action lightbulb when the language server becomes ready after the editor mounts, and keep a waiting CLI session open when its handshake context is cancelled right after it opens. — by [@wibus-wee](https://github.com/wibus-wee) in [#408](https://github.com/wibus-wee/see/pull/408)
- Refresh the all-branches history toggle, its tooltip, and the loading spinner as soon as you click it instead of after the history walk finishes. — by [@wibus-wee](https://github.com/wibus-wee) in [#414](https://github.com/wibus-wee/see/pull/414)
- Offer Markdown preview and the hex viewer for untitled drafts whose language is Markdown or was set from the language menu, detect a draft's language while you edit it, and restore untitled preview tabs from the session. — by [@wibus-wee](https://github.com/wibus-wee) in [#415](https://github.com/wibus-wee/see/pull/415)
- Show the restored editor layout when a workspace opens, instead of leaving the editor area on the empty group it mounted with. — by [@LZhenHong](https://github.com/LZhenHong) in [#416](https://github.com/wibus-wee/see/pull/416)
- Treat an empty `diffLayout` as auto, so default and legacy configs that show Auto in Settings follow the pane width and keep updating when it is resized. — by [@wibus-wee](https://github.com/wibus-wee) in [#418](https://github.com/wibus-wee/see/pull/418)
- Open **What's New…** in an in-app overlay that renders the sanitized release notes in a scrollable panel, give the post-update notice a **View What's New** action, and offer **Open Releases Page** when no local notes exist. — by [@wibus-wee](https://github.com/wibus-wee) in [#421](https://github.com/wibus-wee/see/pull/421)
## 0.4.6

### Added

- Render a limited GitHub-style HTML subset natively in Markdown previews (`div`/`p` alignment, `picture`/`img`, links, layout `table`, `details`/`summary`, `br`, and inline formatting), while keeping other raw HTML as source. — by [@wibus-wee](https://github.com/wibus-wee) in [#363](https://github.com/wibus-wee/see/pull/363)
- Add **Copy** and **Open Logs** actions in the Output panel backed by a shared rotating disk log sink, plus crash log capture and panic recovery. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) in [#334](https://github.com/wibus-wee/see/pull/334), [#336](https://github.com/wibus-wee/see/pull/336), [#385](https://github.com/wibus-wee/see/pull/385)
- Add a disk-backed read-only large-file reader with a sliding viewport, Go to Line, cancellable in-file find, and localized status banners for large files, lossy text, and degraded file watching (with polling fallback, retry action, and IPC/watcher failure notices). — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) in [#338](https://github.com/wibus-wee/see/pull/338), [#376](https://github.com/wibus-wee/see/pull/376), [#394](https://github.com/wibus-wee/see/pull/394)

### Changed

- Show a window-level workspace trust banner inside the editor column (using a native inline bar on macOS) and refresh trust-gated features automatically when trust changes. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@wibus-wee](https://github.com/wibus-wee) in [#345](https://github.com/wibus-wee/see/pull/345), [#404](https://github.com/wibus-wee/see/pull/404)
- Remove custom JSON color themes and unwired declarative extensions from Settings. — by [@wibus-wee](https://github.com/wibus-wee) in [#399](https://github.com/wibus-wee/see/pull/399)
- Harden workspace and remote boundaries: gate untrusted Git actions and disable executable Git config when untrusted, sandbox Markdown image loading behind workspace trust with SSRF checks and bounded caching, reject remote/opaque/UNC `file:` URIs in document and terminal links, and validate executables outside workspaces during `gopls`, TypeScript server (`--ignore-scripts`), and `git clone` setup. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) in [#330](https://github.com/wibus-wee/see/pull/330), [#331](https://github.com/wibus-wee/see/pull/331), [#332](https://github.com/wibus-wee/see/pull/332), [#346](https://github.com/wibus-wee/see/pull/346), [#372](https://github.com/wibus-wee/see/pull/372), [#377](https://github.com/wibus-wee/see/pull/377), [#392](https://github.com/wibus-wee/see/pull/392)
- Improve responsiveness across large workspaces and previews by eliminating idle `OnFrame` repaint loops, making the status bar and panels reactive, parallelizing Git and PR queries, moving outline parsing, blame patches, and Git sidebar path normalization off the UI thread, batch-merging find results, and optimizing file nesting, minimap lookback, hex search, local history eviction, and static navigation. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@wibus-wee](https://github.com/wibus-wee) in [#323](https://github.com/wibus-wee/see/pull/323), [#325](https://github.com/wibus-wee/see/pull/325), [#326](https://github.com/wibus-wee/see/pull/326), [#328](https://github.com/wibus-wee/see/pull/328), [#329](https://github.com/wibus-wee/see/pull/329), [#343](https://github.com/wibus-wee/see/pull/343), [#349](https://github.com/wibus-wee/see/pull/349), [#353](https://github.com/wibus-wee/see/pull/353), [#357](https://github.com/wibus-wee/see/pull/357), [#364](https://github.com/wibus-wee/see/pull/364), [#374](https://github.com/wibus-wee/see/pull/374), [#397](https://github.com/wibus-wee/see/pull/397), [#398](https://github.com/wibus-wee/see/pull/398)

### Fixed

- Stop the doc-comment reader overlay from forcing continuous editor repaints and eliminate the one-frame editor layout flicker when opening files. — by [@wibus-wee](https://github.com/wibus-wee) and [@lodyai[bot]](https://github.com/apps/lodyai) in [#400](https://github.com/wibus-wee/see/pull/400), [#401](https://github.com/wibus-wee/see/pull/401)
- Open files chosen from Open Quickly as regular tabs in the focused editor group instead of reusing the preview slot or jumping to another group, and clean up transient Quick Open documents and Outline diff paths. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@lodyai[bot]](https://github.com/apps/lodyai) in [#391](https://github.com/wibus-wee/see/pull/391), [#402](https://github.com/wibus-wee/see/pull/402)
- Fix commit avatar fallback sizing, initial bitmap updates, and data races in poster, avatar, and diff rendering. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@wibus-wee](https://github.com/wibus-wee) in [#335](https://github.com/wibus-wee/see/pull/335), [#399](https://github.com/wibus-wee/see/pull/399)
- Refresh recent workspaces on the welcome screen and preserve history on close; lock and merge `state.json` across per-window session slots, keep valid folders and recover buffers across path changes, and broadcast live config reloads safely across windows. — by [@wibus-wee](https://github.com/wibus-wee) and [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) in [#321](https://github.com/wibus-wee/see/pull/321), [#362](https://github.com/wibus-wee/see/pull/362), [#367](https://github.com/wibus-wee/see/pull/367), [#371](https://github.com/wibus-wee/see/pull/371)
- Embed `CHANGELOG.md` in the binary and match prerelease version strings when displaying **What's New…** and post-update release notes. — by [@wibus-wee](https://github.com/wibus-wee) in [#341](https://github.com/wibus-wee/see/pull/341)
- Fix saving, large-file, and search-replace reliability: honor raw and root-anchored exclude globs, guard Search & Replace with BOM, sequence, and dirty-buffer checks, report save outcomes accurately, stream save digests, fix large-file `SaveTo`/`BatchEdit` edge cases, and keep symlink identities across file sync. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@wibus-wee](https://github.com/wibus-wee) in [#339](https://github.com/wibus-wee/see/pull/339), [#360](https://github.com/wibus-wee/see/pull/360), [#361](https://github.com/wibus-wee/see/pull/361), [#373](https://github.com/wibus-wee/see/pull/373), [#389](https://github.com/wibus-wee/see/pull/389), [#396](https://github.com/wibus-wee/see/pull/396)
- Fix LSP, terminal, modal, overlay, task, and PR review stability: isolate per-pane inlay hints with bounded LSP retries and staged multi-file edits, centralize terminal pane disposal and OSC coalescing, unify bottom-panel shortcuts and overlay focus restoration, isolate per-editor modal sessions and Ex routing, isolate task lifecycles, harden PR review mutations, and unify CLI `--wait` with cold-start IPC handoff. — by [@google-labs-stitch[bot]](https://github.com/apps/google-labs-stitch) and [@wibus-wee](https://github.com/wibus-wee) in [#344](https://github.com/wibus-wee/see/pull/344), [#365](https://github.com/wibus-wee/see/pull/365), [#366](https://github.com/wibus-wee/see/pull/366), [#368](https://github.com/wibus-wee/see/pull/368), [#369](https://github.com/wibus-wee/see/pull/369), [#370](https://github.com/wibus-wee/see/pull/370), [#379](https://github.com/wibus-wee/see/pull/379), [#382](https://github.com/wibus-wee/see/pull/382), [#388](https://github.com/wibus-wee/see/pull/388), [#390](https://github.com/wibus-wee/see/pull/390), [#393](https://github.com/wibus-wee/see/pull/393), [#395](https://github.com/wibus-wee/see/pull/395), [#396](https://github.com/wibus-wee/see/pull/396)

## 0.4.5

### Fixed

- Fix release ABI verification failing with `Argument list too long`: large `readelf` symbol data (and macOS `otool` output) is now read by Python from temporary files instead of command-line arguments. v0.4.4 was never published; its changes first ship in this release. — by DevinBot

## 0.4.4

### Added

- Open binary files as read-only text from the hex viewer with **Open as Text**; invalid UTF-8 and NUL bytes show as `�`, and the file cannot be saved over. — by [@wibus-wee](https://github.com/wibus-wee) in [#318](https://github.com/wibus-wee/see/pull/318)
- Add hot-reloading JSON color themes from the themes folder, **New Theme Draft…**, and **Import VS Code Theme…** with a preview before saving; add declarative extensions whose capabilities are approved per version and can be revoked. — by [@wibus-wee](https://github.com/wibus-wee) in [#306](https://github.com/wibus-wee/see/pull/306)
- Add Settings → Modules switches that shut down Git, terminal, remote, language-server and extension subsystems when turned off, independent terminal light/dark appearance with a minimum contrast floor, restart after a terminal process exits, and consent before activating a project environment. — by [@wibus-wee](https://github.com/wibus-wee) in [#306](https://github.com/wibus-wee/see/pull/306)
- Keep code navigation working without a language server: definitions, references, file symbols, outline, breadcrumbs and method navigation fall back to in-process static indexing with unsaved-buffer overlays; invoking definition on a declaration flips to references; runtime grammars run within step budgets. — by [@wibus-wee](https://github.com/wibus-wee) in [#309](https://github.com/wibus-wee/see/pull/309)
- Add external formatter chains and zero-execution task discovery across ecosystems; task and formatter runs require approval bound to the exact command, arguments, working directory and environment, refuse executables inside the workspace, terminate process trees and cap output; format-on-save uses a short timeout and applies changed lines as one undo step. — by [@wibus-wee](https://github.com/wibus-wee) in [#310](https://github.com/wibus-wee/see/pull/310)
- Extend the command line with stat-first `file:line:col`, `file(line,col)`, `#L10C5` and trailing line/column targets, multiple targets and new files, `-a`/`--add`, `--merge`, `-n`/`--new-instance`, and `-w`/`--wait`; `see -` streams standard input into a live read-only tab that becomes an editable untitled buffer at EOF. — by [@wibus-wee](https://github.com/wibus-wee) in [#311](https://github.com/wibus-wee/see/pull/311)
- Add opt-in modal keyboard navigation (`modalEnabled` in `config.json`) across the editor and panels, with operators, text objects, dot-repeat, registers, recordings, marks and Ex commands. — by [@wibus-wee](https://github.com/wibus-wee) in [#311](https://github.com/wibus-wee/see/pull/311)
- Make diff review editable and resilient: workspace diffs bind live buffers, large diffs fall back from Myers to anchor alignment, split diffs align by scroll knots, and a combined uncommitted-changes tab loads visible sections first; partial staging and Undo Last Commit verify the index preimage/HEAD with compare-and-swap; blame shifts locally while typing and refreshes without clearing; preview zoom stays anchored at the pointer and live previews keep the last valid frame while text is temporarily invalid; the color picker writes back as one undo step. — by [@wibus-wee](https://github.com/wibus-wee) in [#312](https://github.com/wibus-wee/see/pull/312)
- Add **What's New…** and **Copy Diagnostic Info** to the app menu, show a post-update notice with sanitized notes for every version since the last launch, and warn when See runs from a read-only or translocated location. — by [@wibus-wee](https://github.com/wibus-wee) in [#314](https://github.com/wibus-wee/see/pull/314)

### Changed

- Separate shareable preferences from machine-local state: **Export Settings…** and **Import Settings…** move only preferences and strip local trust and approval records; portable mode activates when a `data/` folder sits beside the executable and can copy host preferences without changing host files; add a Settings keymap preset. — by [@wibus-wee](https://github.com/wibus-wee) in [#306](https://github.com/wibus-wee/see/pull/306)
- Open large documents with bounded memory using a disk-backed store with sparse checkpoints, incremental typing and windowed syntax highlighting; detect BOM, UTF-8, UTF-16 and locale-hinted legacy encodings, save supported encodings back losslessly, and open damaged UTF-8 read-only with replacement characters; the hex viewer uses a bounded virtualized list. — by [@wibus-wee](https://github.com/wibus-wee) in [#307](https://github.com/wibus-wee/see/pull/307)
- Share one exclusion rule set across the file tree, Quick Open, search and file watching, including nested `.gitignore`, `.ignore` and VS Code exclude rules; search unsaved buffers, time-slice in-file find with a bounded match window, expand regex capture groups in replacements, and verify the searched lines before workspace replace writes. — by [@wibus-wee](https://github.com/wibus-wee) in [#308](https://github.com/wibus-wee/see/pull/308)
- Harden release publishing: pin the tagged commit across jobs, require the protected release environment, verify the asset matrix and Linux/macOS ABI baselines, and assemble a draft release with unified `SHA256SUMS` and SLSA provenance attestations. — by [@wibus-wee](https://github.com/wibus-wee) in [#314](https://github.com/wibus-wee/see/pull/314)

### Fixed

- Keep the editor find bar below reading-position pins, including stacked pin rows, so the pins no longer cover it. — by [@xixijay1988](https://github.com/xixijay1988) in [#304](https://github.com/wibus-wee/see/pull/304)
- Fix the canary release job's `SHA256SUMS` generation for nested build artifacts so artifacts are checksummed instead of failing on directories. — by [@wibus-wee](https://github.com/wibus-wee) in [#316](https://github.com/wibus-wee/see/pull/316)
- Fix the blank gap at the bottom of the hex viewer by backing it with the native virtualized list, keeping a bounded row window for multi-GiB files. — by [@wibus-wee](https://github.com/wibus-wee) in [#317](https://github.com/wibus-wee/see/pull/317)

## 0.4.3

### Fixed

- Keep the project navigator's scroll position when expanding folders or refreshing file rows, instead of jumping back toward the start. — by [@xixijay1988](https://github.com/xixijay1988) in [#298](https://github.com/wibus-wee/see/pull/298)
- Close the workspace window with Cmd+Shift+W on macOS while keeping open tabs in the window, and keep Cmd+Shift+W closing a terminal tab while a terminal has focus. — by [@wibus-wee](https://github.com/wibus-wee) in [#299](https://github.com/wibus-wee/see/pull/299)

## 0.4.2

### Changed

- Hide a moved navigator view from the primary sidebar bar, and let its right-sidebar tab be dragged back or moved back from its context menu. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Center tree disclosure chevrons in their arrow box. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Reduce the height of Git log rows so more commits fit, and keep the commit table's scroll position across selection and reloads. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)

### Fixed

- Keep crowded file tabs readable: tabs now size to their content within the existing bounds instead of collapsing every label to an ellipsis, overflowing tabs scroll sideways with the mouse wheel while keeping their scroll position across rebuilds, and the maximized editor's restore button stays reachable outside the scrollable strip. — by [@xixijay1988](https://github.com/xixijay1988) in [#295](https://github.com/wibus-wee/see/pull/295)
- Make the right-sidebar File and History inspectors follow the focused file, refresh when history loads, and resolve symlinked workspace paths. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Open a diagnostic's file when clicking a Problems row for a file that is not open. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Keep the commit file diff scrollable while unchanged lines are expanded. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Make reference and definition peeks render at the editor's size, close from their close button or with Escape, and show without opening the bottom panel. — by [@wibus-wee](https://github.com/wibus-wee) in [#293](https://github.com/wibus-wee/see/pull/293)
- Keep the file navigator's scroll position when a clicked tree row activates after its preview finishes loading, instead of recentering the tree. — by [@wibus-wee](https://github.com/wibus-wee)
- Reserve the Git change-bar gutter while a file's committed version is still loading, so the editor's text origin does not move when it arrives. — by [@wibus-wee](https://github.com/wibus-wee)

## 0.4.1

### Added

- Choose a sidebar density preset or customize sidebar text size and row height in Settings → Appearance. — by [@wibus-wee](https://github.com/wibus-wee) in [#285](https://github.com/wibus-wee/see/pull/285)

### Changed

- Open Settings in a larger window so the sidebar density previews and custom controls have more room. — by [@wibus-wee](https://github.com/wibus-wee) in [#286](https://github.com/wibus-wee/see/pull/286)
- Show a linked worktree's changes in **Working Copy** only after choosing it from **Repositories → Worktrees**, so unchosen checkouts are neither scanned nor counted. — by [@wibus-wee](https://github.com/wibus-wee)

### Fixed

- Open a folder or file passed as the executable's lone positional argument, as desktop launchers and `open --args` pass it, instead of dropping the path. — by [@wibus-wee](https://github.com/wibus-wee) in [#287](https://github.com/wibus-wee/see/pull/287)
- Keep the file navigator's scroll position when opening a row that is already visible, instead of recentering or rebuilding the tree under the pointer. — by [@wibus-wee](https://github.com/wibus-wee) in [#289](https://github.com/wibus-wee/see/pull/289)
- Make Go to Definition, Peek Definition, Find, Save, and the inspector act on the editor group the user clicked into, rather than the group the keyboard had left. — by [@wibus-wee](https://github.com/wibus-wee) in [#292](https://github.com/wibus-wee/see/pull/292)
- Keep Cmd+click and the context menu's definition actions in the group a tab was dragged or moved to, instead of opening the definition in the group the tab came from. — by [@wibus-wee](https://github.com/wibus-wee) in [#292](https://github.com/wibus-wee/see/pull/292)
- Move the terminal split-pane focus outline with the keyboard and focus the new pane after splits and tab changes. — by [@wibus-wee](https://github.com/wibus-wee) in [#288](https://github.com/wibus-wee/see/pull/288)
- Restore dragging terminal split-pane dividers and double-clicking them back to an even split. — by Amp
- Restore editor shortcuts after focus returns from an open terminal; a stale terminal focus snapshot no longer blocks non-terminal shortcuts until the panel closes. — by [@xixijay1988](https://github.com/xixijay1988) in [#291](https://github.com/wibus-wee/see/pull/291)
- Keep long terminal titles inside their tabs, shrinking the directory detail before the title. — by [@wibus-wee](https://github.com/wibus-wee)

## 0.4.0

### Added

- Run See on iPhone and iPad, with a phone shell for the welcome screen, Files, in-process Search, open Tabs, and the essential editor settings; read, edit, and save files in a folder, and come back to the same folder on the next launch when it lives in See's Documents. — by [@wibus-wee](https://github.com/wibus-wee) in [#281](https://github.com/wibus-wee/see/pull/281)
- Open a file without its folder in a standalone document window, with the active file in the toolbar and jump bar instead of an empty workspace root. — by [@wibus-wee](https://github.com/wibus-wee) in [#266](https://github.com/wibus-wee/see/pull/266)

### Changed

- Rebuild the desktop interface on MyGo 1.0's retained, signal-based views. — by [@wibus-wee](https://github.com/wibus-wee) in [#272](https://github.com/wibus-wee/see/pull/272)
- Require GTK 4.14 or later on Linux (Ubuntu 24.04+); the beta Mermaid preview is removed, and the saved editor font-smoothing setting no longer changes rendering under MyGo 1.0. — by [@wibus-wee](https://github.com/wibus-wee) in [#272](https://github.com/wibus-wee/see/pull/272)
- Treat the right pane as a VS Code-style right sidebar: drag navigator views into it as persistent tabs and toggle it with Cmd+Alt+B; Toggle Bookmark moves to Shift+Alt+Cmd+B. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#278](https://github.com/wibus-wee/see/pull/278)

### Fixed

- Keep code in place as the caret moves into and out of documentation comments, including wrapped comments. — by [@OiAnthony](https://github.com/OiAnthony) in [#283](https://github.com/wibus-wee/see/pull/283)
- Navigate reading history with the mouse Back and Forward side buttons without stealing terminal input. — by [@xixijay1988](https://github.com/xixijay1988) in [#280](https://github.com/wibus-wee/see/pull/280)
- Keep Ctrl+W closing the current tab on Windows instead of letting the native window menu close the window first. — by [@xixijay1988](https://github.com/xixijay1988) in [#271](https://github.com/wibus-wee/see/pull/271)
- Keep large Git diff work off the UI thread and bound large embedded patches, so commit details and branch comparisons stay responsive. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#275](https://github.com/wibus-wee/see/pull/275)
- Restore terminal split, close, zoom, clear, and tab-switching shortcuts while a terminal is focused, without capturing editor shortcuts after focus returns. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#277](https://github.com/wibus-wee/see/pull/277)
- Repaint product and file icons when their theme settings change. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#276](https://github.com/wibus-wee/see/pull/276)
- Open the welcome window without focusing **New File** or showing its shortcut tooltip before keyboard navigation. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#273](https://github.com/wibus-wee/see/pull/273)
- Keep the sidebar still: its width no longer changes with the selected navigator, and showing or hiding it no longer slides it. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#274](https://github.com/wibus-wee/see/pull/274)
- Jump to and select line ranges in document file links and terminal file URLs. — by [@wibus-wee](https://github.com/wibus-wee) in [#269](https://github.com/wibus-wee/see/pull/269)
- Open the config file in a See editor tab from Settings → Advanced and show the actual data folder path. — by Wibus Wu
- Match Find results and Call Hierarchy rows to the file tree's row height and font size. — by [@wibus-wee](https://github.com/wibus-wee) in [#262](https://github.com/wibus-wee/see/pull/262)
- Keep the right sidebar fully visible when split editors or the bottom panel run out of horizontal space. — by [@wibus-wee](https://github.com/wibus-wee) in [#263](https://github.com/wibus-wee/see/pull/263)
- Toggle the right sidebar independently in each window and restore its visibility, width, and selected tab when reopening a workspace. — by [@wibus-wee](https://github.com/wibus-wee) in [#268](https://github.com/wibus-wee/see/pull/268)

## 0.3.19

### Added

- On macOS, choose product and file icon themes independently in Settings → Appearance. Xcode uses SF Symbols; See product icons and Pierre file icons remain the defaults. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#244](https://github.com/wibus-wee/see/pull/244)
- Fold a file's search results with a click on its row or Enter, and fold or expand every file from one control beside the summary; files found while a search is still running follow it. — by [@xixijay1988](https://github.com/xixijay1988) in [#256](https://github.com/wibus-wee/see/pull/256)
- Badge the navigator's Git segment with the count of changed files while another view is up; a clean repository shows nothing. — by [@wibus-wee](https://github.com/wibus-wee) in [#257](https://github.com/wibus-wee/see/pull/257)

### Changed

- Find color and icon themes in Appearance, and Git and diff preferences in Source Control, instead of General. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#244](https://github.com/wibus-wee/see/pull/244)
- Collapse the branch switcher from a 700pt two-column dashboard into a 340pt single-column popover that surfaces file notices only when unsaved open files would be affected. — by [@wibus-wee](https://github.com/wibus-wee) in [#239](https://github.com/wibus-wee/see/pull/239)
- Hide the tab bar when a single editor group holds one file, show tab close buttons on hover only, omit redundant workspace names and intermediate folder icons in the jump bar, and keep healthy language servers silent in the status bar. — by [@wibus-wee](https://github.com/wibus-wee) in [#239](https://github.com/wibus-wee/see/pull/239)
- Compress the jump bar's middle path segments before folding, so a long path stays readable instead of losing its tail. — by [@wibus-wee](https://github.com/wibus-wee) in [#250](https://github.com/wibus-wee/see/pull/250)
- Nest files in the navigator by what a name derives — a component's tests and styles, a manifest's lockfile — instead of by the tool each file configures, so a compose file, `tsconfig.json` or `LICENSE` no longer disappears under an unrelated file. Settings → General picks Related, Full or Off, and a project's own `explorer.fileNesting` settings in `.vscode/settings.json` decide for its folders. — by [@wibus-wee](https://github.com/wibus-wee) in [#248](https://github.com/wibus-wee/see/pull/248)
- Open a nest as it appears, as VS Code does, so a nested file shows in the tree instead of behind a chevron. Settings → General turns this off, and a project's `explorer.fileNesting.expand` decides for its folders. — by [@wibus-wee](https://github.com/wibus-wee) in [#249](https://github.com/wibus-wee/see/pull/249)

### Fixed

- Restore the file tree's font size and row height, keep file rows inside the sidebar instead of overflowing it, and match the Problems rows' file names and diagnostic messages to the tree. — by [@wibus-wee](https://github.com/wibus-wee) in [#236](https://github.com/wibus-wee/see/pull/236) and [#237](https://github.com/wibus-wee/see/pull/237), and [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#243](https://github.com/wibus-wee/see/pull/243) and [#246](https://github.com/wibus-wee/see/pull/246)
- Restore the hairline outline on the terminal's pane cards and the accent ring on the focused pane. — by [@wibus-wee](https://github.com/wibus-wee) in [#238](https://github.com/wibus-wee/see/pull/238)
- Open `file://` links in the terminal in the editor instead of ignoring them. — by [@wibus-wee](https://github.com/wibus-wee) in [#245](https://github.com/wibus-wee/see/pull/245)
- Keep language server hover signatures and documentation when Cmd is held, appending a clickable declaration row instead of replacing them with a slice of the target file. — by [@wibus-wee](https://github.com/wibus-wee) in [#239](https://github.com/wibus-wee/see/pull/239)
- Read Xcode product icon themes in full instead of falling back to blank or generic symbols for unmapped controls. — by [@wibus-wee](https://github.com/wibus-wee) in [#252](https://github.com/wibus-wee/see/pull/252)
- Drop dragged files and editor tabs onto the workspace reliably instead of losing them when the drop lands mid-draw. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#251](https://github.com/wibus-wee/see/pull/251)
- Center the commit message inside its capsule in the Git history. — by [@wibus-wee](https://github.com/wibus-wee) in [#247](https://github.com/wibus-wee/see/pull/247)
- Restore a maximized window before sizing a workspace on Windows; a hidden window kept its maximized geometry after it showed. — by [@xixijay1988](https://github.com/xixijay1988) in [#254](https://github.com/wibus-wee/see/pull/254)
- Keep ordinary comments visibly commented in Reader Mode instead of rendering commented-out C and C-like code as documentation. — by [@wibus-wee](https://github.com/wibus-wee) in [#258](https://github.com/wibus-wee/see/pull/258)
- Mark a navigator row whose nested files changed with the same Git dot a folder shows, so a file written into a nest is visible without opening it. — by [@wibus-wee](https://github.com/wibus-wee) in [#248](https://github.com/wibus-wee/see/pull/248)
- Draw the navigator's disclosure arrow at the size and contrast the app's other folds use, instead of the smallest chevron in the grey reserved for ignored files, so a file that hides others no longer reads as a leaf. — by [@wibus-wee](https://github.com/wibus-wee) in [#249](https://github.com/wibus-wee/see/pull/249)

## 0.3.18

### Added

- Preview Mermaid diagrams natively in the editor, with panning and zooming; opt in from Settings → Beta Features. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#224](https://github.com/wibus-wee/see/pull/224)
- Group the Problems navigator by file as Xcode does: a collapsible file row shows its icon, folder, and colored counts of errors and warnings over rows with severity glyphs, with keyboard navigation and filtering. — by [@wibus-wee](https://github.com/wibus-wee) in [#230](https://github.com/wibus-wee/see/pull/230)

### Changed

- Write commit messages in a multiline input as in VS Code: Enter adds a line, Cmd+Enter (Ctrl+Enter outside macOS) commits, and committing without staged changes first offers to stage everything or make an empty commit; a successful commit clears the draft, a failed one keeps it. — by [@wibus-wee](https://github.com/wibus-wee) in [#232](https://github.com/wibus-wee/see/pull/232) and [#234](https://github.com/wibus-wee/see/pull/234)
- Seed workspace search with the editor's selection — or the word at the caret when nothing is selected — when revealing the panel with Cmd+Shift+F, as VS Code does, without retyping a query already written. — by [@wibus-wee](https://github.com/wibus-wee) in [#231](https://github.com/wibus-wee/see/pull/231) and [#234](https://github.com/wibus-wee/see/pull/234)
- Stop showing a toast on every successful save. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#226](https://github.com/wibus-wee/see/pull/226)

### Fixed

- Rank Quick Open matches on the file's real path, so hits in directory names place correctly. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#225](https://github.com/wibus-wee/see/pull/225)
- Reach the network through the system proxy for WakaTime tracking, flush heartbeats recorded offline once the network recovers, and verify the API key when saving it, reporting what actually failed. — by [@wibus-wee](https://github.com/wibus-wee) in [#233](https://github.com/wibus-wee/see/pull/233)
- Retry commit author avatars after a failed read instead of showing initials for the rest of the session, fall back to the next source past server errors and connection failures, and expire cached misses in a day; a corrupt cached picture is removed rather than rejected forever. — by [@wibus-wee](https://github.com/wibus-wee) in [#229](https://github.com/wibus-wee/see/pull/229) and [#234](https://github.com/wibus-wee/see/pull/234)
- Fit the workspace search input in narrow sidebars instead of clipping it and pushing the controls out. — by [@wibus-wee](https://github.com/wibus-wee) in [#231](https://github.com/wibus-wee/see/pull/231)
- Give the Git History section breathing room under the split divider. — by [@wibus-wee](https://github.com/wibus-wee) in [#228](https://github.com/wibus-wee/see/pull/228)

## 0.3.17

### Added

- Choose whether See fetches Git remotes automatically in Settings → General. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#219](https://github.com/wibus-wee/see/pull/219)

### Changed

- Fold **Repositories** beside **Changes** and **History** in the Git sidebar instead of switching pages, keeping long lists from squeezing each other. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#218](https://github.com/wibus-wee/see/pull/218)
- Align navigator content and fold actions within their sections, remove first-row titles from Problems, Outline, and Bookmarks, and use a consistent drawn icon set across the app's controls. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#218](https://github.com/wibus-wee/see/pull/218)
- Refresh Git status when workspace files or Git metadata change, targeting only the affected repository or worktree; external pushes, fetches, and tags update history through the same events. — by [@devin-ai-integration[bot]](https://github.com/apps/devin-ai-integration) in [#219](https://github.com/wibus-wee/see/pull/219) and [#220](https://github.com/wibus-wee/see/pull/220)

## 0.3.16

### Added

- Review GitHub pull requests in See: navigate changed files, read conversations next to the code, and draft and submit reviews. — by [@wibus-wee](https://github.com/wibus-wee) in [#201](https://github.com/wibus-wee/see/pull/201), [#202](https://github.com/wibus-wee/see/pull/202), and [#205](https://github.com/wibus-wee/see/pull/205)
- Opt in to time tracking for coding and code review from Settings → WakaTime. — by [@wibus-wee](https://github.com/wibus-wee) in [#208](https://github.com/wibus-wee/see/pull/208)
- List the selected repository's Git worktrees under **Worktrees** on the Repositories page, with each checkout's branch, detached commit, lock, and missing state; open one in a window of its own, copy its path, reveal the folder, or remove it while keeping its branch. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#197](https://github.com/wibus-wee/see/pull/197)
- Show each worktree's changes in **Working Copy → Changes** beside the repository's own, folded until opened, with its own staging, commit and discard, instead of opening the worktree as another project. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#197](https://github.com/wibus-wee/see/pull/197)
- Offer to initialize a Git repository from **Working Copy** when the opened folder is not one yet. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#216](https://github.com/wibus-wee/see/pull/216)
- Use SourceKit-LSP for Swift code navigation and diagnostics. — by [@wibus-wee](https://github.com/wibus-wee) in [#212](https://github.com/wibus-wee/see/pull/212)
- Open a searchable current-file symbol picker from the Jump Bar with Ctrl+6. — by Wibus Wu
- Browse the Outline as a collapsible symbol tree, with an optional Group by Type mode that nests Go methods under their receiver type. — by Wibus Wu
- Ring when an agent finishes in a terminal: a toast and alert sound while the window is focused, or an audible notification when it is not. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#193](https://github.com/wibus-wee/see/pull/193)

### Changed

- Browse Settings by category in the sidebar, with separate panes for Code Intelligence and Beta Features; panes use material sections, interactive previews, and navigation motion. — by [@wibus-wee](https://github.com/wibus-wee) in [#208](https://github.com/wibus-wee/see/pull/208) and [#215](https://github.com/wibus-wee/see/pull/215)
- Give success, note, and failure toasts a consistent glass-pill look with type badges across all windows. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#214](https://github.com/wibus-wee/see/pull/214)

### Fixed

- Apply mouse-wheel and trackpad scroll settings and the option to dim unfocused panes in the tabbed terminal. — by [@wibus-wee](https://github.com/wibus-wee) in [#206](https://github.com/wibus-wee/see/pull/206)
- Keep terminal bells visible as in-app toasts when the window is focused, even with desktop notifications off. — by [@QuentinHsu](https://github.com/QuentinHsu) in [#193](https://github.com/wibus-wee/see/pull/193)
- Fit toolbar controls in narrow windows. — by Wibus Wu

## 0.3.15

### Added

- Open Git Log from the toolbar or with Cmd+Shift+L.

### Changed

- Render toasts as glass pills with a circular close button, fading in and out.
- Show errors as self-dismissing toasts that stay longer when they carry a recovery action such as Retry or Review, instead of a persistent banner.

### Fixed

- Deliver Escape, Home, End, and the macOS editing chords (Cmd+←/→, Cmd+Delete, Shift selection) to the program running in the terminal.
- Paste clipboard images and copied files into agent CLIs: an image pasted alone attaches as the image rather than a stale path, and copied files paste as quoted paths.
- Keep one lane per hash in the Git history graph.
- Show the hammer icon on the Tasks panel tab.

## 0.3.14

### Changed

- Restore the previous bottom terminal panel as the default, with terminal rows and actions in the right strip; the rebuilt tabbed terminal panel remains available after enabling New Terminal Panel in Settings → Beta Features.

### Fixed

- Keep a navigator moved into the right Inspector pane available as its own tab, preserve it across sessions, and move it back when its primary sidebar tab is chosen.
- Remove the repeated terminal title and extra bordered card around a single terminal in the experimental terminal panel.
- Return keyboard focus to the project outline after committing or cancelling an inline rename, so arrow keys keep moving file selection.

## 0.3.13

### Added

- Rebuild panel terminals as tabs and split cards, with drag reordering, renaming, context menus, busy and attention indicators, split right/down, zoom, directional focus, numbered tab switching, clear, close, and restored layouts.
- Drag navigator views such as Outline from the left sidebar into the right Quick Help/Inspector pane, including onto the Inspector button while the pane is closed; moved views persist in the workspace session.
- Browse large files in hexadecimal through lazily loaded windows, including files too large for the editor, with search and copying of selected bytes.
- Delete local branches, tags, and remote branches from the Git sidebar, and discard every unstaged change under a folder after confirmation.

### Changed

- Show success and informational events in self-dismissing toasts while errors stay in a persistent banner with counts, dismissal, and recovery actions such as Retry or Review; server and watching states remain in the toolbar.
- Reorganize Git working-copy sections with consistent typography, independently collapsible staged, unstaged, and conflicted groups, repository grouping, and modal confirmation for destructive actions.
- Write editor saves, search edits, language-server file edits, and configuration changes through atomic staging so failures do not publish partial files.
- Open Quickly now says when the file listing reached its cap instead of implying the list is complete.

### Fixed

- Keep the project navigator still when the revealed file is already visible instead of centering it on every file switch.
- Keep keyboard focus in the project navigator after preview clicks so arrows and Enter renaming keep working, and make rename and new-entry input text readable on selected rows.
- Canonicalize file identity across case, Unicode spelling, watcher, diagnostic, session-restore, and language-server boundaries so one physical file no longer splits into duplicate tabs; confined workspace paths reject volume escapes and unsafe trailing-dot or trailing-space components.
- Detect file changes while saving with content-strength conditional publishes, preventing a same-size, same-timestamp replacement from being silently overwritten while still allowing identical rewrites.
- Preserve broken or newer configuration files with timestamped backups, keep unknown keys on write-back, and surface configuration problems instead of silently resetting them.
- Redact configured secrets from external tool and language-server stderr before logs are trimmed, classify denied workspace executables, and recover language servers from crash loops with explicit restart affordances.
- Apply language-server code actions only when the document still matches the version for which the edit was computed.
- Keep search results fresh when file listings change mid-scan, stop retry loops after scan failures, and verify local-history snapshot digests before their contents can be restored.
- Prevent hex view refreshes from wedging lazy pages, avoid reading oversized Markdown link targets into memory only to reject them, and keep copy and search consistent when files change mid-read.

## 0.3.12

### Added

- Open and edit VS Code `.code-workspace` files with multiple folders after enabling Multi-root Workspaces in Settings → Beta Features; root names, exclusions, search, language servers, Git repositories, watchers, and restored sessions follow each workspace folder.
- Manage unfinished features in Settings → Beta Features, including experimental Sidebar Vibrancy with a choice of system materials.

### Changed

- Show the same commit subject, body, co-authors, hash, refs, signature key, and file diffs in commit tabs and Git Log, with folding and the whitespace preference in both places.
- Fit Git Log columns to their content, keeping long branch names, authors, hashes, and timestamps readable.

### Fixed

- Keep editor groups opaque over the window material, so split editors do not show the desktop or windows behind them.

## 0.3.11

### Added

- Discover nested Git repositories in immediate child folders when enabled; Changes can group their files with repository-scoped diffs, staging, discarding, and commit composers while Files and Search stay rooted at the workspace.
- Switch working-copy changes between a collapsible folder tree and a flat list, with section-level stage, unstage, and confirmed discard actions.
- Merge project windows into native macOS window tabs with Window → Merge All Windows while keeping each project's editor state separate.
- Choose whether full-file diffs fold unchanged lines, from the diff toolbar or General settings.

### Changed

- Resize Call Hierarchy's source preview and call list with a draggable divider.
- Use the desktop portal file chooser on Linux when available, while preserving explicit `GTK_USE_PORTAL` settings.

### Fixed

- Keep the current Jump Bar symbol visible on deep paths; collapsed crumbs move into an overflow menu in narrow panes.
- Replace transient previews without loading flashes or layout jumps, keeping the outgoing preview visible until its replacement is ready.
- Remove mixed-language and untranslated copy across the Git sidebar, commit views, dates, link actions, empty states, and tab commands.

## 0.3.10

### Added

- Open an editor context menu for navigation, symbol actions, formatting, editing, history and comparison, copying, and sharing.
- Use the Regex Playground as a movable, resizable floating window that can span editor panes and remembers its geometry per workspace.
- Copy host permalinks from commit file diffs and revision comparisons, pinned to the commit being read; lines selected on the diff's new side become the link anchor.

### Changed

- Lead workspace trust prompts with the decision, explain what language servers may do, and make inspector tabs and empty states clearer.

### Fixed

- Keep inlay type and parameter hints anchored through edits instead of letting them vanish or drift while the language server catches up.
- Correct Git log details: show incoming and unpushed arrows only on genuine mainline commits, count the full history exactly, keep Load More clear of rows, middle-truncate long tags, and back off automatic fetches while offline.
- Give icon-only controls, toggles, fields, placeholders, menus, and tips localized accessible names and states.

## 0.3.9

### Added

- Hover a line's trailing inline blame to see the commit author, date, message, and hash in a quiet Quick Help-style card; choose the hash to open the commit in Git Log. The card also works in plain-text files and untrusted workspaces.
- Find commands in the palette by their stable dotted id or English name in any UI language, and see the dotted id under each command title.

### Fixed

- Select and preview the chosen call when clicking a row in Call Hierarchy.
- Show the editor's Cmd-hover link immediately while holding Cmd, rather than waiting for a language-server hover response.
- Keep inlay type and parameter hints visible while scrolling instead of flickering off until each new language-server response.
- Apply the editor line-height preference to row layout, including after preference resets and across workspace windows.
- On Linux, show the launcher when See starts from the desktop and avoid quitting the app when switching projects from the titlebar menu.

## 0.3.8

### Added

- Follow relative links in Markdown previews and Cmd+click links in Markdown source, opening the target file at the line or heading named by the fragment.

### Changed

- Use a clearer glass material for popovers and drawn picker menus, so content behind them reads through.
- Show file-type icons in the editor language menu.
- Configure wrapping for all languages in a single per-language list in Editor settings.
- Flatten inspector sections into Xcode-style rows separated by hairlines instead of boxed cards.

### Fixed

- Keep navigator icons at fixed spacing in narrow sidebars; the selector scrolls horizontally without a visible scrollbar.

## 0.3.7

### Added

- Get language-server completions as you type or request them with Ctrl+Space, including property suggestions and candidate details. Prefix edits refresh suggestions; unsupported snippets, commands, additional edits, and incompatible replacement ranges are omitted rather than partially applied.
- Detect document languages from filenames and content and choose a language from the editor status bar; manual selections remain in effect through edits, reloads, saves, and renames.
- Configure soft wrapping by language in Editor settings. Default follows the global Wrap Lines setting, while Wrap and Don't Wrap override it.

### Changed

- Streamline the Git sidebar with compact Working Copy/Repositories selectors, flat Git-ordered change lists, and single-line stashes. Keep the commit composer in one pill with its inline action, prioritize filenames before directory paths, and show full paths—including both sides of renames—in comparison tooltips.

### Fixed

- Show signature help in a content-sized popup, keep the active parameter current, and suppress it in nested object or array literals and callback bodies.
- Refresh completion suggestions after Backspace and IME composition commits. Resolve completion details even when documentation and label details are already present, preferring the resolved main detail while retaining the label-detail fallback when no main detail is returned.
- Refresh wrapping preferences after a document's first save, apply them to CMake patch diffs, and update cached inline Git previews when language-specific preferences change.

## 0.3.6

### Fixed

- Fix editors cached inside popups and panels — code previews in the pinned references list and call hierarchy, Peek Definition, the merge-conflict panes, the regex playground sample, and the workspace search-and-replace editor — keeping the old appearance after the system or chosen theme changes, so they could draw light inside a dark window (or the reverse) until reopened.

## 0.3.5

### Added

- Reveal the active file in Project Navigator from the keyboard, command palette, or tab menu; the command opens Files, clears its filter, expands the file's folders, and selects it.
- Show whitespace characters in the editor and highlight occurrences of the symbol under the caret, with a stronger tint for writes when the language server distinguishes them.
- Maximize the focused editor in split layouts, change editor font size with commands, and move to the next or previous method.
- Keep enclosing declarations pinned while scrolling and configure an editor page guide.
- Read documentation comments inline with code, emphasis, links, and parameter labels. Move the caret into a comment to edit its source, or disable Render Doc Comments in Editor settings or with Toggle Reader Mode.
- Browse Type Hierarchy with expandable Supertypes and Subtypes trees, code previews, and navigation for language servers that support it.
- Save Find navigator queries, edit workspace search results in place, and open file symbols from Open Quickly with `file@symbol`.
- View workspace diagnostics in the Problems navigator.
- Navigate repositories and use commit actions in the Git navigator; stage or unstage selected hunks and lines, and discard a change from its preview.
- Compare files against past commits in Code Review and ignore whitespace in diffs.
- Resolve merge conflicts in See's native conflict editor.
- Create and browse Git stashes, then apply or drop them, including stashes with staged, unstaged, and untracked changes.

### Changed

- Improve file search and editor scrolling in large workspaces.

### Fixed

- Fix first-run issues involving F12 navigation, unsaved-file close prompts, cloning, trust handling, and command-palette use with split editors.

## 0.3.4

### Added

- Test regular expressions in an inline playground with sample text, match and capture inspection, and a railroad diagram. The playground uses Go / RE2 and reports unsupported JavaScript flags and features without changing source code.
- Preview hex, RGB(A), and HSL(A) color literals with inline swatches; click a swatch to compare the color against light and dark backgrounds.
- Browse local file history in a diff tab and restore selected changed lines with click and Shift-click. Recovery preserves other edits, does not save automatically, and can be undone in the source editor.
- Preview a branch's three latest commits and affected open files from the toolbar branch picker before switching. Comparisons use committed files and mark unsaved buffers without changing the current branch.

### Changed

- Hold Option on macOS or Ctrl+Alt on Windows/Linux to reveal parameter-name hints from the language server; release the keys to hide them. Parameter hints remain available independently of the type-hint preference.

## 0.3.3

### Changed

- Parameter Help now defaults to On Trigger: the signature strip appears only on Control-Shift+Space instead of whenever the caret rests inside a call, matching Xcode's opt-in behavior; Always remains available in Settings.

## 0.3.2

### Added

- Xcode-style inspector tabs on the right: a segmented strip switches between a File inspector (identity, info, location, text settings, Git status), a History inspector (recent commits touching the file), and Quick Help.
- Semantic highlighting from the language server, layered over the tokenizer — calls, types and enum members color by meaning where the server supports it.
- Cmd+click document links: imports, URLs and file references offered by the language server open the file or the browser.
- Code actions: a lightbulb menu offers the fixes and refactorings a server provides and applies their workspace edits.
- Rename a symbol across the workspace with F2, previewed through the language server.
- Format Document and Format Selection through the language server.
- Expand Selection / Shrink Selection step through the syntax ranges the server reports.
- Fold ranges come from the language server when it provides them.

### Fixed

- A race in the app scheduler that could drop or reorder posted work.

## 0.3.1

### Fixed

- Keep the Welcome window's action list from overflowing onto the "Show this window when See launches" checkbox, and keep its recent-folder rows clear of the window buttons on Linux and Windows.
- Move the inspector toggle from the jump bar to the toolbar, tighten the jump bar's right-side buttons so their hover background stays inside the bar, and center the symbol kind letters in their chips.
- Show a chevron separator after the reading pin's collapsed "…", matching the jump bar.

### Removed

- The "Filter folders" field on the Welcome window.

## 0.3.0

### Added

- Follow the symbol around the cursor in the jump bar, Xcode style: each segment is a menu of its siblings, with Show Document Items (Control-6) and Show Group Files (Control-5) on the keyboard.
- Show a minimap of the file beside the editor, toggleable in Settings.
- Switch between a file and its counterparts, Xcode style.
- Quick Help for the symbol at the caret, plus a persistent Quick Help inspector that follows the caret and pins documentation.
- Pin a references list into a References panel that keeps it across files.
- Edit All in Scope renames every occurrence of an identifier in its scope.
- Signature help at the call site shows the current parameter as you type.
- Inlay type hints for the visible lines.
- A reading-position pin naming the declaration enclosing the caret.
- Browse incoming and outgoing calls in a Call Hierarchy panel.
- Compare the working tree against a base branch from the Git navigator, with per-file diffs and Viewed checkboxes.
- Fold unchanged stretches of a diff into expandable "N unmodified lines" separators, in working-tree diffs, comparisons, peeks and file diffs.
- Group changed files by kind — code, tests, docs, generated — with low-value groups folded.
- Nest related files in the tree (component and its tests, styles, stories) using the vscode-file-nesting-config rules.
- Show running work in the toolbar — a task, a workspace find or a starting language server — with a spinner, its name and a stop button.
- Step through a file's uncommitted changes with Next/Previous Change in file tabs, not only in diffs.
- Reveal in Navigator, Copy Path, Quick Look and Show in Finder/Explorer from the tab context menu; New Terminal Here and Open in External Terminal Here from folder rows.
- Reopen closed tabs and restore terminals across sessions.
- Set notification preferences in Settings.
- Line bookmarks with gutter marks and a Bookmarks navigator panel.
- Open Quickly and Ctrl+Tab order files by most recently used.
- File-scoped Git log, jump-to-commit commands and commit row actions in History.
- Filter projects and clone repositories on the Welcome window.
- Configure additional language servers in config.json.
- `see` CLI flags for opening a diff, reading stdin and forcing a new window.
- Middle-truncate long names — files, branches, breadcrumbs, tabs — instead of clipping them.

### Fixed

- Go Back and Go Forward reuse a tab already open in another editor group instead of opening a duplicate.
- Drop the minimap shortcut that collided with Show Problems off macOS.

## 0.2.5

### Added

- Find and replace text in the current file with Replace in File, or across the workspace from the Find navigator with per-match previews and a confirmed Replace All.
- Browse, filter and jump to the current file's symbols in the Outline navigator.
- Go to Implementation and Go to Type Definition from the editor through the language server.
- Fold and unfold code by block, recursively, by level or all at once, optionally fold imports when opening a file, and keep folds across sessions.
- Show the current line's Git blame beside the code and reveal its commit in Git Log; turn inline blame off in Settings or from the command palette.
- Show errors and warnings at the end of their lines with a subtle line tint; turn inline diagnostics off in Settings.

### Fixed

- Stop console windows from flashing on Windows when See runs Git, language servers, search and other tools.
- Open the Welcome window when See starts on Windows, and install the `see` shell command as a launcher that works from PowerShell and Command Prompt.
- Install ripgrep on Windows when its release publishes CertUtil-format checksum files.
- Show relative dates in Git blame and the branch picker in the selected language.

## 0.2.4

### Added

- Preview local videos with native playback controls, and open saved files in Quick Look from the macOS file navigator.
- Create untitled text files with Cmd+N, including from the Welcome screen.

## 0.2.3

### Added

- Browse Git history in an aligned branch graph table with separate branch or tag, graph, commit message, author, date and hash columns; filter commits, load older history and horizontally scroll dense graphs.

### Fixed

- Keep remote Git status current by fetching when a repository opens and periodically afterward, so incoming and outgoing counts refresh without a manual fetch.
- Show upstream-only commits in History and Git Log with incoming and outgoing markers, and refresh history when external pushes, fetches or tags change repository refs.

## 0.2.2

### Fixed

- Match Quick Open queries against directories and filenames independently, preserve directory order in path queries, and highlight matching folder names.
- Report file-discovery failures instead of showing partial results as a successful scan.
- Preserve newly edited text during bulk tab-close confirmation, and close saved untitled tabs correctly after Save As.
- Transfer keyboard focus correctly between text, Markdown, image, diff, hexadecimal and empty editor groups.

### Added

- Jump to a line or column with Ctrl+G, search declarations in the current file with `@` in Open Quickly, and navigate current-file diagnostics with F8 or Shift+F8.
- Browse and filter diagnostics from open workspace files in the Problems navigator with Cmd+Shift+M.
- Run Go build and test tasks in trusted workspaces, stop running tasks, and jump to source locations from their output.
- Close other, right-hand or saved tabs from tab context menus, cycle editor groups with F6 or Shift+F6, and move the active tab to the next editor from the command palette.

## 0.2.1

### Added

- Use See in Simplified Chinese, including the command palette and language settings.
- Highlight CMake files and use clangd or cmake-language-server for code navigation and diagnostics in trusted folders.
- Install or uninstall the `see` shell command from Settings.
- Hide selected file and folder names in the project navigator; `.DS_Store` is hidden by default.

### Fixed

- Dim navigator entries based on Git ignore status, and exclude hidden names from navigator filtering.

## 0.2.0

### Changed

- See has a new app icon and refreshed visual identity.

## 0.1.18

### Added

- Open Git history in a dedicated log tab, filter commits, and view a commit's file diffs together.
- Added a project website with features, installation information, and download links.

## 0.1.17

### Added

- Open recent projects from the macOS Dock menu.
- Stage or unstage all Git changes from the Changes header.

### Fixed

- New windows show the Welcome screen instead of an empty editor.
- Shift-click selects a range of Git changes, and selections survive status refreshes.

## 0.1.16

### Fixed

- Closing Welcome without a folder no longer leaves an empty editor window open.
- Files dropped onto the macOS Dock icon open as files, and folders open as projects.
- Folderless windows no longer show a navigator button without a sidebar.
