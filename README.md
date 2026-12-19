# See

**See the code. Follow the idea.**

English | [简体中文](./README.zh-CN.md) | [License (MIT)](./LICENSE) | [Security Policy](./SECURITY.md)

[![Downloads](https://img.shields.io/github/downloads/wibus-wee/see/total?style=flat-square)](https://github.com/wibus-wee/see/releases)
[![Latest release](https://img.shields.io/github/v/release/wibus-wee/see?style=flat-square)](https://github.com/wibus-wee/see/releases/latest)
[![Tests](https://img.shields.io/github/actions/workflow/status/wibus-wee/see/test.yml?branch=main&style=flat-square&label=tests)](https://github.com/wibus-wee/see/actions/workflows/test.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/wibus-wee/see?style=flat-square)](go.mod)

See is a native app for reading source code, on the desktop and on iPhone. Open a folder and you get its tree, tabs, search, symbols, diffs, and a terminal in one window — written in Go and built with [MyGo](https://github.com/egoist/mygo), drawn natively, with no web view in the stack.


<picture>
  <source media="(prefers-color-scheme: dark)" srcset="website/shots/hero-dark.webp">
  <img alt="See showing a Go project with the file navigator, a hex view, a Markdown preview and a terminal" src="resources/screenshot.webp">
</picture>


## Install

Download the latest build from [Releases](https://github.com/wibus-wee/see/releases/latest).

| Platform | Package |
| --- | --- |
| macOS | `.dmg` for Apple silicon and Intel |
| Windows | `-setup-.exe` for x64 and arm64 |
| Linux | `.deb` or `.tar.gz` for amd64 and arm64 |

The macOS builds are ad hoc signed and not notarized, so Gatekeeper may block them on other Macs. The Windows installers are unsigned and may trigger SmartScreen.

Release builds check for updates in the background and offer to install them; use **See → Check for Updates…** to check manually. Development builds, and installations the current user cannot write to — including Debian package installations — cannot update themselves.


## Features

*This is not a new IDE, but rather a code reader.*

- **Read** — open several folders in separate windows, keep files in tabs, and arrange editors side by side or one below another.
- **Search and replace** — find and replace text in the current file or across the workspace. Workspace search supports case, whole-word, regular expression, and path filters.
- **Jump** — reach files by fuzzy name, search workspace symbols, and step back and forward through your reading history.
- **Understand** — definitions, references, callers, diagnostics, and hover help for Go, TypeScript, JavaScript, and Swift, through language servers.
- **Review** — stage, unstage, commit, and discard changes, open a change as a diff tab, and see each file's status and line counts beside it in the navigator.
- **Resolve merge conflicts** — open a file under **Conflicted Files** in the Git navigator. Compare **Current** and **Incoming**, then keep either side or both (current first) for each conflict. **Save & Stage** stages the resolved file without committing. Resolve binary conflicts and file deletions with Git; to keep a manually edited text file, review it before staging it in See.
- **Compare branches** — choose a local or remote base in the Git navigator to review files changed since the branches diverged, including current working-tree changes.
- **Worktrees** — the Repositories page lists the checkouts of the selected repository, their branch, and whether each is locked or missing. Choosing a checkout shows its changes beside the repository's own under **Working Copy → Changes**, with its own staging, commit and discard; worktrees are not scanned or counted before they are chosen, and no extra project is opened. Open one in a window of its own, copy its path, reveal it in the file manager, or remove it — git asks first for a checkout with changes or a lock, and the branch is always kept.
- **History** — browse the branch and its upstream, or every branch, as a graph; open a commit to read its message and files, and a file as a diff. Incoming commits carry ↓ and outgoing commits ↑. **Git: Show Log** opens a table with separate branch/tag and graph columns, aligned commit messages, authors, dates and hashes, plus the chosen commit's diffs below. Narrow editors keep the message and date visible; dense graphs scroll horizontally. Filtering hides graph connections until cleared, and older commits remain available through **Load More Commits**.
- **Branch and sync** — switch or create branches from the branch name in the toolbar, and fetch, pull and push, with incoming and outgoing commits counted. Local status refreshes when workspace files or Git metadata change. See fetches on opening a repository and every two minutes afterward when automatic fetching is enabled; fetching updates remote references without changing your files. External pushes, fetches and tags refresh the history through the same metadata events.
- **Link** — copy a reference to the selected lines, or their link on GitHub, GitLab and similar hosts.
- **Preview** — Markdown, images, and native video playback, plus hexadecimal bytes for saved files. macOS also offers Quick Look from the file navigator.
- **Run** — a terminal rooted in the open workspace, with split panes and an experimental tabbed panel available in Beta Features.
- **Settle in** — system, light, or dark appearance, editor and terminal preferences, recent folders, and a notice when files change on disk.


### Build from source

You'll need Go 1.27.3 or later and a graphical desktop environment. From the project directory, start the development app with live reload:

```sh
go tool mygo dev
```

Choose **Open Folder** in the welcome window. For a quick run without live reload, use `go run .` or `go run . /path/to/project`.

Build a production app for the current platform:

```sh
go tool mygo build
```

Output goes to `build/`, as configured in [`mygo.json`](./mygo.json). On macOS, `build/darwin-<arch>/` contains `See.app` and a DMG. MyGo also packages the terminal's native library and application resources; the first build may download that library.

Use `go tool mygo build -platform darwin/universal` for a universal macOS build, or `go tool mygo build -h` for other targets and signing options. Creating a DMG and signing a macOS app require macOS. To compile a standalone executable for local use instead, run `go build -o see .` and start it with `./see /path/to/project`.

### iPhone and iPad

See builds for iOS 17 and later. The phone layout is its own: a welcome screen, then **Files**, **Search**, **Tabs**, and **More** across the bottom; a folder opens one level at a time, and a file opens full screen to read or edit. **Save** writes the file, and going back saves changes first. Search runs in the app, so it needs no `rg` on the phone.

Open a folder from Files. A project kept in **On My iPhone → See** is there on the next launch; a folder picked from another app's storage is available for the session, because iOS gives the app access for as long as it runs. The terminal, Git review, and language servers need programs the app cannot start on a phone, so those parts of the desktop app are left out.

```sh
go tool mygo dev -platform ios                    # the booted simulator
go tool mygo dev -platform ios -device <name>     # a connected iPhone
go tool mygo build -platform ios/simulator        # See.app for the simulator
go tool mygo build -platform ios                  # a signed .ipa
```

`make ios` and `make ios-build` wrap the simulator commands. `mygo doctor` checks Xcode, the iOS SDK, simulators, signing identities, and provisioning profiles. Device and App Store builds need an Apple developer team and a profile for `io.github.wibus-wee.see`; the simulator does not.

`make install` packages the app and installs it on this machine — the bundle in `/Applications` on macOS, `~/.local` on Linux — and `make install-dev` does the same for a build with the Dev pane. Quit See first: it replaces the installed copy. MyGo has no install command of its own, and the `install.sh` that `mygo build` writes next to the macOS bundle installs the latest released version rather than the local build.

### Dev mode

For looking at the app's UI by hand — the toast's look, say — work in a build made with the `dev` tag:

```sh
make dev            # the development app, with live reload
make install-dev    # or package it and install it on this machine
```

**Settings → Dev** then previews every kind of toast at once — success, note, failure, a failure with a recovery action, a description, a long line — and fires them live: a success, a failure, a failure with Retry, a note, a long text, a description, a sticky toast, three stacked, and close all. It switches the appearance between light and dark too. The pane is there as soon as a dev build launches: nothing has to be turned on first, since an app started from Finder or the Dock inherits no shell environment.

**Settings → Advanced → Dev Mode** hides the pane again, and the choice is saved with the rest of the settings. `SEE_DEV=0` turns it off for a run started from a shell, as `make dev` and `./see` are.

The tag is what keeps this local: a build without it does not contain the pane or the switch at all, whatever the environment says, so release builds made with plain `go tool mygo build` never have them.

[`Makefile`](./Makefile) wraps these commands. `make` alone lists every one.

### The `see` shell command

In **Settings → General → Shell Command**, click **Install**, or open the command palette with **Cmd+Shift+P** and choose **Shell Command: Install 'see' Command in PATH**. This installs the command in `~/.local/bin` (`%USERPROFILE%\.local\bin` on Windows); add that directory to your `PATH` if needed. On Windows, reinstall the command to create the launcher for PowerShell and Command Prompt. The command returns immediately and launches the executable in place, so use a persistent build rather than `go run`.

Use `see` or `see .` for the current folder, `see /path/to/project` to open a folder, or `see /path/to/file` to open a file in its parent folder. When See is already running, `see` hands the path to it rather than starting another copy: a folder that is open comes forward, a file opens in the window whose folder holds it, and anything else opens in a window of its own. To remove the command, click **Uninstall** in Settings or choose **Shell Command: Uninstall 'see' Command from PATH**; it removes only launchers for the running executable.

## Review a GitHub pull request

Install [GitHub CLI](https://cli.github.com/) on `PATH` and sign in with `gh auth login`. In a trusted repository, choose **Git: Review Pull Request** from the command palette or use the pull-request button beside **Changes** in the Git navigator. See opens the current branch’s PR. If the branch has none, enter a PR number for the repository; opening a review does not check out the branch.

Return reviewers start at **Since last review** when their previous reviewed commit is available. Choose **Full pull request** to see the complete diff. Select a file to scroll to its patch, or expand an inline discussion. An outdated thread keeps the original diff context instead of attaching to a line in the new version. Select a new-side line and choose **Open corresponding source** to continue reading in the editor when the checkout matches the PR. Switch back to the review tab to resume.

**Viewed** and saved line-comment drafts are local. **Submit review…** lets you review the decision and summary before **Publish on GitHub** sends your pending comments. Drafts from an older head are not moved to new lines automatically. Resolving or reopening a thread is a separate GitHub action with its own confirmation; it does not mark the file viewed or approve the PR.

## Working with files

### Windows, tabs, and previews

Opening another folder while a project is open shows it in a separate window. Use **File → New Window** or **Cmd+Shift+N** to start one; closing a window checks that window for unsaved changes.

Open Quickly matches names and relative paths. Separate terms with spaces to require all of them in any order: `runtime package` finds files under `packages/runtime` as well as `runtime` files elsewhere under `packages`. Include `/` to match a path in directory order, such as `packages/runtime`. Append `:line` or `:line:column` to jump to a position.

Clicking a file opens it as a preview, and opening another file replaces that preview. Double-click the file, its tab, or its name in the path bar, or use **Keep Preview Tab** in the command palette, to keep it. With a single file open in one editor, the tab bar stays out of the way and the path bar carries the file; opening a second tab or splitting the editor reveals the tab bar.

Use **F6** / **Shift+F6** to cycle editor groups in layout order, keeping each group’s cursor position. **Move Tab to Next Editor** in the command palette moves the active tab to the next group, wrapping at the end.

In **Settings → Editor → Display**, turn on **Page Guide** and choose a column (80 by default). The guide marks a line-length target without changing how lines wrap.

Right-click a tab to keep a preview, close other tabs, close tabs to its right, or close saved tabs in that editor group. The three bulk close actions are also in the command palette. Closing the last view of an unsaved file asks once to save or discard; Cancel keeps the whole selection open. Other editor groups keep their tabs.

Rename a file or folder from its context menu. On macOS, select an item in the file navigator and press Return to rename it; press Escape to cancel.

### Editing, saving, and recovery

Edit and save UTF-8 text in the source view. Unsaved changes are marked on tabs, and See asks before closing them. If a file changes on disk, See preserves your edits and asks before overwriting it. Files shown with replacement characters remain read-only.

Use **Replace in File** in the command palette to replace one match or all matches in the editor; these edits can be undone. In the Find navigator, turn on **Replace** to preview the replacement next to each match. Replace individual matches from their rows or choose **Replace All** and confirm. Workspace replacement writes to disk, skips files with unsaved edits or stale matches, and cannot be undone from the editor. Replacement text is literal, including when the search uses a regular expression; leave it empty to delete the matches.

In the Find navigator, open the bookmark button next to the search field and choose **Save Current Query**. Saved queries remember the match options and file filters for this workspace. Select one from the same menu to rerun it, or choose **Remove Current Query** when it is active to forget it.

See caches unsaved text for open files so it can restore edits after an unexpected exit. If the disk version changed in the meantime, it preserves the recovered edits and asks before overwriting.

Use **Ctrl+G** or **Go to Line** in the command palette, then enter `:42` or `:42:8` to jump within the current text buffer. Line and column numbers start at 1; columns count UTF-8 bytes. Positions beyond the buffer are clamped. **Go Back** returns to the previous position.

Use **Next Counterpart** or **Previous Counterpart** to cycle through related files in the same folder, such as `server.go` and `server_test.go` or `Widget.h` and `Widget.mm`. The shortcuts are **Ctrl+Cmd+↓/↑** on macOS and **Ctrl+Shift+↓/↑** on Windows and Linux. To choose a file directly, open **Related Items → Counterparts** in the jump bar.

### WakaTime

In **Settings → WakaTime**, paste your [WakaTime API key](https://wakatime.com/settings/api-key) and choose **Save**. On first use, See downloads and verifies the official WakaTime CLI in your user cache. Leave the key blank and See never downloads or starts the CLI, even if you already use WakaTime in another editor. Clear the field and save to stop tracking across all See windows.

In trusted workspaces, reading and editing source count as coding; saving a changed file marks a write. Reading a file diff counts as code reviewing. Activity on the same file and in the same category is limited to one heartbeat every two minutes, except for writes. An idle window sends no periodic heartbeats.

See honors exclusion and name-hiding rules in the user’s `[settings]` section of `.wakatime.cfg`. To avoid using the wrong account or destination, it skips files under project-level `.wakatime` configurations and does not report when the user configuration uses `import_cfg`.

### Markdown preview

For a Markdown file, use the preview button in the editor bar or **Cmd+Shift+V** to open a preview tab, and drag that tab to an editor edge to read it beside the source. The preview uses the current buffer, so unsaved edits show up in it.

Images in their own paragraph can use Markdown image syntax or a standalone HTML `<img>` tag. Remote HTTP and HTTPS images are fetched when the preview opens, so their host can see the request. Other HTML blocks display as source.

### Video preview

Open a local MP4, M4V, MOV, WebM, MKV, AVI, or WMV file to play it with the system media engine. Controls provide play/pause, seeking, mute, volume, and looping. Switching away from a video pauses it; return and press Play to resume. Split editors keep separate playback positions, and closing a view releases its player. Use **Show File Bytes** to inspect the file instead.

Codec support depends on the operating system. Linux requires GStreamer 1.x, its base plugins, and the plugins for the codecs in the file. Unsupported or damaged media shows an error with Retry. Videos stream from disk without the source editor's file-size limit. On macOS, right-click a file in the navigator and choose **Quick Look** for a system preview of the saved file.

### Binary files

Other binary files open as a read-only hexadecimal view with offsets and printable ASCII, including files too large to open as text. Use **Show File Bytes** in the editor bar to inspect the bytes of any saved file; the view reads from disk, so unsaved edits are not shown there.

Click a byte and Shift-click, or hold Shift with the arrow keys, to select a range. **Copy Hex** copies up to 1 MiB. Enter a hexadecimal offset to jump, or search for text or a byte sequence prefixed with `hex:` — for example, `hex: 00 FF`.

## Go build and test tasks

Use **Go: Build Workspace** (**Cmd+Shift+B**) or **Go: Test Workspace** in the command palette to run `go build ./...` or `go test ./...` in a trusted workspace. Tasks use saved files; save edits first. The Tasks panel shows live output and completion status. Click a Go file location in the output to open it, or use **Tasks: Stop** to cancel. Closing the workspace cancels its task. Only one task runs per window; the newest 256 KiB of output is retained.

## Code intelligence

Language support comes from external servers. See installs and manages the ones it knows about, and uses anything you already have:

| Tool | Enables | Where it comes from |
| --- | --- | --- |
| [ripgrep](https://github.com/BurntSushi/ripgrep) (`rg`) | workspace text search | **Settings → Search**, `SEE_RG`, or `PATH` |
| [gopls](https://go.dev/gopls/) | Go definitions and hover help | **Settings → Code Intelligence**, `SEE_GOPLS`, `PATH`, or Go's bin directories |
| [SourceKit-LSP](https://github.com/swiftlang/sourcekit-lsp) | Swift code navigation and diagnostics | Xcode or a Swift toolchain with `sourcekit-lsp` on `PATH`; set `SEE_SOURCEKIT_LSP` to an absolute path to choose another copy |
| **tsrs** | TypeScript and JavaScript support | **Settings → Code Intelligence**, `SEE_TYPESCRIPT_LANGUAGE_SERVER`, or `PATH` |

Tools you install from Settings live in See's application data folder (`~/Library/Application Support/See` on macOS) and are never written into the workspace. See downloads ripgrep's release for your platform and checks it against the published SHA-256, builds gopls with your Go toolchain — so Go must be installed and on `PATH` first — and installs tsrs with Bun, or npm if Bun is unavailable. A copy See installed is used before one on `PATH`; remove it in Settings to go back to your own. Quick Open lists files without ripgrep.

tsrs is a TypeScript 7 implementation under active development, so expect it to move.

The app asks you to trust a folder when you open a supported source file: a server can invoke project tools and download dependencies or toolchains. Reading files does not require trust, and server executables inside the open workspace are not used. Use **Show Output** in the command palette, or **Output** in the bottom panel, to inspect server activity and errors; output is kept in memory for the current session.

Use **Cmd+Shift+M** or **Show Problems** to open the Problems navigator. In a trusted project, it starts the applicable language servers and lists the diagnostics they publish, including for files you have never opened. Servers that only diagnose open documents still report only those documents. Filter by file path, message, or source, then click a problem to jump to it. Unsaved edits hide old diagnostics for that file until its server reports against the new buffer version.

Use **F8** / **Shift+F8** or **Next Problem** / **Previous Problem** in the command palette to move through current-file diagnostics in source order, wrapping at either end. Navigation waits for fresh diagnostics after edits.

Use **Next Method** / **Previous Method** to move the caret to the name of the next or previous function, method or constructor in the current file, as JetBrains IDEs do. The shortcuts are **Ctrl+Option+↓/↑** on macOS and **Alt+↓/↑** on Windows and Linux, which replace the editor's move-line keys there. Navigation uses the language server's document symbols, stops at the first and last declaration, and waits for fresh symbols after edits.

Use **Search File Symbols** or type `@` in Open Quickly to list declarations in the current text file. Type after `@` to filter names, then select a result to jump to it. This uses the file’s language server and requires workspace trust. Results refresh when the active file or buffer changes.

Use **Related Items** in the editor jump bar, or **Find References** and **Find Callers** in the command palette, to move between locations. Callers uses the language server's incoming call hierarchy, so availability depends on the server.

## Keyboard shortcuts

These are the macOS shortcuts; on other platforms, use Ctrl in place of Cmd. The full list is also available in Settings.

| Action | Shortcut |
| --- | --- |
| Command palette | Cmd+Shift+P |
| Open folder | Cmd+O |
| New file | Cmd+N |
| New window | Cmd+Shift+N |
| Save / Save all | Cmd+S / Cmd+Shift+S |
| Open Quickly | Cmd+Shift+O or Cmd+P |
| Search file symbols | Alt+Cmd+O (or type `@` in Open Quickly) |
| Search workspace symbols | Cmd+T (or type `#` in Open Quickly) |
| Find in workspace | Cmd+Shift+F |
| Find in file | Cmd+F |
| Replace in file | Option+Cmd+F (macOS), Ctrl+H (Windows/Linux) |
| Replace in workspace | Cmd+Shift+H |
| Go to line / column | Ctrl+G |
| Toggle sidebar | Cmd+B or Cmd+0 |
| Toggle right sidebar | Alt+Cmd+B |
| Reveal in Project | Cmd+Shift+J |
| Open Markdown preview | Cmd+Shift+V |
| Go to definition | F12 |
| Next / previous problem in current file | F8 / Shift+F8 |
| Next / previous method in current file | Ctrl+Option+↓/↑ (macOS), Alt+↓/↑ (Windows/Linux) |
| Show Problems | Cmd+Shift+M |
| Find references | Shift+F12 |
| Navigate back / forward | Ctrl+- / Ctrl+Shift+- |
| Add editor right / below | Cmd+D / Cmd+Shift+D |
| Focus next / previous editor group | F6 / Shift+F6 |
| Switch tabs | Cmd+1–8, Cmd+9 for the last tab, Ctrl+Tab / Ctrl+Shift+Tab |
| Close tab (the window, once no tab is left) | Cmd+W |
| Close the workspace window (macOS) | Cmd+Shift+W |
| Toggle terminal | Cmd+Shift+Y or Ctrl+` |
| New terminal | Ctrl+Shift+` |
| New terminal tab (terminal focused) | Cmd+T |
| Split terminal right / down | Cmd+D / Cmd+Shift+D |
| Close terminal pane / tab | Cmd+W / Cmd+Shift+W |
| Zoom / unzoom the terminal pane | Cmd+Shift+Enter |
| Focus the terminal pane in a direction | Option+Cmd+←/→/↑/↓ |
| Switch terminal tabs | Cmd+1–9, Cmd+Shift+[ / ] |
| Rename terminal tab | Cmd+Shift+R |
| Clear terminal | Cmd+K |
| Move to the line's start / end (terminal focused) | Cmd+← / Cmd+→ |
| Delete to the line's start / end (terminal focused) | Cmd+Delete / Cmd+Fn+Delete |
| Settings | Cmd+, |

When a terminal has focus, the keys above act on the terminal: Cmd+D splits it instead of adding an editor, Cmd+W closes a pane instead of a tab, and Cmd+1–9 switch terminal tabs instead of editor tabs. The editing chords are the system's text fields': Cmd+←/→ move to the line's start and end, as Home and End do, Cmd+Delete and Cmd+Fn+Delete erase to them, and Shift selects. Split panes are resized by dragging the gap between them—the pointer shows the direction—and a double click on the gap puts the split back at half.

## Development

Run the verification command with Go, Git, ripgrep, gopls and Python 3 on PATH:

```sh
./scripts/verify.sh
```

It runs behavior and real-gopls integration tests, MyGo checks and changelog tests.
For quick feedback, use `CGO_ENABLED=0 go test ./...`; integration tests can skip
without their tools. The [test guide](./docs/testing.md) maps checks to behavior,
records the effectiveness audit and names the native surfaces still requiring
manual verification. Pull requests run the verification command on Linux,
macOS and Windows; POSIX release fixtures run on Linux/macOS.

The application UI and workspace orchestration live in the root package. `internal/workspace` handles file discovery and classification, `internal/search` implements search and Quick Open, `internal/git` reads repository state and diffs, and `internal/lsp`, `internal/uri`, and `internal/nav` support code navigation.

Settings and recent folders are stored in `See/config.json` under the operating system's user configuration directory.

#### Language servers

See wires in gopls, tsrs, clangd, cmake-language-server and SourceKit-LSP for the files they cover. Point it at another server with the `lsp` array of the configuration file:

```json
"lsp": [
  {
    "name": "rust-analyzer",
    "extensions": [".rs"],
    "command": ["rust-analyzer"]
  }
]
```

`name` is what Settings, the toolbar and the logs call the server. `extensions` are the file extensions it covers, `command` the executable and its arguments. `languages`, the LSP language IDs the server reports for them, default to the first; `"env"` adds environment variables and `"initializationOptions"` is sent verbatim when the server starts.

A configured server claims files no built-in server covers. An existing `.swift` configuration takes precedence over the built-in SourceKit-LSP support. Like the built-in servers, it runs only in a folder the user trusts — See asks before starting any of them.

Prepare user-facing notes from the commits since the last release. Run `python3 scripts/changelog/changelog.py context` to collect commit messages, authors, PR links where available, and changed files; use `--from <tag> --to <ref>` for another range. The [AI drafting prompt](./scripts/changelog/AI-PROMPT.md) explains how to format the credits in an Unreleased draft and verify it against the code. Fetch tags first if the checkout is shallow or missing tags.

With an authenticated GitHub CLI, the context command looks up PR authors’ GitHub handles. Use `--offline` to skip lookups and keep Git author names.

Review [`CHANGELOG.md`](./CHANGELOG.md), move the Unreleased notes into a new `## <version>` section, and set the same `version` in [`mygo.json`](./mygo.json). Check the notes, commit both files, and push the commit and matching tag, for example:

```sh
python3 scripts/changelog/changelog.py notes 0.4.5
git tag v0.4.5
git push origin main v0.4.5
```

The [release workflow](./.github/workflows/release.yml) pins the immutable tag SHA, verifies the asset matrix, generates unified `SHA256SUMS` and SLSA provenance attestations, builds macOS, Windows, and Linux packages and signed updates for amd64 and arm64 inside the protected `release` environment, and publishes the GitHub Release automatically once verification passes—no manual draft-publish step. The release and the in-app updater use the same changelog section. The release body starts with installer links, since the asset list also holds the delta files that installed copies use to update themselves. Versions containing a hyphen are marked as prereleases and are not offered by the default update checks. Failed jobs can be rerun from Actions: an unfinished draft is completed and published, while a published release is never overwritten or modified by a rerun.

The `MYGO_UPDATER_PRIVATE_KEY` Actions secret signs updates against the public key in `mygo.json`. Keep a secure backup of the private key: existing installations cannot accept updates signed by a different key. Every tagged version must have a nonempty changelog section with at least one bullet; the release check fails before building if it is missing.

The macOS packages use ad hoc signing and are not notarized, so Gatekeeper may block them on other Macs. Windows installers are unsigned and may trigger SmartScreen. Distribution without these warnings requires configuring platform signing certificates and, for macOS, Apple notarization; see [MyGo's signing instructions](https://mygo.egoist.dev/docs/github-actions).

### Canary builds

The [canary workflow](./.github/workflows/canary.yml) publishes one rolling [Canary prerelease](https://github.com/wibus-wee/see/releases/tag/canary) after every push to `main`; it can also be run manually from Actions. Each build is versioned `<version>-canary.<workflow run>`, the `canary` tag moves to the built commit, and the same release's assets are replaced rather than creating a release per commit. Uploads replace the update manifests after the packages and remove older versions' assets afterward, so installed copies always see a coherent manifest.

Canary builds are separate `See Canary` installations with their own bundle identifier and icon. They use the release asset URL as their update feed rather than the stable release feed, so an installed Canary keeps updating to newer Canaries. Stable builds are unchanged and do not offer Canaries. Because the workflow deliberately rewrites this prerelease, it is incompatible with GitHub immutable releases.
