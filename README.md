<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/hero-dark.webp">
  <img alt="See — See the code. Follow the idea." src="./docs/assets/hero-light.webp" width="960">
</picture>

<p>
  <a href="https://see.wibus.ren/"><strong>Website</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="https://github.com/wibus-wee/see/releases/latest"><strong>Download</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="https://github.com/wibus-wee/see/releases">Releases</a>
  &nbsp;&middot;&nbsp;
  <a href="./CHANGELOG.md">Changelog</a>
  &nbsp;&middot;&nbsp;
  <a href="./docs/specs/README.md">Specs</a>
  &nbsp;&middot;&nbsp;
  <a href="./README.zh-CN.md">简体中文</a>
</p>

<p>
  <a href="https://github.com/wibus-wee/see/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/wibus-wee/see?style=flat-square&labelColor=161b22&color=2f7cf6"></a>
  <a href="https://github.com/wibus-wee/see/releases"><img alt="Downloads" src="https://img.shields.io/github/downloads/wibus-wee/see/total?style=flat-square&labelColor=161b22&color=6e7681"></a>
  <a href="https://github.com/wibus-wee/see/actions/workflows/test.yml"><img alt="Tests" src="https://img.shields.io/github/actions/workflow/status/wibus-wee/see/test.yml?branch=main&style=flat-square&label=tests&labelColor=161b22"></a>
  <a href="./go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/wibus-wee/see?style=flat-square&labelColor=161b22&color=6e7681"></a>
  <a href="./LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-6e7681?style=flat-square&labelColor=161b22"></a>
</p>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/showcase-dark.webp">
  <img alt="See showing a Go project with the file navigator, code editor, hex view, and integrated terminal" src="./docs/assets/showcase-light.webp" width="960">
</picture>

</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Built for reading

*Not another IDE — a native code reader.*

Open a folder and get its file tree, tabs, adaptive search, code navigation, Git diffs, pull request review, rich previews, and an embedded terminal in one quiet window. Written in Go with [MyGo](https://github.com/egoist/mygo), drawn natively on macOS, Windows, Linux, and iOS — with no web view in the stack.

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/bento-dark.webp">
    <img alt="See feature highlights: exact line links, 4-tier search, hex and rich previews, dual-tier large-file engine, and security by default" src="./docs/assets/bento-light.webp" width="960">
  </picture>
</div>

<br>

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/gallery-diff-dark.webp">
        <img alt="Side-by-side diff and staged changes review in See" src="./docs/assets/gallery-diff-light.webp" width="100%">
      </picture>
      <br>
      <sub><strong>Diff, Stage &amp; Resolve</strong> — side-by-side diffs, hunk staging, branch comparisons, conflict resolution, and GitHub PR review.</sub>
    </td>
    <td width="50%" align="center" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/gallery-gitlog-dark.webp">
        <img alt="Visual Git commit graph and history table in See" src="./docs/assets/gallery-gitlog-light.webp" width="100%">
      </picture>
      <br>
      <sub><strong>History &amp; Worktrees</strong> — branch graph, aligned commit table with incoming/outgoing counts, and checkout switching.</sub>
    </td>
  </tr>
</table>

<br>

| Capability | What you get |
| --- | --- |
| **Read & Split** | Multiple folders in separate windows, preview and pinned tabs, side-by-side or stacked editor groups, Page Guide, and Counterpart switching. |
| **Search & Replace** | Workspace and in-file search with literal, RE2, and prefiltered backtracking, case/word/regex/path filters, saved queries, dirty-buffer overlay, and TOCTOU-safe workspace replace. |
| **Navigate & Understand** | Fuzzy Open Quickly (`:line:col`, `@` file symbols, `#` workspace symbols), reading history, definitions, references, callers, diagnostics, hover help, and zero-execution static fallback when no LSP is running. |
| **Large Files & Encodings** | In-memory shards below 4 MiB and read-only disk offsets/sparse index at or above 4 MiB, legacy encoding detection, and bounded-window syntax highlighting. |
| **Git & PR Review** | Stage, unstage, commit, discard, worktrees, branch compare, merge-conflict resolution, history graph, auto-fetch, and local-draft GitHub PR review via `gh`. |
| **Preview & Inspect** | Native Markdown preview, SVG/image/video playback, macOS Quick Look, and virtualized read-only hex view with `hex:` byte search. |
| **Run & Automate** | Embedded terminal with split panes (experimental tabbed panel in Beta Features), Go workspace build/test tasks, external formatters, and zero-execution task discovery. |
| **Link & Share** | Copy line references or hosted links for GitHub, GitLab, and similar providers. Optional WakaTime integration stays disabled until you save a key. |
| **Localize & Customize** | System, light, or dark appearance, English and Simplified Chinese UI ([`locales/`](./locales)), editor/terminal preferences, recent folders, disk-change notices, and crash-recovery drafts. |

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Native, all the way down

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/stack-dark.webp">
    <img alt="Exploded architecture stack: See window over MyGo native UI over Go runtime" src="./docs/assets/stack-light.webp" width="960">
  </picture>
</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Install

Download the latest release from **[GitHub Releases](https://github.com/wibus-wee/see/releases/latest)** and verify checksums against the attached `SHA256SUMS` and SLSA provenance attestation.

| Platform | Package | Architectures |
| --- | --- | --- |
| **macOS** | `.dmg`, portable `.tar.gz` | Apple silicon, Intel |
| **Windows** | `-setup-.exe`, portable `.tar.gz` | x64, arm64 |
| **Linux** | `.deb`, portable `.tar.gz` | amd64, arm64 |
| **iPhone & iPad** | Build from source (`iOS 17+`) | Simulator, device |

> [!NOTE]
> macOS packages are ad hoc signed and not notarized, so Gatekeeper may block them on other Macs. Windows installers are unsigned and may trigger SmartScreen. Release builds check for updates in the background (**See → Check for Updates…** to trigger manually); dev builds and non-writable installs (including `.deb` and package-manager installs) report the available version without self-updating. Use **About → Copy Diagnostic Info** to copy version, architecture, backend, and install-channel details.

### The `see` shell command

Open the Command Palette (<kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>P</kbd>) and run **Shell Command: Install 'see' Command in PATH**, or install it from **Settings → General → Shell Command**. Launchers are placed in `~/.local/bin` (`%USERPROFILE%\.local\bin` on Windows).

```sh
see .                        # open the current folder
see internal/git/history.go  # open a file in its parent folder
see main.go:42:8             # jump directly to a line and column
see ~/code/mygo              # focus an open window or start a new one
```

When See is already running, `see` hands the path over private local IPC rather than spawning another process: open folders come forward, files open in their owning window, and anything else opens in its own window. To uninstall, use **Shell Command: Uninstall 'see' Command from PATH** (removes only launchers targeting the running executable).

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Code intelligence

See integrates with external language servers and search tools while enforcing workspace trust. Server binaries located inside the open repository are never executed. When no LSP is running or available, See falls back to an in-process static index and bounded lexical outline.

| Tool | Purpose | Discovery order / env override |
| --- | --- | --- |
| [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`) | Workspace text search | `SEE_RG`, **Settings → Search**, `PATH` |
| [gopls](https://go.dev/gopls/) | Go navigation, hover & diagnostics | `SEE_GOPLS`, **Settings → Code Intelligence**, `PATH`, Go bin dirs |
| **tsrs** | TypeScript & JavaScript (TS 7) | `SEE_TYPESCRIPT_LANGUAGE_SERVER`, **Settings → Code Intelligence**, `PATH` |
| [clangd](https://clangd.llvm.org/) | C / C++ / Objective-C | `SEE_CLANGD`, `PATH` |
| [SourceKit-LSP](https://github.com/swiftlang/sourcekit-lsp) | Swift navigation & diagnostics | `SEE_SOURCEKIT_LSP`, Xcode / Swift toolchain on `PATH` |
| `cmake-language-server` | CMake | `SEE_CMAKE_LANGUAGE_SERVER`, `PATH` |

Managed tools live in See's application data folder (`~/Library/Application Support/See` on macOS) and are never written into the workspace. See verifies ripgrep releases against published SHA-256 checksums, builds `gopls` with your installed Go toolchain, and installs `tsrs` via Bun (or npm). Point See at any additional server via the `lsp` array in `config.json`:

```json
"lsp": [
  {
    "name": "rust-analyzer",
    "extensions": [".rs"],
    "command": ["rust-analyzer"]
  }
]
```

Configured servers claim extensions no built-in server handles (an explicit `.swift` entry overrides built-in SourceKit-LSP). Like built-in servers, they start only after you trust the folder.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Architecture

User preferences (`config.json`) and machine state such as trust and approvals (`state.json`, mode `0600`) are stored separately under the OS user config directory. Package dependencies form a DAG enforced by [`internal/arch`](./internal/arch).

| Area | Location | Responsibility |
| --- | --- | --- |
| App Shell & UI | [`app.go`](./app.go), [`internal/app`](./internal/app) | Native views, windows, tabs, toolbars, settings, and workspace orchestration. |
| Workspace & Storage | [`internal/workspace`](./internal/workspace), [`internal/largedoc`](./internal/largedoc), [`internal/encoding`](./internal/encoding) | File discovery, dual-tier buffers, sparse indexes, and encoding detection. |
| Search & Navigation | [`internal/search`](./internal/search), [`internal/staticnav`](./internal/staticnav), [`internal/nav`](./internal/nav) | Quick Open, 4-tier search, dirty overlay, replace, and static fallback indexing. |
| Language Servers | [`internal/lsp`](./internal/lsp), [`internal/langserver`](./internal/langserver), [`internal/languages`](./internal/languages) | LSP protocol, diagnostics, managed tool discovery, and server lifecycle. |
| Git & PR Review | [`internal/git`](./internal/git), [`internal/diffview`](./internal/diffview), [`internal/prreview`](./internal/prreview) | Repository state, history graph, diffs, conflict review, and GitHub PR threads. |
| Previews & Hex | [`internal/preview`](./internal/preview), [`internal/hexview`](./internal/hexview) | Bounded Markdown/SVG/media previews and read-only hexadecimal inspection. |
| CLI, IPC & Modal | [`internal/cli`](./internal/cli), [`internal/ipc`](./internal/ipc), [`internal/modal`](./internal/modal) | Path/position handoff, private local IPC, and headless modal navigation. |
| Security & Policy | [`internal/approval`](./internal/approval), [`internal/extensions`](./internal/extensions), [`internal/secrets`](./internal/secrets) | Workspace trust, SHA-256 approvals, secret redaction, and safe subprocess execution. |
| Config, Theme & i18n | [`internal/config`](./internal/config), [`internal/theme`](./internal/theme), [`locales`](./locales) | Versioned config/state separation, themes, and English / Simplified Chinese catalogs. |
| Verification & Guards | [`internal/arch`](./internal/arch), [`internal/uiguard`](./internal/uiguard), [`scripts/perfbench`](./scripts/perfbench) | Dependency DAG checks, UI-thread sentinels, and deterministic performance budgets. |

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## Guides & Reference

<details>
<summary><strong>Keyboard shortcuts</strong> — macOS chords (use Ctrl instead of Cmd on Windows/Linux)</summary>
<br>

| Action | Shortcut |
| --- | --- |
| Command palette | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>P</kbd> |
| Open folder / New file / New window | <kbd>⌘</kbd> <kbd>O</kbd> / <kbd>⌘</kbd> <kbd>N</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>N</kbd> |
| Save / Save all | <kbd>⌘</kbd> <kbd>S</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>S</kbd> |
| Open Quickly | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>O</kbd> or <kbd>⌘</kbd> <kbd>P</kbd> |
| Search file / workspace symbols | <kbd>⌥</kbd> <kbd>⌘</kbd> <kbd>O</kbd> (`@`) / <kbd>⌘</kbd> <kbd>T</kbd> (`#`) |
| Find in workspace / file | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>F</kbd> / <kbd>⌘</kbd> <kbd>F</kbd> |
| Replace in file / workspace | <kbd>⌥</kbd> <kbd>⌘</kbd> <kbd>F</kbd> (<kbd>Ctrl</kbd> <kbd>H</kbd>) / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>H</kbd> |
| Go to line / column | <kbd>Ctrl</kbd> <kbd>G</kbd> |
| Toggle left / right sidebar | <kbd>⌘</kbd> <kbd>B</kbd> (<kbd>⌘</kbd> <kbd>0</kbd>) / <kbd>⌥</kbd> <kbd>⌘</kbd> <kbd>B</kbd> |
| Reveal in Project | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>J</kbd> |
| Markdown preview | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>V</kbd> |
| Go to definition / Find references | <kbd>F12</kbd> / <kbd>⇧</kbd> <kbd>F12</kbd> |
| Next / previous problem | <kbd>F8</kbd> / <kbd>⇧</kbd> <kbd>F8</kbd> |
| Next / previous method | <kbd>Ctrl</kbd> <kbd>⌥</kbd> <kbd>↓</kbd>/<kbd>↑</kbd> (<kbd>Alt</kbd> <kbd>↓</kbd>/<kbd>↑</kbd>) |
| Next / previous counterpart | <kbd>Ctrl</kbd> <kbd>⌘</kbd> <kbd>↓</kbd>/<kbd>↑</kbd> (<kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>↓</kbd>/<kbd>↑</kbd>) |
| Show Problems | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>M</kbd> |
| Navigate back / forward | <kbd>Ctrl</kbd> <kbd>-</kbd> / <kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>-</kbd> |
| Add editor right / below | <kbd>⌘</kbd> <kbd>D</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>D</kbd> |
| Focus next / previous editor group | <kbd>F6</kbd> / <kbd>⇧</kbd> <kbd>F6</kbd> |
| Switch tabs | <kbd>⌘</kbd> <kbd>1–8</kbd>, <kbd>⌘</kbd> <kbd>9</kbd>, <kbd>Ctrl</kbd> <kbd>Tab</kbd> |
| Close tab / workspace window | <kbd>⌘</kbd> <kbd>W</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>W</kbd> |
| Toggle / New terminal | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>Y</kbd> (<kbd>Ctrl</kbd> <kbd>`</kbd>) / <kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>`</kbd> |
| Split terminal right / down *(focused)* | <kbd>⌘</kbd> <kbd>D</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>D</kbd> |
| New / close terminal tab *(focused)* | <kbd>⌘</kbd> <kbd>T</kbd> / <kbd>⌘</kbd> <kbd>W</kbd> (pane), <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>W</kbd> (tab) |
| Zoom terminal pane *(focused)* | <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>Enter</kbd> |
| Focus terminal pane direction *(focused)* | <kbd>⌥</kbd> <kbd>⌘</kbd> <kbd>←</kbd>/<kbd>→</kbd>/<kbd>↑</kbd>/<kbd>↓</kbd> |
| Switch / rename / clear terminal *(focused)* | <kbd>⌘</kbd> <kbd>1–9</kbd>, <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>[</kbd>/<kbd>]</kbd> / <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>R</kbd> / <kbd>⌘</kbd> <kbd>K</kbd> |
| Terminal line start / end / delete | <kbd>⌘</kbd> <kbd>←</kbd>/<kbd>→</kbd> / <kbd>⌘</kbd> <kbd>Delete</kbd>, <kbd>⌘</kbd> <kbd>Fn</kbd> <kbd>Delete</kbd> |
| Settings | <kbd>⌘</kbd> <kbd>,</kbd> |

When a terminal has focus, shared chords act on the terminal instead of the editor. Drag the gap between split panes to resize; double-click to reset to 50/50.

</details>

<details>
<summary><strong>Working with files, Git reviews, previews &amp; tasks</strong></summary>
<br>

- **Windows, tabs &amp; previews** — Open Quickly matches space-separated terms in any order, path order with `/`, and `:line` or `:line:column`. Single clicks open a preview tab (hidden when one file is open in one group); double-click or run **Keep Preview Tab** to pin it. Right-click a tab for bulk close actions. On macOS, select an item in the navigator and press <kbd>Return</kbd> to rename. Enable **Page Guide** (default column 80) in **Settings → Editor → Display**.
- **Editing, saving &amp; recovery** — UTF-8 editing preserves unsaved buffers across disk changes and caches drafts to recover after unexpected exits. Files containing replacement characters open read-only. Workspace **Replace All** writes literal text (including regex queries) directly to disk, skips dirty or stale files, and is non-undoable from the editor. Saved search queries store match options and path filters per workspace.
- **GitHub pull requests** — With [GitHub CLI](https://cli.github.com/) signed in (`gh auth login`), run **Git: Review Pull Request** or click the PR icon beside **Changes**. Returning reviewers start at **Since last review** when available. **Viewed** marks and line-comment drafts stay local until **Publish on GitHub**. Resolving/reopening threads requires separate confirmation.
- **Merge conflicts, worktrees &amp; history** — Resolve text conflicts under **Conflicted Files** (**Current**, **Incoming**, or both, then **Save &amp; Stage**); resolve binary/deletion conflicts with Git. Under **Repositories**, pick a worktree to inspect and stage its changes without opening a separate window (removing keeps its branch). **Git: Show Log** renders a tabular graph with aligned messages, authors, dates, hashes, and diffs; auto-fetch runs on open and every two minutes when enabled.
- **Markdown, video &amp; hex** — Toggle Markdown preview with <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>V</kbd> (tracks unsaved edits; remote HTTP/HTTPS images fetch on open; a limited GitHub-style HTML subset — `div`/`p` alignment, `picture`/`img`, links, layout `table`, `details`/`summary`, `br` and inline formatting — renders as native UI, and other raw HTML renders as source). Local MP4/M4V/MOV/WebM/MKV/AVI/WMV files stream via the system media engine (GStreamer 1.x on Linux); macOS offers **Quick Look**. Binary files and **Show File Bytes** open a read-only hex viewer supporting byte ranges, **Copy Hex** (up to 1 MiB), offsets, and `hex: 00 FF` search.
- **Go build &amp; test tasks** — Run **Go: Build Workspace** (<kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>B</kbd>) or **Go: Test Workspace** in a trusted workspace. Output streams to the Tasks panel (retains newest 256 KiB; one task per window; save edits first).
- **Problems &amp; navigation** — <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>M</kbd> opens Problems across diagnosed files; stale diagnostics hide while editing until refreshed. **Next/Previous Method** uses document symbols; **Related Items** exposes Counterparts, References, and incoming Callers.
- **WakaTime** — Paste an API key in **Settings → WakaTime** and save. See downloads and verifies the official WakaTime CLI on first use. Leaving the key blank never downloads or launches it. Reports only in trusted workspaces, throttled to one heartbeat per two minutes per file/category (writes send immediately), and respects user `.wakatime.cfg` exclusions while skipping project-level `.wakatime` configs and `import_cfg`.

</details>

<details>
<summary><strong>Build from source, iPhone/iPad, dev mode &amp; releases</strong></summary>
<br>

**Desktop source build** *(requires Go 1.27.3+)*

```sh
go tool mygo dev                               # live reload
go tool mygo build                             # package to build/ (configured in mygo.json)
go tool mygo build -platform darwin/universal  # universal macOS bundle
go build -o see .                              # standalone executable
make install                                   # install to /Applications (macOS) or ~/.local (Linux)
```

**iPhone &amp; iPad** *(iOS 17+ — dedicated Files / Search / Tabs / More layout; built-in search requires no `rg`; excludes terminal, Git review, and LSP)*

```sh
go tool mygo dev -platform ios                 # booted simulator (or: make ios)
go tool mygo dev -platform ios -device <name>  # connected iPhone
go tool mygo build -platform ios/simulator     # simulator bundle (or: make ios-build)
go tool mygo build -platform ios               # signed .ipa (requires Apple team + profile)
```

Projects in **On My iPhone → See** persist across launches; external folders picked via Files stay accessible for the active session. Run `mygo doctor` to verify Xcode, SDKs, simulators, and signing.

**Dev mode**

```sh
make dev            # live reload with -tags=dev (enables Settings → Dev)
make install-dev    # install dev build locally
```

The Dev pane previews toast states and switches light/dark appearance. Toggle visibility via **Settings → Advanced → Dev Mode** or `SEE_DEV=0`. Release builds omit the `dev` tag completely.

**Verification**

```sh
./scripts/verify.sh
```

Runs `gofmt`, `go tool mygo vet .`, multi-platform compilation (including `dev` and `e2e` build tags), [`internal/arch`](./internal/arch), [`locales`](./locales), `perfbench`, `verifyapp -race`, and changelog/canary/release Python tests. Requires Go, Git, `rg`, `gopls`, and Python 3 on `PATH`. For quick iteration, run `CGO_ENABLED=0 go test ./...` or `./scripts/changed-test.sh`. See [Testing Guide](./docs/testing.md).

**Releases &amp; Canary**

1. Collect commit notes with `python3 scripts/changelog/changelog.py context` (see [`scripts/changelog/AI-PROMPT.md`](./scripts/changelog/AI-PROMPT.md) or pass `--offline`).
2. Update [`CHANGELOG.md`](./CHANGELOG.md) and [`mygo.json`](./mygo.json) with the matching version.
3. Run `python3 scripts/changelog/changelog.py notes <version>`, commit, tag `v<version>`, and push.

The [release workflow](./.github/workflows/release.yml) pins the tag SHA, verifies the asset matrix, generates `SHA256SUMS` and SLSA provenance, signs updates using `MYGO_UPDATER_PRIVATE_KEY`, and publishes automatically once checks pass (versions containing a hyphen publish as prereleases). The [canary workflow](./.github/workflows/canary.yml) replaces the rolling [`canary` prerelease](https://github.com/wibus-wee/see/releases/tag/canary) on every push to `main` as a separate **See Canary** installation with its own icon and update feed.

[`Makefile`](./Makefile) wraps common tasks — run `make` to list every target.

</details>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

<div align="center">
  <p>
    <sub>
      <a href="./LICENSE">MIT License</a>
      &nbsp;&middot;&nbsp;
      <a href="./SECURITY.md">Security Policy</a>
      &nbsp;&middot;&nbsp;
      <a href="./SECURITY-THREAT-MODEL.md">Threat Model</a>
      &nbsp;&middot;&nbsp;
      <a href="./docs/testing.md">Testing Guide</a>
      &nbsp;&middot;&nbsp;
      <a href="./docs/specs/README.md">Specifications</a>
    </sub>
  </p>
  <p><sub>See — built with <a href="https://github.com/egoist/mygo">MyGo</a>. Default zero telemetry.</sub></p>
</div>
