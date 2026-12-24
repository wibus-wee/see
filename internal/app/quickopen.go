package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/operr"
	"see/internal/proc"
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
		shortcut := ""
		if i < len(q.commands) {
			cmd := q.commands[i]
			enabled = a.commandEnabled(cmd.id)
			if cmd.key != "" {
				shortcut = keyLabel(cmd.mods, cmd.key)
			}
		}
		row := ui.Row().Key(r.Path).Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(8), style.Radius(7), style.Align(style.Center)).Disabled(!enabled)
		text, sub := colors().Text, colors().Muted
		if selected {
			row.Style(style.Background(style.Palette.Accent))
			text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.80)
		}
		row.OnClick(func() { choose(i) })
		row.Children(func() {
			ui.Text(r.Path).Style(style.TextColor(text), style.Grow(1), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).TruncateMiddle()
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

func shortErr(err error) string {
	s := err.Error()
	var failure *operr.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case operr.PermissionDenied:
			// Workspace binaries are never run, so this is almost always
			// a launch denied by the trust boundary rather than a file mode.
			s = "denied: executables inside the workspace are never run"
			if !errors.Is(err, proc.ErrUntrustedExecutable) {
				s = "permission denied"
			}
		case operr.NotFound:
			s = "not installed"
		case operr.Timeout:
			s = "timed out"
		case operr.Unexpected:
			// The bare "unexpected (persistent)" a spent restart budget
			// leaves says nothing: say what persistent means here, and
			// that Retry restarts the server.
			if failure.Status == operr.Persistent {
				s = locales.MsgServerCrashedRepeatedly()
			}
		}
	}
	if len(s) > 80 {
		s = s[:77] + "…"
	}
	return s
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
