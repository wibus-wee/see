package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/sahilm/fuzzy"

	"see/internal/git"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/nav"
	"see/internal/search"
	uriutil "see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

// quickOpenPanel searches files, or commands when the query starts with >.
func (a *App) quickOpenPanel() {
	c := ui.Current()
	q := &a.quick
	ui.Show(func() bool { return q.open.Get() }, func() {
		a.quickOpenOverlay(c)
	})
}

func (a *App) quickOpenOverlay(c *ui.Context) {
	q := &a.quick
	selection := ui.NewSignal(q.sel)
	type rankingInput struct {
		query    string
		revision int
	}
	ranked := ui.NewSignal(uint64(0))
	ui.Watch(func() rankingInput {
		return rankingInput{q.input.Get(), q.revision.Get()}
	}, func(next, _ rankingInput) {
		q.query = next.query
		a.rankQuick()
		selection.Set(q.sel)
		bumpGitView(ranked)
	})
	ui.OnFrame(func(ui.Frame) bool {
		if strings.HasPrefix(q.query, "@") {
			path, version := "", uint64(0)
			if st := a.activeEditor(); st != nil {
				path, version = a.activePath(), st.Buffer.Version()
			}
			if path != q.filePath || version != q.fileVersion {
				q.refreshView()
			}
		} else if _, _, targeted := splitQuickFileSymbol(q.query); targeted {
			path, version, loading := q.targetPath, uint64(0), false
			if path != "" && a.workspaceTrusted() {
				if d := a.docs[path]; d != nil {
					if d.buf != nil {
						version = d.buf.Version()
					}
					loading = d.loading
				}
			}
			if path != q.filePath || version != q.fileVersion || loading != q.targetLoading {
				q.refreshView()
			}
		}
		return true
	})
	close := func() {
		if !q.open.Peek() {
			return
		}
		target := q.returnFocus
		q.returnFocus = overlayFocusTarget{}
		q.modalListMode = false
		q.modalNav.Reset()
		a.closeQuickOpen()
		a.restoreOverlayFocus(target)
	}
	choose := a.chooseQuick
	ui.Overlay(func() {
		near, far := style.RGBA(0, 0, 0, 0.10), style.RGBA(0, 0, 0, 0.24)
		if ui.Untrack(c.Theme).Dark {
			near, far = style.RGBA(0, 0, 0, 0.32), style.RGBA(0, 0, 0, 0.52)
		}
		backdrop := ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Background(style.Transparent))
		backdrop.OnClick(close)
		backdrop.Children(func() {
			panel := ui.Column().Focusable().Label(locales.MsgOpenQuickly()).Style(style.Margin(76, 0, 0, 0), style.Width(600), style.MaxWidth(style.Percent(94)), style.MaxHeight(440), style.Radius(12), style.Padding(6), style.Gap(4), style.BorderWidth(1), style.BorderColor(colors().PopoverEdge), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: near}, style.BoxShadow{X: 0, Y: 18, Blur: 44, Spread: 0, Color: far})).Material(popoverGlass())

			var inputEl *ui.TextInputElement
			var scrollTo func(int)
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.OnShortcut(0, ui.KeyEscape, close)
			panel.OnKey(func(ev ui.KeyEvent) bool {
				if !a.modalEnabled() || !q.modalListMode {
					return false
				}
				if ev.Key == ui.KeyI && ev.Mods == 0 && inputEl != nil {
					q.modalListMode = false
					q.modalNav.Reset()
					inputEl.Focus()
					return true
				}
				if len(q.results) == 0 {
					if ev.Key == ui.KeyEscape && ev.Mods == 0 {
						close()
						return true
					}
					return false
				}
				switch q.modalNav.HandleKeyEvent(true, ev, len(q.results), &q.sel) {
				case PanelNavMoved:
					selection.Set(q.sel)
					if scrollTo != nil {
						scrollTo(q.sel)
					}
					return true
				case PanelNavActivate:
					choose(q.sel)
					return true
				case PanelNavCancel:
					close()
					return true
				}
				return false
			})
			panel.Children(func() {
				ui.Row().Style(style.Padding(5, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
					symbolIcon(icons.SearchSolid, 16, colors().Muted)
					in := ui.TextInput(q.input).Placeholder(locales.MsgOpenQuickly()).OnSubmit(func() { choose(q.sel) })
					inputEl = in
					in.Label(locales.MsgOpenQuickly()).Style(style.FontSize(17), style.Grow(1), style.Background(style.Transparent), style.BorderWidth(0)).AutoFocus()
					in.OnFocus(func(focused bool) {
						if focused {
							q.modalListMode = false
							q.modalNav.Reset()
						}
					})
					in.OnKey(func(ev ui.KeyEvent) bool {
						if ev.Key != ui.KeyEscape || ev.Mods != 0 {
							return false
						}
						if a.modalEnabled() && len(q.results) > 0 {
							q.modalListMode = true
							q.modalNav.Reset()
							panel.Focus()
							return true
						}
						close()
						return true
					})
					in.OnTextKey(func(key ui.TextKey) bool {
						if key.Mods != 0 || key.Key != ui.KeyDown && key.Key != ui.KeyUp {
							return false
						}
						if len(q.results) == 0 {
							return true
						}
						if key.Key == ui.KeyDown {
							q.sel = min(q.sel+1, len(q.results)-1)
						} else {
							q.sel = max(q.sel-1, 0)
						}
						selection.Set(q.sel)
						if scrollTo != nil {
							scrollTo(q.sel)
						}
						return true
					})
				})
				ui.Dynamic(func() {
					ranked.Get()
					scrollTo = nil
					commandMode := strings.HasPrefix(q.query, ">")
					_, _, targeted := splitQuickFileSymbol(q.query)
					fileSymbolMode := strings.HasPrefix(q.query, "@") || targeted
					symbolMode := strings.HasPrefix(q.query, "#") || fileSymbolMode
					lineMode := strings.HasPrefix(q.query, ":")
					if targeted && q.filePath != "" {
						ui.Row().Style(style.Padding(5, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
							fileIcon(filepath.Base(q.filePath), 16)
							ui.Text(a.workspacePath(q.filePath)).Style(style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
						})
					}
					// A workspace larger than the listing cap must not hide it: the
					// files past the cap cannot be opened from here, so the panel
					// says the list is partial — a bare "No Matches" would claim the
					// file does not exist when it may sit past the cap.
					partial := !commandMode && !symbolMode && !lineMode && q.truncated
					switch {
					case fileSymbolMode && !targeted && a.activeEditor() == nil:
						ui.Text(locales.Catalog.Format(i18n.Locale(), "fileSymbolsOpenText", nil)).Style(style.TextColor(colors().Muted), style.Padding(8))
					case lineMode && len(q.results) == 0:
						ui.Text(locales.Catalog.Format(i18n.Locale(), "goToLineHint", nil)).Style(style.TextColor(colors().Muted), style.Padding(8))
					case !commandMode && !lineMode && a.root == "":
						ui.Text(locales.MsgOpenAFolderToSearchFilesOrType()).Style(style.TextColor(colors().Muted), style.Padding(8))
					case symbolMode && !a.workspaceTrusted():
						ui.Button(a.trustSearchButton()).OnClick(func() {
							query := q.query
							close()
							a.requestTrust(func() { a.openQuickPanel(query) })
						})
					case symbolMode && !fileSymbolMode && strings.TrimSpace(q.query[1:]) == "":
						ui.Text(locales.MsgTypeASymbolNameToSearchTheWorkspace()).Style(style.TextColor(colors().Muted), style.Padding(8))
					case symbolMode && q.symbolLoading && len(q.results) == 0:
						ui.Row().Style(style.Padding(8), style.Gap(8)).Children(func() {
							ui.Spinner()
							ui.Text(locales.MsgSearchingSymbols()).Style(style.TextColor(colors().Muted))
						})
					case symbolMode && q.symbolErr != nil:
						ui.Text(q.symbolErr.Error()).Style(style.TextColor(colors().Err), style.Padding(8))
					case !commandMode && !symbolMode && !lineMode && q.listing:
						ui.Row().Style(style.Padding(8), style.Gap(8)).Children(func() {
							ui.Spinner()
							ui.Text(locales.MsgListingFiles()).Style(style.TextColor(colors().Muted))
						})
					case !commandMode && !symbolMode && !lineMode && q.err != nil:
						ui.Text(q.err.Error()).Style(style.TextColor(colors().Err), style.Padding(8))
					case len(q.results) == 0:
						ui.Text(locales.MsgNoMatches()).Style(style.TextColor(colors().Muted), style.Padding(8))
					default:
						ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(colors().Separator))
						label := locales.Files()
						if commandMode {
							label = "Commands"
						} else if symbolMode {
							label = "Symbols"
						}
						indices := make([]int, len(q.results))
						for i := range indices {
							indices[i] = i
						}
						rows := *q
						list := ui.List(indices, func(i int) int { return i }, func(i int, _ ui.ListRow) {
							ui.Dynamic(func() { a.quickRow(&rows, i, selection.Get() == i, choose) })
						}).Style(style.Grow(1), style.Width(style.Fill), style.MaxHeight(380)).Label(label)
						if symbolMode {
							list.Style(style.Height(float32(min(len(q.results), 10)) * 36))
						}
						scrollTo = func(i int) { list.ScrollTo(i, style.Center) }
					}
					if partial {
						ui.Text(locales.MsgOnlyTheFirstCountFilesAreListed(strconv.Itoa(maxQuickFiles))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(2, 8), style.SingleLine(true))
					}
				})
			})
		})
	})
}

func (a *App) quickRow(q *quickOpen, i int, selected bool, choose func(int)) {
	r := q.results[i]
	_, _, targeted := splitQuickFileSymbol(q.query)
	if strings.HasPrefix(q.query, "#") || strings.HasPrefix(q.query, "@") || targeted {
		s := q.symbols[i]
		row := ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(8), style.Radius(7), style.Align(style.Center))
		text, sub := colors().Text, colors().Muted
		if selected {
			row.Style(style.Background(style.Palette.Accent))
			text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.78)
		}
		row.OnClick(func() { choose(i) })
		row.Children(func() {
			ui.Text(s.name).Style(style.TextColor(text), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Textf("%s:%d", a.workspacePath(s.target.path), s.target.pos.Line+1).Style(style.FontSize(11.5), style.TextColor(sub), style.SingleLine(true), style.Ellipsis("…"))
		})
		return
	}
	if strings.HasPrefix(q.query, ">") || strings.HasPrefix(q.query, ":") {
		enabled := true
		shortcut, desc := "", ""
		if i < len(q.commands) {
			cmd := q.commands[i]
			enabled = a.commandEnabled(cmd.id)
			if cmd.key != "" {
				shortcut = keyLabel(cmd.mods, cmd.key)
			}
			desc = commandDescription(cmd.id)
		}
		row := ui.Row().Key(r.Path).Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(8), style.Radius(7), style.Align(style.Center)).Disabled(!enabled)
		text, sub := colors().Text, colors().Muted
		if selected {
			row.Style(style.Background(style.Palette.Accent))
			text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.80)
		}
		row.OnClick(func() { choose(i) })
		row.Children(func() {
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
				ui.Text(r.Path).Style(style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).TruncateMiddle()
				if desc != "" {
					ui.Text(desc).Style(style.FontSize(11), style.TextColor(sub), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				}
			})
			if shortcut != "" {
				ui.Text(shortcut).Style(style.FontSize(11.5), style.TextColor(sub), style.NoShrink(true))
			}
		})
		return
	}
	label := a.workspacePath(r.Path)
	hits := r.Hits
	if q.fileMatchLabels[r.Path] != label {
		hits = nil
	}
	dir, name := filepath.Split(filepath.FromSlash(label))
	row := ui.Row().Key(r.Path).Style(style.Width(style.Fill), style.Padding(5, 8), style.Gap(10), style.Align(style.Center), style.Radius(7))
	if selected {
		row.Style(style.Background(style.Palette.Accent))
	}
	row.OnClick(func() { choose(i) })
	row.Children(func() {
		fileIcon(name, 20)
		ui.Column().Style(style.Grow(1), style.Shrink(1)).Children(func() {
			nameStart := len(label) - len(name)
			highlightText(name, hits, nameStart, selected)
			color := colors().Muted
			if selected {
				color = style.RGBA(0xff, 0xff, 0xff, 0.78)
			}
			highlightTextStyle(strings.TrimSuffix(filepath.ToSlash(dir), "/"), hits, 0, 11, color)
		})
	})
}

// highlightText shows name with the characters the query matched bold,
// hits being byte offsets of the whole path and name starting at off.
func highlightText(name string, hits []int, off int, selected bool) {
	color := colors().Text
	if selected {
		color = style.RGB(0xff, 0xff, 0xff)
	}
	highlightTextStyle(name, hits, off, 13, color)
}

func highlightTextStyle(name string, hits []int, off int, fontSize float32, color style.Color) {
	ui.Row().Children(func() {
		run, bold := "", false
		flush := func() {
			if run == "" {
				return
			}
			t := ui.Text(run).Style(style.FontSize(fontSize), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"))
			if bold {
				t.Style(style.FontWeight(600))
			}
			run = ""
		}
		for i, r := range name {
			hit := slices.Contains(hits, off+i)
			if hit != bold {
				flush()
				bold = hit
			}
			run += string(r)
		}
		flush()
	})
}

// ----- Open Quickly: files by name, ranked by sahilm/fuzzy -----

type quickOpen struct {
	open             *ui.Signal[bool]
	input            *ui.Signal[string]
	revision         *ui.Signal[int]
	query            string
	ranked           string // the query results are of
	files            []string
	listing          bool
	scanGen          int // invalidations observed by the in-flight scan
	filesSeq         uint64
	filesCancel      context.CancelFunc
	fileMatchLabels  map[string]string
	truncated        bool
	err              error
	results          []search.Scored
	commands         []command // palette rows results indexes, command mode only
	list             *ui.ListElement[int, int]
	sel              int
	line             int // line to open, from a trailing :N in the query
	col              int // column to open, from a trailing :N:N
	gen              int
	symbols          []quickSymbol
	symbolCancel     context.CancelFunc
	symbolLoading    bool
	symbolErr        error
	filePath         string
	fileVersion      uint64
	fileSymbols      []quickSymbol
	fileLoaded       bool
	targetQuery      string
	targetFiles      []string
	targetPath       string
	targetLoading    bool
	transientDocPath string
	returnFocus      overlayFocusTarget
	modalNav         PanelModalNavigator
	modalListMode    bool
}

func newQuickOpen() quickOpen {
	return quickOpen{open: ui.NewSignal(false), input: ui.NewSignal(""), revision: ui.NewSignal(0)}
}

func (q *quickOpen) refreshView() {
	if q.revision != nil {
		q.revision.Set(q.revision.Peek() + 1)
	}
}

type quickSymbol struct {
	target target
	enc    string
	name   string
}

// maxQuickFiles bounds the files Open Quickly lists.
const maxQuickFiles = 200000

func (a *App) releaseQuickTransientDoc() {
	q := &a.quick
	if q.transientDocPath == "" {
		return
	}
	path := q.transientDocPath
	q.transientDocPath = ""
	a.releaseIfUnused(path)
}

func (a *App) closeQuickOpen() {
	q := &a.quick
	q.gen++
	if q.symbolCancel != nil {
		q.symbolCancel()
		q.symbolCancel = nil
	}
	q.symbolLoading = false
	a.releaseQuickTransientDoc()
	q.open.Set(false)
}

func (a *App) openQuickly() {
	a.openQuickPanel("")
}

func (a *App) openQuickPanel(query string) {
	q := &a.quick
	if !q.open.Peek() {
		q.returnFocus = a.captureOverlayFocus()
	}
	q.modalListMode = false
	q.modalNav.Reset()
	q.gen++
	if q.symbolCancel != nil {
		q.symbolCancel()
		q.symbolCancel = nil
	}
	q.query, q.ranked, q.sel = query, "\x00", 0
	q.line, q.col = 0, 0
	q.fileLoaded = false
	q.fileSymbols = nil
	// Opening the panel is the user's retry after a scan failure: the
	// sticky error clears here, so the scan below can run again.
	q.err = nil
	if !strings.HasPrefix(query, ":") && !strings.HasPrefix(query, "@") {
		a.ensureFiles()
	}
	q.input.Set(query)
	q.open.Set(true)
	q.refreshView()
}

// ensureFiles lists the workspace's files for Open Quickly and the tree's
// filter, once: the list lasts until the workspace changes or a refresh
// forgets it. A scan failure is sticky — q.err holds it — because anything
// else re-scans every frame forever: the failure post invalidates the
// ranking, the re-rank calls here, and the loop never ends. Opening Open
// Quickly clears the error, and workspace invalidations clear it alongside
// the file list — and invalidate the open panel's ranking, so the re-rank
// reaches this function and the scan is retried there. Those are the two
// deliberate retry points; anywhere else the error stands.
func (a *App) ensureFiles() {
	q := &a.quick
	if q.files != nil || q.listing || q.err != nil || a.root == "" {
		return
	}
	q.listing = true
	scanGen := q.scanGen
	gen := a.gen
	rootsEpoch := a.workspaceRootsEpoch
	q.filesSeq++
	seq := q.filesSeq
	logicalMultiRoot := len(a.workspaceFolderPaths()) > 1
	roots := existingWorkspaceRoots(a.workspaceFolderPaths())
	rootExcludes := make(map[string]workspaceExcludeRules, len(roots))
	rootIgnores := make(map[string]search.IgnoreFileOptions, len(roots))
	for _, root := range roots {
		settings := a.settingsForRoot(root)
		rootExcludes[root] = mergedSearchExcludes(settings)
		rootIgnores[root] = ignoreFileOptions(settings)
	}
	rg, _ := findRipgrep(a.root) // "" lists by walking
	ctx, cancel := context.WithCancel(a.wsCtx)
	q.filesCancel = cancel
	ignored := make(map[string]*git.Ignored, len(a.ignored))
	for root, ig := range a.ignored {
		ignored[root] = ig
	}
	nested := make(map[string][]string, len(roots))
	for _, root := range roots {
		nested[root] = nestedWorkspaceRootPrefixes(root, roots)
	}
	a.safeGo("app/find/ensureFiles", func() {
		var files []string
		seenFiles := map[string]bool{}
		var truncated bool
		var err error
		for _, root := range roots {
			limit := maxQuickFiles - len(files)
			if limit <= 0 {
				truncated = true
				break
			}
			excludePatterns := rootExcludes[root]
			ignoreFiles := rootIgnores[root]
			ig := ignored[root]
			if !ignoreFiles.All && (ignoreFiles.Global || ignoreFiles.Parent) {
				ig, _ = git.ReadIgnoredSources(ctx, root, !ignoreFiles.Global, !ignoreFiles.Parent)
			}
			nestedPrefixes := nested[root]
			skipDir := func(rel string) bool {
				return withinNestedWorkspaceRoot(rel, nestedPrefixes) ||
					(!ignoreFiles.All && ((ig != nil && ig.Dir(rel)) || nestedGitIgnored(root, rel, true)))
			}
			var rootFiles []string
			var rootTruncated bool
			rootFiles, rootTruncated, err = search.ListFiles(ctx, rg, root, limit, skipDir, func(rel string) bool {
				return withinNestedWorkspaceRoot(rel, nestedPrefixes) ||
					excludedByRules(excludePatterns, root, rel) ||
					(!ignoreFiles.All && nestedGitIgnored(root, rel, false))
			}, ignoreFiles)
			if err != nil {
				break
			}
			if logicalMultiRoot {
				for i, rel := range rootFiles {
					rootFiles[i] = filepath.Join(root, filepath.FromSlash(rel))
				}
			}
			for _, file := range rootFiles {
				if !seenFiles[file] {
					seenFiles[file] = true
					files = append(files, file)
				}
			}
			truncated = truncated || rootTruncated
			if rootTruncated {
				break
			}
		}
		a.post.Post(func() { a.finishQuickFileListing(gen, rootsEpoch, seq, scanGen, files, truncated, err, cancel) })
	})
}

func (a *App) finishQuickFileListing(gen int, rootsEpoch, seq uint64, scanGen int, files []string, truncated bool, err error, cancel context.CancelFunc) {
	q := &a.quick
	if a.gen != gen || a.workspaceRootsEpoch != rootsEpoch || q.filesSeq != seq {
		return
	}
	defer a.filter.refreshView()
	defer q.refreshView()
	cancel()
	q.filesCancel = nil
	q.listing = false
	if scanGen != q.scanGen {
		// The workspace changed while this scan ran: its result is
		// behind the disk by at least one event, and committing it
		// would serve that stale list indefinitely. Discard
		// instead: files stays nil, and the ranking is invalidated
		// so a consuming panel or filter re-enters the scan on its
		// next pass — without this the nil list would already have
		// been ranked, and nothing would scan again.
		if !strings.HasPrefix(q.query, ">") && !strings.HasPrefix(q.query, "#") && !strings.HasPrefix(q.query, "@") {
			q.ranked = "\x00"
		}
		a.filter.forQuery = ""
		return
	}
	q.files, q.truncated, q.err = files, truncated, err
	if err != nil {
		// A failed scan leaves no file list behind: a partial list
		// would pass for the workspace's contents while it is not,
		// and an empty non-nil list would pass for an empty
		// workspace. files stays nil — no valid list exists — and
		// err stays set, sticky until the panel is opened or the
		// workspace changes, so this frame does not re-scan forever.
		q.files = nil
	} else if q.files == nil {
		q.files = []string{}
	}
	if !strings.HasPrefix(q.query, ">") && !strings.HasPrefix(q.query, "#") && !strings.HasPrefix(q.query, "@") {
		q.ranked = "\x00" // rank files again
	}
	a.filter.forQuery = "" // filter again over the new list
}

func (a *App) invalidateQuickFiles() {
	q := &a.quick
	if q.filesCancel != nil {
		q.filesCancel()
		q.filesCancel = nil
	}
	q.filesSeq++
	q.listing, q.files, q.truncated, q.err = false, nil, false, nil
	q.fileMatchLabels = nil
	q.targetQuery, q.targetFiles, q.targetPath = "", nil, ""
	q.ranked = "\x00"
	q.refreshView()
}

func (a *App) searchWorkspaceFiles(files []string, query string, limit int) []search.Scored {
	if limit <= 0 {
		return nil
	}
	type candidate struct {
		path, label string
	}
	var paths []string
	owners := make(map[string][]candidate)
	for _, path := range files {
		root := a.workspaceRootForPath(path)
		rel := path
		if root != "" {
			rel = workspace.RelPath(root, path)
		}
		labels := []string{a.workspacePath(path)}
		if len(a.workspaceFolders) > 1 && root != "" {
			labels = append(labels, filepath.ToSlash(filepath.Join(a.workspaceFolderName(root), filepath.FromSlash(rel))), filepath.ToSlash(filepath.Join(filepath.Base(root), filepath.FromSlash(rel))), rel)
		}
		labels = slices.Compact(labels)
		for _, label := range labels {
			paths = append(paths, label)
			owners[label] = append(owners[label], candidate{path: path, label: label})
		}
	}
	matches := search.Files(paths, query, min(len(paths), limit*4))
	results := make([]search.Scored, 0, min(limit, len(matches)))
	seen := make(map[string]bool)
	labels := make(map[string]string)
	used := make(map[string]int)
	for _, match := range matches {
		candidates := owners[match.Path]
		index := used[match.Path]
		if index >= len(candidates) {
			continue
		}
		used[match.Path] = index + 1
		owner := candidates[index]
		if seen[owner.path] {
			continue
		}
		seen[owner.path] = true
		labels[owner.path] = owner.label
		results = append(results, search.Scored{Path: owner.path, Hits: match.Hits})
		if len(results) == limit {
			break
		}
	}
	a.quick.fileMatchLabels = labels
	return results
}

// rankCommands lists the commands the palette offers, ranked against
// the query. A command matches on three spellings at once — its dotted
// id (font.bigger), its English name, and the localized title — so a
// user typing either language, or the id itself, finds it. The best
// score of the three wins; rows keep the command, not the matched
// spelling, as their identity.
func (a *App) rankCommands(query string) ([]command, []search.Scored) {
	var visible []command
	for _, cmd := range commands() {
		if !a.commandModuleEnabled(cmd.id) {
			continue
		}
		switch cmd.id {
		case "git.revealLineCommit":
			if !a.canRevealLineCommit() {
				continue
			}
		case "history.file":
			if !a.canShowFileHistory() {
				continue
			}
		case "git.reviewPullRequest", "git.revealHead", "git.jumpToDate", "git.showLog", "git.showHistory":
			if a.git.root == "" {
				continue
			}
		case "git.stash":
			if a.git.root == "" || len(a.git.changes) == 0 {
				continue
			}
		}
		visible = append(visible, cmd)
	}
	if query == "" {
		scored := make([]search.Scored, len(visible))
		for i, cmd := range visible {
			scored[i] = search.Scored{Path: commandLabel(cmd.id)}
		}
		return visible, scored
	}
	type match struct {
		cmd   command
		score int
	}
	var matches []match
	for _, cmd := range visible {
		best := -1
		for _, spelling := range []string{commandLabel(cmd.id), cmd.name, cmd.id} {
			if m := fuzzy.FindNoSort(query, []string{spelling}); len(m) > 0 && m[0].Score > best {
				best = m[0].Score
			}
		}
		if best >= 0 {
			matches = append(matches, match{cmd, best})
		}
	}
	slices.SortStableFunc(matches, func(x, y match) int { return y.score - x.score })
	cmds := make([]command, len(matches))
	scored := make([]search.Scored, len(matches))
	for i, m := range matches {
		cmds[i] = m.cmd
		scored[i] = search.Scored{Path: commandLabel(m.cmd.id)}
	}
	return cmds, scored
}

// rankQuick ranks the files for the query when it changed.
func (a *App) rankQuick() {
	q := &a.quick
	fileQuery, _, targeted := splitQuickFileSymbol(q.query)
	if !targeted {
		a.releaseQuickTransientDoc()
	}
	if targeted {
		a.ensureFiles()
		if fileQuery != q.targetQuery || len(q.files) != len(q.targetFiles) || len(q.files) > 0 && &q.files[0] != &q.targetFiles[0] {
			q.targetQuery, q.targetFiles, q.targetPath = fileQuery, q.files, ""
			if files := a.searchWorkspaceFiles(q.files, fileQuery, 60); len(files) > 0 {
				q.targetPath = a.docPath(a.workspaceFilePath(files[0].Path))
			}
		}
		if q.transientDocPath != "" && (q.transientDocPath != q.targetPath || !a.workspaceTrusted()) {
			a.releaseQuickTransientDoc()
		}
		path, version, loading := q.targetPath, uint64(0), false
		if path != "" {
			if a.workspaceTrusted() {
				d := a.docs[path]
				if d == nil {
					d = &doc{path: path, uri: uriOf(path), name: filepath.Base(path)}
					a.docs[path] = d
					q.transientDocPath = path
					a.loadDoc(d)
				}
				if d.buf != nil {
					version = d.buf.Version()
				}
				loading = d.loading
			}
		}
		if q.targetLoading != loading {
			q.targetLoading = loading
			q.ranked = "\x00"
		}
		if path != q.filePath || version != q.fileVersion {
			q.filePath, q.fileVersion, q.fileLoaded, q.fileSymbols = path, version, false, nil
			q.ranked = "\x00"
		}
	}
	if strings.HasPrefix(q.query, "@") {
		path, version := "", uint64(0)
		if st := a.activeEditor(); st != nil {
			path, version = a.activePath(), st.Buffer.Version()
		}
		if path != q.filePath || version != q.fileVersion {
			q.filePath, q.fileVersion, q.fileLoaded, q.fileSymbols = path, version, false, nil
			q.ranked = "\x00"
		}
	}
	if q.ranked == q.query {
		return
	}
	q.ranked = q.query
	q.gen++
	if q.symbolCancel != nil {
		q.symbolCancel()
		q.symbolCancel = nil
	}
	q.symbolLoading, q.symbolErr = false, nil
	q.symbols = nil
	if strings.HasPrefix(q.query, ":") {
		q.results = nil
		q.line, q.col = 0, 0
		if path, line, col, ok := splitQuickPosition(q.query); ok && path == "" && a.canGoToLine() {
			q.line, q.col = line, col
			q.results = []search.Scored{{Path: fmt.Sprintf("%s %d:%d", commandLabel("line.goto"), line, max(col, 1))}}
		}
	} else if strings.HasPrefix(q.query, ">") {
		q.commands, q.results = a.rankCommands(strings.TrimSpace(q.query[1:]))
	} else if strings.HasPrefix(q.query, "@") || targeted {
		q.results = nil
		if q.filePath != "" {
			if d := a.docs[q.filePath]; targeted && d != nil && d.loading {
				q.symbolLoading = true
			} else if targeted && a.docs[q.filePath] != nil && a.docs[q.filePath].err != nil {
				q.symbolErr = a.docs[q.filePath].err
			} else if q.fileLoaded {
				a.filterFileSymbols()
			} else {
				a.searchFileSymbols()
			}
		}
	} else if strings.HasPrefix(q.query, "#") {
		q.results = nil
		if a.root != "" && a.workspaceTrusted() && strings.TrimSpace(q.query[1:]) != "" {
			a.searchSymbols(strings.TrimSpace(q.query[1:]))
		}
	} else {
		a.ensureFiles()
		query := q.query
		q.line, q.col = 0, 0
		if path, line, col, ok := splitQuickPosition(query); ok && line > 0 {
			q.line, q.col = line, col
			query = path
		}
		if query == "" {
			q.results = a.recentTabs()
		} else {
			q.results = a.searchWorkspaceFiles(q.files, query, 60)
		}
	}
	q.sel = 0
}

func (a *App) searchSymbols(query string) {
	q := &a.quick
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	q.symbolCancel, q.symbolLoading = cancel, true
	gen, ranked, request := a.gen, q.ranked, q.gen
	servers := []*langserver.Server{a.lsp, a.tsLSP, a.clangLSP, a.cmakeLSP}
	var active []langserver.Client
	for _, m := range a.customLSPs {
		if c := m.Current(); c != nil {
			active = append(active, c)
		}
	}
	if a.swiftLSP != nil {
		if c := a.swiftLSP.Current(); c != nil {
			active = append(active, c)
		}
	}
	a.safeGo("app/find/searchSymbols", func() {
		defer cancel()
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return
		}
		type answer struct {
			symbols []quickSymbol
			err     error
		}
		answers := make(chan answer, len(servers)+len(active))
		queryClient := func(c langserver.Client, err error) {
			var out []quickSymbol
			if err == nil {
				if client, ok := c.(interface {
					WorkspaceSymbols(context.Context, string) ([]lsp.WorkspaceSymbol, error)
				}); ok {
					var symbols []lsp.WorkspaceSymbol
					symbols, err = client.WorkspaceSymbols(ctx, query)
					for _, s := range symbols {
						if path, e := uriutil.ToPath(s.Location.URI); e == nil {
							out = append(out, quickSymbol{target: target{path: path, pos: s.Location.Range.Start}, enc: c.Encoding(), name: s.Name})
						}
					}
				}
			}
			answers <- answer{out, err}
		}
		count := len(active)
		for _, c := range active {
			a.safeGo("app/workspace-symbols", func() { queryClient(c, nil) })
		}
		for _, m := range servers {
			if m == nil {
				continue
			}
			count++
			a.safeGo("app/workspace-symbols", func() { queryClient(m.Get(ctx)) })
		}
		var symbols []quickSymbol
		var firstErr error
		for i := 0; i < count; i++ {
			var result answer
			select {
			case result = <-answers:
			case <-ctx.Done():
				firstErr = ctx.Err()
				i = count
				continue
			}
			symbols = append(symbols, result.symbols...)
			if firstErr == nil {
				firstErr = result.err
			}
			if len(result.symbols) > 0 {
				partial := append([]quickSymbol(nil), symbols...)
				a.post.Post(func() {
					if a.gen != gen || !q.open.Peek() || q.query != ranked || q.ranked != ranked || q.gen != request {
						return
					}
					q.symbols = partial
					q.results = make([]search.Scored, len(partial))
					q.refreshView()
				})
			}
		}
		a.post.Post(func() {
			if a.gen != gen || !q.open.Peek() || q.query != ranked || q.ranked != ranked || q.gen != request {
				return
			}
			q.symbolLoading, q.symbolCancel = false, nil
			q.symbols = symbols
			if len(symbols) == 0 {
				q.symbolErr = firstErr
			}
			q.results = make([]search.Scored, len(symbols))
			q.sel = 0
			q.refreshView()
		})
	})
}

// openQuickFile opens path as a regular tab in the focused group, at to
// when given. Open Quickly is an explicit open: it neither reuses the
// preview slot nor jumps to another group already showing the document.
func (a *App) openQuickFile(path string, to goTo) *doc {
	g := a.focus
	if g == nil {
		return nil
	}
	a.cancelNav()
	d := a.openIn(g, path, to)
	if d == nil {
		return nil
	}
	d.previewOpened, d.focusOnLoad = false, false
	a.pinPreview(g, d.path)
	a.recordSourceOpen(d)
	a.focusPreview = ""
	if isImagePath(a.activePath()) {
		a.focusPreview = a.activePath()
	}
	if st := g.eds[d.path]; st != nil {
		a.focusEditor = st
	} else if d.loading && d.buf == nil {
		d.focusOnLoad = true
	}
	return d
}

func (a *App) chooseQuick(i int) {
	q := &a.quick
	a.rankQuick()
	if i < 0 || i >= len(q.results) {
		return
	}
	q.returnFocus = overlayFocusTarget{}
	q.modalListMode = false
	q.modalNav.Reset()
	if strings.HasPrefix(q.query, ":") {
		if st := a.activeEditor(); st != nil {
			if here, ok := a.here(); ok {
				a.hist.Push(here)
			}
			a.cancelNav()
			offset := st.Buffer.Offset(editor.Pos{Line: q.line - 1, Col: max(q.col-1, 0)})
			st.Select(offset, offset)
			st.Refresh()
			a.recordActiveTab(a.focus)
			a.focusEditor = st
			a.closeQuickOpen()
			return
		}
		if g, d := a.activeLargeDoc(); d != nil {
			a.cancelNav()
			ctrl := a.largeDocControlFor(g, d)
			ctrl.scrollToLine(int64(q.line-1), d.largeDoc.LineCount())
			a.recordActiveTab(g)
			a.focusGroupTarget = g
			a.closeQuickOpen()
			return
		}
		return
	}
	p := q.results[i].Path
	_, _, targeted := splitQuickFileSymbol(q.query)
	if strings.HasPrefix(q.query, "#") || strings.HasPrefix(q.query, "@") || targeted {
		s := q.symbols[i]
		if a.focus != nil {
			if st := a.activeEditor(); st != nil {
				pos := st.CursorPos()
				a.hist.Push(nav.Entry{Path: a.activePath(), Line: pos.Line, ByteColumn: pos.Col})
			}
			a.cancelNav()
			pos := s.target.pos
			a.openQuickFile(s.target.path, goTo{lsp: &pos, enc: s.enc})
		}
		a.closeQuickOpen()
		return
	}
	a.closeQuickOpen()
	if strings.HasPrefix(q.query, ">") {
		if i < len(q.commands) {
			cmd := q.commands[i]
			if a.commandEnabled(cmd.id) {
				cmd.run(a)
				a.bumpEditorStatus()
			}
		}
		return
	}
	if q.line > 0 {
		path := a.workspaceFilePath(p)
		pos := editor.Pos{Line: q.line - 1, Col: q.col}
		if q.col > 0 {
			pos.Col = q.col - 1
		}
		a.openQuickFile(path, goTo{pos: &pos})
	} else {
		a.openQuickFile(a.workspaceFilePath(p), goTo{})
	}
}

// joinRoot is the one join of a quick-open path into the workspace: the
// list it comes from is validated when read, and anything malformed
// degrades to the root rather than reaching outside it.
func joinRoot(root, rel string) string {
	p, err := workspace.JoinRel(root, rel)
	if err != nil {
		return root
	}
	return p
}

func splitQuickFileSymbol(query string) (string, string, bool) {
	if query == "" || strings.ContainsAny(query[:1], ">#@:") {
		return "", "", false
	}
	i := strings.LastIndex(query, "@")
	if i <= 0 || query[i-1] == '/' || strings.Contains(query[i+1:], "/") {
		return "", "", false
	}
	return query[:i], query[i+1:], true
}

// maxQuickRecents bounds the files an empty Open Quickly lists.
const maxQuickRecents = 15

// recentTabs lists the files activated lately for Open Quickly's
// empty query, the one active most lately first. A file activated and
// since closed still lists, so it can be opened again without typing,
// while a file gone from disk or outside the workspace does not; and
// the current document sits it out, first as it would be.
func (a *App) recentTabs() []search.Scored {
	var out []search.Scored
	for i := len(a.recents) - 1; i >= 0 && len(out) < maxQuickRecents; i-- {
		path := a.recents[i]
		if a.root == "" || !a.withinWorkspace(path) || path == a.activePath() {
			continue
		}
		if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if len(a.workspaceFolders) > 1 {
			out = append(out, search.Scored{Path: path})
		} else if rel := workspace.RelPath(a.root, path); rel != path {
			out = append(out, search.Scored{Path: rel})
		}
	}
	return out
}

// splitQuickPosition splits a trailing :line or :line:col from an Open
// Quickly query, so that "foo.go:42" opens foo.go at line 42.
func splitQuickPosition(q string) (string, int, int, bool) {
	parts := strings.Split(q, ":")
	if len(parts) >= 3 {
		if line, err := strconv.Atoi(parts[len(parts)-2]); err == nil && line > 0 {
			if col, err := strconv.Atoi(parts[len(parts)-1]); err == nil && col >= 0 {
				return strings.Join(parts[:len(parts)-2], ":"), line, col, true
			}
		}
	}
	if len(parts) >= 2 {
		if line, err := strconv.Atoi(parts[len(parts)-1]); err == nil && line > 0 {
			return strings.Join(parts[:len(parts)-1], ":"), line, 0, true
		}
	}
	return q, 0, 0, false
}
