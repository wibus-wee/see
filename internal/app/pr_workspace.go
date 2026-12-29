package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/github"
	"see/internal/reviewstate"
	"see/locales"
)

const prReadingWidth = 1000

const prDiffFilesAtOnce = 20

type prReviewPresentation struct {
	readerScroll                                     *ui.ScrollState
	fileFilter                                       string
	navTree                                          []*pathTreeNode[reviewFile]
	navFilter                                        string
	navScope                                         int
	navRevision                                      *ui.Signal[uint64]
	folderClosed                                     map[string]bool
	selected, confirmThread, jumpThread              string
	editingDraftID                                   string
	replyDrafts                                      map[string]string
	replySigs                                        map[string]*ui.Signal[string]
	noteSig                                          *ui.Signal[string]
	expanded                                         map[string]bool
	shown                                            int
	singleFile                                       bool
	unviewedOnly                                     bool
	scopeOpen                                        *ui.Signal[bool]
	choosing, submitting, draftsOpen, showNavigation bool
}

func (v *pullRequestReview) setSingleFile(on bool) {
	v.singleFile = on
	files := v.activeFiles()
	if on && v.selected == "" && len(files) > 0 {
		v.selected = files[0].path
	}
	v.refreshView()
}

func (v *pullRequestReview) revealPath(path string) {
	if path == "" {
		return
	}
	v.selected = path
	v.jump = path
	if v.expanded == nil {
		v.expanded = map[string]bool{}
	}
	v.expanded["\x00fold:"+path] = false
	for i, f := range v.activeFiles() {
		if f.path == path {
			if v.shown == 0 {
				v.shown = prDiffFilesAtOnce
			}
			v.shown = max(v.shown, i+1)
			break
		}
	}
}

func (v *pullRequestReview) noteSignal() *ui.Signal[string] {
	if v.noteSig == nil {
		v.noteSig = ui.NewSignal(v.note)
	}
	return v.noteSig
}

func (v *pullRequestReview) setNote(text string) {
	v.note = text
	if v.noteSig != nil {
		v.noteSig.Set(text)
	}
}

func (v *pullRequestReview) replySignal(threadID string) *ui.Signal[string] {
	if v.replySigs == nil {
		v.replySigs = map[string]*ui.Signal[string]{}
	}
	if sig := v.replySigs[threadID]; sig != nil {
		return sig
	}
	sig := ui.NewSignal(v.replyDrafts[threadID])
	v.replySigs[threadID] = sig
	return sig
}

func (v *pullRequestReview) visibleIndices() []int {
	files := v.activeFiles()
	if !v.unviewedOnly {
		idx := make([]int, len(files))
		for i := range files {
			idx[i] = i
		}
		return idx
	}
	var idx []int
	for i, f := range files {
		if !v.isFileViewed(f) {
			idx = append(idx, i)
		}
	}
	return idx
}

func (v *pullRequestReview) activeFileIndex() int {
	files := v.activeFiles()
	if len(files) == 0 {
		return -1
	}
	for i, f := range files {
		if f.path == v.selected {
			if !v.unviewedOnly || !v.isFileViewed(f) {
				return i
			}
			break
		}
	}
	if vis := v.visibleIndices(); len(vis) > 0 {
		return vis[0]
	}
	return 0
}

func (v *pullRequestReview) viewedCount() (int, int) {
	files := v.activeFiles()
	viewed := 0
	for _, f := range files {
		if v.isFileViewed(f) {
			viewed++
		}
	}
	return viewed, len(files)
}

func (v *pullRequestReview) nextUnviewedPath(after string) string {
	files := v.activeFiles()
	if len(files) == 0 {
		return ""
	}
	start := -1
	for i, f := range files {
		if f.path == after {
			start = i
			break
		}
	}
	for off := 1; off <= len(files); off++ {
		f := files[(start+off)%len(files)]
		if !v.isFileViewed(f) {
			return f.path
		}
	}
	return ""
}

func (a *App) setPRFileViewed(v *pullRequestReview, f reviewFile, on, advance bool) {
	if v.expanded == nil {
		v.expanded = map[string]bool{}
	}
	if v.stack.overviewMode {
		if on {
			if v.stack.overviewViewed == nil {
				v.stack.overviewViewed = map[string]string{}
			}
			v.stack.overviewViewed[f.path] = f.fingerprint
			v.expanded["\x00fold:"+f.path] = true
		} else {
			delete(v.stack.overviewViewed, f.path)
			v.expanded["\x00fold:"+f.path] = false
		}
		if on && advance {
			if next := v.nextUnviewedPath(f.path); next != "" {
				v.revealPath(next)
			}
		}
		v.refreshNav()
		v.refreshView()
		return
	}
	key := v.viewKey(f.path)
	if on {
		if v.state.Viewed == nil {
			v.state.Viewed = map[string]string{}
		}
		v.state.Viewed[key] = f.fingerprint
		v.expanded["\x00fold:"+f.path] = true
	} else {
		delete(v.state.Viewed, key)
		v.expanded["\x00fold:"+f.path] = false
	}
	a.savePRReviewState(v)
	if on && advance {
		if next := v.nextUnviewedPath(f.path); next != "" {
			v.revealPath(next)
		}
	}
	v.refreshNav()
	v.refreshView()
}

func prText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }
func prCaption(text string) {
	ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(mutedColor), s.SingleLine(true))
}
func (a *App) pullRequestReviewContent(g *group, v *pullRequestReview) {
	ui.DynamicOn(v.revisionSignal().Get, func(uint64) { a.pullRequestReviewPage(g, v) })
}

func (a *App) pullRequestReviewPage(g *group, v *pullRequestReview) {
	p := colors()
	r := v.review
	if v.readerScroll == nil {
		v.readerScroll = ui.NewScrollState()
	}
	page := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.MinWidth(0), s.Background(p.Editor))
	if tab := g.diffs[g.active]; tab != nil && tab.review == v {
		a.bindReadOnlyReviewShortcuts(page, g, tab)
	}
	page.Children(func() {
		if v.msg != "" && !v.busy {
			ui.Text(v.msg).Style(s.Padding(7, 12), s.FontSize(12), s.Background(p.InfoBg), s.Width(s.Fill))
		}
		if v.busy {
			ui.Row().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text(prText("prWorking"))
				ui.Button(locales.Cancel()).OnClick(func() {
					if v.mutating {
						a.cancelPullRequestReviewMutation(v)
						return
					}
					a.cancelPullRequestReviewLoad(v)
				})
			})
			return
		}
		if !v.stack.overviewMode && (r == nil || v.choosing) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Padding(12), s.Align(s.Center)).Children(func() {
				number := ui.NewSignal(v.numberText)
				ui.TextInput(number).OnChange(func() { v.numberText = number.Get() }).Placeholder(prText("prNumber")).Style(s.Width(165))
				ui.Button(prText("prOpen")).OnClick(func() { v.choosing = false; a.loadPullRequestReview(v) })
				if r != nil {
					ui.Button(locales.Cancel()).OnClick(func() {
						v.mutate(func() {
							v.choosing = false
							v.numberText = strconv.Itoa(r.Number)
						})
					})
				}
			})
			if r == nil {
				return
			}
		}
		if v.stack.overviewMode && v.stack.overview == nil {
			return
		}
		if v.expanded == nil {
			v.expanded = map[string]bool{}
		}
		if v.shown == 0 {
			v.shown = prDiffFilesAtOnce
		}
		width := g.focusHandle.Bounds().W
		compact := width > 0 && width < 680
		rail := min(float32(276), max(float32(224), width*.24))
		inset := float32(20)
		if compact {
			inset = 12
		}
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip), s.Width(s.Fill)).Children(func() {
			if !compact || v.showNavigation {
				a.prNavigation(v, rail, compact)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
					s.Padding(14, inset, 12, inset),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Hairline),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(prReadingWidth)).Children(func() {
						if v.stack.overviewMode {
							a.prStackOverviewHeading(v, compact)
						} else {
							a.prHeading(v, compact)
						}
					})
				})
				if v.singleFile {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						a.prFiles(g, v)
					})
				} else {
					ui.ScrollView().Key("pr-reader").Style(s.Grow(1), s.MinWidth(0), s.Width(s.Fill)).TrackScroll(v.readerScroll).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, inset, inset, inset)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.MaxWidth(prReadingWidth), s.Gap(16)).Children(func() { a.prFiles(g, v) })
						})
					})
				}
				if v.submitting {
					a.prSubmitPanel(v)
				} else if v.anchor.Line > 0 {
					a.prDraftPanel(g, v)
				} else if v.draftsOpen {
					a.prDraftList(v)
				}
			})
		})
		if v.stack.approving {
			a.prApproveStackSheet(v)
		}
	})
}
func (a *App) prHeading(v *pullRequestReview, compact bool) {
	r := v.review
	p := colors()
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			if compact {
				glyphButton(icons.Sidebar, locales.MsgNavigator(), locales.MsgNavigator(), false, false).OnClick(func() {
					v.mutate(func() { v.showNavigation = !v.showNavigation })
				})
			}
			if v.stack.hasStack() {
				a.prStackBar(v)
			} else {
				symbolIcon(icons.ReviewPR, 14, s.Palette.Accent)
				repoLabel := filepath.Base(v.root)
				if r.Repo.Valid() {
					repoLabel = r.Repo.FullName()
				}
				ui.Button(fmt.Sprintf("%s / #%d ▾", repoLabel, r.Number)).Style(s.Height(25), s.FontSize(12), s.Radius(6)).Tooltip(prText("prChoose")).OnClick(func() {
					v.mutate(func() { v.choosing = true; v.numberText = "" })
				})
				ui.Box().Style(s.Grow(1))
			}
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				a.prThreadPicker(v)
				if len(v.state.Drafts) > 0 {
					ui.Button(fmt.Sprintf("%s · %d", prText("prDrafts"), len(v.state.Drafts))).Style(s.Height(26), s.FontSize(12), s.Radius(6)).OnClick(func() {
						v.mutate(func() {
							v.draftsOpen = !v.draftsOpen
							v.submitting = false
							v.anchor = github.Draft{}
						})
					})
				}
				glyphButton(icons.Refresh, locales.MsgRefresh(), locales.MsgRefresh(), false, false).OnClick(func() {
					v.numberText = strconv.Itoa(r.Number)
					a.loadPullRequestReview(v)
				})
				ui.PrimaryButton(prText("prFinish")).Style(s.Height(26), s.FontSize(12), s.Padding(0, 12), s.Radius(6)).Disabled(r.State != "OPEN" || v.note != "").OnClick(func() {
					v.mutate(func() { v.submitting = true; v.event = "COMMENT" })
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			ui.Text(r.Title).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Text), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
				a.personAvatar(r.Author, "", 15)
				ui.Text(r.Author).Style(s.FontSize(11.5), s.TextColor(p.Muted))
				ui.Box().Style(s.Width(1), s.Height(10), s.Background(p.Separator))
				a.prScopePicker(v)
				ui.Box().Style(s.Width(1), s.Height(10), s.Background(p.Separator))
				ui.Text(r.HeadRefName+" → "+r.BaseRefName).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			})
		})
	})
}
func (a *App) prNavigation(v *pullRequestReview, width float32, compact bool) {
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
	ui.Column().Style(s.Width(width), s.NoShrink(true), s.Height(s.Fill), s.Background(p.Sidebar), s.BorderColor(p.Hairline), s.Padding(8, 6), s.BorderWidth(0, 1, 0, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(27), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
			gitSidebarMainLabel(prText("prChangedFiles"))
			ui.Box().Style(s.Grow(1))
			ui.Textf("+%d", adds).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('A')))
			ui.Textf("−%d", dels).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(a.gitStatusColor('D')))
		})
		ui.ScrollView().Key("pr-files").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(v.navRevisionSignal().Get, func(uint64) { a.prNavigationRows(v, compact, files) })
			})
		})
		filter := ui.NewSignal(v.fileFilter)
		ui.Row().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 4, 2, 4), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.SearchField(filter).OnChange(func() {
				v.mutateNav(func() { v.fileFilter = filter.Peek() })
			}).Placeholder(locales.CommandFilterFiles()).Key("filter-review-files").Label(locales.CommandFilterFiles()).Style(
				s.Grow(1), s.MinWidth(0), s.Height(28), s.FontSize(12), s.Radius(14), s.Background(pillColor), s.BorderWidth(0),
			)
			a.prStackLayerFilterMenu(v)
		})
	})
}

func (a *App) prNavigationRows(v *pullRequestReview, compact bool, files []reviewFile) {
	p := colors()
	query := strings.ToLower(strings.TrimSpace(v.fileFilter))
	if v.navTree == nil || v.navFilter != query || v.navScope != v.scope || v.unviewedOnly {
		filtered := make([]reviewFile, 0, len(files))
		for _, f := range files {
			if v.unviewedOnly && v.isFileViewed(f) {
				continue
			}
			if strings.Contains(strings.ToLower(f.path), query) {
				filtered = append(filtered, f)
			}
		}
		v.navTree = buildPathTree(filtered, func(f reviewFile) string { return f.path })
		v.navScope = v.scope
		v.navFilter = query
	}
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
			selected := v.selected
			if selected == "" && len(files) > 0 {
				selected = files[0].path
			}
			row := ui.ButtonBase().Key(item.path).Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(a.sidebarRowHeight), s.Gap(5), s.Align(s.Center), s.Justify(s.Start), s.Padding(0, 8, 0, treeInset(7, min(depth, 6))), s.Radius(5)).Label(item.path).Tooltip(item.path)
			if !isDir && selected == item.path {
				row.Style(s.Background(p.SelectedRow))
			} else {
				row.Style(s.Hover(s.Background(p.Pill)))
			}
			row.Children(func() {
				if isDir {
					treeChevron(open)
				} else {
					treeArrowSpace()
				}
				ui.Dynamic(func() {
					treeLabel(treeLabelOptions{Name: name, Dir: isDir, Open: open, IconSize: a.sidebarIconSize(), FontSize: a.sidebarFontSize()})
				})
				if !isDir {
					ui.Box().Style(s.Grow(1))
					f := item.item
					if prs := v.fileStackPRs(f.path); len(prs) > 0 {
						label := fmt.Sprintf("#%d", prs[0])
						if len(prs) > 1 {
							label = fmt.Sprintf("#%d+%d", prs[0], len(prs)-1)
						}
						ui.Text(label).Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.NoShrink(true))
					}
					if v.isFileViewed(f) {
						symbolIcon(icons.Check, 11, p.Muted)
					}
					status := byte('M')
					switch {
					case f.OldName == "":
						status = 'A'
					case f.NewName == "":
						status = 'D'
					case f.NewName != f.OldName:
						status = 'R'
					}
					ui.Text(string(status)).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(a.gitStatusColor(status)))
				}
			})
			row.OnClick(func() {
				if isDir {
					if query == "" {
						v.mutateNav(func() { v.folderClosed[item.path] = open })
					}
					return
				}
				v.mutate(func() {
					v.revealPath(item.path)
					if compact {
						v.showNavigation = false
					}
				})
				a.recordWakaTime(a.reviewActivityPath(v, item.path), true, false)
			})
			if isDir && open {
				draw(item.children, depth+1)
			}
		}
	}
	draw(v.navTree, 0)
	if len(v.navTree) == 0 && query != "" {
		ui.Text(locales.MsgNoMatches()).Style(s.FontSize(12), s.TextColor(p.Muted), s.Padding(8))
	}
}
func (a *App) prScopePicker(v *pullRequestReview) {
	r := v.review
	p := colors()
	keys := []string{"prFull", "prSince"}
	picker := ui.ButtonBase().Key("scope-picker").Style(s.Direction(s.Horizontal), s.Justify(s.Start), s.Align(s.Center), s.Padding(0, 8), s.Gap(5), s.Height(24), s.Radius(4)).Label(prText("prScope")).Tooltip(prText("prScope"))
	picker.Style(s.Hover(s.Background(p.Pill)))
	picker.Children(func() {
		label := prText(keys[v.scope])
		if v.commitIndex > 0 && v.commitIndex <= len(r.Commits) {
			short := r.Commits[v.commitIndex-1].SHA
			if len(short) > 7 {
				short = short[:7]
			}
			label = fmt.Sprintf("%d/%d %s", v.commitIndex, len(r.Commits), short)
		}
		ui.Text(label).Style(s.FontSize(12), s.TextColor(p.Muted))
		symbolIcon(icons.Chevron, 8, p.Muted).Style(s.Rotate(90))
	})
	if v.scopeOpen == nil {
		v.scopeOpen = ui.NewSignal(false)
	}
	picker.PopoverMenuButton(func(m *ui.Menu) {
		for i, k := range keys {
			m.Item(prText(k)).Disabled(i == 1 && (r.PreviousSHA == "" || r.IntervalError != "")).OnClick(func() {
				if i == v.scope && v.commitIndex == 0 {
					return
				}
				v.scope = i
				v.commitIndex = 0
				v.readerScroll.ScrollTo(0, 0)
				v.anchor = github.Draft{}
				v.note = ""
				v.selected = ""
				v.navTree = nil
				v.showNavigation = false
				v.refreshNav()
				v.refreshView()
			})
		}
		if len(r.Commits) > 0 {
			m.Separator()
			for idx, cm := range r.Commits {
				ci := idx + 1
				short := cm.SHA
				if len(short) > 7 {
					short = short[:7]
				}
				m.Item(fmt.Sprintf("%s  %s", short, cm.Subject)).OnClick(func() {
					a.selectPRCommit(v, ci)
				})
			}
		}
	}, ui.PopoverMenuButtonOptions{Open: v.scopeOpen, Panel: popoverMenuPanel()})
	if len(r.Commits) > 0 {
		glyphButton(icons.Back, locales.MsgPreviousCommit(), locales.MsgPreviousCommit(), false, v.commitIndex <= 0).OnClick(func() {
			a.selectPRCommit(v, v.commitIndex-1)
		})
		glyphButton(icons.Forward, locales.MsgNextCommit(), locales.MsgNextCommit(), false, v.commitIndex >= len(r.Commits)).OnClick(func() {
			a.selectPRCommit(v, v.commitIndex+1)
		})
	}
}
func (a *App) prThreadPicker(v *pullRequestReview) {
	unresolved := slices.DeleteFunc(slices.Clone(v.review.Threads), func(t github.Thread) bool { return t.IsResolved })
	if len(unresolved) == 0 {
		return
	}
	title := prText("prUnresolved")
	b := ui.ButtonBase().Key("pr-discussions").Style(s.Direction(s.Horizontal), s.Height(24), s.Align(s.Center), s.Gap(4), s.Radius(4), s.Padding(0, 5)).Label(title).Tooltip(title)
	b.Style(hoverBackground(pillColor))
	b.Children(func() {
		symbolIcon(icons.ReviewDiscussion, 14, colors().Muted)
		ui.Text(strconv.Itoa(len(unresolved))).Style(s.FontSize(12), s.TextColor(mutedColor))
	})
	b.PopoverMenuButton(func(m *ui.Menu) {
		for _, t := range unresolved {
			label := fmt.Sprintf("%s:%d", t.Path, max(t.OriginalLine, t.Line))
			if len(t.Comments) > 0 {
				body := []rune(strings.Join(strings.Fields(t.Comments[0].Body), " "))
				if len(body) > 48 {
					body = append(body[:48], '…')
				}
				label += "  ·  " + string(body)
			}
			m.Item(label).OnClick(func() {
				v.mutate(func() {
					v.revealPath(t.Path)
					v.jumpThread = t.ID
					v.expanded[t.ID] = true
				})
			})
		}
	}, ui.PopoverMenuButtonOptions{Panel: popoverMenuPanel()})
}
func (a *App) prDraftPanel(g *group, v *pullRequestReview) {
	d := v.anchor
	allowed := v.scope == 0 || d.Side == "RIGHT" && v.inFullPatch(d)
	ui.Column().Style(s.Gap(5), s.Width(s.Fill), s.Padding(8, 12), s.Background(func() s.Color { return colors().Sidebar })).Children(func() {
		ui.Row().Style(s.Gap(7), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			loc := fmt.Sprintf("%s:%d", d.Path, d.Line)
			if d.StartLine > 0 && d.StartLine < d.Line {
				loc = fmt.Sprintf("%s:%d–%d", d.Path, d.StartLine, d.Line)
			}
			prCaption(fmt.Sprintf("%s · %s", loc, d.Side))
			ui.Box().Style(s.Grow(1))
			if d.Side == "RIGHT" && !v.externalRepo {
				ui.Button(prText("prSource")).OnClick(func() { a.inspectPRCallers(g, v, d.Path, d.Line) })
			}
			ui.Button(locales.Cancel()).OnClick(func() {
				v.mutate(func() { v.anchor = github.Draft{}; v.setNote(""); v.editingDraftID = "" })
			})
		})
		if !allowed {
			ui.Text(prText("prNoAnchor")).Style(s.FontSize(12))
			return
		}
		ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
			note := v.noteSignal()
			ui.TextInput(note).OnChange(func() { v.note = note.Get() }).Placeholder(prText("prDraftHint")).Label(prText("prDraftHint")).Style(s.Grow(1))
			ui.Button(prText("prSaveDraft")).Disabled(func() bool { return strings.TrimSpace(note.Get()) == "" }).OnClick(func() {
				if v.editingDraftID != "" {
					for i := range v.state.Drafts {
						if v.state.Drafts[i].ID == v.editingDraftID {
							v.state.Drafts[i].Body = v.note
							break
						}
					}
				} else {
					v.state.Drafts = append(v.state.Drafts, reviewstate.Draft{ID: strconv.FormatInt(time.Now().UnixNano(), 36), HeadSHA: v.review.HeadSHA, Path: d.Path, StartLine: d.StartLine, Line: d.Line, Side: d.Side, Body: v.note})
				}
				a.savePRReviewState(v)
				v.anchor = github.Draft{}
				v.setNote("")
				v.editingDraftID = ""
				v.refreshView()
			})
		})
	})
}
func (v *pullRequestReview) inFullPatch(d github.Draft) bool {
	for _, f := range v.scopes[0] {
		if f.path == d.Path {
			for _, h := range f.Hunks {
				if d.Line >= h.NewStart && d.Line < h.NewStart+h.NewLines {
					return true
				}
			}
		}
	}
	return false
}
func (a *App) prDraftList(v *pullRequestReview) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(110), s.Background(func() s.Color { return colors().Sidebar })).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(8, 12)).Children(func() {
			prCaption(prText("prDrafts"))
			if len(v.state.Drafts) == 0 {
				ui.Text(prText("prDraftHint")).Style(s.FontSize(12))
			}
			for i, d := range v.state.Drafts {
				ui.Row().Key(d.ID).Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
					label := fmt.Sprintf("%s:%d · %s", d.Path, d.Line, d.Body)
					if d.HeadSHA != v.review.HeadSHA {
						label = prText("prStale") + " · " + label
					}
					ui.Text(label).Style(s.Grow(1), s.FontSize(12))
					ui.Button(locales.MsgEdit()).OnClick(func() {
						v.mutate(func() {
							v.editingDraftID = d.ID
							v.anchor = github.Draft{Path: d.Path, StartLine: d.StartLine, Line: d.Line, Side: d.Side}
							v.setNote(d.Body)
							v.draftsOpen = false
						})
					})
					ui.Button(prText("prRemove")).OnClick(func() {
						v.mutate(func() {
							v.state.Drafts = append(v.state.Drafts[:i], v.state.Drafts[i+1:]...)
							a.savePRReviewState(v)
						})
					})
				})
			}
		})
	})
}
func (a *App) prSubmitPanel(v *pullRequestReview) {
	ui.Column().Style(s.Width(s.Fill), s.Background(func() s.Color { return colors().Sidebar }), s.Padding(10, 14), s.Gap(7)).Children(func() {
		prCaption(fmt.Sprintf("%s #%d · %s: %d", prText("prSendTo"), v.review.Number, prText("prDrafts"), len(v.state.Drafts)))
		choice := 0
		events := []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}
		for i, e := range events {
			if e == v.event {
				choice = i
			}
		}
		event := ui.NewSignal(choice)
		ui.Segmented(event, prText("prComment"), prText("prApprove"), prText("prRequest")).OnChange(func() { v.event = events[event.Get()] })
		body := ui.NewSignal(v.body)
		ui.TextArea(body).OnChange(func() { v.body = body.Get() }).Placeholder(prText("prSummary")).Style(s.Width(s.Fill), s.Height(58))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
			ui.Button(locales.Cancel()).OnClick(func() {
				v.mutate(func() { v.submitting = false; v.event = "" })
			})
			ui.Button(prText("prPublish")).OnClick(func() {
				a.submitPullRequestReview(v)
			})
		})
	})
}
