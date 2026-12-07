package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"see/locales"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/operr"
	"see/internal/proc"
)

// quickOpenPanel searches files, or commands when the query starts with >.
func (a *App) quickOpenPanel(c *ui.Context) {
	q := &a.quick
	a.rankQuick()
	if c.Shortcut(0, ui.KeyEscape) {
		q.open = false
		return
	}
	ui.Overlay(c, func() {
		near, far := ui.RGBA(0, 0, 0, 0.10), ui.RGBA(0, 0, 0, 0.24)
		if c.Theme().Dark {
			near, far = ui.RGBA(0, 0, 0, 0.32), ui.RGBA(0, 0, 0, 0.52)
		}
		backdrop := ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Background(ui.Transparent)
		backdrop.OnClick(func() { q.open = false })
		backdrop.Children(func() {
			panel := ui.Column(c).Margin(76, 0, 0, 0).Width(600).MaxWidthPercent(94).MaxHeight(440).Radius(12).Padding(6).Gap(4).
				Material(popoverGlass()).Border(1, colors(c).PopoverEdge).
				Shadow(0, 1, 3, 0, near).Shadow(0, 18, 44, 0, far)
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.Children(func() {
				ui.Row(c).Padding(5, 8).Gap(8).AlignItems(ui.Center).Children(func() {
					symbolIcon(c, icons.SearchSolid, 16, colors(c).Muted)
					in := ui.TextInput(c, &q.query).Label(locales.MsgOpenQuickly()).Placeholder(locales.MsgOpenQuickly()).FontSize(17).Grow(1).AutoFocus().Background(ui.Transparent).BorderWidth(0)
					// The field has the keyboard: it takes the list's keys.
					switch {
					case in.Submitted():
						a.chooseQuick(q.sel)
					case in.Shortcut(0, ui.KeyEscape):
						q.open = false
					case in.Shortcut(0, ui.KeyDown):
						q.sel = min(q.sel+1, len(q.results)-1)
						q.list.ScrollTo(q.sel, ui.Center)
					case in.Shortcut(0, ui.KeyUp):
						q.sel = max(q.sel-1, 0)
						q.list.ScrollTo(q.sel, ui.Center)
					}
				})
				a.rankQuick()
				commandMode := strings.HasPrefix(q.query, ">")
				_, _, targeted := splitQuickFileSymbol(q.query)
				fileSymbolMode := strings.HasPrefix(q.query, "@") || targeted
				symbolMode := strings.HasPrefix(q.query, "#") || fileSymbolMode
				lineMode := strings.HasPrefix(q.query, ":")
				if targeted && q.filePath != "" {
					ui.Row(c).Padding(5, 8).Gap(8).AlignItems(ui.Center).Children(func() {
						fileIcon(c, filepath.Base(q.filePath), 16)
						ui.Text(c, a.workspacePath(q.filePath)).TextColor(colors(c).Muted).SingleLine().Ellipsis("…").MinWidth(0)
					})
				}
				// A workspace larger than the listing cap must not hide it: the
				// files past the cap cannot be opened from here, so the panel
				// says the list is partial — a bare "No Matches" would claim the
				// file does not exist when it may sit past the cap.
				partial := !commandMode && !symbolMode && !lineMode && q.truncated
				switch {
				case fileSymbolMode && !targeted && a.activeEditor() == nil:
					ui.Text(c, locales.Catalog.Format(i18n.Locale(), "fileSymbolsOpenText", nil)).TextColor(colors(c).Muted).Padding(8)
				case lineMode && len(q.results) == 0:
					ui.Text(c, locales.Catalog.Format(i18n.Locale(), "goToLineHint", nil)).TextColor(colors(c).Muted).Padding(8)
				case !commandMode && !lineMode && a.root == "":
					ui.Text(c, locales.MsgOpenAFolderToSearchFilesOrType()).TextColor(colors(c).Muted).Padding(8)
				case symbolMode && !a.workspaceTrusted():
					if ui.Button(c, a.trustSearchButton()).Clicked() {
						query := q.query
						q.open = false
						a.trustAsk = true
						a.afterTrust = func() { a.openQuickPanel(query) }
					}
				case symbolMode && !fileSymbolMode && strings.TrimSpace(q.query[1:]) == "":
					ui.Text(c, locales.MsgTypeASymbolNameToSearchTheWorkspace()).TextColor(colors(c).Muted).Padding(8)
				case symbolMode && q.symbolLoading && len(q.results) == 0:
					ui.Row(c).Padding(8).Gap(8).Children(func() { ui.Spinner(c); ui.Text(c, locales.MsgSearchingSymbols()).TextColor(colors(c).Muted) })
				case symbolMode && q.symbolErr != nil:
					ui.Text(c, q.symbolErr.Error()).TextColor(colors(c).Err).Padding(8)
				case !commandMode && !symbolMode && !lineMode && q.listing:
					ui.Row(c).Padding(8).Gap(8).Children(func() {
						ui.Spinner(c)
						ui.Text(c, locales.MsgListingFiles()).TextColor(colors(c).Muted)
					})
				case !commandMode && !symbolMode && !lineMode && q.err != nil:
					ui.Text(c, q.err.Error()).TextColor(colors(c).Err).Padding(8)
				case len(q.results) == 0:
					ui.Text(c, locales.MsgNoMatches()).TextColor(colors(c).Muted).Padding(8)
				default:
					ui.Box(c).Height(1).FillWidth().Background(colors(c).Separator)
					label := locales.Files()
					if commandMode {
						label = "Commands"
					} else if symbolMode {
						label = "Symbols"
					}
					list := ui.List(c, &q.list, len(q.results), func(i int) { a.quickRow(c, i) }).Grow(1).FillWidth().MaxHeight(380).Label(label)
					if symbolMode {
						list.Height(float32(min(len(q.results), 10)) * 36)
					}
				}
				if partial {
					ui.Text(c, locales.MsgOnlyTheFirstCountFilesAreListed(strconv.Itoa(maxQuickFiles))).FontSize(11).TextColor(colors(c).Muted).Padding(2, 8).SingleLine()
				}
			})
		})
	})
}

func (a *App) quickRow(c *ui.Context, i int) {
	q := &a.quick
	r := q.results[i]
	selected := i == q.sel
	_, _, targeted := splitQuickFileSymbol(q.query)
	if strings.HasPrefix(q.query, "#") || strings.HasPrefix(q.query, "@") || targeted {
		s := q.symbols[i]
		row := ui.Row(c.Key(i)).FillWidth().Padding(6, 8).Gap(8).Radius(7).AlignItems(ui.Center)
		text, sub := colors(c).Text, colors(c).Muted
		if selected {
			row.Background(c.Theme().Accent)
			text, sub = ui.RGB(0xff, 0xff, 0xff), ui.RGBA(0xff, 0xff, 0xff, 0.78)
		}
		row.OnClick(func() { a.chooseQuick(i) })
		row.Children(func() {
			ui.Text(c, s.name).TextColor(text).Grow(1).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, fmt.Sprintf("%s:%d", a.workspacePath(s.target.path), s.target.pos.Line+1)).FontSize(11.5).TextColor(sub).SingleLine().Ellipsis("…")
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
		row := ui.Row(c.Key(r.Path)).FillWidth().Padding(6, 8).Gap(8).Radius(7).AlignItems(ui.Center).Disabled(!enabled)
		text, sub := colors(c).Text, colors(c).Muted
		if selected {
			row.Background(c.Theme().Accent)
			text, sub = ui.RGB(0xff, 0xff, 0xff), ui.RGBA(0xff, 0xff, 0xff, 0.80)
		}
		row.OnClick(func() { a.chooseQuick(i) })
		row.Children(func() {
			ui.Text(c, r.Path).TextColor(text).Grow(1).Shrink(1).SingleLine().Ellipsis("…").TruncateMiddle().MinWidth(0)
			if shortcut != "" {
				ui.Text(c, shortcut).FontSize(11.5).TextColor(sub).Shrink(0)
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
	row := ui.Row(c.Key(r.Path)).FillWidth().Padding(5, 8).Gap(10).AlignItems(ui.Center).Radius(7)
	if selected {
		row.Background(c.Theme().Accent)
	}
	row.OnClick(func() { a.chooseQuick(i) })
	row.Children(func() {
		fileIcon(c, name, 20)
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			nameStart := len(label) - len(name)
			highlightText(c, name, hits, nameStart, selected)
			color := colors(c).Muted
			if selected {
				color = ui.RGBA(0xff, 0xff, 0xff, 0.78)
			}
			highlightTextStyle(c, strings.TrimSuffix(filepath.ToSlash(dir), "/"), hits, 0, 11, color)
		})
	})
}

// highlightText shows name with the characters the query matched bold,
// hits being byte offsets of the whole path and name starting at off.
func highlightText(c *ui.Context, name string, hits []int, off int, selected bool) {
	color := colors(c).Text
	if selected {
		color = ui.RGB(0xff, 0xff, 0xff)
	}
	highlightTextStyle(c, name, hits, off, 13, color)
}

func highlightTextStyle(c *ui.Context, name string, hits []int, off int, fontSize float32, color ui.Color) {
	ui.Row(c).Children(func() {
		run, bold := "", false
		flush := func() {
			if run == "" {
				return
			}
			t := ui.Text(c, run).FontSize(fontSize).TextColor(color).SingleLine().Ellipsis("…")
			if bold {
				t.FontWeight(600)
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
