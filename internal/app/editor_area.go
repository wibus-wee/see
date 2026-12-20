package app

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"
)

// tabDrag is a tab, or a file of the tree, being dragged: onto a tab bar
// it goes among the tabs, onto an editor's edge it splits the editor.
type tabDrag struct {
	from   *group // nil for a file of the tree
	path   string
	change *git.Change
	staged bool
	root   string
}

func (a *App) editorArea() {
	frameStart := a.beginFrameDiag()
	defer a.endFrameDiag(frameStart)
	if a.rightSidebarLayoutRev == nil {
		a.rightSidebarLayoutRev = ui.NewSignal(uint64(0))
	}
	if target := a.focusGroupTarget; target != nil && (a.layout.find(target) == nil || target.focusHandle.FocusWithin()) {
		a.focusGroupTarget = nil
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.Overflow(style.ClipX)).Children(func() {
			a.editorsAndPanel(func() {
				var workspace ui.Element
				ui.Column().Key("regex-tool-editor-workspace").Style(style.Width(style.Fill), style.Height(style.Fill)).Ref(&workspace).Children(func() {
					ui.Dynamic(func() {
						a.workspace.Get()
						if a.layout != nil {
							a.layout.revisionSignal().Get()
						}
						if g := a.maximized; g != nil && a.layout.find(g) != nil && len(a.groups()) > 1 {
							a.groupView(g)
						} else {
							a.layoutView(a.layout)
						}
					})
					if a.regexToolRevision == nil {
						a.regexToolRevision = ui.NewSignal(uint64(0))
					}
					ui.DynamicOn(func() *regexPlayground {
						a.regexToolRevision.Get()
						p := a.regexPlayground
						if p != nil {
							a.layout.revisionSignal().Get()
							p.group.revisionSignal().Get()
						}
						if a.regexToolSourceVisible(p) {
							return p
						}
						return nil
					}, func(p *regexPlayground) {
						if p != nil {
							a.regexToolWindowView(p, workspace)
						}
					})
				})
			})
		})
		ui.Show(func() bool {
			a.rightSidebarLayoutRev.Get()
			return a.rightSidebarOpen()
		}, func() {
			ui.Column().Style(style.Width(a.reactiveRightSidebarW), style.Height(style.Fill), style.NoShrink(true)).Children(func() {
				a.rightSidebarDivider()
				a.rightSidebarView()
			})
		}, func() {
			ui.Show(func() bool {
				a.rightSidebarLayoutRev.Get()
				return a.navigatorDragging
			}, func() {
				ui.Column().Style(style.Width(120), style.Height(style.Fill), style.NoShrink(true), style.Padding(6)).Children(a.navigatorDropPane)
			})
		})
	})
}

// navigatorDropPane is the secondary-sidebar landing strip shown while the
// right sidebar is closed. Dropping there opens the moved view on the right
// instead of making the user open Quick Help first.
func (a *App) navigatorDropPane() {
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().Sidebar), style.Radius(6))
	over := ui.NewSignal(false)
	pane.OnDragOver(func(_ *navigatorDrag, in bool) { over.Set(in) })
	pane.OnDrop(func(drag *navigatorDrag, _ ui.Point) { a.queueNavigatorDrop(drag) })
	pane.Children(func() {
		ui.Show(over, func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colors().DropZone), style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Radius(6)).PassThrough(true)
		})
	})
}

func (a *App) layoutView(n *layout) {
	if n == nil {
		return
	}
	if n.g != nil {
		a.groupView(n.g)
		return
	}
	// A drop in the first child can collapse n before the second is built.
	left, right := n.a, n.b
	first, second := func() { a.layoutView(left) }, func() { a.layoutView(right) }
	if n.percent == nil {
		n.percent = ui.NewSignal(n.pct)
	}
	changed := func() {
		n.pct = n.percent.Peek()
		a.saveConfigSoon()
	}
	if n.vertical {
		ui.SplitVerticalPercent(n.percent, first, second).Key(n).Style(style.Grow(1), style.Width(style.Fill)).OnChange(changed)
	} else {
		ui.SplitPercent(n.percent, first, second).Key(n).Style(style.Grow(1), style.Height(style.Fill)).OnChange(changed)
	}
}

func (a *App) showsTabBar(g *group) bool {
	if len(a.groups()) > 1 || len(g.order) > 1 {
		return true
	}
	if len(g.order) == 1 {
		if v := g.diffs[g.active]; v != nil && v.review != nil {
			return true
		}
	}
	return false
}

func (a *App) groupView(g *group) {
	focused := g == a.focus && len(a.groups()) > 1
	// The root is transparent where the window material shows; the editor stays opaque.
	col := ui.Column().Key(g).Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Background(func() style.Color { return colors().Editor })).FocusRing(false).
		Ref(&g.focusHandle).
		Label(fmt.Sprintf("%s %d", locales.Catalog.Format(i18n.Locale(), "editorGroup", nil), g.id))
	paneSize := col.Size()
	a.followKeyboardFocus(g)

	if !a.groupHasFocusTarget(g) {
		col.Focusable()
		if a.focusGroupTarget == g {
			col.AutoFocus()
		}
	}
	if focused {
		accent := style.Palette.Accent
		col.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, accent, 0)
		})
	}
	col.Children(func() {
		ui.Watch(func() string {
			g.revisionSignal().Get()
			return g.active
		}, func(_, prev string) {
			if prev == "" {
				return
			}
			g.jumpPathMenu, g.jumpSymbolPath = false, nil
			g.jumpFiles, g.jumpFilesDirect = false, false
			if g.jumpFilesMenu != nil {
				g.jumpFilesMenu.Set(false)
			}
			a.closeJumpSymbolPicker(g, false)
		})
		ui.DynamicOn(g.revisionSignal().Get, func(_ uint64) {
			if a.showsTabBar(g) {
				a.tabBar(g)
			}
			if len(g.order) > 0 {
				if isDiffTab(g.active) {
					a.diffJumpBar(g)
				} else {
					ui.Dynamic(func() {
						a.outline.viewRevision().Get()
						a.jumpBar(g, paneSize.Get().Width)
					})
				}
			}
			ui.Show(func() bool {
				a.trustSignal().Get()
				return g == a.focus && a.trustAsk && g.eds[g.active] != nil
			}, a.trustBanner)
			a.dropArea(g, func() { a.groupContent(g) })
			if v := g.diffs[g.active]; v != nil && v.branch != nil {
				a.branchDiffStatusBar(g, v.branch)
			} else if v != nil && v.search != nil {
				a.searchEditStatusBar(g, v.search)
			}
			if st := g.eds[g.active]; st != nil {
				d := a.docs[g.active]
				if d != nil {
					a.detectDocumentLanguage(d)
				}
				pos := st.CursorPos()
				line := st.Buffer.Line(pos.Line)
				column := utf8.RuneCountInString(line[:min(pos.Col, len(line))]) + 1
				ui.Row().Style(style.Width(style.Fill), style.Height(24), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.BorderColor(colors().Separator), style.Background(colors().Editor), style.BorderWidth(1, 0, 0, 0)).Children(func() {
					a.blameStatus(a.docs[g.active], st)
					if d := a.docs[g.active]; d != nil {
						ui.Show(func() bool {
							_, found := g.regexAtCaret(d, st)
							return found
						}, func() {
							button := ui.Button(locales.CommandTestRegex()).Key("regex-context-action").Style(style.FontSize(10), style.Height(20), style.Padding(1, 5), style.NoShrink(true)).Label(locales.CommandTestRegex())
							button.OnClick(func() { a.openRegexPlaygroundFor(g, d, st) })
						})
					}
					ui.Box().Style(style.Grow(1))
					if pending := g.pendingPreview; pending != nil && pending.doc.loadingVisible {
						loading := locales.MsgLoading2() + pending.doc.name + "…"
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
							ui.Spinner().Style(style.FontSize(10))
							ui.Text(loading).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120), style.Shrink(1), style.MinWidth(0)).Tooltip(loading)
						})
					}
					if d != nil && d.buf != nil {
						a.documentLanguageMenu(d)
					}
					ui.Textf(locales.MsgLineDColumnD(), pos.Line+1, column).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
				})
			}
		})
	})
}

func (a *App) documentLanguageMenu(d *doc) {
	c := ui.Current()
	if d.languageRevision == nil {
		d.languageRevision = ui.NewSignal(uint64(0))
	}
	ui.Dynamic(func() {
		d.languageRevision.Get()
		a.documentLanguageButton(c, d)
	})
}

func (a *App) documentLanguageButton(c *ui.Context, d *doc) {
	current := documentLanguage(d)
	name := locales.InspectorTypeText()
	if current != nil {
		name = current.Name
	}
	label := locales.Language() + ": " + name
	button := ui.ButtonBase().Key("document-language").Label(label).Tooltip(label).Style(style.Height(20), style.Padding(0, 5), style.Radius(4), style.NoShrink(true)).KeepFocus().Disabled(d.plain)
	button.Style(hoverBackground(pillColor))
	button.Children(func() {
		ui.Text(name).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
	})
	button.PopoverMenuButton(func(m *ui.Menu) {
		dark := c.Theme().Dark
		m.Item(locales.InspectorTypeText()).Icon(fileMenuIcon("file-text-duo", dark)).Radio(current == nil).OnClick(func() {
			a.selectDocumentLanguage(d, nil)
		})
		for _, lang := range documentLanguages() {
			m.Item(lang.Name).Icon(fileMenuIcon(languageIconName(lang), dark)).Radio(current == lang).OnClick(func() {
				a.selectDocumentLanguage(d, lang)
			})
		}
	}, ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{EdgeMargin: 32},
		Panel:     popoverMenuPanel(),
	})
}

// dropArea takes tabs and files dropped onto an editor: on its edges they
// open in a new editor there, in its middle in this one.
func (a *App) dropArea(g *group, content func()) {
	area := ui.Column().Style(style.Grow(1), style.Width(style.Fill))
	zone := ui.NewSignal(sideNone)
	dragging := ui.NewSignal(false)
	atZone := func(at ui.Point) side {
		x, y, _ := area.WindowToLocal(at.X, at.Y)
		b := area.LayoutBounds()
		return zoneAt(x, y, b.W, b.H)
	}
	move := func(at ui.Point) { zone.Set(atZone(at)) }
	area.OnDragOver(func(_ *tabDrag, over bool) { dragging.Set(over) })
	area.OnDragMove(func(_ *tabDrag, at ui.Point) { move(at) })
	area.OnDrop(func(v *tabDrag, at ui.Point) { a.queueTabDrop(v, g, atZone(at), len(g.order)) })
	area.OnFileDragOver(dragging.Set).OnFileDragMove(move).OnFileDrop(func(paths []string) {
		target := zone.Peek()
		a.queueDropAction(func() {
			if a.layout.find(g) != nil {
				a.openDropped(g, target, paths)
			}
		})
	})
	area.Children(func() {
		content()
		ui.Show(dragging, func() {
			size := area.Size()
			ui.Box().Style(style.Position(style.Absolute), style.Background(func() style.Color { return colors().DropZone }), style.Radius(6), style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Dynamic(func() style.Attr {
				b := size.Get()
				switch zone.Get() {
				case sideLeft:
					return style.Of(style.Left(4), style.Top(4), style.Bottom(4), style.Width(max(0, b.Width/2-8)))
				case sideRight:
					return style.Of(style.Right(4), style.Top(4), style.Bottom(4), style.Width(max(0, b.Width/2-8)))
				case sideTop:
					return style.Of(style.Left(4), style.Right(4), style.Top(4), style.Height(max(0, b.Height/2-8)))
				case sideBottom:
					return style.Of(style.Left(4), style.Right(4), style.Bottom(4), style.Height(max(0, b.Height/2-8)))
				default:
					return style.Of(style.Left(4), style.Right(4), style.Top(4), style.Bottom(4))
				}
			})).PassThrough(true)
		})
	})
}

// zoneAt says where over an editor of w×h a drop at x, y goes: within a
// quarter of an edge, beside it; elsewhere into the editor.
func zoneAt(x, y, w, h float32) side {
	if w <= 0 || h <= 0 {
		return sideNone
	}
	fx, fy := x/w, y/h
	edge := min(fx, 1-fx, fy, 1-fy)
	if edge > 0.25 {
		return sideNone
	}
	switch edge {
	case fx:
		return sideLeft
	case 1 - fx:
		return sideRight
	case fy:
		return sideTop
	}
	return sideBottom
}

func (a *App) queueDropAction(fn func()) {
	a.dropActions = append(a.dropActions, fn)
	if a.ctx != nil {
		a.ctx.After(0, a.applyDropActions)
	}
}

// applyDropActions runs drops before the view builds. Applying one where
// Drop reports it can build the same persistent widget state twice in a pass.
func (a *App) applyDropActions() {
	if len(a.dropActions) == 0 {
		return
	}
	actions := a.dropActions
	a.dropActions = nil
	for _, action := range actions {
		action()
	}
}

func (a *App) queueTabDrop(v *tabDrag, g *group, s side, at int) {
	a.queueDropAction(func() {
		if a.layout.find(g) == nil || v.from != nil && a.layout.find(v.from) == nil {
			return
		}
		a.dropTab(v, g, s, at)
	})
}

func (a *App) dropTab(v *tabDrag, g *group, s side, at int) {
	a.cancelNav()
	if v.change != nil {
		root := v.root
		if root == "" {
			root = a.git.root
		}
		if workingCopy := a.workingCopyAt(root); workingCopy != nil {
			a.showGitWorkingCopyDiff(root, *v.change, v.staged, g, s, at, workingCopy)
		} else {
			a.showGitDiffInRepository(root, *v.change, v.staged, g, s, at, nil)
		}
		return
	}
	if v.from == nil || !v.from.has(v.path) {
		if a.isTreeDir(v.path) {
			return
		}
		// A file from the tree.
		target := g
		if s != sideNone {
			target = a.splitBeside(g, s)
		}
		a.recordSourceOpen(a.openIn(target, v.path, goTo{}))
		return
	}
	a.moveTab(v.from, v.path, g, s, at)
}

func (a *App) groupContent(g *group) {
	if v := g.diffs[g.active]; v != nil && v.commit != nil {
		a.commitContent(g, v.commit)
		return
	} else if v != nil && v.search != nil {
		a.searchEditContent(g, v.search)
		return
	} else if v != nil && v.branch != nil {
		a.branchDiffContent(g, v.branch)
		return
	} else if v != nil && v.review != nil {
		a.pullRequestReviewContent(g, v.review)
		return
	} else if v != nil && v.log != nil {
		a.gitLogContent(g, v.log)
		return
	} else if v != nil && v.revision != nil {
		a.revisionContent(g, v)
	} else if v != nil && v.localHistory != nil {
		a.localHistoryContent(g, v)
		return
	} else if v != nil && v.conflict != nil {
		a.gitConflictContent(g, v)
		return
	} else if v != nil && v.combined != nil {
		a.combinedDiffContent(g, v)
		return
	} else if v != nil && v.state == nil {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgReading() + v.name + "…").Style(style.TextColor(colors().Muted))
		})
		return
	} else if v != nil && v.change && v.patch.OldName == "" && v.patch.NewName == "" {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(locales.MsgNoChanges()).Style(style.TextColor(colors().Muted))
		})
		return
	} else if v != nil {
		if a.diffChangesHidden(v.state) {
			a.hiddenWhitespaceDiff()
			return
		}
		if v.rev != "" {
			// A commit's file: the diff over a bar with its permalink,
			// as the revision comparison's.
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
				view := editor.DiffView(v.state).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
				a.diffActivity(view, a.tabFile(g, g.active))
				if a.focusGroupTarget == g {
					view.Focus()
				}
				if a.focusGroupTarget == nil && view.FocusWithin() {
					a.observeFocusedGroup(g)
				}
				a.commitFileBar(v)
			})
			return
		}
		view := editor.DiffView(v.state).Style(style.Grow(1), style.Width(style.Fill))
		a.diffActivity(view, a.tabFile(g, g.active))
		if a.focusGroupTarget == g {
			view.Focus()
		}
		if a.focusGroupTarget == nil && view.FocusWithin() {
			a.observeFocusedGroup(g)
		}
		return
	}
	d := a.docs[tabPath(g.active)]
	if d == nil {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(locales.MsgNoEditor()).Style(style.FontSize(20), style.TextColor(colors().Dim))
			ui.Text(locales.MsgChooseAFileInTheNavigatorOrPress()+keyLabel("Cmd+Shift+", "O")+locales.MsgToOpenOneQuickly()).Style(style.FontSize(12), style.TextColor(colors().Dim))
		})
		return
	}
	if d.loading {
		visible := d.loadingVisible
		ui.OnFrame(func(ui.Frame) bool {
			if d.loading && d.loadingVisible == visible {
				return true
			}
			g.touch()
			return false
		})
	}
	a.document(g, d)
}

func (a *App) document(g *group, d *doc) {
	c := ui.Current()
	if cs := a.completionFor(g); cs.path != "" && cs.path != d.path {
		a.cancelCompletions(g, g.eds[cs.path])
	}
	st := g.eds[d.path]
	switch {
	case d.err != nil:
		a.message(locales.MsgCouldNotOpen()+d.name, describeErr(d.err), locales.Retry(), func() { a.reloadDoc(d) })
	case d.loadingVisible && st == nil:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgLoading2() + d.name + "…").Style(style.TextColor(colors().Muted))
		})
	case !g.hexPreview[d.path] && d.video:
		a.videoPreview(g, d)
	case g.hexPreview[d.path] || d.kind == workspace.Binary && d.image == nil:
		a.hexView(g, d)
	case d.image != nil:
		a.imagePreview(g, d)
	case d.kind == workspace.TooLarge:
		a.message(locales.TooLargeTitle(d.name),
			locales.TooLargeDetail(size(d.size), size(workspace.MaxSize)), locales.MsgHEXVIEW(), func() {
				if g.hexPreview == nil {
					g.hexPreview = map[string]bool{}
				}
				g.hexPreview[d.path] = true
				g.touch()
			})
	case d.kind == workspace.BadEncoding:
		a.message(locales.BadEncodingTitle(d.name),
			locales.BadEncodingDetail(), locales.ShowReplacement(), func() {
				d.lossy = true
				a.reloadDoc(d)
			})
	case st != nil:
		if st.Theme == nil {
			st.Theme = a.edTheme
		}
		ui.Watch(st.Version, func(v, _ uint64) {
			d.notifyBufVersion(v)
			a.syncBlame(d)
			if v == d.lspVersion {
				return
			}
			a.invalidateHover()
			d.lspVersion = v
			a.dropStaleReferences()
			a.captureEditedLocalHistory(d)
			if a.root == "" {
				// Make a saved file's recovery record reachable from the shared
				// standalone session if the process crashes.
				a.saveConfigSoon()
			}
			if d.untitled {
				a.cacheDraft(d)
			} else if !d.lossy {
				a.cacheRecovery(d)
			}
			if m := a.serverFor(d.path); m != nil {
				m.Changed(d.uri, d.buf.Snapshot())
			}
			if d.buf.Modified() && g.preview == d.path {
				a.pinPreview(g, d.path)
			}
		})
		ui.DynamicOn(d.diskStatusSignal().Get, func(status documentDiskStatus) {
			if status.conflict {
				a.banner(colors().WarnBg, locales.FileChangedBanner(), []action{{locales.Overwrite(), func() {
					if d.buf != nil && d.buf.Len() > largeSaveThreshold {
						a.saveDocAsync(d, true, nil)
					} else {
						a.saveDoc(d, true)
					}
				}}})
			}
			if status.gone {
				a.banner(colors().WarnBg, locales.FileDeletedBanner(), []action{
					{locales.Reload(), func() { a.reloadDoc(d) }},
					{locales.Close(), func() { a.closeTab(g, g.active) }},
				})
			}
		})
		ui.Dynamic(func() {
			a.scopeRevision.Get()
			if status := a.scopeEditStatus(st); status != "" {
				ui.Text(status).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(6, 12), style.Width(style.Fill), style.Background(colors().TabBar))
			}
		})
		if d.plain || d.lossy {
			msg := "Large file: syntax highlighting is off."
			if d.lossy {
				msg = "Non-UTF-8 or NUL bytes show as \uFFFD. This file is read-only to protect its contents."
			}
			ui.Text(msg).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(3, 12), style.Width(style.Fill), style.Background(colors().TabBar))
		}
		previewing := isMarkdownTab(g.active) || g.markdownPreview[d.path]
		if previewing && isMarkdown(d.path) {
			a.markdownView(g, d, st)
			return
		}
		if p := g.colorPreview; p != nil && (g != a.focus || g.active != d.path || p.path != d.path || d.buf == nil || p.version != d.buf.Version()) {
			g.dismissColorPreview()
		}
		a.syncBlame(d)
		if d.linkRevision == nil {
			d.linkRevision = ui.NewSignal(uint64(0))
		}
		ui.Effect(func() {
			st.Version()
			d.linkRevision.Get()
			a.syncDocumentLinks(d, st)
		})
		a.syncFoldingRanges(d, st)
		textBackgrounds := st.TextBackgrounds
		symbols := &a.symbolHighlights
		if symbols.revision == nil {
			symbols.revision = ui.NewSignal(uint64(0))
		}
		type textBackgroundKey struct {
			text, links, highlights uint64
		}
		ui.Watch(func() textBackgroundKey {
			return textBackgroundKey{st.Version(), d.linkRevision.Get(), symbols.revision.Get()}
		}, func(_, _ textBackgroundKey) {
			st.TextBackgrounds = textBackgrounds
			if symbols.target.editor == st && len(symbols.backgrounds) > 0 {
				st.TextBackgrounds = append(slices.Clone(symbols.backgrounds), textBackgrounds...)
			}
			a.linkBackgrounds(st, d)
			st.Refresh()
		})
		ui.OnCleanup(func() { st.TextBackgrounds = textBackgrounds })
		ui.Effect(func() {
			d.watchBlame()
			st.SetInlays(a.editorInlays(d, st))
		})
		if a.editorSettingsRevision == nil {
			a.editorSettingsRevision = ui.NewSignal(uint64(0))
		}
		var previousReplacements []editor.Replacement
		var previousVersion uint64
		var previousFont editor.Font
		ui.Effect(func() {
			version := st.Version()
			a.editorSettingsRevision.Get()
			if preview := g.colorPreview; preview != nil && preview.path == d.path && preview.version != version {
				g.dismissColorPreview()
			}
			replacements := a.colorReplacements(g, d, st)
			if previousVersion == version && previousFont == st.Font && slices.EqualFunc(previousReplacements, replacements, func(a, b editor.Replacement) bool {
				return a.Start == b.Start && a.End == b.End && a.Width == b.Width && a.Label == b.Label &&
					(a.Content == nil) == (b.Content == nil)
			}) {
				return
			}
			previousVersion, previousFont = version, st.Font
			previousReplacements = replacements
			st.SetReplacements(replacements)
		})
		backgrounds := st.LineBackgrounds
		st.LineBackgrounds = a.diagnosticLineBackgrounds(d, st)
		st.LineBackgrounds = append(st.LineBackgrounds, bookmarkLineBackgrounds(a.bookmarkedLines(d.path), st.Theme)...)
		gutterMarks := st.GutterMarks
		st.GutterMarks = append(slices.Clone(a.bookmarkGutterMarks(d.path)), a.blameGutterMarks(d)...)
		st.OnGutterClick = func(line int) { a.bookmarks.Toggle(d.path, line); a.saveConfigSoon() }
		var ed ui.Element
		row := ui.Row().Style(style.Grow(1), style.Width(style.Fill)).OnHover(func(over bool) {
			if !over {
				g.pointerInEditor = false
			}
		})
		rowSize := row.Size()
		row.Children(func() {
			cs := a.completionFor(g)
			if g != a.focus && (cs.visible || cs.cancel != nil || cs.resolvePending) {
				a.cancelCompletions(g, st)
			}
			wasVisible := cs.visible
			cs.visible = false
			st.RenderCompletions = func(panel ui.Element, menu *editor.CompletionMenu) {
				cs.visible = g == a.focus
				if cs.visible {
					cs.displayedSeq = cs.resultSeq
				}
				a.renderCompletions(panel, menu, g, st)
			}
			ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
				ed = editor.View(st).Key(d.path).Ref(&g.textFocusHandle).Style(style.Grow(1), style.Width(style.Fill))
				a.stickyScopeHeaders(g, d, st)
			})
			if wasVisible && !cs.visible && cs.seq == cs.displayedSeq {
				a.cancelCompletions(g, st)
			}
			ui.Show(func() bool {
				a.editorSettingsRevision.Get()
				room := rowSize.Get().Width
				return !mobileUI && !a.cfg.HideMinimap && (room == 0 || room >= minimapMinEditor+minimapWidth)
			}, func() {
				a.minimap(g, d, st)
			})
		})
		st.LineBackgrounds = backgrounds
		st.GutterMarks = gutterMarks
		st.OnGutterClick = nil
		ed.OnPointerMove(func(x, y float32) {
			wx, wy := ed.LocalToWindow(x, y)
			g.pointerAnchor = ui.Point{X: wx, Y: wy}
			g.pointerInEditor = true
			a.moveQuickHelpPointer(c, st, ui.Point{X: x, Y: y})
			a.moveBlameHover(c, st, ui.Point{X: x, Y: y})
		})
		ui.OnCleanup(func() { g.pointerInEditor = false })
		bounds := ed.LayoutBounds()
		pos := st.CursorPos()
		fontSize := st.Font.Size
		if fontSize <= 0 {
			fontSize = 13
		}
		lineHeight := st.LineHeight
		if lineHeight <= 0 {
			lineHeight = 1.5
		}
		charWidth := c.ShapeText("0", style.Of(style.Font(st.Font.Family), style.FontSize(fontSize)), 0).Width
		gutter := float32(8)
		if st.LineNumbers != editor.LineNumbersOff {
			gutter += float32(max(3, len(fmt.Sprint(d.buf.LineCount())))+2) * charWidth
		}
		if !st.NoFolding {
			gutter += fontSize * lineHeight * 0.8
		}
		gutter += 6
		var activity *editorActivity
		if a.activityEnabled() && !d.untitled {
			activity = &editorActivity{}
		}
		ed.OnPinch(func(ui.Pinch) {
			if g.colorPreview != nil {
				g.dismissColorPreview()
			}
		})
		st.OnInput = func(ev editor.InputEvent) bool {
			if ev.Kind == editor.InputScroll {
				if activity != nil && ev.DX != 0 {
					a.recordWakaTime(d.path, false, false)
				}
				if g.colorPreview != nil {
					g.dismissColorPreview()
				}
			}
			editorBounds := g.textFocusHandle.Bounds()
			if a.changeBarInput(g, d, st, ui.Point{X: editorBounds.X, Y: editorBounds.Y}, ev) {
				return true
			}
			if activity != nil {
				activity.before(st, ev)
				c.After(0, func() {
					if activity.changed(st) {
						a.recordWakaTime(d.path, false, false)
					}
				})
			}
			in, ok := editorObservedInput(ev)
			if !ok {
				return false
			}
			if a.navCancel != nil && (completionInputEdits(in) || (in.Kind == ui.InputKeyDown && (ev.Key == ui.KeyEscape || ev.Key == ui.KeyUp || ev.Key == ui.KeyDown || ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight))) {
				a.cancelNav()
			}
			if cs := a.completionFor(g); completionInputEdits(in) {
				hasSourceResults := cs.incomplete || (cs.visible && len(cs.originals) > 0)
				backspace := completionInputBackspace(in)
				if hasSourceResults || (backspace && cs.cancel != nil) {
					var refresh *completionEditRefresh
					if backspace && cs.resultSeq != 0 && st.Buffer != nil {
						refresh = &completionEditRefresh{start: cs.resultStart, version: st.Buffer.Version()}
					}
					a.cancelCompletions(g, st)
					cs.refreshAfterEdit = refresh
				}
			}
			if cs := a.completionFor(g); cs.visible && completionNavigationInput(in) {
				a.cancelCompletionResolve(cs)
				cs.hasResolveSelected = false
			}
			if cs := a.completionFor(g); cs.visible && completionAcceptInput(in) {
				a.cancelCompletionResolve(cs)
				cs.hasResolveSelected = false
			}
			if in.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
				cs := a.completionFor(g)
				if cs.visible || cs.cancel != nil {
					a.cancelCompletions(g, st)
				}
			}
			if a.signatureInput(g, st, in) {
				return true
			}
			if a.modalEditorInput(g, d, st, ev) {
				return true
			}
			return a.quickHelpEditorInput(g, d, st, in)
		}
		edSize := ed.Size()
		ui.Dynamic(func() {
			a.gitPeekRevision().Get()
			edSize.Get()
			a.gitPeekView(g, d, st, g.textFocusHandle.Bounds())
		})
		ui.Dynamic(func() {
			a.overlayRevision().Get()
			edSize.Get()
			peekBounds := g.textFocusHandle.Bounds()
			if peekBounds.W <= 0 || peekBounds.H <= 0 {
				return
			}
			if p := a.peek; p != nil && p.group == g && p.doc == d {
				openDef := &peekAction{
					icon:  icons.OpenInTab,
					label: commandLabel("definition.goto"),
					tip:   commandLabel("definition.goto"),
					do: func() {
						a.jump(p.group, p.from, p.t, p.enc)
						a.setPeek(nil)
					},
				}
				a.editorPeekAction(peekBounds, st, p.from.Line, a.peekTitle(p.t), locales.PeekDefinitionClose(), peekContentHeight(st, p), false, openDef, func() { a.setPeek(nil) }, func() {
					a.peekView(p)
				})
			}
			if ch := a.choices; ch != nil && ch.g == g && ch.from.Path == d.path {
				closeLabel := locales.MsgCloseReferencesPreview()
				if ch.title == "definitions" {
					closeLabel = locales.MsgCloseDefinitionsPreview()
				}
				if ch.navigation != "" {
					closeLabel = navigationText(ch.navigation, "Close")
				}
				var pin *peekAction
				if ch.title == "references" {
					pin = &peekAction{icon: icons.Pin, label: commandLabel("references.pin"), tip: commandLabel("references.pin"), do: func() { a.pinReferences(ch) }}
				}
				a.editorPeekAction(peekBounds, st, ch.from.Line, fmt.Sprintf("%d %s", len(ch.locs), referenceTitle(ch.title)), closeLabel, 264, false,
					pin, func() { a.setChoices(nil) }, func() { a.relatedView(ch) })
			}
		})
		line := d.buf.Line(pos.Line)
		prefix := strings.ReplaceAll(line[:min(pos.Col, len(line))], "\t", "    ")
		width := c.ShapeText(prefix, style.Of(style.Font(st.Font.Family), style.FontSize(fontSize)), 0).Width
		caretX := min(bounds.X+bounds.W-4, max(bounds.X+gutter, bounds.X+gutter+width))
		g.caretAnchor = ui.Point{X: caretX, Y: min(bounds.Y+bounds.H-4, max(bounds.Y, bounds.Y+float32(st.LineTop(pos.Line)-st.ScrollY())+fontSize*lineHeight))}
		if a.signature.revision == nil {
			a.signature.revision = ui.NewSignal(uint64(0))
		}
		type signatureLayout struct {
			bounds ui.Rect
			scroll float64
		}
		layout := ui.NewSignal(signatureLayout{})
		ed.DrawOver(func(p *ui.Painter, r ui.Rect) {
			a.paintReader(p, r, d, st, previousReplacements)
			a.syncInlayHints(d, st)
			cs := a.completionFor(g)
			refreshCompletionsAfterDeletion(st, cs)
			if cs.resolvePending && !a.completionResolveCurrent(g, cs, st) {
				a.cancelCompletionResolve(cs)
			}
			a.syncSignature(g, d, st)
			layout.Set(signatureLayout{ed.LayoutBounds(), st.ScrollY()})
		})
		ui.Effect(func() {
			a.editorSettingsRevision.Get()
			ed.Repaint()
		})
		ui.Dynamic(func() {
			a.signature.revision.Get()
			b := layout.Get().bounds
			a.signatureStrip(b, st, g, d, gutter)
		})
		ui.Dynamic(func() {
			l := layout.Get()
			st.Version()
			a.editorGitChangeBars(g, d, st, l.bounds, l.scroll, charWidth, fontSize*lineHeight)
		})
		a.renameStrip(bounds, st, d, gutter)
		ui.Dynamic(func() {
			l := layout.Get()
			a.codeActionLightbulb(g, d, st, l.bounds, gutter, fontSize, lineHeight)
		})
		switch {
		case a.focusEditor == st || a.focusGroupTarget == g:
			// A navigation went here: the keys read on from it.
			ed.Focus()
			a.focusEditor = nil
		case g == a.focus && !a.term.open && !d.previewOpened:
			// An editor opened to be edited takes the keyboard as it
			// appears; a preview's does not, so that a click in the tree
			// keeps the keys walking its rows.
			ed.AutoFocus()
		}
		if a.focusGroupTarget == nil && ed.FocusWithin() && a.focus != g {
			a.observeFocusedGroup(g)
		}
	}
}

func diffHunkOffset(st *editor.State, d *editor.DiffState, index int) float32 {
	if index <= 0 {
		return 0
	}
	fontSize, lineHeight := st.Font.Size, st.LineHeight
	if fontSize <= 0 {
		fontSize = 13
	}
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	context := d.ContextLines
	if context <= 0 {
		context = 3
	}
	var height float32
	shown := 0
	for i, h := range d.Hunks() {
		from := max(shown, h.NewStart-context)
		if from > shown {
			height += 32
		}
		if i == index {
			return max(0, height-float32(context)*fontSize*lineHeight)
		}
		after := min(d.New.LineCount(), h.NewEnd+context)
		height += float32(h.NewStart-from+h.OldEnd-h.OldStart+h.NewEnd-h.NewStart+after-h.NewEnd) * fontSize * lineHeight
		shown = after
	}
	return height
}

// changeBar is a Git change bar of an editor, in the window, and the line
// its change starts at.
type changeBar struct {
	r    ui.Rect
	line int
}

// changeBarInput opens the change of a bar pressed in the editor of d,
// whose top left is origin in the window, taking the press and its
// release from the editor. The bars take nothing else: the wheel over
// them scrolls the editor as anywhere in it.
func (a *App) changeBarInput(g *group, d *doc, st *editor.State, origin ui.Point, ev editor.InputEvent) bool {
	switch ev.Kind {
	case editor.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		for _, bar := range g.changeBars {
			if bar.r.Contains(ui.Point{X: origin.X + ev.X, Y: origin.Y + ev.Y}) {
				g.changeBarPress = true
				a.showGitPeek(g, d, st, bar.line)
				return true
			}
		}
	case editor.InputPointerMove, editor.InputPointerUp:
		if g.changeBarPress {
			g.changeBarPress = ev.Kind == editor.InputPointerMove
			return true
		}
	}
	return false
}

func (a *App) editorGitChangeBars(g *group, d *doc, st *editor.State, bounds ui.Rect, scroll float64, charWidth, lineDIP float32) {
	g.changeBars = g.changeBars[:0]
	if d.gitChanges != nil {
		// The editor paints its change bars immediately before the fold
		// gutter; a press on one opens its change.
		barGutter := float32(10) // 6 for the change bar and 4 for padding
		if st.LineNumbers != editor.LineNumbersOff {
			barGutter += (float32(max(3, len(fmt.Sprint(d.buf.LineCount())))) + 1.5) * charWidth
		}
		if !st.NoFolding {
			barGutter += lineDIP * 0.8
		}
		barX := bounds.X + float32(math.Ceil(float64(barGutter))) - 7
		if !st.NoFolding {
			barX -= lineDIP * 0.8
		}
		first, last := st.VisibleLines()
		for _, h := range d.gitChanges.Hunks() {
			line := min(h.NewStart, d.buf.LineCount()-1)
			end := max(h.NewEnd, line+1)
			if end <= first || line > last {
				continue
			}
			top := max(bounds.Y, bounds.Y+float32(st.LineTop(line)-scroll))
			bottom := min(bounds.Y+bounds.H, bounds.Y+float32(st.LineTop(min(end, d.buf.LineCount()))-scroll))
			if bottom <= top {
				continue
			}
			bar := changeBar{r: ui.Rect{X: barX - 3, Y: top, W: 9, H: bottom - top}, line: line}
			g.changeBars = append(g.changeBars, bar)
			ui.Overlay(func() {
				key := struct {
					group *group
					line  int
				}{g, h.NewStart}
				// The bar's face, for the eye and assistive technology:
				// the pointer passes through to the editor, which keeps
				// the wheel and takes the press (changeBarInput).
				b := ui.ButtonBase().Key(key).Style(style.Position(style.Absolute), style.Left(bar.r.X), style.Top(bar.r.Y), style.Width(bar.r.W), style.Height(bar.r.H), style.Radius(3)).
					PassThrough(true).Label(fmt.Sprintf(locales.MsgShowGitChangeAtLineD(), line+1))
				b.OnClick(func() { a.showGitPeek(g, d, st, line) })
			})
		}
	}
}

func editorObservedInput(ev editor.InputEvent) (ui.InputEvent, bool) {
	var kind ui.InputKind
	switch ev.Kind {
	case editor.InputKeyDown:
		kind = ui.InputKeyDown
	case editor.InputText:
		kind = ui.InputText
	case editor.InputCommand:
		kind = ui.InputCommand
	case editor.InputPointerDown:
		kind = ui.InputPointerDown
	case editor.InputPointerUp:
		kind = ui.InputPointerUp
	default:
		return ui.InputEvent{}, false
	}
	return ui.InputEvent{Kind: kind, Key: ev.Key, Code: ev.Code, Mods: ev.Mods, Repeat: ev.Repeat,
		Text: ev.Text, X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks, Canceled: ev.Canceled}, true
}

func (a *App) relatedView(ch *defChoices) {
	if ch.collapsed == nil {
		ch.collapsed = make(map[string]bool)
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(2), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
			if ch.previewEditor == nil {
				message := "Loading code preview…"
				if ch.buffers != nil {
					message = "Code preview unavailable"
				}
				ui.Text(message).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(12))
			} else {
				editor.View(ch.previewEditor).Key("reference-code").Style(style.Grow(1), style.Width(style.Fill))
			}
		})
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.BorderColor(colors().Separator), style.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Label(locales.MsgNavigationResults()).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					a.relatedList(ch, ch.collapsed, "", nil,
						func(i int) { a.selectRelated(ch, i) },
						func(i int) { a.jump(ch.g, ch.from, ch.locs[i], ch.enc) })
				})
			})
		})
	})
}

// peekAction is a second button of a peek's header, beside its close
// button, as the references peek's pin.
type peekAction struct {
	destructive bool
	icon        *ui.SVG
	label       string
	tip         string
	do          func()
}

// editorPeek shows content in a popover at a line of the editor, as
// Xcode's change and reference previews: rounded, lifted off the code by a
// soft shadow, below the line, or above it where there is no room below.
// A title "name — detail" shows the detail muted. It is as tall as
// contentHeight, the height content would take, up to a third of a
// screenful; content scrolls past that.
func (a *App) editorPeek(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight float32, close, content func()) {
	a.editorPeekAction(bounds, st, line, title, closeLabel, contentHeight, false, nil, close, content)
}

// editorPeekAction is editorPeek with a second header action before the
// close button, or none for a nil action.
func (a *App) gitPeekView(g *group, d *doc, st *editor.State, bounds ui.Rect) {
	if peek := a.git.peek; peek != nil && peek.doc == d && peek.group == g {
		diff, visible := a.gitPeekDiff(peek, st)
		height := float32(36)
		if visible {
			height = 264
		}
		act := &peekAction{label: commandLabel("change.discard"), destructive: true, do: func() { a.discardChangeAt(d, st, peek.line) }}
		a.editorPeekAction(bounds, st, peek.line, d.name+" — Git changes", "Close Change Preview", height, visible, act, func() { a.setGitPeek(nil) }, func() {
			if !visible {
				a.hiddenWhitespaceDiff()
				return
			}
			ui.ScrollView().Style(style.MinHeight(0), style.Width(style.Fill)).TrackScroll(&peek.scroll).Label(locales.MsgGitChangePreview()).Children(func() {
				editor.DiffView(diff).Style(style.Width(style.Fill))
			})
		})
	}
}

func (a *App) editorPeekAction(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight float32, fitContent bool, act *peekAction, close, content func()) {
	a.editorPeekSizedContent(bounds, st, line, title, closeLabel, contentHeight, 300, fitContent, act, close, content)
}

func (a *App) editorPeekSized(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight, maxHeight float32, act *peekAction, close, content func()) {
	a.editorPeekSizedContent(bounds, st, line, title, closeLabel, contentHeight, maxHeight, false, act, close, content)
}

func (a *App) editorPeekSizedContent(bounds ui.Rect, st *editor.State, line int, title, closeLabel string, contentHeight, maxHeight float32, fitContent bool, act *peekAction, close, content func()) {
	c := ui.Current()
	const inset, gap = 12, 4
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	lineHeight := st.LineHeight
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	const header = 36
	height := min(header+contentHeight, maxHeight, max(120, bounds.H-2*inset))
	top := bounds.Y + float32(st.LineTop(line)-st.ScrollY())
	y := top + fontSize*lineHeight + gap
	if y+height > bounds.Y+bounds.H-inset && top-gap-height >= bounds.Y+inset {
		y = top - gap - height
	}
	y = min(max(y, bounds.Y+inset), max(bounds.Y+inset, bounds.Y+bounds.H-inset-height))
	pal := colors()
	near, far := style.RGBA(0, 0, 0, 0.08), style.RGBA(0, 0, 0, 0.16)
	if c.Theme().Dark {
		near, far = style.RGBA(0, 0, 0, 0.30), style.RGBA(0, 0, 0, 0.45)
	}
	name, detail, _ := strings.Cut(title, " — ")
	ui.Overlay(func() {
		panel := ui.Column().Style(style.Position(style.Absolute), style.Left(bounds.X+inset), style.Width(max(200, bounds.W-2*inset)))
		if fitContent {
			panel.Style(style.MaxHeight(height)).Role(ui.RoleGroup).Label(title)
			if y < top {
				panel.Style(style.Bottom(func() float32 { return c.Size().Get().Height - (top - gap) }))
			} else {
				panel.Style(style.Top(y))
			}
		} else {
			panel.Style(style.Top(y), style.Height(height))
		}
		panel.Style(style.Radius(10), style.Overflow(style.Clip), style.BorderWidth(1), style.BorderColor(pal.PopoverEdge),
			style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: near}, style.BoxShadow{Y: 10, Blur: 28, Color: far})).Material(popoverGlass()).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(header), style.NoShrink(true), style.Padding(0, 8, 0, 14), style.Gap(6), style.Align(style.Center), style.BorderColor(pal.Separator), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(name).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true), style.Shrink(1))
				if detail != "" {
					ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.Muted), style.SingleLine(true), style.Shrink(2))
				}
				ui.Box().Style(style.Grow(1))
				if act != nil {
					if act.destructive {
						button := ui.ButtonBase().Label(act.label).Style(style.Padding(3, 6), style.Radius(4), style.Cursor(style.CursorPointer))
						button.Style(hoverBackground(pillColor))
						button.OnClick(act.do).Children(func() {
							ui.Text(act.label).Style(style.FontSize(11), style.TextColor(pal.Err.Alpha(0.75)))
						})
					} else {
						glyphButton(act.icon, act.label, act.tip, false, false).OnClick(act.do)
					}
				}
				glyphButton(icons.Close, closeLabel, locales.MsgClose(), false, false).OnClick(func() {
					close()
				})
			})
			body := ui.Column().Style(style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip))
			if fitContent {
				body.Style(style.Padding(0, 0, 6, 0))
			} else {
				body.Style(style.Grow(1))
			}
			body.Children(content)
		})
	})
}

type action struct {
	label string
	fn    func()
}

func (a *App) banner(bg style.Color, msg string, actions []action) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 12), style.Gap(8), style.Align(style.Center), style.Background(bg)).Children(func() {
		ui.Text(msg).Style(style.FontSize(12), style.Grow(1), style.Shrink(1))
		for _, ac := range actions {
			ui.Button(ac.label).OnClick(ac.fn)
		}
	})
}

func (a *App) message(title, detail, button string, fn func()) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold))
		ui.Text(detail).Style(style.TextColor(colors().Muted), style.MaxWidth(520), style.TextAlign(style.Center))
		if button != "" {
			ui.Button(button).OnClick(fn)
		}
	})
}

func (a *App) trustBanner() {
	// The decision is the lead; what servers may do reads as the detail
	// under it, or the wall of text buried the buttons the banner exists
	// for.
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(12), style.Align(style.Center), style.Background(colors().InfoBg)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(a.trustBannerLead()).Style(style.FontSize(12), style.FontWeight(600), style.Width(style.Fill))
			ui.Text(locales.TrustBannerDetail()).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Width(style.Fill))
		})
		ui.Button(a.trustButtonLabel()).OnClick(a.trust)
		ui.Button(locales.NotNow()).OnClick(a.dismissTrust)
	})
}
