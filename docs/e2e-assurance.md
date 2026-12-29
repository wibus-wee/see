# E2E assurance model

This document is See's architecture-derived, journey-centric E2E assurance
model. It defines what must be proven about the product, where the proof can
live, and how interaction latency should be observed. It is not generated
from the current test suite, and it is not a deterministic test implementation.

A **journey** is a multi-link user outcome that crosses at least one real
state boundary: memory to disk, UI thread to background work, one window to
another, See to Git or a language server, a running process to a restarted
process, or a user decision to a destructive mutation. A visible page or a
single control state is component coverage, not an E2E journey.

## Principles

1. Derive coverage from the product's architecture and state ownership. The
   existing suite is evidence, not the coverage model.
2. Prioritize journeys that can lose user data, apply work to the wrong
   namespace, resurrect stale asynchronous results, leak processes, or make a
   destructive operation ambiguous.
3. Treat restart, crash recovery, cancellation, external mutation, offline
   operation, and destructive confirmation as part of the journey, not as
   variations to add later.
4. Separate exploratory agent runs from release evidence. Exploration may use
   a model; a release gate must explain exactly why it passed.
5. Treat performance as an observed user-action boundary. A slow but correct
   journey is still a product regression when the user cannot tell that the
   action was accepted.

## Verification layers

See has no web view, so the frontend-web mapping of Vitest, Browser Mode,
Playwright, and axe does not apply literally. The equivalent layers are:

| Layer | What it can prove | What it cannot prove |
| --- | --- | --- |
| Go package and MyGo harness tests | State-machine behavior, command ownership, buffer correctness, exact asynchronous handoff, rendered native view model without an OS window | Real window lifetime, native dialogs, OS file events, process singles, terminal rendering, updater behavior, end-user latency |
| Live app driven through MyGo automation | Cross-platform real-process UI journeys using the app's stable keys, native input, snapshots, screenshots, and settle signals | Kernel/package installation, some OS permission prompts, hardware/desktop variability |
| Native smoke matrix | Packaging, first launch, shell command installation, single-instance handoff, updater, file dialogs, filesystem watchers, real shells, platform integration | Broad product coverage on every commit |
| Agent exploration | Missing oracles, surprising routes, UX defects, repro hypotheses, bug-bash evidence | Deterministic release truth by itself |
| Performance observer | User action to observable response, latency attribution, baseline drift, regression evidence | Functional correctness by itself |

The driver of record for live See journeys should be MyGo automation unless a
specific OS boundary excludes it. See already contains the `e2e`-tagged
automation plugin. A build made with that tag exposes the app's own element
keys on macOS, Linux, and Windows, while release builds strip the inspector
and leave the endpoint out. This matters when evaluating external E2E
systems: See does not need a generic screen-scraping driver as its first
automation primitive.

## State ownership map

| Namespace | Owner and source of truth | Lifetime, invalidation, and cross-boundary risk |
| --- | --- | --- |
| Process, windows, and project routing | `internal/app/main.go` and `project_manager.go`; MyGo owns native windows, See owns the project list and active project | Single-instance handoff, system open-file events, window focus, multi-window quit approval, window destruction, and menu rebuilding can route an action to the wrong project or drop a dirty-document prompt. |
| Workspace identity and session | `internal/workspace` path identity; `config.Config.Workspaces`; `App.workspaceID`, `root`, `realRoot`, folder list, generation, and workspace context | Canonical spelling, symlinked roots, case/Unicode folding, `.code-workspace` identity, workspace switches, stale async results by generation, restored layout, terminal panel state, bookmarks, and multi-root folder changes. |
| Trust and privileged execution | `Config.Trusted`, `App.trustAsk`, `afterTrust`, and workspace enforcement | Trust gates language servers, tasks, and PR review. Approval must resume exactly the deferred action; revocation must stop running servers across windows without breaking unrelated windows. |
| Documents and buffers | `App.docs`; `editor.Buffer`; `doc.diskText`, kind, untitled, lossy, video/image/hex state | Dirty state, file kind, read-only lossy decoding, external disk writes, document close, rename identity, shared buffers across splits, and exact byte preservation are user-data boundaries. |
| Drafts and crash recovery | User-cache draft files and recovery records; serialized per document by `draftCache` | Untitled documents, unsaved saved-files, in-flight cache writes, Save As races, discard approval, process death, and equal-to-disk cleanup must never resurrect discarded text or lose newer edits. |
| Atomic persistence | `internal/atomicfile`, `internal/fileobs`, save conflict checks | Save, Save As, settings, local history, review state, and tool installation cross a staging-to-rename boundary. Conflict detection is digest-based and best-effort near rename; tests must treat it as a race boundary, not a trivial write. |
| Editor layout and tabs | `layout`, `group`, tab order, preview tab, closed-tab stack, editor positions/folds, diff/markdown tab specs | Splits share document buffers but have independent view state. Restoring sessions, moving tabs, closing groups, reopening closed tabs, and Markdown/diff tab identity must not duplicate or lose a buffer. |
| Local history | `internal/localhistory.Store` plus per-document debounce/checkpoint state | Writes are asynchronous and lossy by design. Captures must survive restart, respect file eligibility, preserve useful checkpoints, and finish before test or app teardown without recreating deleted directories. |
| File tree, watcher, and quick file index | `App.tree`, directory state, watcher cancellation, quick-open file list | External builds and atomic saves produce replacement events. Rename-by-watcher is close+open identity, not continued document identity. Workspace switches and watcher errors must invalidate stale events without dropping dirty buffers. |
| Find and workspace replace | `findState` query/options, search sequence, cancellation, streamed batches, saved queries in config | Typing cancels older searches; results must carry the query generation. Replace All writes many files, skips dirty or stale matches, cannot be editor-undo, and must make partial completion visible. |
| Navigation and language intelligence | `nav.History`, navigation sequence/cancellation, language-server clients, server epochs, diagnostics versions | Language servers are external processes. Trust, install, removal, crash, document close, rapid editing, and server replacement make stale replies dangerous. Diagnostics and navigation must be tied to document version and server generation. |
| Git repository state | `gitState` repository selection, working copies, metadata/worktree watches, refresh timers, busy/syncing/offline state | Nested repositories, multi-root workspaces, worktrees, external Git commands, fetch cadence, offline backoff, branch switching, and refresh replacement can apply a baseline or selection from the wrong repository. |
| Git destructive operations | Git index/worktree plus open document baselines | Stage, unstage, partial-stage, discard, conflict resolution, stash, branch switch, and worktree removal are destructive or index-mutating. Confirmations, busy state, exact path/root scope, and dirty open buffers define the safety contract. |
| GitHub pull-request review | `prreview` remote data plus local `reviewstate` drafts/viewed state | Review scope, previous head, stale drafts, resolve/reopen mutations, publish failure, cancellation, reload, and restart persistence cross local/remote ownership. Local drafts must not be silently moved or lost. |
| Terminal panel | `termPanel` tabs, split tree, terminal processes, callbacks, focus, session layout | Terminal callbacks arrive from goroutines after panes close. Process exit, workspace close, library load failure, paste/clipboard policy, bell/notification, restart layout restoration, and split focus are lifecycle boundaries. |
| Tasks | `taskRun`, task output, process context, workspace cancellation | Only one Go task runs per window. Output is bounded; source links navigate into editors; Stop and workspace close must cancel the real child process, not merely update status text. |
| Settings and integrations | `config.Config`, beta migrations, tool installers, shell command, updater, WakaTime, appearance/language | Settings are shared across windows and versions. Corruption backup, unknown-key preservation, beta graduation, failed atomic save, install/remove races, checksum rejection, secret handling, and cross-window application are release-critical. |
| Preview and media resources | Document kind-specific state: Markdown preview, image, video player, hex view | Hidden videos pause, split video positions stay independent, closing views release native players, hex reads disk rather than unsaved buffers for saved files (an untitled draft pins a snapshot of its buffer), and Markdown preview follows the live buffer. |

## Priority meaning

| Priority | Meaning |
| --- | --- |
| P0 | Can lose or corrupt user data, mutate the wrong repository/file, leak a privileged process, or make recovery ambiguous. These journeys define release confidence. |
| P1 | Can strand the user, lose significant time, expose stale information as current, or break a core workflow across restart/cancellation. |
| P2 | Important product polish or narrower integration risk; automate after P0/P1 evidence exists. |

## Lifecycle fusion audit

Lifecycle coverage is deliberately fused into the journeys instead of being a
separate checklist of artificial states. When a journey is implemented or
audited, its row below names the lifecycle dimensions it must retain; removing
one makes it a narrower test, not the same journey.

| Lifecycle dimension | Required meaning in See | Principal journeys |
| --- | --- | --- |
| Open/create | Open real folders, files, workspaces, untitled drafts, previews, terminals, reviews, and tool processes through the user's entry point | J01–J03, J05, J11–J14, J17, J20 |
| Edit/mutate | Change buffers, Git index/worktree state, settings, review drafts, terminal processes, and external files while ownership is clear | J01–J02, J06–J10, J13–J15, J17 |
| Save/persist | Cross an atomic or versioned persistence boundary and prove what restart means | J01–J04, J06, J08, J13–J15 |
| Cancel | Cancel dialogs, loads, searches, tasks, server work, sync, and destructive confirmations without hidden partial effects | J04, J06–J07, J09–J11, J13, J16, J18–J19 |
| Crash/restart | Kill or close real processes and recover only the state the product promises | J01–J04, J08, J11–J13, J20 |
| External mutation | Let builds, other editors, Git commands, servers, remotes, or the OS change state while See is running | J01, J05, J07, J09, J11, J13, J18–J19 |
| Destructive action | Make scope, confirmation, cancellation, partial completion, and irreversibility explicit | J04, J06–J08, J13–J15, J20 |
| Cross-window/cross-process | Prove routing and ownership across windows, CLI invocations, child processes, servers, and the single app instance | J04–J05, J09–J12, J15, J20 |
| Offline/failure/recovery | Surface failure honestly, preserve local state, backoff or retry as designed, and recover without duplicate noise | J09–J10, J13–J15, J17, J19–J20 |
| Teardown/dispose | Release panes, servers, tasks, watchers, players, and processes without late callbacks resurrecting state | J09–J12, J17–J18, J20 |

## Journey catalog

The journeys below are framework-neutral. They are written as user outcomes,
not as prescriptions for locator or model use.

### J01: Dirty edit, external conflict, crash recovery, and local history

**Risk:** P0. **Namespaces:** documents, atomic persistence, drafts/recovery,
local history, file watcher.

1. Open a text file in a workspace, edit it without saving, and have another
   tool write the same path.
2. Attempt Save; cancel the conflict resolution rather than overwriting.
3. Kill the app without a clean quit, relaunch the same workspace, and inspect
   the recovered document.
4. Resolve the conflict explicitly, then inspect local history.

**Observable oracle:** the external bytes are never silently overwritten; the
recovered buffer contains the user's newer edits; the conflict remains explicit
until the user chooses; the final disk bytes match only the chosen resolution;
local history preserves useful pre-conflict and post-resolution snapshots.

**Performance boundary:** Save command → dirty marker clears or conflict UI
appears. Attribute input dispatch, conflict observation, staged write, publish,
postback, and repaint separately.

### J02: Untitled draft survives restart and Save As does not lose newer edits

**Risk:** P0. **Namespaces:** untitled documents, draft cache, recovery,
session, atomic persistence.

1. From the welcome or folderless state, create an untitled document and type
   content.
2. Close its window and cancel the unsaved-changes prompt once, then kill the
   process.
3. Relaunch, confirm the draft returns, and start Save As.
4. While the save panel or save operation is still in flight, type newer text.
5. Complete Save As, continue editing, and restart cleanly.

**Observable oracle:** the untitled identity is restored exactly once; the
first Save As writes the snapshot it was given but newer edits remain dirty;
the draft cache is removed only after the document is safely saved or
explicitly discarded; no duplicate untitled recovery tab appears in another
window.

**Performance boundary:** New File command → editable empty buffer accepts the
first keystroke; Save As completion → tab identity and dirty state settle.

### J03: Split-editor session restores shared buffers and independent view state

**Risk:** P0. **Namespaces:** layout/groups, documents, session, Markdown and
diff tabs, bookmarks, terminal layout.

1. Open several files in horizontal and vertical splits, including the same
   file in two groups.
2. Scroll and fold differently in each view, open a Markdown preview and a
   restorable Git diff tab, place bookmarks, arrange terminal tabs/splits, and
   choose a non-default navigator layout.
3. Quit cleanly, relaunch the workspace, activate the restored views, and edit
   the shared file in one split.

**Observable oracle:** tab order, active tab, focused group, cursor positions,
folds, preview state, bookmarks, navigator state, and terminal layout match the
saved session; both views of the shared file observe one buffer while retaining
independent positions; no ephemeral local-history or revision tab is restored
as a normal document.

**Performance boundary:** process launch → first restored frame → all restored
editors accept input. First visible restoration and asynchronous settling are
separate measurements.

### J04: Multi-window quit asks once per real dirty document

**Risk:** P0. **Namespaces:** process/project routing, documents, recovery,
destructive cancellation.

1. Open two project windows and one folderless window, each with dirty files.
2. Quit the app. In the first prompt choose Cancel; verify the app remains
   alive and no other prompt consumes the same document version.
3. Quit again; save one document, discard another, and allow the rest.
4. Reopen the workspaces.

**Observable oracle:** each dirty document is presented once per buffer
version; Cancel stops the entire quit; Save and Discard affect only their own
documents; focus moves to the window being asked about; recovery records match
the user's final choice rather than the intermediate prompt state.

**Performance boundary:** Quit action → first relevant window focused and its
prompt visible; final approval → all windows close.

### J05: Logical path identity survives symlinks, atomic replacement, and second-instance routing

**Risk:** P0. **Namespaces:** workspace identity, document identity, process
routing, language-server path mapping.

1. Open a workspace through a symlinked or differently spelled path.
2. Open a file in it, start the app again through `see` with a file path that
   reaches the same workspace through the real path.
3. Let a language server report the real path, and navigate from it.
4. Have an external tool atomically replace the file, then rename the file
   through See and watch the tree update.

**Observable oracle:** the second launch focuses or reuses the correct window
instead of duplicating the project; language-server paths map to the logical
open document; internal rename continues document identity; external atomic
replacement is treated as close+open identity and never merges the replacement
with unsaved edits.

**Performance boundary:** `see` invocation → existing window focused and file
visible; external replacement event → tree/editor state settles.

### J06: Workspace search cancellation and Replace All protect dirty and stale files

**Risk:** P0. **Namespaces:** find state, ripgrep process, documents, atomic
persistence, saved queries.

1. Type a workspace query quickly enough that earlier searches are cancelled,
   and open one streamed match before completion.
2. Edit that file in the editor without saving, and have another match become
   stale on disk.
3. Preview replacement, confirm Replace All, then rerun the same saved query
   after restarting See.

**Observable oracle:** old ripgrep processes do not append results to the new
query; the result list names truncation/failure honestly; Replace All writes
only eligible files, skips dirty buffers and stale matches, reports partial
completion, and does not pretend editor undo can revert workspace replacement;
the saved query restores all match options and filters.

**Performance boundary:** query commit → first result batch visible → final
statistics or cancellation acknowledged; Replace All confirmation → first
visible progress/completion summary.

### J07: Stage and discard apply to the selected repository, worktree, and exact paths

**Risk:** P0. **Namespaces:** Git repository selection, working copies,
worktrees, open document baselines, watcher refresh.

1. Use a workspace containing nested repositories and at least one worktree.
2. Modify the same relative path in more than one repository or checkout.
3. Select several changes across staged/unstaged sections, cancel the first
   destructive confirmation, then confirm discard for one scoped selection.
4. Stage exact hunks or lines in another file while external Git activity
   refreshes metadata.

**Observable oracle:** the confirmation names the destructive scope; Cancel
changes nothing; discard uses the baseline of the checkout that owns the row;
partial staging moves exactly the selected lines; busy state prevents duplicate
mutation; refreshed decorations/counts reflect the correct repository and no
other checkout's baseline.

**Performance boundary:** filesystem or metadata event → status rows/counts
visibly converge; stage/discard click → row state settles or confirmation
appears.

### J08: Conflict resolution is explicit, staged, and restart-safe

**Risk:** P0. **Namespaces:** Git merge state, conflict view, documents, index,
session.

1. Create or open a repository with conflicted files.
2. Open a conflict, compare Current and Incoming, choose different resolutions
   for different conflict blocks, and edit the result manually.
3. Save & Stage, then inspect the working tree, index, editor dirty state, and
   conflict navigator.
4. Restart before committing and verify the merge state and resolved file.

**Observable oracle:** unresolved choices remain visibly unresolved; Save &
Stage writes the exact resolved text and stages only that file; manual edits
are not overwritten by the conflict model; binary/deletion limitations remain
clear; restart does not lose either the merge state or the staged resolution.

**Performance boundary:** conflict row activation → comparison usable;
Save & Stage → navigator/index state settles.

### J09: Trust, language-server lifecycle, and stale async results stay separated

**Risk:** P0. **Namespaces:** trust, language servers, document versions,
navigation cancellation, diagnostics ownership.

1. Open a supported source file in an untrusted workspace and invoke a server
   feature; approve trust once.
2. While the server starts, type rapidly and invoke definition/hover/completion
   in more than one file.
3. Restart or crash the server, remove/reinstall its tool, revoke trust, and
   close documents while responses are in flight.

**Observable oracle:** no server starts before trust; approval resumes only the
deferred action; responses from an old server epoch, old document version, or
closed document cannot navigate, insert completion, or publish diagnostics;
revocation stops owned servers; failures expose an actionable output/log path.

**Performance boundary:** server feature invocation → visible pending state or
navigation/hover/completion response, split into server start wait, request
round trip, UI postback, and render.

### J10: Go task output, navigation, and cancellation own the child process

**Risk:** P0. **Namespaces:** task process, workspace context, output buffer,
editor navigation.

1. Start Go Build or Test in a trusted workspace.
2. Click a file location in streaming output while the task is still running.
3. Start a second task, then stop the first and close the workspace while a
   child process is still emitting output.
4. Reopen and run the task to completion.

**Observable oracle:** only one task runs per window; output is bounded and
marked when truncated; source navigation lands on the intended byte position;
Stop and workspace close cancel the child process tree rather than only the
UI status; late output cannot mutate a new task or reopened workspace;
completion notification fires once with the real status.

**Performance boundary:** task command → Tasks panel visible → first output
byte; Stop click → cancellation status and process exit.

### J11: External watcher storms do not corrupt tree, search, or dirty documents

**Risk:** P1. **Namespaces:** file watcher, tree state, quick file index,
search, document identity, workspace generation.

1. Open a large workspace and several dirty files.
2. Have an external build create, delete, rename, and atomically replace many
   files, including ignored files and files inside nested Git repositories.
3. Switch or close the workspace while events are still arriving.

**Observable oracle:** tree expansion and selection survive where their logical
paths still exist; ignored files stay hidden; quick-open/search indexes do not
duplicate case/symlink aliases; watcher errors surface without marking the
whole tree empty; dirty buffers remain authoritative; events from the old
workspace generation cannot mutate the new one.

**Performance boundary:** first filesystem event → visible tree/status
convergence, measured separately for small change and build-storm fixtures.

### J12: Terminal tabs and splits own callbacks, focus, process exit, and restored layout

**Risk:** P1. **Namespaces:** terminal panel, process callbacks, focus,
session, clipboard/notification policy.

1. Open terminal tabs and split panes, rename a tab, run programs that print,
   change titles, ring the bell, paste text/files/images, and exit one shell.
2. Close a pane while output callbacks are in flight, zoom and focus another
   pane, then quit and restore the workspace.
3. Change terminal preferences and clipboard policy while terminals are live.

**Observable oracle:** process exit closes only its pane; late output does not
revive a closed pane; directional focus and tab zoom target the visible pane;
layout and names restore without promising process restoration; preferences
apply consistently to live and new terminals; clipboard prompts follow policy
and never paste the wrong data type silently.

**Performance boundary:** New Terminal → prompt usable; keypress in a focused
terminal → terminal repaint/output echo; workspace restart → restored panel
visible.

### J13: Pull-request review drafts survive restart but stale heads block publication

**Risk:** P1. **Namespaces:** PR remote state, local review state, trust,
network cancellation, editor/source navigation.

1. Open a PR review in a trusted checkout, switch between Full pull request
   and Since last review, and inspect files and outdated discussions.
2. Mark files viewed, write line-comment drafts, restart See, and return.
3. Let the PR head change or a draft anchor disappear, then attempt publish.
4. Simulate or use a network failure, cancel a load, resolve/reopen a thread,
   and publish valid feedback.

**Observable oracle:** returning reviewers start in the correct scope; viewed
state and drafts persist locally across restart; stale head or missing anchor
blocks publication without deleting drafts; cancellation cannot apply an older
load after a newer one; resolve/reopen is a distinct confirmed action; a
successful submit clears only submitted drafts.

**Performance boundary:** Review PR action → loading visible → diff interactive;
Publish click → success/failure state visible. Attribute GitHub API wait,
patch parsing, local state save, and UI postback.

### J14: Managed tool installation is atomic, checksummed, and server-generation aware

**Risk:** P1. **Namespaces:** settings/tools, language servers, external
processes, network/downloads, application data.

1. Install ripgrep, gopls, or TypeScript support from Settings.
2. Interrupt or fail a download/checksum/build, retry, and then remove the
   managed copy while its server is running.
3. Reopen a workspace that needs the tool and inspect server selection.

**Observable oracle:** one install job runs at a time; partial downloads never
become executable tools; checksum failure is visible and retryable where the
tool has a published checksum, and build/package failure is visible for the
others; removal stops the server before deleting its executable; post-install
and post-removal server selection uses the intended precedence and old server
replies cannot cross the epoch boundary; nothing is written into the user's
workspace.

**Performance boundary:** Install click → row state/progress visible → success
or actionable failure; server feature retry → first usable response.

### J15: Settings corruption, migration, and failed save never silently discard user intent

**Risk:** P1. **Namespaces:** config, beta lifecycle, trusted workspaces,
cross-window settings propagation.

1. Start with malformed, partly mistyped, unknown, and newer-version keys in
   the settings file.
2. Launch, inspect the degradation notice, change appearance/editor/terminal
   settings, and revoke or grant trust while several windows are open.
3. Make one settings save fail and then retry.
4. Downgrade/upgrade across beta graduation or retirement boundaries.

**Observable oracle:** valid and unknown keys survive; corrupted original data
is backed up before overwrite; a failed save preserves the previous file and
offers retry; explicit stable settings outrank graduated beta values; language,
appearance, editor, terminal, and trust changes reach every open window
without applying workspace-specific state globally.

**Performance boundary:** settings action → visible control state; successful
save → other windows visibly converge.

### J16: Navigation chains remain correct across edits, cancellation, and back/forward history

**Risk:** P1. **Namespaces:** navigation history, language intelligence,
editor positions, workspace symbols, quick open.

1. Use Open Quickly with path and line/column terms, jump to a definition,
   peek a second definition, open references/callers, and jump to a problem.
2. Edit the source while a request is in flight, cancel or change the caret,
   then use Back and Forward across groups and files.

**Observable oracle:** every navigation records the position it leaves once;
stale replies never move the caret; Unicode positions remain byte-accurate;
Back/Forward survives file close only according to its documented identity
rules; repeated jumps do not duplicate adjacent equal entries; cancel leaves
the user in the original position with no hidden pending navigation.

**Performance boundary:** navigation key/command → visible pending state →
destination caret and viewport settled; cancellation input → pending state
cleared.

### J17: Markdown, hex, image, and video previews preserve the correct source of truth

**Risk:** P1. **Namespaces:** document kind, preview resources, disk versus
buffer, split view state.

1. Edit Markdown without saving and open its preview beside the source.
2. Open the saved file's bytes as hex, compare them with the unsaved editor,
   select/search/copy a byte range, and close the hex view.
3. Open image/video files in splits, seek independently, switch away, close
   one view, and reopen.

**Observable oracle:** Markdown preview follows the live unsaved buffer; hex
shows disk bytes for saved files and never implies unsaved text is present,
while an untitled draft shows a snapshot of its buffer; selection/search
limits are honest; hidden videos pause and separate splits retain independent
positions; closing a view releases its player without affecting another view;
unsupported codecs produce retryable errors rather than a blank player.

**Performance boundary:** preview/hex open action → first meaningful frame or
explicit loading/error; video seek action → frame/time update.

### J18: Branch comparison and history remain truthful while lazy data loads

**Risk:** P1. **Namespaces:** Git history, branch comparison, repository
selection, diff tabs, cancellation.

1. Open a repository with many commits, branches, tags, renames, binary files,
   and working-tree changes.
2. Compare against local and remote bases, open files and commits, filter the
   log, load older commits, and switch repositories or close the tab while
   loading.
3. Change the working tree and refresh the comparison.

**Observable oracle:** comparison includes the intended merge base and current
working-tree state; filtering does not invent graph connectivity; Load More is
idempotent; binary/rename rows are represented honestly; stale base or repo
selection results cannot populate a newer view; open-file changes appear in
preview without switching branches.

**Performance boundary:** base selection → comparison first rows usable → full
metadata settled; commit selection → detail diff visible.

### J19: Fetch/pull/push surface offline failure and recover without duplicate notifications

**Risk:** P1. **Namespaces:** Git sync, network, remote refs, offline backoff,
notifications, history.

1. Open a repository with incoming and outgoing commits.
2. Fetch manually, then make the remote unreachable and wait for or trigger
   automatic fetches.
3. Restore connectivity, fetch, pull or push, and watch history/status update
   through metadata events.

**Observable oracle:** syncing state is exclusive and truthful; automatic
fetch stands down after proven offline failure while manual fetch remains
available; one user-visible failure does not become repeated noise; incoming
count notification only increases when new information arrives; external
pushes/fetches/tags refresh history without rewriting local files.

**Performance boundary:** Fetch/Pull/Push click → syncing indicator → counts,
history, or actionable error settled.

### J20: Packaged first run, shell command, updater, and single instance form one release journey

**Risk:** P0 for release packaging, P1 for everyday use. **Namespaces:**
packaging/installer, shell integration, process routing, updater, settings.

1. Install the platform package on a clean user environment and launch it.
2. Install the `see` shell command, open a folder and a file, invoke it again
   while See is running, then uninstall it.
3. Check for updates, attempt installation where the install location is not
   writable, and retry in a writable installation.

**Observable oracle:** first launch shows the intended welcome state; shell
handoff reaches the running instance; uninstall removes only launchers owned
by the running executable; development or unwritable installations explain why
self-update is unavailable; failed update never corrupts the currently running
installation; no second process steals the single-instance lock.

**Performance boundary:** package launch → first frame; `see` shell invocation
→ existing window focus; update action → actionable progress/result. These are
native smoke measurements per platform, not a single cross-platform number.

### J21: Accessibility and localization survive real navigation, not just static labels

**Risk:** P2. **Namespaces:** localization, focus, commands, accessible names,
window/navigation state.

1. Switch language and appearance with several windows open.
2. Navigate the welcome screen, file tree, editor, find results, Git conflict
   view, terminal panel, and settings using only keyboard/focus traversal.
3. Inspect accessible names and roles while opening dialogs, menus, toasts,
   and destructive confirmations.

**Observable oracle:** interactive elements keep meaningful localized names;
focus is visible and returns to a sensible owner after a dialog/menu closes;
shortcut ownership does not steal terminal/editor keys; destructive
confirmations expose their real choices; no untranslated or placeholder text
appears in the selected language.

**Performance boundary:** language/appearance change → all open windows
converge; focus key → visible focus movement.

## Risk-prioritized missing evidence

The current repository checks already prove many state-machine contracts in
the MyGo harness. The largest missing evidence is therefore not more shallow
UI visibility coverage; it is live product closure at these boundaries:

| Priority | Missing evidence | Why it matters |
| --- | --- | --- |
| P0 | Real restart/crash journeys across packaged processes | Harness tests can simulate state restoration, but only a real process proves cache timing, window ownership, single-instance behavior, and native teardown. |
| P0 | Real destructive Git operations against fixtures with external concurrent Git changes | The wrong baseline or repository selection is user-data loss even when each component test passes. |
| P0 | Real cancellation of tasks, searches, language servers, terminals, and workspace close | Cancellation is correct only when the external process and late callback are both gone or rejected. |
| P0 | Native package/update/shell-command smoke per release target | These are outside the harness by design and are release-blocking product behavior. |
| P1 | Real filesystem watcher storms and platform-specific file dialogs | Logical path identity is subtle, and the watcher/dialog implementations are OS boundaries. |
| P1 | Real Git network/auth/offline behavior | Offline backoff, credentials, and notification behavior depend on actual Git remotes and failure modes. |
| P1 | Real terminal shell, clipboard, rendering, and process behavior | Ghostty emulation and OS shell integration cannot be proven by view-model tests alone. |
| P1 | Real language-server matrix beyond the current Go closure | TypeScript/JavaScript, Swift, custom servers, install/remove, crash, and trust behavior are external-process integrations, not fake-client contracts. |
| P1 | Interaction latency baselines | There is no durable action-to-observable-response performance model yet, so regressions are discovered anecdotally. |
| P2 | Real accessibility traversal with platform assistive technology | Static accessible-name tests help, but focus traversal and platform exposure need live evidence. |

## Interaction performance observability

### Authored boundaries

A performance boundary starts at a user action and ends at an observable
response. "Finished" means the user can act on the result, not merely that a
goroutine returned. Record at least these two moments when they differ:

- **First response:** the app acknowledges the action visibly or audibly.
- **Settled response:** the result is usable and no stale pending state remains.

| Boundary | User action | First response | Settled response | Primary attribution segments |
| --- | --- | --- | --- | --- |
| Cold workspace open | Launch/open folder | Window or workspace shell visible | Tree and active editor usable | Process init, config/session load, filesystem scan, first frame, async file load |
| Open file | Click/Quick Open selection | Tab or editor appears | Text visible and caret/scroll correct | Input dispatch, file read/decode, editor state build, paint |
| Open Quickly query | Type query | Modal/query text visible | First useful ranked results visible | Keystroke, debounce, file index scan/filter, list build |
| Save | Save command | Dirty state changes or conflict appears | Durable write/conflict resolution complete | Observation, staging write, rename publish, watcher/self-event, UI postback |
| Workspace search | Query commit | Searching state visible | First batch and final statistics | Debounce, ripgrep spawn, stream batching, UI postback, list render |
| Workspace replace | Confirm Replace All | Replacement state visible | Summary and file states settle | Confirmation, per-file observation/write, skip accounting, watcher events |
| Go task | Build/Test command | Tasks panel/status visible | First output byte; final status | Trust/save precondition, process spawn, output streaming, parser/render, process exit |
| Terminal input | Keypress in terminal | Terminal repaint/echo | Program output rendered | Input delivery, PTY write, child processing, emulator update, paint |
| Git status refresh | File/Git metadata event | Repository busy/decoration change | Rows, counts, branch and history converge | Watcher delivery, debounce, git subprocesses, model update, list render |
| Git sync | Fetch/Pull/Push click | Syncing indicator | Counts/history or error visible | Git network/process, metadata events, refresh pipeline, notification/render |
| Language navigation | Definition/hover/completion command | Pending or feedback state | Destination/popup/menu usable | Server start wait, LSP round trip, path/version mapping, UI postback/render |
| Problems after edit | Edit source | Old diagnostics hidden/updated state | Fresh diagnostics list and inline marks | Did-change send, server analysis, publication, version filter, UI render |
| PR review open | Review PR command | Loading state | Diff list/files interactive | gh/GitHub API, patch parse, local review state load, list/diff render |
| Session restore | Relaunch workspace | First restored frame | Restored editors accept input | Config load, file reads, layout construction, editor paint, async recovery |

### Baseline record

A baseline is meaningful only with its fixture and environment. Record:

- platform, OS version, CPU count, memory, display scale, and build mode;
- workspace shape: file count, repository count, commit count, dependency
  vendor size, and whether ripgrep/language-server tools are warm;
- starting state: cold/warm process, cold/warm file cache, existing server,
  trusted/untrusted workspace, online/offline remote;
- action boundary, first-response latency, settled latency, P50/P95 over a
  fixed number of runs, and the attribution segments above;
- artifacts needed to investigate outliers: trace timeline, screenshots or
  video, process list, relevant subprocess output, and agent/token cost when
  an agent drove the journey.

Do not reduce a regression investigation to one end-to-end mean. Compare the
segment that moved: input dispatch, UI-thread build, background scheduling,
subprocess/network wait, postback queueing, render/paint, or persistence.
A regression belongs to the namespace that owns the moved segment until
evidence says otherwise.

## Tooling evaluation: e2e versus an AUV-style custom system

This comparison uses [e2e](https://github.com/e2e-inc/e2e) and
[AUV](https://github.com/moeru-ai/auv) as they are documented today. The
important See-specific fact is that **MyGo automation already supplies the
cross-platform live UI driver**. Therefore the choice is not simply "buy a
driver" versus "write a driver." It is whether See adopts e2e's agentic runner
and cache model, or builds an AUV-style reusable operation and evidence model
on top of the driver it already owns.

| Criterion | `e2e-inc/e2e` | AUV-style custom system |
| --- | --- | --- |
| Out-of-box platform fit | `@e2e-dev/desktop` is experimental and macOS-only; it does not fit See's Linux and Windows release matrix. The engine protocol can connect a custom engine, so this is not a hard blocker, but the built-in desktop engine is not the answer. | AUV targets native macOS/Linux/Windows drivers, but its public evidence matrix is uneven and many surfaces are contract/tested rather than supported. For See, the custom system can bypass AUV drivers and use MyGo automation directly. |
| Authoring model | Natural-language `agent.act`, semantic assertions, exact locators, exploration, and bug bashes. Strong when product intent is easier to state than to script. | Typed, reusable operations with explicit direct results and separate semantic verification. Strong when a workflow is stable enough to become a command. |
| Token cost when tokens are unlimited | Best fit. Agent exploration and self-healing reduce authoring effort and can probe edge cases a human did not script. | Still useful, but less differentiated; the operation layer must be authored before it saves effort. |
| Token cost when tokens are limited | Mixed. Replay cache can make verified `agent.act` steps zero-model, and strict cache can enforce that, but `agent.assert`/`waitFor` remain live model calls and stale recordings fail or need repair. | Best runtime fit. Once a journey is compiled into deterministic operations, CI needs no inference tokens. Agents are used only to author, diagnose, or repair operations outside the release gate. |
| Release-gate determinism | Good only with disciplined locator assertions plus strict replay cache, and after solving the custom cross-platform engine boundary. | Potentially strongest, because operation inputs, direct results, verification, fixtures, and artifacts can be explicit and deterministic. |
| Evidence and performance observability | Provides runner traces, videos, cache state, action summaries, and model cost. Good evidence of what the agent did; custom latency attribution still needs instrumentation. | AUV's model emphasizes durable runs, artifacts, trace records, direct results, and verification as separate facts. That shape is a better conceptual fit for latency attribution, but upstream replay/inspection is explicitly unfinished; See would own the useful parts. |
| Engineering cost | Low for macOS-only experimentation with the built-in desktop engine; medium/high for a proper cross-platform custom MyGo engine. | High upfront: operation catalog, fixture lifecycle, artifact store, trace schema, runner, and verification discipline all need ownership. Marginal cost per additional stable journey falls after the core exists. |
| Dependency and maintenance risk | Fast-moving product with a broad web/mobile scope; desktop support is experimental. Custom-engine protocol mitigates lock-in but is still an integration surface. | AUV itself is not a turnkey test runner and does not yet provide the complete replay/inspector product surface. Copying its architecture rather than adopting the whole runtime reduces dependency risk but increases local ownership. |
| Security posture | Agent steps and exploration can expose visible screen content and diffs to a model. Secret handling exists, but See fixtures still need isolation. | Deterministic operations can run without a model. Sensitive integration journeys can keep credentials entirely in local fixtures. |

### Conditional recommendation

**If tokens are effectively unlimited:** use e2e as the agentic exploration
and journey-authoring layer, but do not use `@e2e-dev/desktop` as the primary
driver for See. The coherent shape is an e2e custom engine backed by MyGo
automation. Use e2e exploration/bug bashes to discover missing oracles and
turn confirmed defects into stable journeys. This favors speed, adaptability,
and broad exploration over runtime cost.

**If tokens are limited or CI cost matters:** build an AUV-style operation
system directly on MyGo automation. Treat AUV as an architectural reference
for typed operations, direct results, separate verification, durable runs,
artifacts, and trace evidence, not as a turnkey dependency. Use agents only
while authoring or repairing operations; the release gate executes
deterministic operations with zero model calls.

**Default for See:** the cost-sensitive shape is the better architectural fit
even if tokens are sometimes unlimited, because See is a cross-platform native
desktop app and its release evidence must be deterministic. Keep agentic e2e
exploration as a non-gating discovery layer. The journey catalog above remains
the source of truth in both modes; neither tool defines coverage.

## Adoption order

1. Keep the existing deterministic Go/MyGo harness as the first regression
   layer for state-machine contracts.
2. Author the P0 journeys as framework-neutral scenarios with explicit fixtures
   and observable oracles before choosing runner details.
3. Keep the live-driver seam narrow: launch fixture, isolated
   HOME/config/cache, window selection, element-key actions, settle signal,
   screenshots, process cleanup, and trace timestamps.
4. Derive only the highest-risk `see.*` operation primitives needed by P0
   journeys: open workspace, open/edit/save file, external mutation,
   kill/relaunch, quit decision, Git fixture mutation, process cancellation,
   and artifact capture.
5. Use agent exploration against the same fixtures to look for missing
   oracles. Confirmed findings become deterministic journeys or native smoke
   checks; they do not remain model-dependent release gates.
6. Add performance capture only after correctness evidence is stable, then
   baseline P0 boundaries per platform and fixture. Investigate segment movement
   before changing product code.

## Deterministic operation backbone

The repository has the first cost-sensitive execution seam. It is deliberately
smaller than a journey runner:

```text
Go operation author
  -> internal/e2e typed operation
  -> Driver capability or ProcessSupervisor lifecycle ownership
  -> direct result
  -> events.jsonl plus artifacts/
  -> separate semantic verification
```

`internal/e2e` is split by ownership. The root package owns the operation
runner, recorder, and report; `automation` owns the protocol client, typed
driver methods, and accessibility queries; `process` owns supervised process
lifecycles and resource samples; `video` owns capture and MP4 encoding;
`evidence` owns portable artifact references; and `ops` owns concrete
operations. The initial `mygo.*` operations are capability operations:
`windows`, `tree`, `idle`, `capture`, `act`, `input`, and `menu`. They prove
only what they directly did or observed.
`see.launch`, `see.kill`, and `see.relaunch` own the application process
boundary needed by restart and crash journeys. The first implemented
application-facing slice is `see.document.new`, `see.document.edit`, and
`see.document.read`. `new` and `edit` cross user-facing input boundaries;
`read` is a separate accessibility-tree readback. Document text is returned to
the caller but durable operation results carry only size and hash, while the
full tree artifact remains evidence. Dirty state is exposed on the editor's
accessibility description so the readback does not scrape an adjacent glyph.

`NodeQuery` is the accessibility selection contract behind that slice. It
matches role, stable key, label/value/placeholder/description, states,
actions, focus, and an optional ancestor scope, and it rejects zero or
ambiguous matches instead of guessing. Later `see.*` operations still need to
be derived from the P0 journeys rather than invented as shallow wrappers:
workspace launch arguments, document opening and saving, Git mutation, and
cancellation ownership.

The high-level slice is intentionally small and split by ownership. Application-action operations may change the product through the
same user-facing boundaries a person uses; fixture operations mutate the outside
world; readback operations return direct state for separate verification. They
must not collapse those responsibilities into one scripted helper.

| Operation | Ownership | P0 journeys | Direct result / evidence boundary |
| --- | --- | --- | --- |
| `see.workspace.open` | application action | J01-J05 | window/project identity after the open boundary, not proof that restoration finished |
| `see.document.new` / `see.document.open` | application action | J01-J04 | document identity and initial dirty state |
| `see.document.edit` | application action | J01-J04 | input acceptance; buffer contents remain subject to readback verification |
| `see.document.save` / `see.document.saveAs` | application action | J01, J02 | save boundary outcome: clean, conflict, cancellation, or error |
| `see.app.quit` / `see.app.cancelQuit` | application action | J04 | prompt/focus/exit outcome, distinct from force `see.kill` |
| `see.document.read` | readback | J01-J04 | artifact-backed buffer identity, dirty state, text hash, cursor/view metadata |
| `fixture.write` / `fixture.atomicReplace` | external world | J01, J05 | exact bytes, logical/real path, and mutation time |
| `fixture.repo.clone` | external world | pressure journeys | pinned repository identity, checked-out commit, working-tree size, and clone log |
| `fixture.git` | external world | J07, J08 | repository/worktree/path-scoped mutation result |

This slice is enough to author the first real restart chain without inventing
journey-shaped primitives too early: open workspace, edit a document, mutate it
externally, attempt save, kill/relaunch, read recovery state, then explicitly
resolve or cancel. Split/session state, Git operations, cancellation of tasks,
and multi-window prompting are later slices owned by their own P0 journeys.

### High-pressure corpus contract

The pressure corpus must not be See itself. See is the product under test, and
its own tree is too narrow to prove behavior under real workspace pressure.
The first corpus is `wibus-wee/cradle-app`, pinned to a full commit object ID
rather than a moving branch. The materialized pin has about 6.9k files and
102 MB of working-tree content across TypeScript, TSX, Markdown, JSON, SQL,
Go, Rust, YAML, images, and several app/package boundaries, plus a Git
submodule. That shape exercises indexing, search, rendering, Git, language
servers, media, and workspace persistence together instead of reducing E2E to
toy text files.

`fixture.repo.clone` materializes a fresh mutable checkout for each run. The
checkout keeps `.git` because repository behavior is part of the product
surface, initializes submodules when the corpus asks for them, records the
checked-out commit and working-tree size, and redacts credential-bearing URLs
before they enter durable traces. The pin is the correctness boundary. CI may
cache transport objects keyed by URL and commit, but a run must never depend on
a mutable checkout left behind by another run.

A pressure journey should compose product surfaces concurrently: open the
corpus as a workspace, let indexing and language work settle, quick-open and
edit several real files in splits, run workspace search while external tools
mutate files, inspect Git state, exercise Markdown/media where relevant, then
persist and restore across restart. Do not collapse this into one opaque
fixture script. Each mutation remains a typed fixture operation, each user
action remains an application operation, and each oracle remains a separate
readback.

The real corpus supplies plausible scale and entropy, not every pathological
path shape. When a journey needs Unicode names, symlinks, extremely deep
nesting, very large files, or atomic replacement patterns absent from the real
tree, fixture setup should add those files explicitly as an overlay in the
mutable checkout. That keeps real-world pressure and edge-case coverage
separate and auditable.

`ProcessSupervisor` gives each process name one stable isolated home inside
the run directory and a monotonically increasing generation across
kill/relaunch. It starts from the host environment, applies the spec's explicit
environment overrides, then forces `MYGO_AUTOMATION` to the spec's socket.
`see.kill` is a force kill, not graceful quit. It records exit
status plus stdout/stderr/resource evidence references. `see.relaunch` reuses
the recorded spec; if the previous generation already exited on its own, its
result carries that exit evidence as `previousExit`. The isolated home keeps
`HOME` and the per-platform config/cache locations inside the run while
preserving display access. On X11 it points `XAUTHORITY` at the host authority
file instead of copying the cookie into the run directory.

Each generation also writes `<generation>.resources.jsonl`. The sampler starts
with the process and records both views in one ndjson file: rows with
`aggregate:false` describe the root or one descendant process, while rows with
`aggregate:true` sum the whole process tree. Rows carry RSS/VMS bytes,
cumulative user/system CPU seconds, thread count, PID ancestry, executable
name, and generation. CPU percent is derived between samples rather than baked
into the file, so readers can choose their own windowing. This measures the
supervised tree only; a child orphaned by force kill is outside later samples.

`SocketDriver` is the reconnecting driver used with supervised processes. It
connects lazily, retries until the operation context expires, and lifecycle
operations reset it after launch, kill, or relaunch. A transport or deadline
failure also invalidates the connection. A late response from a dead process
can otherwise arrive on the next request and look like the next process's
answer.

`VideoRecorder` adds run-level motion evidence. It captures window frames on a
separate automation connection, both on a small interval and after operation
boundaries, then `see.video.stop` encodes them as `artifacts/run-video.mp4`
with ffmpeg. Frame timestamps are preserved, so capture gaps during kill and
relaunch appear as gaps rather than being compressed into constant-time frames.
Frames are intermediate data and are removed after a successful
encode; if encoding fails they remain under `artifacts/video-frames` for
diagnosis. Capture is observation overhead, so latency-sensitive performance
runs should either disable video or treat the capture cost as part of the
measurement design. Videos can contain whatever the window contains; use them
only with fixture data.

`Recorder.Finish` also renders `report.html` in the run directory. The report
is a static inspection surface rather than a separate platform service: it
links the encoded video, operation timeline, direct results, artifacts,
process logs, and process resource curves with relative paths. The resource
section can switch between tree aggregate and per-process views from the same
ndjson evidence file. Operation rows carry time offsets into the video, so a
hosted preview must support HTTP byte ranges for video seeking; a plain static
file open also works. The directory is therefore portable across local
inspection, zipped CI artifacts, and future static preview deployments.

A run directory contains:

- `report.html`: static run inspection page linking video, timeline, results,
  artifacts, and logs.
- `events.jsonl`: one synced JSON object per line: run metadata,
  `operation_start`, `operation_finish`, and final `finish`. A crash after a
  start record still shows which operation was in flight.
- `artifacts/`: evidence such as full accessibility trees and PNG captures.
  Capture results carry dimensions and an artifact reference, never pixel bytes;
  tree results return the full tree to the Go caller but record a compact
  summary plus the artifact reference in the trace.
- `processes/`: per-process isolated homes plus generation-numbered stdout,
  stderr, and resource ndjson files. Kill and relaunch results reference this
  evidence relative to the run directory.

Operations whose inputs can contain credentials must implement `TraceParams`
and redact those fields before the runner writes `operation_start`. Launch
environment values are redacted as a class because process environments often
contain credentials.

### Probe a live app

Build See with the automation plugin, launch it with a private socket and an
isolated fixture, then run the probe:

```sh
go build -tags e2e -o /tmp/see-e2e/see .
mkdir -p /tmp/see-e2e/workspace
MYGO_AUTOMATION=/tmp/see-e2e/auto.sock /tmp/see-e2e/see /tmp/see-e2e/workspace &
go run ./cmd/see-e2e probe -socket /tmp/see-e2e/auto.sock -out /tmp/see-e2e/runs
```

The probe lists windows, waits for the focused window to settle, records its
accessibility tree, and captures a screenshot. It is a smoke check for the
operation/trace backbone, not a user journey and not release coverage. Use a
fixture workspace and isolated user configuration when probing manually; never
point live operations at a workspace whose contents matter.

### Probe process restart

`restart-probe` exercises the lifecycle seam against a real application
binary. It launches the binary with an isolated home, records windows/tree/
capture evidence, force-kills generation 1, reconnects after relaunching
generation 2, records the same evidence again, and kills the final generation.
It records `artifacts/run-video.mp4` by default; pass `-video=false` when
ffmpeg is unavailable or when capture overhead would invalidate a measurement.
All operations share one run directory and one continuous `events.jsonl`
sequence.

```sh
go build -tags e2e -o /tmp/see-e2e/see .
go run ./cmd/see-e2e restart-probe -app /tmp/see-e2e/see -out /tmp/see-e2e/runs
```

This is still a smoke check for process ownership and reconnection. It is not
J01/J02/J03 coverage because it does not edit user data or verify semantic
recovery.
