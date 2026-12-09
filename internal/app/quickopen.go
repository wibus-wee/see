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
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/operr"
	"see/internal/proc"
)

// quickOpenPanel searches files, or commands when the query starts with >.
func (a *App) quickOpenPanel() {
	c := ui.Current()
	q := &a.quick
	a.rankQuick()
	// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
	// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(0, ui.KeyEscape) {
		q.open = false
		return
	}
	ui.Overlay(func() {
		near, far := style.RGBA(0, 0, 0, 0.10), style.RGBA(0, 0, 0, 0.24)
		if c.Theme().Dark {
			near, far = style.RGBA(0, 0, 0, 0.32), style.RGBA(0, 0, 0, 0.52)
		}
		backdrop := ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Background(style.Transparent))
		backdrop.OnClick(func() { q.open = false })
		backdrop.Children(func() {
			// TODO(mygo 1.0): .Border(colors().PopoverEdge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel := ui.Column().Style(style.Margin(76, 0, 0, 0), style.Width(600), style.MaxWidth(style.Percent(94)), style.MaxHeight(440), style.Radius(12), style.Padding(6), style.Gap(4), style.BorderWidth(1), style.BorderColor(colors().PopoverEdge), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: near}, style.BoxShadow{X: 0, Y: 18, Blur: 44, Spread: 0, Color: far})).Material(popoverGlass())

			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.Children(func() {
				ui.Row().Style(style.Padding(5, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
					symbolIcon(icons.SearchSolid, 16, colors().Muted)
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep q.query in a *ui.Signal and pass it
					in := ui.TextInput(&q.query).Placeholder(locales.MsgOpenQuickly()).Label(locales.MsgOpenQuickly()).Style(style.FontSize(17), style.Grow(1), style.Background(style.Transparent), style.BorderWidth(0)).AutoFocus()
					// The field has the keyboard: it takes the list's keys.
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
					switch {
					case in.Submitted():
						a.chooseQuick(q.sel)
					case in.Shortcut(0, ui.KeyEscape):
						q.open = false
					case in.Shortcut(0, ui.KeyDown):
						q.sel = min(q.sel+1, len(q.results)-1)
						q.list.ScrollTo(q.sel, style.Center)
					case in.Shortcut(0, ui.KeyUp):
						q.sel = max(q.sel-1, 0)
						q.list.ScrollTo(q.sel, style.Center)
					}
				})
				a.rankQuick()
				commandMode := strings.HasPrefix(q.query, ">")
				_, _, targeted := splitQuickFileSymbol(q.query)
				fileSymbolMode := strings.HasPrefix(q.query, "@") || targeted
				symbolMode := strings.HasPrefix(q.query, "#") || fileSymbolMode
				lineMode := strings.HasPrefix(q.query, ":")
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if targeted && q.filePath != "" {
					ui.Row().Style(style.Padding(5, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
						fileIcon(filepath.Base(q.filePath), 16)
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(a.workspacePath(q.filePath)).Style(style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
				}
				// A workspace larger than the listing cap must not hide it: the
				// files past the cap cannot be opened from here, so the panel
				// says the list is partial — a bare "No Matches" would claim the
				// file does not exist when it may sit past the cap.
				partial := !commandMode && !symbolMode && !lineMode && q.truncated
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case fileSymbolMode && !targeted && a.activeEditor() == nil:
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.Catalog.Format(i18n.Locale(), "fileSymbolsOpenText", nil)).Style(style.TextColor(colors().Muted), style.Padding(8))
				case lineMode && len(q.results) == 0:
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.Catalog.Format(i18n.Locale(), "goToLineHint", nil)).Style(style.TextColor(colors().Muted), style.Padding(8))
				case !commandMode && !lineMode && a.root == "":
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgOpenAFolderToSearchFilesOrType()).Style(style.TextColor(colors().Muted), style.Padding(8))
				case symbolMode && !a.workspaceTrusted():
					// TODO(mygo 1.0): this handler changes q.open, a.trustAsk, a.afterTrust, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(a.trustSearchButton()).OnClick(func() {
						query := q.query
						q.open = false
						a.trustAsk = true
						a.afterTrust = func() { a.openQuickPanel(query) }
					})
				case symbolMode && !fileSymbolMode && strings.TrimSpace(q.query[1:]) == "":
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgTypeASymbolNameToSearchTheWorkspace()).Style(style.TextColor(colors().Muted), style.Padding(8))
				case symbolMode && q.symbolLoading && len(q.results) == 0:
					ui.Row().Style(style.Padding(8), style.Gap(8)).Children(func() {
						ui.Spinner()
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.MsgSearchingSymbols()).Style(style.TextColor(colors().Muted))
					})
				case symbolMode && q.symbolErr != nil:
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(q.symbolErr.Error()).Style(style.TextColor(colors().Err), style.Padding(8))
				case !commandMode && !symbolMode && !lineMode && q.listing:
					ui.Row().Style(style.Padding(8), style.Gap(8)).Children(func() {
						ui.Spinner()
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.MsgListingFiles()).Style(style.TextColor(colors().Muted))
					})
				case !commandMode && !symbolMode && !lineMode && q.err != nil:
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(q.err.Error()).Style(style.TextColor(colors().Err), style.Padding(8))
				case len(q.results) == 0:
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgNoMatches()).Style(style.TextColor(colors().Muted), style.Padding(8))
				default:
					// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(colors().Separator))
					label := locales.Files()
					if commandMode {
						label = "Commands"
					} else if symbolMode {
						label = "Symbols"
					}
					// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
					list := ui.List(&q.list, len(q.results), func(i int) { a.quickRow(i) }).Style(style.Grow(1), style.Width(style.Fill), style.MaxHeight(380)).Label(label)
					if symbolMode {
						// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
						list.Height(float32(min(len(q.results), 10)) * 36)
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if partial {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgOnlyTheFirstCountFilesAreListed(strconv.Itoa(maxQuickFiles))).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(2, 8), style.SingleLine(true))
				}
			})
		})
	})
}

func (a *App) quickRow(i int) {
	q := &a.quick
	r := q.results[i]
	selected := i == q.sel
	_, _, targeted := splitQuickFileSymbol(q.query)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if strings.HasPrefix(q.query, "#") || strings.HasPrefix(q.query, "@") || targeted {
		s := q.symbols[i]
		row := ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(8), style.Radius(7), style.Align(style.Center))
		text, sub := colors().Text, colors().Muted
		if selected {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(style.Palette.Accent)
			text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.78)
		}
		row.OnClick(func() { a.chooseQuick(i) })
		row.Children(func() {
			// TODO(mygo 1.0): .TextColor(text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.name).Style(style.TextColor(text), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			// TODO(mygo 1.0): .TextColor(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%s:%d", a.workspacePath(s.target.path), s.target.pos.Line+1).Style(style.FontSize(11.5), style.TextColor(sub), style.SingleLine(true), style.Ellipsis("…"))
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(style.Palette.Accent)
			text, sub = style.RGB(0xff, 0xff, 0xff), style.RGBA(0xff, 0xff, 0xff, 0.80)
		}
		row.OnClick(func() { a.chooseQuick(i) })
		row.Children(func() {
			// TODO(mygo 1.0): .TextColor(text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(r.Path).Style(style.TextColor(text), style.Grow(1), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).TruncateMiddle()
			if shortcut != "" {
				// TODO(mygo 1.0): .TextColor(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
	}
	row.OnClick(func() { a.chooseQuick(i) })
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
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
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
