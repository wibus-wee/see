package app

import (
	"path/filepath"
	"regexp"
	"strings"

	"see/internal/git"
	"see/internal/workspace"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The right-side pane is an inspector like Xcode's: a segmented strip of
// tabs at its top picks the page — file details, the file's history, or
// the Quick Help of the caret's symbol — and the divider and its width
// are shared by all of them.

// inspectorFileHistory is the History page's commits of the file the
// focused editor shows, read once per path.
type inspectorFileHistory struct {
	path    string // relative to git.root
	head    string // HEAD when the page was read
	commits []git.Commit
	loading bool
	err     string
	seq     uint64
	scroll  *ui.ScrollState // made as the page first shows
}

const inspectorHistoryPage = 50
const inspectorNavigatorTab = "navigator"

// inspectorTabIDs are the strip's pages. A moved navigator adds its own
// page after the three inspectors rather than replacing them.
func (a *App) inspectorTabIDs() []string {
	ids := []string{"file", "history", "quickhelp"}
	if a.rightNavigator != navNone {
		ids = append(ids, inspectorNavigatorTab)
	}
	return ids
}

// inspectorTab is the page the strip selects, kept over restarts.
func (a *App) inspectorTab() string {
	tab := a.inspector.layout.Tab
	switch tab {
	case "file", "history":
		return tab
	case inspectorNavigatorTab:
		if a.rightNavigator != navNone {
			return tab
		}
	}
	return "quickhelp"
}

// setInspectorTab switches the pane's page, as clicking one of Xcode's
// inspector icons does.
func (a *App) setInspectorTab(tab string) {
	if a.inspector.layout.Tab == tab {
		return
	}
	a.inspector.layout.Tab = tab
	bumpGitView(a.inspectorLayoutRev)
	a.saveInspectorSoon()
}

// inspectorTabIdx is the strip's index of the page's name.
func (a *App) inspectorTabIdx() int {
	tab := a.inspectorTab()
	for i, id := range a.inspectorTabIDs() {
		if id == tab {
			return i
		}
	}
	return 2
}

// setInspectorTabIdx persists the strip's selection as its page's name.
func (a *App) setInspectorTabIdx(i int) {
	ids := a.inspectorTabIDs()
	if i >= 0 && i < len(ids) {
		a.setInspectorTab(ids[i])
		return
	}
	a.setInspectorTab("quickhelp")
}

type inspectorSegment struct {
	icon  *ui.SVG
	label string
}

// inspectorTabs switches the pane's pages with the same icon-only glass
// segmented track the primary navigator bar uses. A thumb of glass slides
// to the page chosen.
func (a *App) inspectorTabs() {
	c := ui.Current()
	const segGap = 2
	tab := ui.NewSignal(a.inspectorTabIdx())
	ui.Watch(func() int {
		a.inspectorLayoutRev.Get()
		return a.inspectorTabIdx()
	}, func(value, _ int) { tab.Set(value) })
	thumb := ui.AnimateTo(func() float32 { return float32(tab.Get()) }, thumbSpring)
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10, 10, 10)).Children(func() {
		segments := []inspectorSegment{
			{icons.Page, inspectorText("inspectorFileTip")},
			{icons.Clock, inspectorText("inspectorHistoryTip")},
			{icons.Question, inspectorText("inspectorQuickHelpTip")},
		}
		if a.rightNavigator != navNone {
			icon, label := navigatorViewSpec(a.rightNavigator)
			segments = append(segments, inspectorSegment{icon: icon, label: label})
		}
		count := float32(len(segments))
		segW := func() float32 { return (a.reactiveInspectorW() - 26 - (count-1)*segGap) / count }
		parts := ui.SegmentedBase(tab)
		parts.Group.Label(inspectorText("inspectorTabs")).OnChange(func() { a.setInspectorTabIdx(tab.Peek()) }).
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
				parts.Segment().Label(seg.label).Tooltip(seg.label).
					Style(style.Grow(1), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center)).
					Children(func() {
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

// inspectorFilePage is Xcode's File inspector: what the file is, where
// it is, and how it is read — name, type, size and modified, the path
// that opens the file manager, encoding and line endings, and the file's
// source control status.
func (a *App) inspectorFilePage() {
	d := a.inspectorFileDoc()
	if d == nil || d.untitled || strings.HasPrefix(d.path, diffTabPrefix) {
		a.inspectorPlaceholder(icons.Page, inspectorText("inspectorNoFile"))
		return
	}
	if a.inspector.fileScroll == nil {
		a.inspector.fileScroll = ui.NewScrollState()
	}
	ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(a.inspector.fileScroll).
		Label(inspectorText("inspectorFilePane")).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6, 14, 6), style.Gap(20)).Children(func() {
			inspectorSection(inspectorText("inspectorIdentity"), func() {
				row := ui.Row().Style(style.Width(style.Fill), style.Padding(10), style.Gap(10), style.Align(style.Center))
				row.Children(func() {
					fileIcon(d.name, 30)
					ui.Column().Style(style.Shrink(1), style.Gap(1)).Children(func() {
						ui.Text(d.name).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(inspectorFileType(d)).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
					})
				})
			})
			inspectorSection(inspectorText("inspectorInfo"), func() {
				inspectorField(inspectorText("inspectorSize"), size(d.size))
				if !d.stamp.modTime.IsZero() {
					inspectorHairline()
					inspectorField(inspectorText("inspectorModified"), d.stamp.modTime.Local().Format("Jan 2, 2006 15:04"))
				}
			})
			inspectorSection(inspectorText("inspectorLocation"), func() {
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
				inspectorSection(inspectorText("inspectorTextSettings"), func() {
					enc := "UTF-8"
					if d.bom {
						enc = inspectorText("inspectorEncodingBOM")
					}
					if d.lossy {
						enc += inspectorText("inspectorEncodingLossy")
					}
					inspectorField(inspectorText("inspectorEncoding"), enc)
					inspectorHairline()
					inspectorField(inspectorText("inspectorLineEndings"), inspectorLineEndings(d))
				})
			}
			if a.git.root != "" {
				if status, key := inspectorGitStatus(a, d); status != "" {
					inspectorSection(inspectorText("inspectorSourceControl"), func() {
						inspectorField(inspectorText("inspectorStatus"), inspectorText(key))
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
		return inspectorText("inspectorTypeBinary")
	case workspace.BadEncoding:
		return inspectorText("inspectorTypeUnknown")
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
			return inspectorText("inspectorTypeText")
		}
		return inspectorText("inspectorTypeUnknown")
	}
	return inspectorText("inspectorTypeText")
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
	h := &a.inspector.history
	a.syncInspectorHistory()
	if h.scroll == nil {
		h.scroll = ui.NewScrollState()
	}
	// TODO(mygo 1.0): the page is made once; the inspector pane (quickhelp.go) must rebuild it, in a ui.Dynamic, as the focused file and its history change
	switch {
	case a.git.root == "":
		a.inspectorPlaceholder(icons.Clock, inspectorText("inspectorNotRepo"))
	case a.inspectorFileDoc() == nil:
		a.inspectorPlaceholder(icons.Page, inspectorText("inspectorNoFile"))
	case h.loading && len(h.commits) == 0:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
	case h.err != "":
		a.inspectorPlaceholder(icons.Clock, h.err)
	case len(h.commits) == 0:
		a.inspectorPlaceholder(icons.Clock, inspectorText("inspectorNoHistory"))
	default:
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(h.scroll).
			Label(inspectorText("inspectorHistoryPane")).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6, 14, 6), style.Gap(20)).Children(func() {
				inspectorSection(inspectorText("inspectorRecent"), func() {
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
	h := &a.inspector.history
	var rel string
	if d := a.inspectorFileDoc(); d != nil && !d.untitled && !strings.HasPrefix(d.path, diffTabPrefix) && a.git.root != "" {
		if r, err := filepath.Rel(a.git.root, d.path); err == nil && !strings.HasPrefix(r, "..") {
			rel = r
		}
	}
	if h.path == rel && h.head == a.git.head && (h.loading || h.err != "" || h.commits != nil || rel == "") {
		return
	}
	h.seq++
	h.path, h.head, h.err = rel, a.git.head, ""
	h.commits = nil
	if rel == "" {
		h.loading = false
		return
	}
	h.loading = true
	seq, gen, scopeSeq, ctx, root, path := h.seq, a.gen, a.git.scopeSeq, a.wsCtx, a.git.root, rel
	go func() {
		commits, err := git.LogFile(ctx, root, false, 0, inspectorHistoryPage, path)
		a.post.Post(func() {
			if a.gen != gen || a.git.scopeSeq != scopeSeq || h.seq != seq {
				return
			}
			h.loading = false
			if err != nil {
				h.err = gitErrLine(err)
				return
			}
			h.commits = commits
		})
	}()
}

// docURL is the first web address of a doc comment's markdown, the one
// Xcode's "Open in Developer Documentation" button goes to.
var docURL = regexp.MustCompile(`https?://[^\s)\]]+`)
