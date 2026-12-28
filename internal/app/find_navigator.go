package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/proc"
	"see/internal/search"
	"see/locales"
)

// findNavigator is Xcode's Find navigator: the query, its options, and
// the matches by file, found with ripgrep.
func (a *App) findNavigator() {
	f := &a.find
	toggle := func(signal *ui.Signal[bool], option *bool, label, name, tip string) {
		ui.Toggle(signal, label).OnChange(func() {
			*option = signal.Peek()
			a.runFind()
		}).Label(name).Tooltip(tip).KeepFocus()
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
			a.findQueryField()
			a.savedFindMenu()
		})
		ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Wrap(true)).Children(func() {
			toggle(f.caseSensitive, &f.opts.CaseSensitive, "Aa", locales.MsgMatchCase(), locales.MsgMatchCase())
			toggle(f.wholeWord, &f.opts.WholeWord, "W", locales.MsgWholeWords(), locales.MsgMatchWholeWords())
			toggle(f.regexp, &f.opts.Regexp, ".*", locales.MsgRegularExpression(), locales.MsgRegularExpression())
			ui.Box().Style(style.Grow(1))
			ui.Toggle(f.replace, locales.WorkspaceReplace()).OnChange(func() {
				f.showReplace, f.confirm = f.replace.Peek(), false
				f.refreshView()
			}).KeepFocus()
			ui.Toggle(f.filters, locales.MsgFilters()).OnChange(func() {
				f.showFilters = f.filters.Peek()
			}).Tooltip(locales.MsgFilesToIncludeAndExclude()).KeepFocus()
		})
		ui.Show(f.filters, func() {
			include, exclude := locales.MsgIncludeGoCmd(), locales.MsgExcludeTestGo()
			ui.TextInput(f.include).OnChange(func() { f.opts.Include = f.include.Peek(); a.findSoon() }).
				Placeholder(include).Label(include).Style(style.Width(style.Fill))
			ui.TextInput(f.exclude).OnChange(func() { f.opts.Exclude = f.exclude.Peek(); a.findSoon() }).
				Placeholder(exclude).Label(exclude).Style(style.Width(style.Fill))
		})
		ui.Show(f.replace, a.findReplaceControls)
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Dynamic(func() { f.revision.Get(); a.findSummary() })
			ui.Box().Style(style.Grow(1))
			ui.Dynamic(func() {
				f.revision.Get()
				if len(f.results) == 0 {
					return
				}
				if f.expanded.Len() > 0 {
					glyphButton(icons.Collapse, locales.MsgCollapseAllResults(), locales.MsgCollapseAllResults(), false, false).OnClick(f.collapseAll)
				} else {
					glyphButton(icons.Expand, locales.MsgExpandAllResults(), locales.MsgExpandAllResults(), false, false).OnClick(f.expandAll)
				}
				treeMode := f.compactTree != nil && f.compactTree.Get()
				glyphButton(icons.Folder, "View as Directory Tree", "Toggle Compact Directory Tree", treeMode, false).OnClick(func() {
					if f.compactTree == nil {
						return
					}
					next := !f.compactTree.Peek()
					f.compactTree.Set(next)
					if next && !f.collapseNew {
						a.expandCompactFindDirs()
					}
					f.refreshView()
				})
				ui.Button(searchEditText("searchEditOpen")).Style(style.FontSize(11), style.Height(20), style.Padding(1, 7), style.NoShrink(true)).KeepFocus().
					Disabled(f.running).Tooltip(searchEditText("searchEditOpenHint")).OnClick(a.openSearchEdit)
			})
		})
	})
	tree := ui.Tree(func() []findKey {
		f.revision.Get()
		return a.findRoots()
	}, treeKey[findKey], func(k findKey) []findKey {
		f.revision.Get()
		return a.findChildren(k)
	}, func(k findKey, _ ui.TreeRow) {
		ui.Dynamic(func() {
			f.revision.Get()
			a.findRow(k)
		})
	}).Expanded(f.expanded).Prefix(outlinePrefix(6)).Select(f.selected).OnActivate(a.activateFindRow).
		Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, sidebarInset)).Label(locales.MsgFindResults())
	f.list = tree
	tree.Element.OnKey(func(ev ui.KeyEvent) bool { return a.handleFindTreeModalKey(ev, tree) })
}

// findQueryField is the query input of the Find navigator: a magnifying
// glass, the text, and a button clearing it while it holds any, as
// Escape does then. It builds on TextInputBase rather than SearchField,
// whose input keeps a minimum width of its own that leaves a narrow
// sidebar no room to shrink into: this one's input gives up all of its
// width, and the row wraps nothing out of view.
func (a *App) findQueryField() {
	f := &a.find
	c := ui.Current()
	focused := ui.NewSignal(false)
	row := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6), style.Padding(4.5, 10), style.Radius(func() float32 { return c.Theme().Radius }),
		style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Cursor(style.CursorText),
		style.Dynamic(func() style.Attr {
			if focused.Get() {
				return style.BorderColor(style.Palette.Accent)
			}
			t := c.Theme()
			return style.Hover(style.BorderColor(t.Border.Mix(t.Text, 0.25)))
		})).Label(locales.MsgFindInWorkspace())
	row.Children(func() {
		symbolIcon(icons.Search, 15, colors().Muted)
		input := ui.TextInputBase(f.query).OnChange(func() {
			f.opts.Query = f.query.Peek()
			a.findSoon()
		}).OnSubmit(a.runFind)
		f.field = input
		input.Placeholder(locales.MsgFindInWorkspace()).Style(style.Grow(1), style.MinWidth(0)).Label(locales.MsgFindInWorkspace()).
			OnFocus(focused.Set).OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key != ui.KeyEscape || f.query.Peek() == "" {
				return false
			}
			f.opts.Query = ""
			f.query.Set("")
			a.findSoon()
			return true
		})
		if f.focus {
			f.focusField()
		}
		ui.Show(func() bool { return f.query.Get() != "" }, func() {
			clear := ui.ButtonBase().Label(locales.MsgClear()).Tooltip(locales.MsgClear()).
				Style(style.Padding(2), style.Radius(3), style.NoShrink(true), pressBackground(pillColor)).KeepFocus()
			clear.Children(func() { symbolIcon(icons.Close, 11, colors().Muted) })
			clear.OnClick(func() {
				f.opts.Query = ""
				f.query.Set("")
				a.findSoon()
				input.Focus()
			})
		})
	})
	row.OnClick(func() { f.field.Focus() })
}

func (a *App) savedFindMenu() {
	f := &a.find
	current := f.currentQuery()
	queries := a.cfg.SavedFindQueries[a.workspaceID]
	saved := slices.Contains(queries, current)
	label := locales.MsgSavedFindQueries()

	glyphButton(icons.Bookmark, label, label, saved, a.workspaceID == "" || f.replacing).
		Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).PopoverMenuButton(func(m *ui.Menu) {
		current := f.currentQuery()
		queries := a.cfg.SavedFindQueries[a.workspaceID]
		saved := slices.Contains(queries, current)
		m.MaxWidth(320)
		action := locales.MsgSaveFindQuery()
		if saved {
			action = locales.MsgRemoveSavedFindQuery()
		}

		m.Item(action).Disabled(strings.TrimSpace(current.Query) == "").OnClick(func() { a.setSavedFindQuery(current, !saved) })
		m.Separator()
		if len(queries) == 0 {
			m.Item(locales.MsgNoSavedFindQueries()).Disabled(true)
		}
		for _, query := range queries {
			var details []string
			if query.CaseSensitive {
				details = append(details, locales.MsgMatchCase())
			}
			if query.WholeWord {
				details = append(details, locales.MsgWholeWords())
			}
			if query.Regexp {
				details = append(details, locales.MsgRegularExpression())
			}
			if query.Include != "" {
				details = append(details, locales.MsgSavedFindInclude(query.Include))
			}
			if query.Exclude != "" {
				details = append(details, locales.MsgSavedFindExclude(query.Exclude))
			}
			if query.Replacement != "" {
				details = append(details, "→ "+query.Replacement)
			}
			item := m.Item(query.Query).Checked(query == current)
			if len(details) > 0 {
				item.Subtitle(strings.Join(details, " · "))
			}
			item.OnClick(func() { a.rerunSavedFindQuery(query) })
		}
	}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: style.End}, Panel: popoverMenuPanel()})
}

func (a *App) findSummary() {
	f := &a.find
	var msg string
	color := colors().Muted
	switch {
	case f.err != nil && f.err == search.ErrNoRipgrep:
		msg, color = "Finding needs ripgrep: install it in Settings, or "+search.InstallHint()+".", colors().Err
	case f.err != nil && errors.Is(f.err, proc.ErrUntrustedExecutable):
		msg, color = "Finding is off: executables inside this workspace are never run. Install ripgrep in Settings, or "+search.InstallHint()+".", colors().Err
	case f.err != nil:
		msg, color = f.err.Error(), colors().Err
	case f.running && f.stats.Matches == 0:
		msg = "Searching…"
	case strings.TrimSpace(f.ran.Query) == "":
		return
	case f.stats.Matches == 0 && !f.running:
		msg = "No results"
		if f.stats.BacktrackCappedFiles > 0 {
			msg += fmt.Sprintf(" (%d hit regex backtrack limit)", f.stats.BacktrackCappedFiles)
			color = colors().Err
		}
		if f.stats.WalkErrors > 0 {
			msg += fmt.Sprintf(" (%d unreadable)", f.stats.WalkErrors)
		}
	default:
		msg = fmt.Sprintf("%d results in %d files", f.stats.Matches, f.stats.Files)
		if f.stats.Truncated {
			msg += " (stopped at the limit)"
		}
		if f.stats.BacktrackCappedFiles > 0 {
			msg += fmt.Sprintf(" (%d hit regex backtrack limit)", f.stats.BacktrackCappedFiles)
		}
		if f.stats.WalkErrors > 0 {
			msg += fmt.Sprintf(" (%d unreadable)", f.stats.WalkErrors)
		}
	}
	ui.Column().Style(style.Gap(2)).Children(func() {
		ui.Text(msg).Style(style.FontSize(11), style.TextColor(color))
		if f.walkFallbackNote != "" {
			ui.Text(f.walkFallbackNote).Style(style.FontSize(10), style.TextColor(dimColor))
		}
	})
}

func (a *App) findRow(k findKey) {
	if k.dir {
		tree := a.ensureCompactFindTree()
		node := tree.nodes[k]
		if node == nil {
			return
		}
		row := ui.Row().Style(style.Grow(1), style.Height(a.sidebarRowHeight), style.Gap(6), style.Align(style.Center))
		row.Children(func() {
			ui.Dynamic(func() { symbolIcon(icons.Folder, a.sidebarIconSize(), colors().Muted) })
			ui.Text(node.label).Style(style.FontSize(a.sidebarFontSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
			ui.Box().Style(style.Grow(1))
			ui.Text(fmt.Sprint(node.totalMatches)).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.Padding(0, 6), style.Radius(8), style.Background(pillColor))
		})
		row.OnClick(func() { a.find.selected.Set(k); a.find.toggleFindKey(k) })
		return
	}
	file := a.findFile(k.path)
	if file == nil || k.match >= len(file.Matches) {
		return
	}
	if k.match < 0 {
		row := ui.Row().Style(style.Grow(1), style.Height(a.sidebarRowHeight), style.Gap(6), style.Align(style.Center))
		row.Children(func() {
			ui.Dynamic(func() { fileIcon(filepath.Base(k.path), a.sidebarIconSize()) })
			ui.Text(filepath.Base(k.path)).Style(style.FontSize(a.sidebarFontSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.NoShrink(true)).TruncateMiddle()
			if !(a.find.compactTree != nil && a.find.compactTree.Peek()) {
				if dir := filepath.Dir(a.workspacePath(k.path)); dir != "." {
					ui.Text(dir).Style(style.FontSize(a.sidebarFontSize), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
				}
			}
			ui.Box().Style(style.Grow(1))
			if file.FromUnsaved {
				ui.Text("unsaved").Style(style.FontSize(10), style.TextColor(style.Palette.Accent), style.Padding(0, 5), style.Radius(6), style.Background(pillColor))
			}
			ui.Text(fmt.Sprint(len(file.Matches))).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.Padding(0, 6), style.Radius(8), style.Background(pillColor))
		})
		row.OnClick(func() { a.find.selected.Set(k); a.find.toggleFindKey(k) })
		return
	}
	m := file.Matches[k.match]
	ui.Row().Style(style.Grow(1), style.Height(a.sidebarRowHeight), style.Gap(3), style.Align(style.Center)).Children(func() {
		a.findMatchText(k, m)
		if a.find.showReplace {
			label := locales.MsgReplaceThisMatch()
			tip := label
			protected := a.replaceProtected(k.path)
			if protected {
				tip = locales.MsgReplaceProtected(filepath.Base(k.path))
			}
			b := ui.ButtonBase().Label(label).Tooltip(tip).Style(style.Width(23), style.Height(func() float32 { return min(22, a.sidebarRowHeight()) }), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Disabled(!a.find.canReplace() || a.find.confirm || protected).OnClick(func() { a.replaceFind(&k) })
			b.Style(hoverBackground(pillColor))
			b.Children(func() { symbolIcon(icons.ReplaceMatch, 14, colors().Muted) })
		}
	})
}

func (a *App) findMatchText(k findKey, m search.Match) {
	row := ui.Row().Style(style.Grow(1), style.Shrink(1), style.Gap(0), style.Align(style.Center))
	before := m.Preview[m.PreStart:m.PreEnd]
	replacing := a.find.showReplace && a.find.ran == a.find.opts
	replacement := a.find.replacement
	if replacing && a.find.opts.Regexp {
		if len(m.GroupTexts) > 0 {
			replacement = search.ExpandReplacementWithGroups(replacement, m.GroupTexts, true)
		} else {
			replacement = search.ExpandReplacement(replacement, before, []int{0, len(before)}, true)
		}
	}
	row.Children(func() {
		// A text drops the spaces at its ends: the joins get them as room.
		gap := func(n int) {
			if n > 0 {
				ui.Box().Style(style.Width(func() float32 { return float32(n) * a.sidebarFontSize() * 0.29 }), style.NoShrink(true))
			}
		}
		pre, post := m.Preview[:m.PreStart], m.Preview[m.PreEnd:]
		trimmed := strings.TrimRight(pre, " \t")
		ui.Text(trimmed).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		gap(len(pre) - len(trimmed))

		match := ui.Text(before).Style(style.FontSize(a.sidebarFontSize), style.FontWeight(style.Bold), style.Background(colors().Match), style.Radius(3), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if replacing && before != replacement {
			match.Style(style.Strikethrough(true))
			ui.Text(" → ").Style(style.FontSize(11), style.Padding(0, 3), style.NoShrink(true))
			label := replacement
			if label == "" {
				label = locales.MsgReplaceDeleteMatch()
			}
			ui.Text(label).Style(style.FontSize(a.sidebarFontSize), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		}
		trimmed = strings.TrimLeft(post, " \t")
		gap(len(post) - len(trimmed))
		ui.Text(trimmed).Style(style.FontSize(a.sidebarFontSize), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
	})
	tip := fmt.Sprintf(locales.MsgLineD(), m.Line+1)
	if replacing {
		tip += "\n" + m.Preview + "\n→ " + m.Preview[:m.PreStart] + replacement + m.Preview[m.PreEnd:]
	}
	row.Tooltip(tip)
	row.OnClick(func() {
		a.find.selected.Set(k)
		a.openMatch(k)
	})
}
