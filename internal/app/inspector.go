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

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// inspectorFileHistory is the History page's commits of the file the
// focused editor shows, read once per path.
type inspectorFileHistory struct {
	path    string // relative to git.root
	head    string // HEAD when the page was read
	commits []git.Commit
	loading bool
	err     string
	seq     uint64
	scroll  ui.ScrollState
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
// segmented track the primary navigator bar uses.
func (a *App) inspectorTabs() {
	c := ui.Current()
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10, 10, 10)).Children(func() {
		const segGap = 2
		ids := a.inspectorTabIDs()
		count := len(ids)
		segW := (a.inspectorW() - 26 - float32((count-1)*segGap)) / float32(count)
		in := &a.inspector
		in.tab = a.inspectorTabIdx()
		// TODO(mygo 1.0): ui.SegmentedBase takes a signal in 1.0, not a pointer: keep in.tab in a *ui.Signal and pass it
		parts := ui.SegmentedBase(&in.tab)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
		parts.Group.FillWidth().Height(30).Padding(3).Gap(segGap).Radius(15).
			Background(style.Palette.Text.Alpha(0.06)).Label(inspectorText("inspectorTabs"))
		if c.Preferences().HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			parts.Group.Border(1, style.Palette.Border)
		}
		segments := []inspectorSegment{
			{icons.Page, inspectorText("inspectorFileTip")},
			{icons.Clock, inspectorText("inspectorHistoryTip")},
			{icons.Question, inspectorText("inspectorQuickHelpTip")},
		}
		if a.rightNavigator != navNone {
			icon, label := navigatorViewSpec(a.rightNavigator)
			segments = append(segments, inspectorSegment{icon: icon, label: label})
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		at := parts.Group.AnimateTo("thumb", float32(in.tab), thumbSpring)
		parts.Group.Children(func() {
			// TODO(mygo 1.0): .Width(segW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .MarginEnd(-(segW + segGap)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MarginEnd(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Start(at * (segW + segGap)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.InsetStart(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(segW), style.Height(24), style.Radius(12), style.NoShrink(true), style.MarginEnd(-(segW + segGap)), style.InsetStart(at*(segW+segGap))).
				Material(glass.Glass{Interactive: true}).PassThrough(true)
			for i, s := range segments {
				i, s := i, s
				// TODO(mygo 1.0): .Segment() takes no index in 1.0: the first call makes segment 0, the next segment 1, so call it in their order (it was i)
				// TODO(mygo 1.0): .Center is an attribute now: put s.Align(s.Center), s.Justify(s.Center) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
				seg := parts.Segment().Grow(1).Height(24).Radius(12).Center().Label(s.label).Tooltip(s.label)
				seg.Children(func() {
					color := colors().Muted
					if i == in.tab {
						color = colors().Text
					}
					symbolIcon(s.icon, 14, color)
				})
			}
		})
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if parts.Group.Changed() {
			a.setInspectorTabIdx(in.tab)
		}
	})
}

// inspectorPlaceholder is a page's empty state, as inspectorEmpty is for
// the Quick Help page but with the icon of the page's own.
func (a *App) inspectorPlaceholder(icon *ui.SVG, text string) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 20), style.Gap(8)).Children(func() {
		symbolIcon(icon, 32, colors().Dim)
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(style.FontSize(12), style.TextColor(colors().Muted), style.TextAlign(style.Center), style.Width(style.Fill))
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
	ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(&a.inspector.fileScroll).
		Label(inspectorText("inspectorFilePane")).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6, 14, 6), style.Gap(20)).Children(func() {
			inspectorSection(inspectorText("inspectorIdentity"), func() {
				row := ui.Row().Style(style.Width(style.Fill), style.Padding(10), style.Gap(10), style.Align(style.Center))
				row.Children(func() {
					fileIcon(d.name, 30)
					ui.Column().Style(style.Shrink(1), style.Gap(1)).Children(func() {
						ui.Text(d.name).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(inspectorFileType(d)).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true))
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
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(colors().Pill)
				}
				row.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						symbolIcon(icons.Folder, 13, colors().Muted)
						ui.Text(loc).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
						ui.Box().Style(style.Grow(1))
						symbolIcon(icons.External, 9, colors().Dim)
					})
				})
				row.OnClick(func() {
					a.services.OpenURL("file://" + filepath.Dir(d.path))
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
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true), style.NoShrink(true))
		ui.Box().Style(style.Grow(1))
		ui.Text(value).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
	})
}

// inspectorHairline is the separator between a section's rows, fainter
// than the pane's dividers.
func inspectorHairline() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 10)).Children(func() {
		// TODO(mygo 1.0): .Background(colors().Hairline.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(colors().Hairline.Alpha(0.6)))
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
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(&h.scroll).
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
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if row.Hovered() {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(colors().Pill)
						}
						row.Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
								a.commitAvatars(cm, avatarSize)
								ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(1)).Children(func() {
									commitSubject(cm.Subject, commitSubjectRow)
									// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(a.commitByline(cm)+" · "+cm.Short).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
								})
								compare := ui.ButtonBase().Style(style.Width(22), style.Height(22), style.Padding(0), style.Radius(4), style.Align(style.Center), style.Justify(style.Center)).KeepFocus().
									Label(commandLabel("history.compare")).Tooltip(commandLabel("history.compare"))
								// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
								if compare.Hovered() {
									// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
									compare.Background(colors().Pill)
								}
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
