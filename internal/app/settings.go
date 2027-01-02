package app

import (
	"iter"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

type settingsPane struct {
	id       string
	title    func() string
	icon     *ui.SVG
	tile     style.Color
	keywords string
}

func (p settingsPane) badge(size float32) {
	if p.icon == nil {
		ui.Image(appIcon()).Style(style.Width(size), style.Height(size), style.NoShrink(true))
		return
	}
	iconTile(p.icon, p.tile, size)
}

// settingsSection is a group of panes under one title in the sidebar.
type settingsSection struct {
	title func() string
	panes []settingsPane
}

func settingsSections() []settingsSection {
	return []settingsSection{
		{locales.SettingsApplication, []settingsPane{
			{"general", locales.General, icons.Sidebar, style.RGB(0x19, 0x9e, 0xee), strings.Join([]string{
				locales.Language(), locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgHiddenNames(), locales.MsgFileNesting(),
				"reopen launch recent folders shell command install uninstall path cli nesting nested files related full off expand collapsed open 嵌套 展开 文件",
			}, " ")},
			{"appearance", locales.Appearance, icons.SplitH, style.RGB(0x68, 0x56, 0xc8), strings.Join(appearanceSearchTerms(runtime.GOOS), " ")},
			{"notifications", locales.Notifications, icons.Bell, style.RGB(0xff, 0x95, 0x00), "notify waiting done failed sound dock badge bounce"},
			{"shortcuts", locales.Shortcuts, icons.Command, style.RGB(0x63, 0x63, 0x66), "keys keyboard"},
		}},
		{locales.SettingsWorkspace, []settingsPane{
			{"editor", locales.Editor, icons.Lines, style.RGB(0x0a, 0x84, 0xff), "font size line numbers relative soft wrap minimap page guide column 页面参考线"},
			{"intelligence", locales.CodeIntelligence, icons.Braces, style.RGB(0xaf, 0x52, 0xde), "gopls tsrs typescript javascript language server go to definition hover trusted folders trust"},
			{"source-control", sourceControlSettingsTitle, icons.Git, style.RGB(0xe9, 0x65, 0x3c), strings.Join([]string{
				locales.MsgGitStatusInTheNavigator(), locales.AutoDiscoverGitRepositories(), locales.AutoFetchGitRepositories(),
				locales.MsgShowUnchangedDiffLines(), locales.MsgDiffLayout(), "git status repositories auto fetch diff unchanged lines",
			}, " ")},
			{"search", locales.Search, icons.Search, style.RGB(0xdd, 0x32, 0xb5), "ripgrep rg find open quickly files"},
			{"terminal", locales.Terminal, icons.Terminal, style.RGB(0x2c, 0x2c, 0x2e), "shell font size copy on select panel external ghostty rex seedmux"},
		}},
		{locales.SettingsIntegrations, []settingsPane{
			{"wakatime", func() string { return "WakaTime" }, icons.Clock, style.RGB(0x46, 0x57, 0x68), "api key time tracking heartbeat 密钥 时间统计"},
		}},
		{locales.SettingsMaintenance, []settingsPane{
			{"beta", locales.BetaFeatures, icons.Flask, style.RGB(0xff, 0x2d, 0x92), "beta experimental unfinished multi-root workspace folders terminal panel 测试 实验 多根 工作区 文件夹 终端 面板"},
			{"modules", locales.SettingsModules, icons.Grid, style.RGB(0x34, 0xc7, 0x59), "modules subsystems git terminal remote lsp 模块 子系统"},
			{"advanced", locales.Advanced, icons.Gear, style.RGB(0x8e, 0x8e, 0x93), "config reset data folder"},
			{"about", locales.About, nil, style.Transparent, "see version about wibus"},
		}},
	}
}

// visibleSettings drives both the sidebar and keyboard navigation. Matching a
// section title exposes the panes in that section, but not hidden beta features.
// A dev build whose Dev mode is on adds its Dev section at the end.
func (a *App) visibleSettings(query string) iter.Seq2[string, settingsPane] {
	q := strings.ToLower(strings.TrimSpace(query))
	// A test may build an App without its settings, as settingsStep's do.
	hidden := a.cfg != nil && a.cfg.HideDevPane
	return func(yield func(string, settingsPane) bool) {
		for _, section := range append(slices.Clone(settingsSections()), devSettingsSections(hidden)...) {
			title := section.title()
			for _, p := range section.panes {
				if p.id == "beta" && len(config.ActiveBetaFeatures()) == 0 {
					continue
				}
				if q != "" && !strings.Contains(strings.ToLower(title+" "+p.title()+" "+p.keywords), q) {
					continue
				}
				if !yield(title, p) {
					return
				}
			}
		}
	}
}

// settingsState is the settings window's own state.
type settingsState struct {
	wakaRevision               uint64
	wakaDraft                  string
	wakaCLIMissing             bool
	wakaLoaded, wakaSaveFailed bool

	shellCommandMessage string
	termFeaturesDraft   string
	editorFeaturesDraft string
	envDraft            string
	pane                string
	activePane          *ui.Signal[string]
	sidebarHidden       *ui.Signal[bool]
	fontRevision        *ui.Signal[uint64]
	softWrapList        *ui.ListElement[string, string]
	terminalPath        *ui.Signal[string]
	query               string
	back, forward       []string
	fontOpen            bool
	fontQuery           string
	fontFilter          int
	fontFamilies        []ui.FontFamily
	fontValuesSet       bool
	termWheelRows       float64
	termTrackpadScale   float64
	termWeight          float64
	termHeight          float64
	termFontSize        float64
	lineNumbers         int
	serverInstall       string
	toolRevision        *ui.Signal[int]
	jobWasRunning       bool
	languageChoice      int
	languageChoiceSet   bool
	terminalIcons       map[string]*ui.Bitmap
	betaDrafts          map[string]*string
	motionDir           settingsNavigationDirection
	toolFinds           map[string]toolFind
	loginKnown          bool
	loginOpen           bool
}

// toolFind is what looking for one tool told Settings once: its path or
// why it was not found, and whether See's own copy is there. Pane builds
// repeat while their transitions play, and a lookup is a filesystem walk
// of several milliseconds, so one pane visit looks once rather than once
// per frame.
type toolFind struct {
	path    string
	err     error
	managed bool
}

// toolFindFor answers a tool lookup, cached for the pane visit. Navigating
// and a finished install or removal clear the cache, so the answer the
// pane then shows is fresh.
func (s *settingsState) toolFindFor(id string, find func() (string, error), managed func() bool) toolFind {
	if s.toolFinds == nil {
		s.toolFinds = map[string]toolFind{}
	}
	if f, ok := s.toolFinds[id]; ok {
		return f
	}
	path, err := find()
	f := toolFind{path: path, err: err, managed: managed()}
	s.toolFinds[id] = f
	return f
}

// openAtLogin answers whether See starts at login, cached for the pane
// visit as the tool lookups are: the answer is a round trip to the login
// items service, which scrolling would pay for every frame. Setting it
// through the switch keeps the answer in step, and navigating refreshes
// it as the tool lookups refresh.
func (s *settingsState) openAtLogin() bool {
	if !s.loginKnown {
		s.loginOpen = mygo.App.OpenAtLogin()
		s.loginKnown = true
	}
	return s.loginOpen
}

func (s *settingsState) sectionPane() string {
	pane, _, _ := strings.Cut(s.pane, "/")
	return pane
}

func (s *settingsState) goBack() {
	if len(s.back) == 0 {
		return
	}
	s.forward = append(s.forward, s.pane)
	target := s.back[len(s.back)-1]
	s.motionDir = -settingsEnterForward
	s.pane, s.back = target, s.back[:len(s.back)-1]
	s.fontOpen = false
	s.publishPane()
}

func (s *settingsState) publishPane() {
	if s.activePane != nil {
		s.activePane.Set(s.pane)
	}
}

func (a *App) settingsGo(pane string) {
	s := &a.settings
	if pane == s.pane {
		return
	}
	s.fontOpen = false
	s.toolFinds = nil
	s.loginKnown = false
	s.motionDir = a.settingsDirectionFor(s.pane, pane, false)
	s.back = append(s.back, s.pane)
	s.forward = nil
	s.pane = pane
	s.publishPane()
}

func (a *App) changeEditorFontSize(delta float64) {
	a.setEditorFontSize(a.cfg.EditorFontSize() + delta)
}

func (a *App) setEditorFontSize(size float64) {
	size = min(max(size, 9), 28)
	if size == a.cfg.EditorFontSize() {
		return
	}
	a.cfg.FontSize = size
	a.settings.updateFontPreview()
	a.applyEditorPrefsAll()
	a.settingsChanged()
}

// changed tells the main window that a setting changed what it shows.
func (a *App) settingsChanged() {
	a.saveConfig()
	a.onDiffSettingsChanged()
	bumpGitView(a.editorSettingsRevision)
	if a.settings.sidebarHidden != nil {
		a.settings.sidebarHidden.Set(a.cfg.HideDevPane)
		a.settings.publishPane()
	}
	if path := a.settings.terminalPath; path != nil {
		path.Set(a.cfg.ExternalTerminalPath)
	}
	a.post.Post(func() {})
}

func settingsCardColor() style.Color { return colors().SettingsCard }

func settingsSwitch(on *ui.Signal[bool], label string) ui.Element {
	return ui.Switch(on, "").Label(label)
}

// sampleSettings bridges model state not yet exposed as signals. Only the
// mounted pane samples it, and equal values leave its bindings untouched.
func sampleSettings[T comparable](read func() T) *ui.Signal[T] {
	value := ui.NewSignal(read())
	c := ui.Current()
	var cancel func()
	var sample func()
	sample = func() {
		value.Set(read())
		cancel = c.After(150*time.Millisecond, sample)
	}
	cancel = c.After(150*time.Millisecond, sample)
	ui.OnCleanup(func() { cancel() })
	return value
}

func (a *App) gitAutoDiscoverSettingChanged() {
	a.settingsChanged()
	if a.gitDiscoveryChanged != nil {
		a.gitDiscoveryChanged()
	} else {
		a.refreshGitDiscovery()
	}
}

func (a *App) vibrancySettingChanged() {
	a.settingsChanged()
	if a.vibrancyChanged != nil {
		a.vibrancyChanged()
	}
}

// applyEditorPrefs gives an editor the settings of the Editor pane.
func (a *App) applyEditorPrefs(st *editor.State) {
	st.Bindings = a.editorBindings()
	st.Font = editor.Font{
		Family:   a.cfg.FontFamily,
		Size:     float32(a.cfg.EditorFontSize()),
		Weight:   a.cfg.EditorFontWeight,
		Features: strings.Join(a.cfg.EditorFontFeatures, ", "),
	}
	st.LineHeight = float32(a.cfg.EditorLineHeight)
	st.SoftWrap = a.cfg.SoftWrapForLanguage(documentLanguageName(st.Buffer))
	st.Whitespace = editor.WhitespaceSelection
	if a.cfg.ShowInvisibles {
		st.Whitespace = editor.WhitespaceAll
	}
	st.LineNumbers = editor.LineNumbers(min(max(a.cfg.LineNumbers, 0), 2))
	st.WrapGuides = st.WrapGuides[:0]
	if a.cfg.EditorShowPageGuide {
		st.WrapGuides = append(st.WrapGuides, a.cfg.PageGuideColumn())
	}
	if a.cfg.EditorNoLigatures {
		if st.Font.Features == "" {
			st.Font.Features = "-liga, -calt"
		} else {
			st.Font.Features = "-liga, -calt, " + st.Font.Features
		}
	}
	st.Refresh()
}

func (a *App) applyEditorPrefsAll() {
	a.syncModalConfig()
	for _, g := range a.groups() {
		for path, st := range g.eds {
			a.applyEditorPrefs(st)
			a.applyEditorIndent(a.docs[path], st)
			a.attachModalToEditor(g, a.docs[path], st)
		}
		for _, v := range g.diffs {
			for _, d := range v.diffStates() {
				a.applyDiffPrefs(d)
			}
		}
	}
	if peek := a.git.peek; peek != nil {
		if peek.diff != nil {
			a.applyDiffPrefs(peek.diff)
		}
		if peek.filtered != nil {
			a.applyDiffPrefs(peek.filtered)
		}
	}
}

func (a *App) applyEditorPrefsAcrossWindows() {
	if a.editorPrefsChanged != nil {
		a.editorPrefsChanged()
		return
	}
	a.applyEditorPrefsAll()
}

func (a *App) applyDiffPrefs(diff *editor.DiffState) {
	diff.Bindings = a.editorBindings()
	diff.Font = editor.Font{
		Family:   a.cfg.FontFamily,
		Size:     float32(a.cfg.EditorFontSize()),
		Weight:   a.cfg.EditorFontWeight,
		Features: strings.Join(a.cfg.EditorFontFeatures, ", "),
	}
	diff.LineHeight = float32(a.cfg.EditorLineHeight)
	if a.cfg.EditorNoLigatures {
		if diff.Font.Features == "" {
			diff.Font.Features = "-liga, -calt"
		} else {
			diff.Font.Features = "-liga, -calt, " + diff.Font.Features
		}
	}
	diff.Wrap = a.cfg.SoftWrapForLanguage(documentLanguageName(diff.New))
	diff.NoLineNumbers = !diff.LineSelection && a.cfg.LineNumbers == int(editor.LineNumbersOff)
	diff.ExpandUnchanged = a.cfg.DiffShowUnchanged
	diff.Connectors = !a.cfg.DiffNoConnectors
	diff.Layout = a.resolveDiffLayout(a.activeDiffPaneWidth())
	diff.Refresh()
}

// toggleDiffUnchanged shows every unchanged line, or folds them again,
// in every diff and the next ones.
func (a *App) toggleDiffUnchanged() {
	a.cfg.DiffShowUnchanged = !a.cfg.DiffShowUnchanged
	a.applyEditorPrefsAcrossWindows()
	a.settingsChanged()
}

// goToChange moves the active tab's caret to the next change, or the
// previous one with dir -1; it wraps around. A single-file diff tab steps
// through its hunks, a multi-file diff steps across hunks and files, and a
// file editor steps through the hunks of its uncommitted changes.
func (a *App) goToChange(dir int) {
	if isDiffTab(a.focus.active) {
		v := a.focus.diffs[a.focus.active]
		if v == nil {
			return
		}
		if v.state == nil {
			if a.stepMultiFileChange(v, dir) {
				a.recordActiveTab(a.focus)
			}
			return
		}
		n := len(v.state.Hunks())
		if n == 0 {
			return
		}
		// i is the hunk the caret is in, else the last one before it.
		i, inside := v.state.CurrentHunk()
		if v.partial != nil {
			v.state.SetSelectedLines(editor.DiffLineRange{}, false)
		}
		v.state.GoToHunk(nextHunk(i, inside, n, dir))
		bumpGitView(v.partRevision)
		a.recordActiveTab(a.focus)
		return
	}
	d := a.docs[a.focus.active]
	st := a.focus.eds[a.focus.active]
	if d == nil || d.gitChanges == nil || st == nil {
		return
	}
	hunks := d.gitChanges.Hunks()
	if len(hunks) == 0 {
		return
	}
	// i is the hunk the caret is in, else the last one before it: the
	// same counting CurrentHunk does for the diff's new side, hunkAtNew.
	line := st.CursorPos().Line
	i, inside := -1, false
	for j, h := range hunks {
		if h.NewStart <= line && line < h.NewEnd || h.NewStart == h.NewEnd && h.NewStart == line {
			i, inside = j, true
			break
		}
		if h.NewStart > line {
			break
		}
		i = j
	}
	st.GoTo(editor.Pos{Line: min(hunks[nextHunk(i, inside, len(hunks), dir)].NewStart, d.buf.LineCount()-1)})
	st.Refresh()
	a.recordSourceOpen(d)
}

// nextHunk is the hunk to go to from hunk i: i + 1 for a next change, i
// - 1 for a previous one from inside it, else i, wrapping around the n
// hunks.
func nextHunk(i int, inside bool, n, dir int) int {
	switch {
	case dir > 0:
		i++
	case inside:
		i--
	}
	return (i%n + n) % n
}

// settingsView is the settings window's view.
func (a *App) settingsView() {
	c := ui.Current()
	a.applyAppearance(c)
	s := &a.settings
	if s.pane == "" {
		s.pane = "general"
	}
	s.activePane = ui.NewSignal(s.pane)
	active := s.activePane
	s.sidebarHidden = ui.NewSignal(a.cfg.HideDevPane)
	s.fontRevision = ui.NewSignal(uint64(0))
	s.toolRevision = ui.NewSignal(0)
	ui.OnCleanup(func() {
		if s.activePane == active {
			s.activePane, s.sidebarHidden, s.fontRevision = nil, nil, nil
			s.toolRevision = nil
		}
	})
	c.Root().Style(style.Background(func() style.Color {
		if c.Vibrancy().Get() {
			return style.Transparent
		}
		return colors().Settings
	}))
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		a.host.CloseSettings()
	})
	bar := c.TitleBar()
	a.feedbackView()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		side := ui.Column().Style(style.Width(204), style.NoShrink(true), style.Dynamic(func() style.Attr {
			return style.Padding(max(bar.Get().Height, 40), 8, 10, 8)
		})).DragWindow()
		side.Children(func() { a.settingsSidebar() })
		content := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 0, 1))
		content.Children(func() { a.settingsContent(bar) })
	})
}

func (a *App) settingsSidebar() {
	c := ui.Current()
	s := &a.settings
	query := ui.NewSignal(s.query)
	ui.ScrollView().Key("settings-sections").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(1)).Children(func() {
			ui.Dynamic(func() {
				_ = c.Locale()
				if s.sidebarHidden != nil {
					s.sidebarHidden.Get()
				}
				q := strings.TrimSpace(query.Get())
				last := ""
				for section, p := range a.visibleSettings(q) {
					if section != last {
						ui.Text(section).Style(style.FontSize(11), style.TextColor(mutedColor), style.Padding(9, 7, 3, 7))
						last = section
					}
					chosen := func() bool {
						if s.activePane == nil {
							return s.sectionPane() == p.id
						}
						pane, _, _ := strings.Cut(s.activePane.Get(), "/")
						return pane == p.id
					}
					title := p.title()
					row := sidebarRow(chosen, title, func() { a.settingsGo(p.id) }).Key(p.id)
					ui.Effect(func() {
						if chosen() {
							row.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					row.Children(func() {
						p.badge(20)
						ui.Text(title).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.TextColor(textColor))
					})
				}
				if last == "" {
					ui.Column().Style(style.Width(style.Fill), style.Padding(24, 8), style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Text(locales.MsgNoResults()).Style(style.FontWeight(style.Bold), style.TextColor(mutedColor))
						ui.Text(locales.MsgFor()+q+"”").Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"))
					})
				}
			})
		})
	})
	ui.SearchField(query).Placeholder(locales.Search()).Label(locales.MsgSearchSettings()).Style(style.Width(style.Fill), style.Height(28), style.Radius(14), style.Margin(8, 0, 0, 0)).OnChange(func() {
		s.query = query.Get()
	})
	// Up and Down go from pane to pane, as in System Settings, unless
	// something else takes them, as a field being typed in.
	ui.Shortcut(0, ui.KeyUp, func() { a.settingsStep(query.Get(), true) })
	ui.Shortcut(0, ui.KeyDown, func() { a.settingsStep(query.Get(), false) })
}

// settingsStep goes to the pane above or below the one shown, among those
// the search leaves.
func (a *App) settingsStep(q string, up bool) {
	ids := []string{}
	for _, p := range a.visibleSettings(q) {
		ids = append(ids, p.id)
	}
	i := slices.Index(ids, a.settings.sectionPane())
	switch {
	case len(ids) == 0:
		return
	case i < 0:
		i = 0
	case up:
		i = max(i-1, 0)
	default:
		i = min(i+1, len(ids)-1)
	}
	a.settingsGo(ids[i])
}

func sidebarRow(chosen func() bool, label string, fn func()) ui.Element {
	palette := colors()
	row := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Justify(style.Start), style.Width(style.Fill), style.Padding(5, 7), style.Gap(8), style.Radius(7), style.Align(style.Center), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Label(label).Role(ui.RoleRow).AccessSelected(chosen)
	row.Style(style.Dynamic(func() style.Attr {
		if chosen() {
			return style.Background(palette.SelectedRow)
		}
		return style.Of(style.Hover(style.Background(palette.Pill)), style.Pressed(style.Background(palette.Pill.Mix(palette.Text, 0.08))))
	}))
	row.OnClick(fn)
	return row
}

// iconTile draws an icon white on a rounded tile of color, as System
// Settings' panes have them: lit from above, with a fine rim and shadow.
func iconTile(icon *ui.SVG, color style.Color, size float32) {
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.26), style.Align(style.Center), style.Justify(style.Center), ui.GradientFill(ui.LinearGradient{From: color.Mix(style.RGB(0xff, 0xff, 0xff), 0.22), To: color.Mix(style.RGB(0, 0, 0), 0.06), Angle: 180}), style.Shadow(style.BoxShadow{X: 0, Y: 0.5, Blur: 0, Spread: 0, Color: style.RGBA(0xff, 0xff, 0xff, 0.28), Inset: true}, style.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Spread: 0, Color: style.RGBA(0, 0, 0, 0.22)})).
		Children(func() { symbolIcon(icon, size*0.62, style.RGB(0xff, 0xff, 0xff)) })
}

func (a *App) versionLabel() string {
	if a.version == "" {
		return locales.Settings()
	}
	return locales.MsgVersion() + a.version
}

func (a *App) settingsContent(bar ui.Reader[ui.TitleBar]) {
	s := &a.settings
	c := ui.Current()
	ui.DynamicOn(func() [2]string { return [2]string{c.Locale(), s.activePane.Get()} }, func(_ [2]string) {
		title := appName()
		var pane settingsPane
		for _, p := range a.visibleSettings("") {
			if p.id == s.sectionPane() {
				title, pane = p.title(), p
				break
			}
		}
		ui.Row().Style(style.Width(style.Fill), style.Height(func() float32 { return max(bar.Get().Height, settingsBarHeight) }), style.Padding(0, 16), style.Gap(8), style.Align(style.Center)).DragWindow().Children(func() {
			pane.badge(23)
			if s.pane == "search/scope" {
				ui.ButtonBase().Label(title).OnClick(func() {
					if len(s.back) > 0 && s.back[len(s.back)-1] == "search" {
						s.goBack()
					} else {
						a.settingsGo("search")
					}
				}).Children(func() {
					ui.Text(title).Style(style.TextColor(mutedColor))
				})
				symbolIcon(icons.Forward, 12, colors().Muted)
				title = locales.MsgWhatIsSearched()
			}
			ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.Ellipsis("…"))
			back := iconButtonWithState(icons.Back, locales.MsgBack(), locales.MsgBack(), false, len(s.back) == 0, 13)
			back.OnClick(s.goBack)
			fwd := iconButtonWithState(icons.Forward, locales.MsgForward(), locales.MsgForward(), false, len(s.forward) == 0, 13)
			fwd.OnClick(func() {
				s.back = append(s.back, s.pane)
				target := s.forward[len(s.forward)-1]
				s.motionDir = a.settingsDirectionFor(s.pane, target, false)
				s.pane, s.forward = target, s.forward[:len(s.forward)-1]
				s.fontOpen = false
				s.publishPane()
			})
		})
		paneTransition := []style.Attr{
			style.Grow(1),
			style.Width(style.Fill),
			style.Enter(style.Opacity(0.5), style.X(24*float32(s.motionDir))),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
		}
		if s.pane == "about" || s.pane == "" {
			ui.Box().Key(s.pane).Style(append(paneTransition, style.MinHeight(0))...).Children(func() {
				a.aboutPane()
			})
			return
		}
		ui.ScrollView().Key(s.pane).Style(paneTransition...).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16, 20, 16), style.Gap(10)).Children(func() {
				switch s.pane {
				case "wakatime":
					a.wakaTimePane()
				case "general":
					a.generalPane()
				case "appearance":
					a.appearancePane()
				case "editor":
					a.editorPane()
				case "source-control":
					a.sourceControlPane()
				case "terminal":
					a.terminalPane()
				case "notifications":
					a.notificationsPane()
				case "intelligence":
					a.intelligencePane()
				case "beta":
					a.betaPane()
				case "modules":
					a.modulesPane()
				case "search":
					a.searchPane()
				case "search/scope":
					a.searchScopePane()
				case "shortcuts":
					a.shortcutsPane()
				case "advanced":
					a.advancedPane()
				case "dev":
					a.devPane()
				default:
					a.aboutPaneBody()
				}
			})
		})
	})
}

// ----- Groups and rows -----

// card is a rounded group of settings; its rows are divided by lines.
func card(rows ...func()) {
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
		for i, row := range rows {
			if i > 0 {
				settingsDivider()
			}
			settingsRow(i, row)
		}
	})
}

func settingsDivider() {
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
}

func settingsRow(key int, row func()) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.MinHeight(38), style.Padding(6, 0), style.Gap(12), style.Align(style.Center)).Children(row)
}

// heading heads a group, as System Settings' section titles.
func heading(s string) {
	ui.Text(s).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(6, 4, 0, 4))
}

// labeled is a row's label and its description, which take the room
// before its control.
func labeled(label, detail string) {
	ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
		ui.Text(label)
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(mutedColor))
		}
	})
}

// statusCard is a card with a tile, a name, a status, and an action, as
// the server's at the top of the picture this follows.
func statusCard(icon *ui.SVG, tile style.Color, name, status string, action func()) {
	ui.Row().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(12, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		iconTile(icon, tile, 38)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(name).Style(style.FontWeight(style.Bold))
			ui.Text(status).Style(style.FontSize(12), style.TextColor(mutedColor))
		})
		if action != nil {
			action()
		}
	})
}
