package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/github"
	"see/locales"
)

const (
	prInspectorTabFiles       = "files"
	prInspectorTabDiscussions = "discussions"
	prInspectorTabOverview    = "overview"
)

// activePRReview returns the loaded Pull Request review currently focused in
// the workspace, so the Right Sidebar acts as its contextual PR Inspector.
func (a *App) activePRReview() *pullRequestReview {
	g := a.focus
	if g == nil || !isDiffTab(g.active) {
		return nil
	}
	tab := g.diffs[g.active]
	if tab == nil || tab.review == nil || !tab.review.hasLoadedContent() {
		return nil
	}
	return tab.review
}

func (a *App) rightSidebarLayoutSignal() *ui.Signal[uint64] {
	if a.rightSidebarLayoutRev == nil {
		a.rightSidebarLayoutRev = ui.NewSignal(uint64(0))
	}
	return a.rightSidebarLayoutRev
}

// rightSidebarShown reports whether the secondary right sidebar should render
// in the window layout: automatically open for loaded PR reviews (unless
// dismissed on that review), and governed by rightSidebar.layout.Open otherwise.
func (a *App) rightSidebarShown() bool {
	if pr := a.activePRReview(); pr != nil {
		return !pr.inspectorHidden
	}
	return a.rightSidebarOpen()
}

func (a *App) reactiveRightSidebarShown() bool {
	a.rightSidebarLayoutSignal().Get()
	a.workspace.Get()
	a.focusSignal().Get()
	a.layoutRevisionSignal().Get()
	if a.focus != nil {
		a.focus.revisionSignal().Get()
		if isDiffTab(a.focus.active) {
			if tab := a.focus.diffs[a.focus.active]; tab != nil && tab.review != nil {
				tab.review.revisionSignal().Get()
			}
		}
	}
	return a.rightSidebarShown()
}

func (v *pullRequestReview) effectiveInspectorTab(hasRightNav bool) string {
	switch v.inspectorTab {
	case prInspectorTabDiscussions, prInspectorTabOverview:
		return v.inspectorTab
	case rightSidebarNavigatorTab:
		if hasRightNav {
			return rightSidebarNavigatorTab
		}
	}
	return prInspectorTabFiles
}

func (a *App) prInspectorTabIDs() []string {
	ids := []string{prInspectorTabFiles, prInspectorTabDiscussions, prInspectorTabOverview}
	if a.rightNavigator != navNone {
		ids = append(ids, rightSidebarNavigatorTab)
	}
	return ids
}

func (a *App) prInspectorTabIdx(v *pullRequestReview) int {
	cur := v.effectiveInspectorTab(a.rightNavigator != navNone)
	for i, id := range a.prInspectorTabIDs() {
		if id == cur {
			return i
		}
	}
	return 0
}

func (a *App) setPRInspectorTab(v *pullRequestReview, tab string) {
	if v == nil {
		return
	}
	if pr := a.activePRReview(); pr == v && v.inspectorHidden {
		v.inspectorHidden = false
		bumpGitView(a.rightSidebarLayoutSignal())
	}
	if v.inspectorTab == tab {
		return
	}
	v.inspectorTab = tab
	bumpGitView(a.rightSidebarLayoutSignal())
	v.refreshView()
}

func (a *App) prRightSidebarContent(v *pullRequestReview) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) {
		a.prInspectorTabs(v)
		switch v.effectiveInspectorTab(a.rightNavigator != navNone) {
		case rightSidebarNavigatorTab:
			a.navigatorContent(a.rightNavigator)
		case prInspectorTabDiscussions:
			a.prInspectorDiscussionsPage(v)
		case prInspectorTabOverview:
			a.prInspectorOverviewPage(v)
		default:
			a.prInspectorFilesPage(v)
		}
	})
}

func (a *App) prInspectorTabs(v *pullRequestReview) {
	c := ui.Current()
	const segGap = 2
	idx := a.prInspectorTabIdx(v)
	tab := ui.NewSignal(idx)
	ui.Watch(func() int {
		a.rightSidebarLayoutSignal().Get()
		v.revisionSignal().Get()
		return a.prInspectorTabIdx(v)
	}, func(val, _ int) { tab.Set(val) })
	thumb := ui.AnimateTo(func() float32 { return float32(tab.Get()) }, thumbSpring)

	discCount := len(v.state.Drafts) + v.unresolvedThreadCount()
	discLabel := prText("prInspectorDiscussions")
	if discCount > 0 {
		discLabel = fmt.Sprintf("%s (%d)", discLabel, discCount)
	}

	segments := []struct {
		id        string
		icon      *ui.SVG
		label     string
		badge     bool
		navigator int
	}{
		{id: prInspectorTabFiles, icon: icons.Outline, label: prText("prInspectorFiles"), navigator: navNone},
		{id: prInspectorTabDiscussions, icon: icons.ReviewDiscussion, label: discLabel, badge: discCount > 0, navigator: navNone},
		{id: prInspectorTabOverview, icon: icons.Info, label: prText("prInspectorOverview"), navigator: navNone},
	}
	if a.rightNavigator != navNone {
		icon, label := navigatorViewSpec(a.rightNavigator)
		segments = append(segments, struct {
			id        string
			icon      *ui.SVG
			label     string
			badge     bool
			navigator int
		}{id: rightSidebarNavigatorTab, icon: icon, label: label, navigator: a.rightNavigator})
	}

	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 10, 8, 10)).Children(func() {
		count := float32(len(segments))
		segW := func() float32 { return (a.reactiveRightSidebarW() - 26 - (count-1)*segGap) / count }
		parts := ui.SegmentedBase(tab)
		parts.Group.Label(rightSidebarText("rightSidebarTabs")).OnChange(func() {
			ids := a.prInspectorTabIDs()
			if chosen := tab.Peek(); chosen >= 0 && chosen < len(ids) {
				a.setPRInspectorTab(v, ids[chosen])
			}
		}).Style(
			s.Width(s.Fill), s.Height(30), s.Padding(3), s.Gap(segGap), s.Radius(15),
			s.Background(s.Palette.Text.Alpha(0.06)),
			s.Dynamic(func() s.Attr {
				if c.Preferences().HighContrast {
					return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
				}
				return s.Of()
			}),
		)
		parts.Group.Children(func() {
			ui.Box().Style(
				s.Width(segW), s.Height(24), s.Radius(12), s.NoShrink(true),
				s.MarginEnd(func() float32 { return -(segW() + segGap) }),
				s.InsetStart(func() float32 { return thumb.Get() * (segW() + segGap) }),
			).Material(glass.Glass{Interactive: true}).PassThrough(true)
			for i, seg := range segments {
				seg := seg
				idxCopy := i
				segEl := parts.Segment().Label(seg.label).Tooltip(seg.label).
					Style(s.Grow(1), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Gap(4))
				if seg.navigator != navNone {
					segEl.Drag(&navigatorDrag{navigator: seg.navigator, fromRight: true}).OnDragging(func(dragging bool) {
						a.navigatorDragging = dragging
						bumpGitView(a.rightSidebarLayoutSignal())
					})
					segEl.ContextMenu(func(m *ui.Menu) {
						m.Item(locales.MsgMoveLeft()).OnClick(func() { a.moveNavigatorLeft(seg.navigator) })
					})
				}
				segEl.Children(func() {
					symbolIcon(seg.icon, 14, colors().Text).Hidden(func() bool { return tab.Get() != idxCopy })
					symbolIcon(seg.icon, 14, colors().Muted).Hidden(func() bool { return tab.Get() == idxCopy })
					if seg.badge {
						ui.Box().Style(s.Width(5), s.Height(5), s.Radius(3), s.Background(s.Palette.Accent), s.NoShrink(true))
					}
				})
			}
		})
	})
}

func (a *App) prInspectorFilesPage(v *pullRequestReview) {
	p := colors()
	files := v.activeFiles()
	if v.navRevision == nil {
		v.navRevision = ui.NewSignal(uint64(0))
	}
	if v.folderClosed == nil {
		v.folderClosed = map[string]bool{}
	}
	var adds, dels int
	for _, f := range files {
		adds += f.adds
		dels += f.dels
	}
	viewed, total := v.viewedCount()

	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
		// Section header: Changed files + count + diff stats + tree/list & collapse controls.
		ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 10), s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			gitSidebarMainLabel(prText("prChangedFiles"))
			gitSidebarCount(len(files))
			ui.Box().Style(s.Grow(1))
			ui.Textf("+%d", adds).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')), s.SingleLine(true), s.NoShrink(true))
			ui.Textf("−%d", dels).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')), s.SingleLine(true), s.NoShrink(true))
			viewIcon, viewTip := icons.List, locales.MsgListView()
			if v.flatFiles {
				viewIcon, viewTip = icons.Outline, locales.MsgTreeView()
			}
			glyphButton(viewIcon, viewTip, viewTip, v.flatFiles, len(files) == 0).OnClick(func() {
				v.mutateNav(func() { v.flatFiles = !v.flatFiles })
			})
			if !v.flatFiles {
				glyphButton(icons.Collapse, commandLabel("files.collapseAll"), commandLabel("files.collapseAll"), false, len(files) == 0 || strings.TrimSpace(v.fileFilter) != "").OnClick(func() {
					v.collapseOrExpandAllFolders(files)
				})
			}
		})

		// Viewed progress strip + Unviewed-only toggle pill.
		if total > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(2, 10, 6, 10), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Textf("%s %d/%d", branchDiffText("gitViewed"), viewed, total).Style(
					s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true),
				)
				ratio := float32(viewed) / float32(max(1, total))
				ui.Box().Style(s.Grow(1), s.Height(4), s.Radius(2), s.Background(p.Pill), s.Overflow(s.Clip)).Children(func() {
					barColor := s.Palette.Accent
					if viewed == total {
						barColor = a.gitStatusColor('A')
					}
					ui.Box().Style(s.Width(s.Percent(ratio*100)), s.Height(s.Fill), s.Radius(2), s.Background(barColor))
				})
				unviewedBtn := ui.ToggleBase(ui.NewSignal(v.unviewedOnly)).Key("pr-inspector-unviewed").
					Label(locales.MsgUnviewedOnly()).Tooltip(locales.MsgUnviewedOnly()).
					Style(s.Direction(s.Horizontal), s.Height(20), s.Padding(0, 6), s.Radius(5), s.Gap(3), s.Align(s.Center), s.NoShrink(true))
				if v.unviewedOnly {
					unviewedBtn.Style(s.Background(s.Palette.Accent.Alpha(0.16)))
				} else {
					unviewedBtn.Style(s.Hover(s.Background(p.Pill)))
				}
				unviewedBtn.Children(func() {
					col := p.Muted
					if v.unviewedOnly {
						col = s.Palette.Accent
					}
					symbolIcon(icons.Check, 10, col)
				})
				unviewedBtn.OnClick(func() {
					v.unviewedOnly = !v.unviewedOnly
					v.navTree = nil
					v.refreshNav()
					v.refreshView()
				})
			})
		}

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.Hairline), s.NoShrink(true))

		// Scrollable file tree or flat file list.
		ui.ScrollView().Key("pr-files").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 6, 8, 6), s.Gap(1)).Children(func() {
				ui.DynamicOn(v.navRevisionSignal().Get, func(uint64) {
					a.prInspectorFileRows(v, files)
				})
			})
		})

		// Bottom capsule filter bar (matching See's primary navigator filterBar).
		filter := ui.NewSignal(v.fileFilter)
		ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10, 10, 10), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.SearchField(filter).OnChange(func() {
				v.mutateNav(func() { v.fileFilter = filter.Peek() })
			}).Placeholder(locales.CommandFilterFiles()).Key("filter-review-files").Label(locales.CommandFilterFiles()).Style(
				s.Grow(1), s.MinWidth(0), s.Height(28), s.FontSize(12), s.Radius(14), s.Background(pillColor), s.BorderWidth(0),
			)
			a.prStackLayerFilterMenu(v)
		})
	})
}

func (v *pullRequestReview) collapseOrExpandAllFolders(files []reviewFile) {
	tree := buildPathTree(files, func(f reviewFile) string { return f.path })
	var dirs []string
	var collect func([]*pathTreeNode[reviewFile])
	collect = func(nodes []*pathTreeNode[reviewFile]) {
		for _, node := range nodes {
			for !node.leaf && len(node.children) == 1 && !node.children[0].leaf {
				node = node.children[0]
			}
			if !node.leaf {
				dirs = append(dirs, node.path)
				collect(node.children)
			}
		}
	}
	collect(tree)
	if len(dirs) == 0 {
		return
	}
	allClosed := true
	for _, d := range dirs {
		if !v.folderClosed[d] {
			allClosed = false
			break
		}
	}
	v.mutateNav(func() {
		if v.folderClosed == nil {
			v.folderClosed = map[string]bool{}
		}
		for _, d := range dirs {
			v.folderClosed[d] = !allClosed
		}
	})
}

func prFileStatusByte(f reviewFile) byte {
	switch {
	case f.OldName == "":
		return 'A'
	case f.NewName == "":
		return 'D'
	case f.NewName != f.OldName:
		return 'R'
	default:
		return 'M'
	}
}

func (a *App) prInspectorFileRows(v *pullRequestReview, files []reviewFile) {
	p := colors()
	query := strings.ToLower(strings.TrimSpace(v.fileFilter))

	filtered := make([]reviewFile, 0, len(files))
	for _, f := range files {
		if v.unviewedOnly && v.isFileViewed(f) {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(f.path), query) {
			filtered = append(filtered, f)
		}
	}
	if len(filtered) == 0 {
		msg := locales.MsgNoMatches()
		if query == "" && v.unviewedOnly && len(files) > 0 {
			msg = prText("prViewed")
		}
		ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.Muted), s.Padding(12, 8))
		return
	}

	selected := v.selected
	if selected == "" && len(files) > 0 {
		selected = files[0].path
	}

	renderTrailing := func(f reviewFile) {
		if prs := v.fileStackPRs(f.path); len(prs) > 0 {
			label := fmt.Sprintf("#%d", prs[0])
			if len(prs) > 1 {
				label = fmt.Sprintf("#%d+%d", prs[0], len(prs)-1)
			}
			ui.Text(label).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
		}
		if threads := v.openThreadsForPath(f.path); threads > 0 {
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				symbolIcon(icons.ReviewDiscussion, 10, s.Palette.Accent)
				ui.Text(strconv.Itoa(threads)).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.SingleLine(true))
			})
		}
		if v.isFileViewed(f) {
			symbolIcon(icons.Check, 11, a.gitStatusColor('A')).Style(s.NoShrink(true))
		}
		status := prFileStatusByte(f)
		ui.Text(string(status)).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(a.gitStatusColor(status)), s.SingleLine(true), s.NoShrink(true))
	}

	if v.flatFiles {
		for _, f := range filtered {
			f := f
			isSel := selected == f.path
			isViewed := v.isFileViewed(f)
			row := ui.ButtonBase().Key("flat:"+f.path).Style(
				s.Direction(s.Horizontal), s.Width(s.Fill),
				s.Gap(7), s.Align(s.Center), s.Justify(s.Start), s.Padding(5, 8), s.Radius(6),
			).Label(f.path).Tooltip(f.path)
			if isSel {
				row.Style(s.Background(p.SelectedRow))
			} else {
				row.Style(s.Hover(s.Background(p.Pill)))
			}
			row.Children(func() {
				ui.Dynamic(func() { fileIcon(filepath.Base(f.path), a.sidebarIconSize()) })
				base := filepath.Base(f.path)
				dir := filepath.ToSlash(filepath.Dir(f.path))
				nameCol := p.Text
				if isViewed {
					nameCol = p.Muted
				}
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
						ui.Text(base).Style(s.FontSize(a.sidebarFontSize), s.FontWeight(500), s.TextColor(nameCol), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0)).TruncateMiddle()
						renderTrailing(f)
					})
					if dir != "." && dir != "" {
						ui.Text(dir).Style(s.FontSize(10.5), s.TextColor(p.Dim), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill)).TruncateMiddle()
					}
				})
			})
			row.OnClick(func() {
				a.jumpToPRFile(v, f.path)
			})
		}
		return
	}

	if v.navTree == nil || v.navFilter != query || v.navScope != v.scope || v.navCommit != v.commitIndex || v.navUnviewed != v.unviewedOnly {
		v.navTree = buildPathTree(filtered, func(f reviewFile) string { return f.path })
		v.navScope = v.scope
		v.navCommit = v.commitIndex
		v.navUnviewed = v.unviewedOnly
		v.navFilter = query
	}

	const stepIndent = float32(10)
	var draw func([]*pathTreeNode[reviewFile], int)
	draw = func(nodes []*pathTreeNode[reviewFile], depth int) {
		for _, node := range nodes {
			name := node.name
			for !node.leaf && len(node.children) == 1 && !node.children[0].leaf {
				node = node.children[0]
				name += "/" + node.name
			}
			item := node
			isDir := !item.leaf
			open := query != "" || !v.folderClosed[item.path]

			// Single-indent tree geometry: folders render [9px chevron + 4px gap + folderIcon];
			// leaf files omit the redundant arrow column and align their fileIcon cleanly
			// with the parent folder's label start, saving 16–22px for deep monorepo filenames.
			d := float32(min(depth, 6))
			leadPad := 6 + d*stepIndent
			if !isDir && depth > 0 {
				leadPad = 6 + (d-1)*stepIndent + 13
			}

			row := ui.ButtonBase().Key(item.path).Style(
				s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(a.sidebarRowHeight),
				s.Gap(5), s.Align(s.Center), s.Justify(s.Start),
				s.Padding(0, 8, 0, leadPad), s.Radius(6),
			).Label(item.path).Tooltip(item.path)
			if !isDir && selected == item.path {
				row.Style(s.Background(p.SelectedRow))
			} else {
				row.Style(s.Hover(s.Background(p.Pill)))
			}
			row.Children(func() {
				if isDir {
					treeChevron(open)
				}
				isViewed := !isDir && v.isFileViewed(item.item)
				ui.Dynamic(func() {
					t := treeLabel(treeLabelOptions{
						Name:     name,
						Dir:      isDir,
						Open:     open,
						IconSize: a.sidebarIconSize(),
						FontSize: a.sidebarFontSize(),
					})
					if isDir {
						t.Style(s.TextColor(p.Muted), s.FontWeight(500))
					} else if isViewed {
						t.Style(s.TextColor(p.Muted))
					}
				})
				if !isDir {
					ui.Box().Style(s.Grow(1))
					renderTrailing(item.item)
				}
			})
			row.OnClick(func() {
				if isDir {
					if query == "" {
						v.mutateNav(func() { v.folderClosed[item.path] = open })
					}
					return
				}
				a.jumpToPRFile(v, item.path)
			})
			if isDir && open {
				draw(item.children, depth+1)
			}
		}
	}
	draw(v.navTree, 0)
}

func (a *App) prInspectorDiscussionsPage(v *pullRequestReview) {
	p := colors()
	if v.inspectorScroll == nil {
		v.inspectorScroll = ui.NewScrollState()
	}

	if v.stack.overviewMode {
		var stackThreads []github.StackThread
		if v.stack.overview != nil {
			stackThreads = v.stack.overview.Threads
		}
		if len(stackThreads) == 0 {
			a.prInspectorEmptyState(icons.ReviewDiscussion, prText("prDiscussionsEmpty"), "")
			return
		}
		ui.ScrollView().Key("pr-inspector-discussions").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(v.inspectorScroll).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 14, 8), s.Gap(12)).Children(func() {
				inspectorSection(fmt.Sprintf("%s · %d", prText("prUnresolved"), len(stackThreads)), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 4)).Children(func() {
						for _, st := range stackThreads {
							st := st
							a.prInspectorThreadCard(
								fmt.Sprintf("stack-thread:%s", st.Thread.ID),
								fmt.Sprintf("#%d · %s:%d", st.PRNumber, filepath.Base(st.Thread.Path), max(st.Thread.OriginalLine, st.Thread.Line)),
								st.Thread,
								func() {
									v.stack.pendingPath = st.Thread.Path
									v.stack.pendingThreadID = st.Thread.ID
									a.switchStackToPR(v, st.PRNumber)
								},
							)
						}
					})
				})
			})
		})
		return
	}

	var unresolved, resolved []github.Thread
	if v.review != nil {
		for _, t := range v.review.Threads {
			if t.IsResolved {
				resolved = append(resolved, t)
			} else {
				unresolved = append(unresolved, t)
			}
		}
	}
	drafts := v.state.Drafts

	if len(drafts) == 0 && len(unresolved) == 0 && len(resolved) == 0 {
		a.prInspectorEmptyState(icons.ReviewDiscussion, prText("prDiscussionsEmpty"), prText("prDiscussionsHint"))
		return
	}

	ui.ScrollView().Key("pr-inspector-discussions").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(v.inspectorScroll).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 14, 8), s.Gap(16)).Children(func() {
			if len(drafts) > 0 {
				inspectorSection(fmt.Sprintf("%s · %d", prText("prDrafts"), len(drafts)), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 4)).Children(func() {
						for idx, dr := range drafts {
							dr := dr
							idx := idx
							stale := v.review != nil && dr.HeadSHA != v.review.HeadSHA
							ui.Column().Key("insp-draft:"+dr.ID).Style(
								s.Width(s.Fill), s.Radius(8), s.Padding(8, 10), s.Gap(5),
								s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
							).Children(func() {
								jumpRow := ui.ButtonBase().Label(fmt.Sprintf("%s:%d", dr.Path, dr.Line)).Tooltip(dr.Path).Style(
									s.Direction(s.Horizontal), s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Justify(s.Start),
								)
								jumpRow.Children(func() {
									fileIcon(filepath.Base(dr.Path), 13)
									loc := fmt.Sprintf("%s:%d", filepath.Base(dr.Path), dr.Line)
									if dr.StartLine > 0 && dr.StartLine < dr.Line {
										loc = fmt.Sprintf("%s:%d–%d", filepath.Base(dr.Path), dr.StartLine, dr.Line)
									}
									ui.Text(loc).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
									if stale {
										ui.Text(prText("prStale")).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(prWarningColor()), s.SingleLine(true), s.NoShrink(true))
									}
								})
								jumpRow.OnClick(func() { a.jumpToPRDraft(v, dr) })

								ui.Text(strings.Join(strings.Fields(dr.Body), " ")).Style(
									s.FontSize(11.5), s.TextColor(p.Muted), s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"),
								)
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
									ui.Button(locales.MsgEdit()).Style(s.Height(22), s.FontSize(11), s.Padding(0, 8), s.Radius(5)).OnClick(func() {
										a.editPRDraft(v, dr)
									})
									ui.Button(prText("prRemove")).Style(s.Height(22), s.FontSize(11), s.Padding(0, 8), s.Radius(5)).OnClick(func() {
										v.mutate(func() {
											if idx >= 0 && idx < len(v.state.Drafts) {
												v.state.Drafts = append(v.state.Drafts[:idx], v.state.Drafts[idx+1:]...)
												a.savePRReviewState(v)
											}
										})
									})
								})
							})
						}
					})
				})
			}

			if len(unresolved) > 0 {
				inspectorSection(fmt.Sprintf("%s · %d", prText("prUnresolved"), len(unresolved)), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 4)).Children(func() {
						for _, t := range unresolved {
							t := t
							a.prInspectorThreadCard(
								"insp-thread:"+t.ID,
								fmt.Sprintf("%s:%d", filepath.Base(t.Path), max(t.OriginalLine, t.Line)),
								t,
								func() { a.jumpToPRThread(v, t) },
							)
						}
					})
				})
			}

			if len(resolved) > 0 {
				inspectorSection(fmt.Sprintf("%s · %d", prText("prDiffResolved"), len(resolved)), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(2, 4)).Children(func() {
						for _, t := range resolved {
							t := t
							a.prInspectorThreadCard(
								"insp-thread:"+t.ID,
								fmt.Sprintf("%s:%d", filepath.Base(t.Path), max(t.OriginalLine, t.Line)),
								t,
								func() { a.jumpToPRThread(v, t) },
							)
						}
					})
				})
			}
		})
	})
}

func (a *App) prInspectorThreadCard(key, locLabel string, t github.Thread, onJump func()) {
	p := colors()
	card := ui.ButtonBase().Key(key).Label(locLabel).Tooltip(t.Path).Style(
		s.Direction(s.Vertical), s.Width(s.Fill), s.Radius(8), s.Padding(8, 10), s.Gap(5),
		s.Align(s.Start), s.Justify(s.Start),
		s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline),
		s.Hover(s.Background(p.SelectedRow)),
	)
	card.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			if len(t.Comments) > 0 && t.Comments[0].Author.Login != "" {
				a.personAvatar(t.Comments[0].Author.Login, "", 15)
				ui.Text(t.Comments[0].Author.Login).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Box().Style(s.Grow(1))
			if t.IsOutdated {
				ui.Text(prText("prDiffOutdated")).Style(s.FontSize(10), s.TextColor(prWarningColor()), s.SingleLine(true), s.NoShrink(true))
			}
			if len(t.Comments) > 1 {
				ui.Textf("+%d", len(t.Comments)-1).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
			}
		})
		ui.Text(locLabel).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
		if len(t.Comments) > 0 {
			snippet := strings.Join(strings.Fields(t.Comments[0].Body), " ")
			ui.Text(snippet).Style(s.FontSize(11.5), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
		}
	})
	card.OnClick(onJump)
}

func (a *App) prInspectorOverviewPage(v *pullRequestReview) {
	p := colors()
	if v.inspectorScroll == nil {
		v.inspectorScroll = ui.NewScrollState()
	}
	files := v.activeFiles()
	var adds, dels int
	for _, f := range files {
		adds += f.adds
		dels += f.dels
	}

	ui.ScrollView().Key("pr-inspector-overview").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).TrackScroll(v.inspectorScroll).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 6, 16, 6), s.Gap(18)).Children(func() {
			if v.stack.overviewMode && v.stack.hasStack() {
				rootPR := v.stack.path[0]
				tipPR := v.stack.path[len(v.stack.path)-1]
				inspectorSection(prText("prMetadata"), func() {
					if v.repo.Valid() {
						inspectorField(prText("prRepository"), v.repo.FullName())
						inspectorHairline()
					}
					inspectorField(prText("prStackBadge"), fmt.Sprintf("#%d–#%d (%d)", rootPR.Number, tipPR.Number, len(v.stack.path)))
					if tipPR.HeadRefName != "" && rootPR.BaseRefName != "" {
						inspectorHairline()
						inspectorField(prText("prBranch"), tipPR.HeadRefName+" → "+rootPR.BaseRefName)
					}
					inspectorHairline()
					inspectorField(prText("prChangedFiles"), fmt.Sprintf("%d (+%d −%d)", len(files), adds, dels))
				})
				inspectorSection(prText("prStackAllTab"), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(2, 6)).Children(func() {
						for _, pr := range v.stack.path {
							pr := pr
							row := ui.ButtonBase().Key(fmt.Sprintf("insp-stack-pr-%d", pr.Number)).
								Label(fmt.Sprintf("#%d %s", pr.Number, pr.Title)).Tooltip(pr.Title).
								Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Padding(7, 8), s.Radius(6), s.Gap(7), s.Align(s.Center), s.Hover(s.Background(p.Pill)))
							row.Children(func() {
								ui.Textf("#%d", pr.Number).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent), s.NoShrink(true))
								ui.Text(pr.Title).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							})
							row.OnClick(func() { a.switchStackToPR(v, pr.Number) })
						}
					})
				})
				return
			}

			r := v.review
			if r == nil {
				return
			}
			stateLabel, _ := a.prStateDisplay(r)
			inspectorSection(prText("prMetadata"), func() {
				inspectorField(rightSidebarText("inspectorStatus"), stateLabel)
				if decLabel, _, ok := a.prDecisionDisplay(r.ReviewDecision); ok {
					inspectorHairline()
					inspectorField(prText("prSendTo"), decLabel)
				}
				if chkLabel, _, ok := a.prCheckDisplay(r.CheckState); ok {
					inspectorHairline()
					inspectorField(prText("prChecks"), chkLabel)
				}
				if r.Author != "" {
					inspectorHairline()
					inspectorField(prText("prAuthor"), r.Author)
				}
				if r.HeadRefName != "" && r.BaseRefName != "" {
					inspectorHairline()
					inspectorField(prText("prBranch"), r.HeadRefName+" → "+r.BaseRefName)
				}
				inspectorHairline()
				inspectorField(prText("prChangedFiles"), fmt.Sprintf("%d (+%d −%d)", len(files), adds, dels))

				if strings.HasPrefix(r.URL, "https://") || strings.HasPrefix(r.URL, "http://") {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10, 2, 10), s.Gap(6), s.Align(s.Center)).Children(func() {
						openBtn := ui.ButtonBase().Key("pr-insp-open-url").Label(prText("prOpenInGitHub")).Tooltip(r.URL).Style(
							s.Direction(s.Horizontal), s.Grow(1), s.Height(26), s.Padding(0, 8), s.Radius(6),
							s.Gap(5), s.Align(s.Center), s.Justify(s.Center),
							s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline), s.Hover(s.Background(p.Pill)),
						)
						openBtn.Children(func() {
							symbolIcon(icons.External, 11, p.Muted)
							ui.Text(prText("prOpenInGitHub")).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.Text), s.SingleLine(true))
						})
						openBtn.OnClick(func() { a.openDocLink(r.URL) })

						copyBtn := ui.ButtonBase().Key("pr-insp-copy-url").Label(prText("prCopyURL")).Tooltip(prText("prCopyURL")).Style(
							s.Direction(s.Horizontal), s.Height(26), s.Padding(0, 8), s.Radius(6),
							s.Align(s.Center), s.Justify(s.Center),
							s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline), s.Hover(s.Background(p.Pill)),
						)
						copyBtn.Children(func() {
							symbolIcon(icons.Copy, 12, p.Muted)
						})
						copyBtn.OnClick(func() { a.copyText(r.URL) })
					})
				}
			})

			inspectorSection(prText("prDescription"), func() {
				body := strings.TrimSpace(r.Body)
				ui.Column().Style(s.Width(s.Fill), s.Padding(2, 10)).Children(func() {
					if body == "" {
						ui.Text(prText("prNoDescription")).Style(s.FontSize(12), s.TextColor(p.Muted))
						return
					}
					ui.Column().Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Radius(8),
						s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Hairline), s.Overflow(s.Clip),
					).Children(func() {
						markdown.View(body, popoverProseOptions(a.openDocLink))
					})
				})
			})

			inspectorSection(fmt.Sprintf("%s · %d", prText("prCommits"), len(r.Commits)), func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(2, 6), s.Gap(2)).Children(func() {
					renderScopeItem := func(key, label string, active, disabled bool, onClick func()) {
						row := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
							s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(26), s.Padding(0, 8),
							s.Radius(6), s.Gap(7), s.Align(s.Center), s.Justify(s.Start),
						)
						if active {
							row.Style(s.Background(p.SelectedRow))
						} else if !disabled {
							row.Style(s.Hover(s.Background(p.Pill)))
						}
						row.Children(func() {
							symbolIcon(icons.Layers, 12, p.Muted)
							weight := 400
							if active {
								weight = 600
							}
							ui.Text(label).Style(s.FontSize(12), s.FontWeight(weight), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if active {
								symbolIcon(icons.Check, 11, s.Palette.Accent)
							}
						})
						row.OnClick(onClick)
					}

					renderScopeItem("insp-scope-full", prText("prFull"), v.commitIndex == 0 && v.scope == 0, false, func() {
						a.selectPRScope(v, 0)
					})
					if r.PreviousSHA != "" && r.IntervalError == "" {
						renderScopeItem("insp-scope-since", prText("prSince"), v.commitIndex == 0 && v.scope == 1, false, func() {
							a.selectPRScope(v, 1)
						})
					}
					if len(r.Commits) > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.Hairline), s.Margin(3, 4))
					}
					for idx, cm := range r.Commits {
						ci := idx + 1
						cm := cm
						active := v.commitIndex == ci
						short := cm.SHA
						if len(short) > 7 {
							short = short[:7]
						}
						row := ui.ButtonBase().Key(fmt.Sprintf("insp-commit-%d", ci)).
							Label(fmt.Sprintf("%s %s", short, cm.Subject)).Tooltip(cm.Subject).
							Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Padding(6, 8), s.Radius(6), s.Gap(7), s.Align(s.Center), s.Justify(s.Start))
						if active {
							row.Style(s.Background(p.SelectedRow))
						} else {
							row.Style(s.Hover(s.Background(p.Pill)))
						}
						row.Children(func() {
							ui.Text(short).Style(s.Font("monospace"), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.NoShrink(true))
							weight := 400
							if active {
								weight = 600
							}
							ui.Text(cm.Subject).Style(s.FontSize(11.5), s.FontWeight(weight), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if active {
								symbolIcon(icons.Check, 11, s.Palette.Accent).Style(s.NoShrink(true))
							}
						})
						row.OnClick(func() { a.selectPRCommit(v, ci) })
					}
				})
			})
		})
	})
}

func (a *App) prInspectorEmptyState(icon *ui.SVG, title, hint string) {
	p := colors()
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Padding(0, 20, 48, 20), s.Gap(8),
	).Children(func() {
		symbolIcon(icon, 28, p.Dim)
		ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.Muted), s.TextAlign(s.Center), s.Width(s.Fill))
		if hint != "" {
			ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(p.Dim), s.TextAlign(s.Center), s.Width(s.Fill), s.MaxWidth(220))
		}
	})
}
