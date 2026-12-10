package app

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/mobile"

	"see/internal/platform"
	"see/internal/workspace"
	"see/locales"
)

// mobileUI is true in a build for a phone. Tests switch it on to run the
// phone interface on a desktop tester.
var mobileUI = platform.Mobile

// The phone interface keeps one window and one navigation state: a list
// of destinations at the bottom, and a full screen for reading. The
// navigator becomes that list, the sidebar a screen of its own, and the
// desktop's toolbar, tab strip and welcome window are not built.

type mobileState struct {
	tab        *ui.Signal[int]
	path       *ui.Signal[string] // the folder the Files tab shows
	read       *ui.Signal[bool]   // the editor is in front of the browser
	query      *ui.Signal[string]
	appearance *ui.Signal[string]
	wrap       *ui.Signal[bool]
}

func newMobileState() mobileState {
	return mobileState{
		tab:        ui.NewSignal(0),
		path:       ui.NewSignal(""),
		read:       ui.NewSignal(false),
		query:      ui.NewSignal(""),
		appearance: ui.NewSignal(""),
		wrap:       ui.NewSignal(false),
	}
}

func (m *mobileState) reset(root string) {
	m.path.Set(root)
	m.read.Set(false)
	m.tab.Set(0)
}

func mobileText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

// runMobile starts the app on a phone. It is Main's counterpart to the
// desktop's two windows: one window shows the welcome screen, the browser
// or the editor, and the system's safe areas are left to MyGo.
func (a *App) runMobile() {
	mygo.App.WhenReady(func() {
		a.version = mygo.App.Version()
		win := mygo.NewWindow(mygo.WindowOptions{
			Page:    mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
			Title:   appName(),
			Width:   390,
			Height:  844,
			Content: ui.View(a.view),
		})
		host := newWindowHost(a, win)
		host.createProject = func(path string) {
			if path == "" {
				a.showWelcome.Set(true)
				return
			}
			a.openWorkspace(path)
		}
		host.revealOpenFile = func(string) bool { return false }
		a.host = host
		a.post.set(platform.SchedulerFunc(func(fn func()) { win.Update(fn) }))
		mygo.Power.OnSuspend(func() {
			var docs []*doc
			for _, d := range a.dirtyDocs() {
				if !d.untitled {
					docs = append(docs, d)
				}
			}
			a.saveDocs(docs, nil)
			a.saveConfig()
		})
		win.OnResize(func() {
			win.Update(func() { a.windowWidth, a.windowHeight = win.Size() })
		})
		win.Show()
		win.Focus()
		a.mobileStart()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// mobileStart opens the folder the app owns, as one a user put in its
// Documents, when there is one; everything else waits for the welcome
// screen. A folder picked from another app loses its security scope when
// the app quits, so reopening one is not attempted.
func (a *App) mobileStart() {
	last := a.cfg.LastWorkspace
	if last == "" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" || !workspace.Within(home, last) {
		return
	}
	if fi, err := os.Stat(last); err == nil && fi.IsDir() {
		a.openWorkspace(last)
	}
}

// mobileView is the phone's root. The desktop's view keeps its own.
func (a *App) mobileView() {
	c := ui.Current()
	a.ctx = c
	a.applyAppearance(c)
	a.feedbackView()
	a.mobileShortcuts()
	ui.Watch(func() string { return a.workspace.Get() }, func(root, prev string) {
		if root != prev {
			if root == "" {
				a.mobile.reset("")
			} else {
				a.mobile.reset(root)
			}
		}
	})
	c.Root().Style(style.Of(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)))
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		editorShown := func() bool {
			if !a.mobile.read.Get() || a.focus == nil {
				return false
			}
			a.focus.revisionSignal().Get()
			return a.focus.active != ""
		}
		ui.Show(editorShown, a.mobileEditorView)
		ui.Show(func() bool { return !editorShown() && a.workspace.Get() != "" }, a.mobileWorkspaceView)
		ui.Show(func() bool { return !editorShown() && a.workspace.Get() == "" }, a.mobileWelcomeView)
	})
}

// mobileShortcuts are the keys a hardware keyboard keeps on a phone: the
// app's save, open, and new file. The rest of the desktop's table belongs
// to windows, panels and menu bars a phone does not show.
func (a *App) mobileShortcuts() {
	ui.Shortcut(ui.Cmd, ui.KeyS, a.saveActive)
	ui.Shortcut(ui.Cmd, ui.KeyO, a.openFolderDialog)
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		a.newFile()
		a.mobile.read.Set(true)
	})
}

// mobileWelcomeView is the first screen: what to open, and what opened
// lately, as one column a thumb reaches.
func (a *App) mobileWelcomeView() {
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(28, 16, 40, 16), style.Gap(24)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(8, 0, 0, 0)).Children(func() {
				ui.Image(appIcon()).Style(style.Width(96), style.Height(96))
				ui.Text(appName()).Style(style.FontSize(34), style.FontWeight(style.Bold))
				ui.Text(mobileText("mobileTagline")).Style(style.FontSize(15), style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center))
				if a.version != "" {
					ui.Text(locales.MsgVersion()+a.version).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
				}
			})
			mobile.Section(mobileText("mobileStart"), func() {
				row := mobile.ListRow(mobile.RowOptions{Title: locales.MsgOpenFolder2(), Subtitle: mobileText("mobileOpenFolderDetail"), Disclosure: true, Leading: func() { folderGlyph(true, 24) }})
				row.OnClick(a.openFolderDialog)
				row = mobile.ListRow(mobile.RowOptions{Title: locales.MsgOpenFile2(), Subtitle: mobileText("mobileOpenFileDetail"), Disclosure: true, Leading: func() { symbolIcon(icons.Page, 22, style.Palette.TextMuted) }})
				row.OnClick(a.openFileDialog)
				row = mobile.ListRow(mobile.RowOptions{Title: locales.MsgNewFile2(), Subtitle: mobileText("mobileNewFileDetail"), Disclosure: true, Leading: func() { symbolIcon(icons.Add, 22, style.Palette.Accent) }})
				row.OnClick(func() {
					a.newFile()
					a.mobile.read.Set(true)
				})
			})
			ui.Show(func() bool {
				if a.focus == nil {
					return false
				}
				a.focus.revisionSignal().Get()
				return len(a.focus.order) > 0
			}, func() {
				mobile.Section(mobileText("mobileOpenFiles"), func() {
					if a.focus == nil {
						return
					}
					for _, tab := range a.focus.order {
						tab := tab
						name := filepath.Base(a.tabFile(a.focus, tab))
						if d := a.docs[tabPath(tab)]; d != nil && d.name != "" {
							name = d.name
						}
						if name == "" || name == "." {
							name = mobileText("mobileTab")
						}
						row := mobile.ListRow(mobile.RowOptions{Title: name, Leading: func() { ui.Dynamic(func() { treeIcon(name, false, false, 22) }) }})
						row.OnClick(func() {
							a.userActivateIn(a.focus, tab)
							a.mobile.read.Set(true)
						})
					}
				})
			})
			ui.Show(func() bool { return len(a.mobileRecent()) > 0 }, func() {
				mobile.Section(mobileText("mobileRecent"), func() {
					for _, p := range a.mobileRecent() {
						p := p
						row := mobile.ListRow(mobile.RowOptions{Title: filepath.Base(p), Subtitle: tildePath(filepath.Dir(p)), Disclosure: true, Leading: func() { folderGlyph(false, 24) }})
						row.OnClick(func() { a.openRecent(p) })
					}
				})
			})
			ui.Text(a.welcomeNote).Hidden(func() bool { return a.welcomeNote.Get() == "" }).
				Style(style.FontSize(13), style.TextColor(style.Palette.Danger), style.TextAlign(style.Center))
			ui.Text(mobileText("mobileFooter")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center), style.Padding(8, 0, 0, 0))
		})
	})
}

// mobileRecent lists the folders a phone can open again: only those in
// the app's own container, since a folder picked from another app's
// Files loses its security scope when the app quits.
func (a *App) mobileRecent() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	var out []string
	for _, p := range a.cfg.Recent {
		if len(out) == 5 {
			break
		}
		if workspace.Within(home, p) {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) mobileWorkspaceView() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Dynamic(func() {
			tab := a.mobile.tab.Get()
			if tab < 0 || tab > 3 {
				tab = 0
			}
			a.mobileTopBar(tab)
		})
		ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
			ui.Show(func() bool { return a.mobile.tab.Get() == 0 }, a.mobileFilesView)
			ui.Show(func() bool { return a.mobile.tab.Get() == 1 }, a.mobileSearchView)
			ui.Show(func() bool { return a.mobile.tab.Get() == 2 }, a.mobileTabsView)
			ui.Show(func() bool { return a.mobile.tab.Get() == 3 }, a.mobileMoreView)
		})
		mobile.BottomBar(a.mobile.tab,
			mobile.BarButton{Label: mobileText("mobileFiles"), Icon: mobileIconFolder},
			mobile.BarButton{Label: mobileText("mobileSearch"), Icon: mobileIconSearch},
			mobile.BarButton{Label: mobileText("mobileTabs"), Icon: mobileIconTabs},
			mobile.BarButton{Label: mobileText("mobileMore"), Icon: mobileIconMore},
		)
	})
}

func (a *App) mobileTopBar(tab int) {
	title := ""
	var leading, trailing func()
	switch tab {
	case 0:
		dir := a.mobile.path.Get()
		if dir == "" {
			dir = a.root
		}
		title = filepath.Base(dir)
		if dir != "" && dir != a.root {
			leading = func() {
				parent := filepath.Dir(dir)
				if !workspace.Within(a.root, parent) {
					parent = a.root
				}
				a.mobile.path.Set(parent)
				a.loadDir(parent)
			}
		}
		trailing = a.openFolderDialog
	case 1:
		title = mobileText("mobileSearch")
	case 2:
		title = mobileText("mobileTabs")
	case 3:
		title = mobileText("mobileMore")
	}
	mobile.TopBar(mobile.TopBarOptions{Title: title, Leading: func() {
		if leading != nil {
			mobileBackButton(leading)
		}
	}, Trailing: func() {
		if trailing != nil {
			mobileBarButton(mobileText("mobileOpen"), trailing)
		}
	}})
}

func mobileBarButton(label string, fn func()) ui.Element {
	b := ui.ButtonBase().Style(style.Padding(0, 8), style.Height(32), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleButton).Label(label).OnClick(fn)
	b.Children(func() { ui.Text(label).Style(style.FontSize(17), style.TextColor(style.Palette.Accent)) })
	return b
}

func mobileBackButton(fn func()) ui.Element {
	b := ui.ButtonBase().Style(style.Padding(0, 8), style.Height(32), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleButton).Label(locales.MsgBack()).OnClick(fn)
	b.Children(func() { ui.Text("‹").Style(style.FontSize(20), style.TextColor(style.Palette.Accent)) })
	return b
}

// mobileFilesView browses one folder at a time, the way Files does, rather
// than the desktop's indented tree: a thumb reaches rows, and folders move
// the screen forward instead of widening it.
func (a *App) mobileFilesView() {
	ui.Dynamic(func() {
		a.dirsRevision.Get()
		a.mobile.path.Get()
		a.mobileFilesBody()
	})
}

func (a *App) mobileFilesBody() {
	dir := a.mobile.path.Get()
	if dir == "" {
		dir = a.root
	}
	if dir == "" {
		a.mobileEmpty(mobileText("mobileNoFolder"))
		return
	}
	d := a.dirs[dir]
	if d != nil && d.err != nil {
		a.mobileError(locales.MsgCouldNotListTheFiles()+describeErr(d.err), func() { a.loadDir(dir) })
		return
	}
	if d == nil || (!d.loaded && !d.loading) {
		a.loadDir(dir)
	}
	if d == nil || (!d.loaded && d.loading) {
		a.mobileLoading(locales.MsgLoading())
		return
	}
	entries := a.entryPaths(d)
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 32, 0), style.Gap(16)).Children(func() {
			ui.Text(tildePath(dir)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(8, 16, 0, 16), style.SingleLine(true), style.Ellipsis("…"))
			mobile.Section("", func() {
				if dir != a.root {
					parent := filepath.Dir(dir)
					if !workspace.Within(a.root, parent) {
						parent = a.root
					}
					row := mobile.ListRow(mobile.RowOptions{Title: mobileText("mobileParentFolder"), Leading: func() { symbolIcon(icons.Back, 16, style.Palette.TextMuted) }})
					row.OnClick(func() {
						a.mobile.path.Set(parent)
						a.loadDir(parent)
					})
				}
				for _, p := range entries {
					p := p
					e, ok := a.entry(p)
					name := filepath.Base(p)
					isdir := ok && e.Dir
					if ok && e.Name != "" {
						name = e.Name
					}
					row := mobile.ListRow(mobile.RowOptions{
						Title:      name,
						Disclosure: isdir,
						Leading:    func() { ui.Dynamic(func() { treeIcon(name, isdir, false, 24) }) },
					})
					row.OnClick(func() {
						if isdir {
							a.mobile.path.Set(p)
							a.loadDir(p)
							return
						}
						a.mobileOpenFile(p, goTo{})
					})
				}
			})
			if len(entries) == 0 {
				ui.Text(locales.MsgThisFolderIsEmpty()).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center), style.Padding(24, 16, 0, 16))
			}
		})
	})
}

func (a *App) mobileOpenFile(path string, to goTo) {
	if a.focus == nil {
		return
	}
	a.cancelNav()
	a.openIn(a.focus, path, to)
	a.mobile.read.Set(true)
}

// mobileEditorView is one document, full screen, with the browser one tap
// away. Leaving saves, as a phone has no Cmd-S and the app may be ended in
// the background.
func (a *App) mobileEditorView() {
	g := a.focus
	if g == nil || g.active == "" {
		return
	}
	path := g.active
	d := a.docs[tabPath(path)]
	title := "Tab"
	if d != nil {
		if d.name != "" {
			title = d.name
		}
	} else if p := a.tabFile(g, path); p != "" {
		title = filepath.Base(p)
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(48), style.Padding(0, 4), style.Gap(4), style.Align(style.Center), style.Background(style.Palette.Background)).Children(func() {
			mobileBackButton(a.mobileLeaveEditor)
			ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Justify(style.Center)).Children(func() {
				ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Semibold), style.SingleLine(true), style.Ellipsis("…")).TruncateMiddle()
			})
			mobileBarButton(mobileText("mobileSave"), func() { a.saveActive() })
		})
		ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
			ui.Dynamic(func() {
				g.revisionSignal().Get()
				a.groupContent(g)
			})
		})
	})
}

// mobileLeaveEditor saves what changed and goes back to the browser. A
// save that the disk refuses keeps the editor up with its message.
func (a *App) mobileLeaveEditor() {
	if g := a.focus; g != nil {
		if d := a.docs[tabPath(g.active)]; d != nil && d.buf != nil && d.buf.Modified() {
			a.saveActive()
			if d.buf.Modified() {
				return
			}
		}
	}
	a.mobile.read.Set(false)
	// A file opened from the document picker has no folder to go back to:
	// closing it returns to the welcome screen instead of leaving a tab
	// with no way to reach it.
	if a.root == "" && a.focus != nil && a.focus.active != "" {
		a.closeDoc(a.focus.active)
	}
}

func (a *App) mobileSearchView() {
	f := &a.find
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(8, 16), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.SearchField(a.mobile.query).OnSubmit(a.mobileRunSearch).Placeholder(mobileText("mobileSearchPlaceholder")).Label(mobileText("mobileSearchPlaceholder")).Style(style.Grow(1))
				ui.Button(mobileText("mobileSearchButton")).Style(style.Height(34)).OnClick(a.mobileRunSearch)
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				a.mobileFindToggle("Aa", f.caseSensitive, func(on bool) { f.opts.CaseSensitive = on })
				a.mobileFindToggle(".*", f.regexp, func(on bool) { f.opts.Regexp = on })
				a.mobileFindToggle(mobileText("mobileWholeWord"), f.wholeWord, func(on bool) { f.opts.WholeWord = on })
			})
		})
		ui.Dynamic(func() {
			f.revision.Get()
			a.mobileSearchResults()
		})
	})
}

func (a *App) mobileFindToggle(label string, on *ui.Signal[bool], set func(bool)) ui.Element {
	b := ui.ButtonBase().Style(style.Padding(0, 12), style.Height(30), style.Radius(8), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleToggleButton).Label(label).Checked(on)
	b.Style(style.Dynamic(func() style.Attr {
		if on.Get() {
			return style.Of(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText))
		}
		return style.Of(style.Background(style.Palette.Surface))
	}))
	b.OnClick(func() {
		on.Set(!on.Peek())
		set(on.Peek())
		a.runFind()
	})
	b.Children(func() {
		ui.Text(label).Style(style.Dynamic(func() style.Attr {
			if on.Get() {
				return style.Of(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(style.Palette.AccentText))
			}
			return style.Of(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}))
	})
	return b
}

func (a *App) mobileRunSearch() {
	q := strings.TrimSpace(a.mobile.query.Peek())
	a.find.opts.Query = q
	a.find.query.Set(q)
	a.runFind()
}

func (a *App) mobileSearchResults() {
	f := &a.find
	if strings.TrimSpace(f.opts.Query) == "" {
		a.mobileEmpty(mobileText("mobileSearchEmpty"))
		return
	}
	if f.running && len(f.results) == 0 {
		a.mobileLoading(locales.Searching())
		return
	}
	if f.err != nil {
		a.mobileError(describeErr(f.err), a.mobileRunSearch)
		return
	}
	if len(f.results) == 0 {
		a.mobileEmpty(locales.MsgNoResults())
		return
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 32, 0), style.Gap(12)).Children(func() {
			ui.Text(locales.Catalog.Format(i18n.Locale(), "mobileSearchCount", map[string]any{"matches": f.stats.Matches, "files": len(f.results)})).
				Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(4, 16, 0, 16))
			limited := false
			mobile.Section("", func() {
				n := 0
				for _, file := range f.results {
					for _, m := range file.Matches {
						if n == 200 {
							limited = true
							return
						}
						n++
						file, m := file, m
						rel, err := filepath.Rel(a.root, file.Path)
						if err != nil || strings.HasPrefix(rel, "..") {
							rel = tildePath(file.Path)
						}
						title := clipMobileText(strings.TrimSpace(m.Preview), 80)
						if title == "" {
							title = filepath.Base(file.Path)
						}
						row := mobile.ListRow(mobile.RowOptions{
							Title:    title,
							Subtitle: rel + ":" + strconv.Itoa(m.Line+1),
							Leading:  func() { fileIcon(filepath.Base(file.Path), 22) },
						})
						row.OnClick(func() {
							pos := editor.Pos{Line: m.Line, Col: m.Col}
							a.mobileOpenFile(file.Path, goTo{pos: &pos, selLen: m.End - m.Col})
						})
					}
				}
			})
			if f.stats.Truncated || limited {
				ui.Text(mobileText("mobileResultsTruncated")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(0, 16))
			}
		})
	})
}

func clipMobileText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (a *App) mobileTabsView() {
	ui.Dynamic(func() {
		if a.focus != nil {
			a.focus.revisionSignal().Get()
		}
		a.mobileTabsBody()
	})
}

func (a *App) mobileTabsBody() {
	g := a.focus
	if g == nil || len(g.order) == 0 {
		a.mobileEmpty(mobileText("mobileNoTabs"))
		return
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 32, 0)).Children(func() {
			mobile.Section(mobileText("mobileOpenTabs"), func() {
				for _, p := range g.order {
					p := p
					file := a.tabFile(g, p)
					name := filepath.Base(file)
					if d := a.docs[tabPath(p)]; d != nil && d.name != "" {
						name = d.name
					}
					if name == "" || name == "." {
						name = mobileText("mobileTab")
					}
					subtitle := ""
					if file != "" {
						if rel, err := filepath.Rel(a.root, file); err == nil && !strings.HasPrefix(rel, "..") {
							subtitle = rel
						} else {
							subtitle = tildePath(file)
						}
					}
					row := mobile.ListRow(mobile.RowOptions{
						Title:    name,
						Subtitle: subtitle,
						Leading:  func() { ui.Dynamic(func() { treeIcon(name, false, false, 22) }) },
						Trailing: func() {
							if d := a.docs[tabPath(p)]; d != nil && d.buf != nil && d.buf.Modified() {
								ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(style.Palette.Accent))
							}
						},
					})
					row.OnClick(func() {
						a.userActivateIn(g, p)
						a.mobile.read.Set(true)
					})
				}
			})
		})
	})
}

func (a *App) mobileMoreView() {
	ui.Dynamic(func() {
		a.editorSettingsRevision.Get()
		a.mobile.appearance.Get()
		a.mobile.wrap.Get()
		a.workspace.Get()
		a.mobileMoreBody()
	})
}

func (a *App) mobileMoreBody() {
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 40, 0), style.Gap(20)).Children(func() {
			mobile.Section(mobileText("mobileWorkspaceActions"), func() {
				row := mobile.ListRow(mobile.RowOptions{Title: locales.MsgOpenFolder2(), Leading: func() { folderGlyph(true, 22) }})
				row.OnClick(a.openFolderDialog)
				row = mobile.ListRow(mobile.RowOptions{Title: locales.MsgOpenFile2(), Leading: func() { symbolIcon(icons.Page, 20, style.Palette.TextMuted) }})
				row.OnClick(a.openFileDialog)
				row = mobile.ListRow(mobile.RowOptions{Title: locales.MsgNewFile2(), Leading: func() { symbolIcon(icons.Add, 20, style.Palette.Accent) }})
				row.OnClick(func() {
					a.newFile()
					a.mobile.read.Set(true)
				})
				if a.root != "" {
					row = mobile.ListRow(mobile.RowOptions{Title: locales.MsgCloseFolder(), Leading: func() { symbolIcon(icons.Close, 18, style.Palette.Danger) }})
					row.OnClick(a.closeFolder)
				}
			})
			mobile.Section(mobileText("mobileAppearance"), func() {
				for _, o := range []struct{ label, value string }{{locales.System(), ""}, {locales.Light(), "light"}, {locales.Dark(), "dark"}} {
					o := o
					row := mobile.ListRow(mobile.RowOptions{Title: o.label, Trailing: func() {
						if a.mobile.appearance.Get() == o.value {
							ui.Text("✓").Style(style.FontSize(18), style.TextColor(style.Palette.Accent))
						}
					}})
					row.OnClick(func() {
						a.mobile.appearance.Set(o.value)
						a.chooseAppearance(o.value)
					})
				}
			})
			mobile.Section(mobileText("mobileEditor"), func() {
				ui.Row().Style(style.MinHeight(44), style.Padding(10, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
						ui.Text(mobileText("mobileFontSize"))
						ui.Text(strconv.Itoa(int(a.cfg.EditorFontSize()))+" pt").Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
					})
					ui.Button("-").Style(style.Width(36), style.Height(32)).OnClick(func() { a.changeEditorFontSize(-1) })
					ui.Button("+").Style(style.Width(36), style.Height(32)).OnClick(func() { a.changeEditorFontSize(1) })
				})
				row := mobile.ListRow(mobile.RowOptions{Title: locales.MsgWrapLines(), Subtitle: mobileText("mobileWrapDetail"), Trailing: func() {
					ui.Text(func() string {
						if a.mobile.wrap.Get() {
							return mobileText("mobileOn")
						}
						return mobileText("mobileOff")
					}).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
				}})
				row.OnClick(func() {
					on := !a.mobile.wrap.Peek()
					a.mobile.wrap.Set(on)
					a.cfg.SoftWrap = on
					a.applyEditorPrefsAll()
					a.settingsChanged()
				})
			})
			mobile.Section(mobileText("mobileAbout"), func() {
				mobile.ListRow(mobile.RowOptions{Title: appName(), Subtitle: locales.MsgVersion() + a.version, Leading: func() { ui.Image(appIcon()).Style(style.Width(28), style.Height(28)) }})
				ui.Text(mobileText("mobileAboutDetail")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(10, 16))
			})
		})
	})
}

func (a *App) mobileEmpty(message string) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(32)).Children(func() {
		ui.Text(message).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center))
	})
}

func (a *App) mobileLoading(message string) {
	ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
		ui.Spinner()
		ui.Text(message).Style(style.TextColor(style.Palette.TextMuted))
	})
}

func (a *App) mobileError(message string, retry func()) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(32)).Children(func() {
		ui.Text(message).Style(style.FontSize(14), style.TextColor(style.Palette.Danger), style.TextAlign(style.Center))
		ui.Button(locales.Retry()).OnClick(retry)
	})
}

// The bar's icons are drawn rather than SVG: at 24 points a path is
// sharper than a scaled symbol, and it follows the bar's tint.

func mobileStroke(path func(*ui.Path, ui.Rect)) func(*ui.Painter, ui.Rect, style.Color) {
	return func(p *ui.Painter, r ui.Rect, col style.Color) {
		var l ui.Path
		path(&l, r)
		p.StrokePath(&l, 1.8, col)
	}
}

var (
	mobileIconFolder = mobileStroke(func(p *ui.Path, r ui.Rect) {
		p.MoveTo(r.X+2, r.Y+7).LineTo(r.X+9, r.Y+7).LineTo(r.X+11, r.Y+9).LineTo(r.X+22, r.Y+9).LineTo(r.X+22, r.Y+19).LineTo(r.X+2, r.Y+19).Close()
	})
	mobileIconSearch = mobileStroke(func(p *ui.Path, r ui.Rect) {
		p.Circle(r.X+10, r.Y+10, 6.5)
		p.MoveTo(r.X+15, r.Y+15).LineTo(r.X+21, r.Y+21)
	})
	mobileIconTabs = mobileStroke(func(p *ui.Path, r ui.Rect) {
		p.MoveTo(r.X+3, r.Y+6).LineTo(r.X+16, r.Y+6).LineTo(r.X+16, r.Y+19).LineTo(r.X+3, r.Y+19).Close()
		p.MoveTo(r.X+8, r.Y+3).LineTo(r.X+21, r.Y+3).LineTo(r.X+21, r.Y+16)
	})
	mobileIconMore = func(p *ui.Painter, r ui.Rect, col style.Color) {
		for _, x := range []float32{r.X + 4, r.X + 12, r.X + 20} {
			p.Fill(ui.Rect{X: x - 1.5, Y: r.Y + 10.5, W: 3, H: 3}, col, 1.5)
		}
	}
)
