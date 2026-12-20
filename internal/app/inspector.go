package app

import (
	"path/filepath"
	"regexp"
	"strings"

	"see/internal/git"
	"see/internal/workspace"
	"see/locales"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The right sidebar is a secondary sidebar like VS Code's: a segmented
// strip at its top picks the view — file details, the file's history,
// Quick Help, or a navigator moved from the primary sidebar — and the
// divider and its width are shared by all of them.

// inspectorFileHistory is the History page's commits of the file the
// focused editor shows, read once per path.
type inspectorFileHistory struct {
	path    string // relative to git.root
	head    string // HEAD when the page was read
	commits []git.Commit
	root    string
	loading bool
	loaded  bool
	err     string
	seq     uint64
	scroll  *ui.ScrollState // made as the page first shows
}

const inspectorHistoryPage = 50
const rightSidebarNavigatorTab = "navigator"

// rightSidebarTabIDs are the strip's pages. A moved navigator adds its own
// page after the three inspectors rather than replacing them.
func (a *App) rightSidebarTabIDs() []string {
	ids := []string{"file", "history", "quickhelp"}
	if a.rightNavigator != navNone {
		ids = append(ids, rightSidebarNavigatorTab)
	}
	return ids
}

// rightSidebarTab is the page the strip selects, kept over restarts.
func (a *App) rightSidebarTab() string {
	tab := a.rightSidebar.layout.Tab
	switch tab {
	case "file", "history":
		return tab
	case rightSidebarNavigatorTab:
		if a.rightNavigator != navNone {
			return tab
		}
	}
	return "quickhelp"
}

// setRightSidebarTab switches the sidebar's view, as clicking one of the
// strip's icons does.
func (a *App) setRightSidebarTab(tab string) {
	if a.rightSidebar.layout.Tab == tab {
		return
	}
	a.rightSidebar.layout.Tab = tab
	bumpGitView(a.rightSidebarLayoutRev)
	a.saveRightSidebarSoon()
}

// rightSidebarTabIdx is the strip's index of the page's name.
func (a *App) rightSidebarTabIdx() int {
	tab := a.rightSidebarTab()
	for i, id := range a.rightSidebarTabIDs() {
		if id == tab {
			return i
		}
	}
	return 2
}

// setRightSidebarTabIdx persists the strip's selection as its page's name.
func (a *App) setRightSidebarTabIdx(i int) {
	ids := a.rightSidebarTabIDs()
	if i >= 0 && i < len(ids) {
		a.setRightSidebarTab(ids[i])
		return
	}
	a.setRightSidebarTab("quickhelp")
}

type rightSidebarSegment struct {
	icon      *ui.SVG
	label     string
	navigator int // the moved navigator, or navNone for an inspector page
}

// rightSidebarTabs switches the pane's pages with the same icon-only glass
// segmented track the primary navigator bar uses. A thumb of glass slides
// to the page chosen.
func (a *App) rightSidebarTabs() {
	c := ui.Current()
	const segGap = 2
	tab := ui.NewSignal(a.rightSidebarTabIdx())
	ui.Watch(func() int {
		a.rightSidebarLayoutRev.Get()
		return a.rightSidebarTabIdx()
	}, func(value, _ int) { tab.Set(value) })
	thumb := ui.AnimateTo(func() float32 { return float32(tab.Get()) }, thumbSpring)
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10, 10, 10)).Children(func() {
		segments := []rightSidebarSegment{
			{icon: icons.Page, label: rightSidebarText("inspectorFileTip"), navigator: navNone},
			{icon: icons.Clock, label: rightSidebarText("inspectorHistoryTip"), navigator: navNone},
			{icon: icons.Question, label: rightSidebarText("inspectorQuickHelpTip"), navigator: navNone},
		}
		if a.rightNavigator != navNone {
			icon, label := navigatorViewSpec(a.rightNavigator)
			segments = append(segments, rightSidebarSegment{icon: icon, label: label, navigator: a.rightNavigator})
		}
		count := float32(len(segments))
		segW := func() float32 { return (a.reactiveRightSidebarW() - 26 - (count-1)*segGap) / count }
		parts := ui.SegmentedBase(tab)
		parts.Group.Label(rightSidebarText("rightSidebarTabs")).OnChange(func() { a.setRightSidebarTabIdx(tab.Peek()) }).
			Style(style.Width(style.Fill), style.Height(30), style.Padding(3), style.Gap(segGap), style.Radius(15), style.Background(style.Palette.Text.Alpha(0.06)),
				style.Dynamic(func() style.Attr {
					if c.Preferences().HighContrast {
						return style.Of(style.BorderWidth(1), style.BorderColor(style.Palette.Border))
					}
					return style.Of()
				}))
		parts.Group.Children(func() {
			ui.Box().Style(style.Width(segW), style.Height(24), style.Radius(12), style.NoShrink(true),
				style.MarginEnd(func() float32 { return -(segW() + segGap) }),
				style.InsetStart(func() float32 { return thumb.Get() * (segW() + segGap) })).
				Material(glass.Glass{Interactive: true}).PassThrough(true)
			for i, seg := range segments {
				segEl := parts.Segment().Label(seg.label).Tooltip(seg.label).
					Style(style.Grow(1), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center))
				if seg.navigator != navNone {
					segEl.Drag(&navigatorDrag{navigator: seg.navigator, fromRight: true}).OnDragging(func(dragging bool) {
						a.navigatorDragging = dragging
						bumpGitView(a.rightSidebarLayoutRev)
					})
					segEl.ContextMenu(func(m *ui.Menu) {
						m.Item(locales.MsgMoveLeft()).OnClick(func() { a.moveNavigatorLeft(seg.navigator) })
					})
				}
				segEl.Children(func() {
					symbolIcon(seg.icon, 14, colors().Text).Hidden(func() bool { return tab.Get() != i })
					symbolIcon(seg.icon, 14, colors().Muted).Hidden(func() bool { return tab.Get() == i })
				})
			}
		})
	})
}

// inspectorPlaceholder is a page's empty state, as inspectorEmpty is for
// the Quick Help page but with the icon of the page's own.
func (a *App) inspectorPlaceholder(icon *ui.SVG, text string) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 20), style.Gap(8)).Children(func() {
		symbolIcon(icon, 32, colors().Dim)
		ui.Text(text).Style(style.FontSize(12), style.TextColor(mutedColor), style.TextAlign(style.Center), style.Width(style.Fill))
	})
}

// inspectorFileDoc is the document the File and History pages are about:
// the focused editor's, as Xcode's inspectors show the active file.
func (a *App) inspectorFileDoc() *doc {
	g := a.focus
	if g == nil {
		return nil
	}
	if v := g.diffs[g.active]; v != nil {
		if v.revision != nil {
			return a.docs[v.revision.path]
		}
		if v.localHistory != nil {
			return a.docs[v.localHistory.path]
		}
	}
	return a.docs[tabPath(g.active)]
}

// fileRevision is the signal that remakes the File and History pages as
// the file they inspect changes.
func (in *rightSidebarState) fileRevision() *ui.Signal[uint64] {
	if in.fileRev == nil {
		in.fileRev = ui.NewSignal(uint64(0))
	}
	return in.fileRev
}

// syncInspectorFilePage notices the focused file changing, or the commit
// it is read against, and remakes the File and History pages for it.
func (a *App) syncInspectorFilePage() {
	in := &a.rightSidebar
	key := ""
	if d := a.inspectorFileDoc(); d != nil {
		key = d.path + "\x00" + a.git.root + "\x00" + a.git.head
	}
	if key == in.inspected {
		return
	}
	in.inspected = key
	bumpGitView(in.fileRevision())
}

// inspectorFilePage is Xcode's File inspector: what the file is, where
// it is, and how it is read — name, type, size and modified, the path
// that opens the file manager, encoding and line endings, and the file's
// source control status.
func (a *App) inspectorFilePage() {
	ui.Dynamic(func() {
		a.rightSidebar.fileRevision().Get()
		a.inspectorFilePageContent()
	})
}

func (a *App) inspectorFilePageContent() {
	d := a.inspectorFileDoc()
	if d == nil || d.untitled || strings.HasPrefix(d.path, diffTabPrefix) {
		a.inspectorPlaceholder(icons.Page, rightSidebarText("inspectorNoFile"))
		return
	}
	if a.rightSidebar.fileScroll == nil {
		a.rightSidebar.fileScroll = ui.NewScrollState()
	}
	ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(a.rightSidebar.fileScroll).
		Label(rightSidebarText("inspectorFilePane")).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6, 14, 6), style.Gap(20)).Children(func() {
			inspectorSection(rightSidebarText("inspectorIdentity"), func() {
				row := ui.Row().Style(style.Width(style.Fill), style.Padding(10), style.Gap(10), style.Align(style.Center))
				row.Children(func() {
					fileIcon(d.name, 30)
					ui.Column().Style(style.Shrink(1), style.Gap(1)).Children(func() {
						ui.Text(d.name).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(inspectorFileType(d)).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
					})
				})
			})
			inspectorSection(rightSidebarText("inspectorInfo"), func() {
				inspectorField(rightSidebarText("inspectorSize"), size(d.size))
				if !d.stamp.modTime.IsZero() {
					inspectorHairline()
					inspectorField(rightSidebarText("inspectorModified"), d.stamp.modTime.Local().Format("Jan 2, 2006 15:04"))
				}
			})
			inspectorSection(rightSidebarText("inspectorLocation"), func() {
				loc := filepath.ToSlash(filepath.Dir(d.path))
				if rel, err := filepath.Rel(a.realRoot, filepath.Dir(d.path)); err == nil && a.realRoot != "" && !strings.HasPrefix(rel, "..") {
					loc = filepath.ToSlash(rel)
					if loc == "." {
						loc = filepath.Base(a.realRoot)
					}
				}
				row := ui.ButtonBase().Label(loc).Tooltip(d.path).Style(style.Width(style.Fill), style.Padding(7, 10))
				row.Style(hoverBackground(pillColor))
				row.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						symbolIcon(icons.Folder, 13, colors().Muted)
						ui.Text(loc).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
						ui.Box().Style(style.Grow(1))
						symbolIcon(icons.External, 9, colors().Dim)
					})
				})
				row.OnClick(func() {
					a.ctx.OpenURL("file://" + filepath.Dir(d.path))
				})
			})
			if d.kind == workspace.Text || d.plain {
				inspectorSection(rightSidebarText("inspectorTextSettings"), func() {
					enc := "UTF-8"
					if d.bom {
						enc = rightSidebarText("inspectorEncodingBOM")
					}
					if d.lossy {
						enc += rightSidebarText("inspectorEncodingLossy")
					}
					inspectorField(rightSidebarText("inspectorEncoding"), enc)
					inspectorHairline()
					inspectorField(rightSidebarText("inspectorLineEndings"), inspectorLineEndings(d))
				})
			}
			if a.git.root != "" {
				if status, key := inspectorGitStatus(a, d); status != "" {
					inspectorSection(rightSidebarText("inspectorSourceControl"), func() {
						inspectorField(rightSidebarText("inspectorStatus"), rightSidebarText(key))
					})
				}
			}
		})
	})
}

// inspectorField is one label–value row of a section, as Xcode's
// property rows: the name muted, its value at the end.
func inspectorField(label, value string) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(4, 10), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(mutedColor), style.SingleLine(true), style.NoShrink(true))
		ui.Box().Style(style.Grow(1))
		ui.Text(value).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
	})
}

// inspectorHairline is the separator between a section's rows, fainter
// than the pane's dividers.
func inspectorHairline() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 10)).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(func() style.Color { return colors().Hairline.Alpha(0.6) }))
	})
}

// inspectorFileType names the file's kind for the header, as Xcode's
// Type field: a friendly name where one is known, else the extension.
func inspectorFileType(d *doc) string {
	switch d.kind {
	case workspace.Binary:
		return rightSidebarText("inspectorTypeBinary")
	case workspace.BadEncoding:
		return rightSidebarText("inspectorTypeUnknown")
	}
	names := map[string]string{
		".go": "Go source", ".mod": "Go module file", ".sum": "Go checksum file",
		".ts": "TypeScript source", ".tsx": "TypeScript source", ".js": "JavaScript source",
		".jsx": "JavaScript source", ".mts": "TypeScript source", ".cts": "TypeScript source",
		".json": "JSON", ".jsonc": "JSON with Comments", ".yaml": "YAML", ".yml": "YAML",
		".toml": "TOML", ".xml": "XML", ".html": "HTML", ".css": "CSS", ".svg": "SVG image",
		".md": "Markdown", ".markdown": "Markdown", ".txt": "Plain text",
		".c": "C source", ".h": "C/C++ header", ".cc": "C++ source", ".cpp": "C++ source",
		".hpp": "C/C++ header", ".rs": "Rust source", ".py": "Python source",
		".java": "Java source", ".kt": "Kotlin source", ".swift": "Swift source",
		".sh": "Shell script", ".bash": "Shell script", ".zsh": "Shell script",
		".png": "PNG image", ".jpg": "JPEG image", ".jpeg": "JPEG image", ".gif": "GIF image",
		".webp": "WebP image", ".mp4": "Video", ".mov": "Video", ".mkv": "Video",
		".zig": "Zig source", ".cmake": "CMake file",
	}
	ext := strings.ToLower(filepath.Ext(d.name))
	if name := names[ext]; name != "" {
		return name
	}
	if ext == "" {
		if d.kind == workspace.Text || d.plain {
			return rightSidebarText("inspectorTypeText")
		}
		return rightSidebarText("inspectorTypeUnknown")
	}
	return rightSidebarText("inspectorTypeText")
}

// inspectorLineEndings is the file's dominant line ending, read from its
// loaded text: CRLF, CR, or LF, as Xcode's Line Endings field.
func inspectorLineEndings(d *doc) string {
	text := d.diskText
	if text == "" && d.buf != nil {
		text = d.buf.Snapshot().String()
	}
	if len(text) > 1<<20 {
		text = text[:1<<20]
	}
	if strings.Contains(text, "\r\n") {
		return "CRLF"
	}
	if strings.Contains(text, "\r") {
		return "CR"
	}
	return "LF"
}

// inspectorGitStatus is the file's source control status letter and its
// message's key, or "" when the file is unchanged or not in the repo.
func inspectorGitStatus(a *App, d *doc) (string, string) {
	for _, ch := range a.git.changes {
		abs := filepath.Join(a.git.root, filepath.FromSlash(ch.Path))
		if abs != d.path {
			continue
		}
		switch {
		case ch.Index == '?' || ch.Work == '?':
			return "?", "inspectorStatusUntracked"
		case ch.Index == 'U' || ch.Work == 'U' || ch.Index == 'A' && ch.Work == 'A':
			return "U", "inspectorStatusConflicted"
		case ch.Index == 'R' || ch.Work == 'R':
			return "R", "inspectorStatusRenamed"
		case ch.Index == 'A' || ch.Work == 'A':
			return "A", "inspectorStatusAdded"
		case ch.Index == 'D' || ch.Work == 'D':
			return "D", "inspectorStatusDeleted"
		default:
			return "M", "inspectorStatusModified"
		}
	}
	return "", ""
}

// inspectorHistoryPage is Xcode's History inspector: the commits that
// touched the file the focused editor shows, newest first, each opening
// its commit view.
func (a *App) inspectorHistoryPage() {
	ui.Dynamic(func() {
		a.rightSidebar.fileRevision().Get()
		a.inspectorHistoryPageContent()
	})
}

func (a *App) inspectorHistoryPageContent() {
	h := &a.rightSidebar.history
	a.syncInspectorHistory()
	if h.scroll == nil {
		h.scroll = ui.NewScrollState()
	}
	switch {
	case a.git.root == "":
		a.inspectorPlaceholder(icons.Clock, rightSidebarText("inspectorNotRepo"))
	case a.inspectorFileDoc() == nil:
		a.inspectorPlaceholder(icons.Page, rightSidebarText("inspectorNoFile"))
	case h.loading && len(h.commits) == 0:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
	case h.err != "":
		a.inspectorPlaceholder(icons.Clock, h.err)
	case len(h.commits) == 0:
		a.inspectorPlaceholder(icons.Clock, rightSidebarText("inspectorNoHistory"))
	default:
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(h.scroll).
			Label(rightSidebarText("inspectorHistoryPane")).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6, 14, 6), style.Gap(20)).Children(func() {
				inspectorSection(rightSidebarText("inspectorRecent"), func() {
					for i, cm := range h.commits {
						cm := cm
						if i > 0 {
							inspectorHairline()
						}
						row := ui.ButtonBase().Label(cm.Subject).
							Style(style.Width(style.Fill), style.Padding(7, 10))
						row.Style(hoverBackground(pillColor))
						row.Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
								a.commitAvatars(cm, avatarSize)
								ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(1)).Children(func() {
									commitSubject(cm.Subject, commitSubjectRow)
									ui.Text(a.commitByline(cm)+" · "+cm.Short).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
								})
								compare := ui.ButtonBase().Style(style.Width(22), style.Height(22), style.Padding(0), style.Radius(4), style.Align(style.Center), style.Justify(style.Center)).KeepFocus().
									Label(commandLabel("history.compare")).Tooltip(commandLabel("history.compare"))
								compare.Style(hoverBackground(pillColor))
								compare.Children(func() { symbolIcon(icons.ReplaceMatch, 12, colors().Muted) })
								compare.OnClick(func() {
									a.compareInspectorRevision(cm.Hash)
								})
							})
						})
						row.OnClick(func() { a.openCommit(cm) })
					}
				})
			})
		})
	}
}

// syncInspectorHistory keeps the History page's commits of the focused
// file: it reads them when the file, HEAD, or the page changed.
func (a *App) syncInspectorHistory() {
	h := &a.rightSidebar.history
	var root, rel string
	if d := a.inspectorFileDoc(); d != nil && !d.untitled && !strings.HasPrefix(d.path, diffTabPrefix) && a.git.root != "" {
		if r, ok := a.gitRelPath(d.path); ok {
			root, rel = a.git.root, r
		}
	}
	if h.path == rel && h.root == root && h.head == a.git.head && h.loaded {
		return
	}
	h.seq++
	h.path, h.root, h.head, h.err, h.loaded = rel, root, a.git.head, "", false
	h.commits = nil
	if rel == "" {
		h.loading, h.loaded = false, true
		return
	}
	h.loading = true
	seq, gen, scopeSeq, ctx, path := h.seq, a.gen, a.git.scopeSeq, a.gitCtx(), rel
	a.safeGo("app/inspector/syncInspectorHistory", func() {
		commits, err := git.LogFile(ctx, root, false, 0, inspectorHistoryPage, path)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || h.seq != seq {
				return
			}
			h.loading, h.loaded = false, true
			if err != nil {
				h.err = gitErrLine(err)
			} else {
				h.commits = commits
			}
			bumpGitView(a.rightSidebar.fileRevision())
		})
	})
}

// docURL is the first web address of a doc comment's markdown, the one
// Xcode's "Open in Developer Documentation" button goes to.
var docURL = regexp.MustCompile(`https?://[^\s)\]]+`)
