package app

import (
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/proc"
	"see/internal/search"
	"see/internal/wakatime"
	"see/internal/workspace"

	"see/internal/langserver"
	"see/internal/languages"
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
			{"extensions", locales.SettingsExtensions, icons.Braces, style.RGB(0x5e, 0x5c, 0xe6), "extensions manifests capabilities grants 扩展 清单 权限"},
		}},
		{locales.SettingsMaintenance, []settingsPane{
			{"beta", locales.BetaFeatures, icons.Flask, style.RGB(0xff, 0x2d, 0x92), "beta experimental unfinished vibrancy material glass sidebar multi-root workspace folders terminal panel 测试 实验 边栏 毛玻璃 材质 多根 工作区 文件夹 终端 面板"},
			{"modules", locales.SettingsModules, icons.Grid, style.RGB(0x34, 0xc7, 0x59), "modules subsystems git terminal remote lsp extensions 模块 子系统"},
			{"advanced", locales.Advanced, icons.Gear, style.RGB(0x8e, 0x8e, 0x93), "config reset data folder"},
			{"about", locales.About, nil, style.Transparent, "see version about"},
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
	diff.Layout = editor.DiffSplit
	if a.cfg.DiffUnified {
		diff.Layout = editor.DiffUnified
	}
	if a.cfg.DiffLayout == "unified" {
		diff.Layout = editor.DiffUnified
	}
	if a.cfg.DiffLayout == "split" {
		diff.Layout = editor.DiffSplit
	}
	diff.Refresh()
}

// toggleDiffLayout shows every diff inline, or side by side again, and
// keeps the choice for the next ones.
func (a *App) toggleDiffLayout() {
	a.cfg.DiffUnified = !a.cfg.DiffUnified
	for _, g := range a.groups() {
		for _, v := range g.diffs {
			for _, d := range v.diffStates() {
				a.applyDiffPrefs(d)
			}
		}
	}
	a.saveConfig()
}

// toggleDiffUnchanged shows every unchanged line, or folds them again,
// in every diff and the next ones.
func (a *App) toggleDiffUnchanged() {
	a.cfg.DiffShowUnchanged = !a.cfg.DiffShowUnchanged
	a.applyEditorPrefsAcrossWindows()
	a.settingsChanged()
}

// goToChange moves the active tab's caret to the next change, or the
// previous one with dir -1, as Xcode's and Peek's Next and Previous
// Change; it wraps around. A diff tab steps through its hunks, a file
// editor through the hunks of its uncommitted changes.
func (a *App) goToChange(dir int) {
	if isDiffTab(a.focus.active) {
		v := a.focus.diffs[a.focus.active]
		if v == nil || v.state == nil {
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
		ui.ScrollView().Key(s.pane).Style(style.Grow(1), style.Width(style.Fill),
			style.Enter(style.Opacity(0.5), style.X(24*float32(s.motionDir))),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16, 20, 16), style.Gap(10)).Children(func() {
				switch s.pane {
				case "wakatime":
					a.wakaTimePane()
				case "extensions":
					a.extensionsPane()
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
					a.aboutPane()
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

// ----- Panes -----

func (a *App) wakaTimePane() {
	s := &a.settings
	a.loadWakaDraft()
	draft := ui.NewSignal(s.wakaDraft)
	status, hint := a.wakaTimeStatus()
	statusText, hintText := ui.NewSignal(status), ui.NewSignal(hint)
	type outcome struct {
		revision   uint64
		validation int
		failure    wakatime.FailureKind
	}
	current := sampleSettings(func() (v outcome) {
		if a.wakaTime != nil {
			v.revision = a.wakaTime.revision
			v.validation = a.wakaTime.validationOutcome()
			if f := a.wakaTime.failure(); f != nil {
				v.failure = f.Kind
			}
		}
		return
	})
	refresh := func() {
		if a.loadWakaDraft() {
			draft.Set(s.wakaDraft)
		}
		status, hint := a.wakaTimeStatus()
		statusText.Set(status)
		hintText.Set(hint)
	}
	ui.Effect(func() {
		current.Get()
		refresh()
	})
	card(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(locales.WakaTimeKey())
			ui.Text(statusText).Style(style.FontSize(12), style.TextColor(mutedColor))
			ui.Text(hintText).Style(style.FontSize(12), style.TextColor(mutedColor))
		})
		ui.TextInput(draft).Password(true).Label(locales.WakaTimeKey()).Style(style.Width(160)).OnChange(func() {
			s.wakaDraft = draft.Get()
		})
		ui.Button(locales.MsgSave()).Key("save-wakatime").OnClick(func() {
			key := strings.TrimSpace(draft.Get())
			s.wakaSaveFailed = a.cfg.SetWakaTimeKey(key) != nil
			if !s.wakaSaveFailed {
				s.wakaDraft = key
				draft.Set(key)
				a.wakaTime.configure(key)
			}
			refresh()
		})
	})
}

func (a *App) loadWakaDraft() bool {
	s := &a.settings
	if !s.wakaLoaded || (a.wakaTime != nil && s.wakaRevision != a.wakaTime.revision) {
		if a.wakaTime != nil {
			s.wakaRevision = a.wakaTime.revision
		}
		s.wakaSaveFailed = false
		s.wakaDraft = a.cfg.WakaTimeKey()
		s.wakaLoaded = true
		s.wakaCLIMissing = !a.activityEnabled() && wakatime.CLIMissing()
		return true
	}
	return false
}

func (a *App) wakaTimeStatus() (string, string) {
	s := &a.settings
	status, hint := locales.WakaTimeDisabled(), locales.WakaTimeHint()
	if a.activityEnabled() {
		status, hint = locales.WakaTimeEnabled(), locales.WakaTimeEnabledHint()
	} else if s.wakaCLIMissing {
		status = locales.WakaTimeNotDownloaded()
	}
	switch {
	case s.wakaSaveFailed:
		hint = locales.WakaTimeSaveFailed()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationChecking:
		hint = locales.WakaTimeVerifying()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.InvalidKey):
		hint = locales.WakaTimeInvalidKey()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.NetworkFailure):
		hint = locales.WakaTimeNetworkFailed()
	case a.wakaTime != nil && a.wakaTime.validationOutcome() == validationDone+int(wakatime.ServerFailure):
		hint = locales.WakaTimeServerFailed()
	default:
		if f := a.wakaTime.failure(); f != nil {
			switch f.Kind {
			case wakatime.FailureAuth:
				hint = locales.WakaTimeInvalidKey()
			case wakatime.FailureInstall:
				hint = locales.WakaTimeInstallFailed()
			case wakatime.FailureNetwork:
				hint = locales.WakaTimeNetworkFailed()
			case wakatime.FailureServer:
				hint = locales.WakaTimeServerFailed()
			default:
				hint = locales.WakaTimeRetry()
			}
		}
	}
	return status, hint
}

func (a *App) generalPane() {
	s := &a.settings
	card(
		func() {
			if !s.languageChoiceSet {
				switch a.cfg.Language {
				case "en":
					s.languageChoice = 1
				case "zh-Hans":
					s.languageChoice = 2
				default:
					s.languageChoice = 0
				}
				s.languageChoiceSet = true
			}
			labeled(locales.Language(), locales.LanguageDescription())
			selection := ui.NewSignal(s.languageChoice)
			ui.Segmented(selection, locales.System(), "English", "简体中文").Label(locales.Language()).OnChange(func() {
				s.languageChoice = selection.Get()
				a.cfg.Language = []string{"", "en", "zh-Hans"}[s.languageChoice]
				mygo.App.SetLocale(a.cfg.Language)
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgOtherwiseTheWelcomeWindowShowsWithTheFolders())
			on := ui.NewSignal(a.cfg.ReopenLast)
			settingsSwitch(on, locales.MsgReopenTheLastFolderAtLaunch()).OnChange(func() {
				a.cfg.ReopenLast = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgSeeAsksBeforeClosingATabOrWindow())
			on := ui.NewSignal(a.cfg.ConfirmClose)
			settingsSwitch(on, locales.MsgAskBeforeClosing()).OnChange(func() {
				a.cfg.ConfirmClose = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgHiddenNames(), locales.MsgHideMatchingFilesAndFoldersInTheProject())
			input := ui.NewSignal(a.cfg.HiddenNames)
			ui.TextInput(input).Placeholder(".DS_Store").Label(locales.MsgHiddenNames()).Style(style.Width(200)).OnChange(func() {
				a.cfg.HiddenNames = input.Get()
				a.filter.forQuery = ""
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFileNesting(), locales.MsgFileNestingHint())
			nesting := 0
			switch a.cfg.FileNesting {
			case "full":
				nesting = 1
			case "off":
				nesting = 2
			}
			selection := ui.NewSignal(nesting)
			ui.Segmented(selection, locales.MsgNestRelated(), locales.MsgNestFull(), locales.MsgOff()).Label(locales.MsgFileNesting()).OnChange(func() {
				nesting = selection.Get()
				a.cfg.FileNesting = []string{"related", "full", "off"}[nesting]
				a.nestingSettingChanged()
			})
		},
		func() {
			settingHint(locales.MsgExpandNestedFiles(), locales.MsgExpandNestedFilesHint())
			expanded := a.cfg.FileNestingExpanded()
			on := ui.NewSignal(expanded)
			settingsSwitch(on, locales.MsgExpandNestedFiles()).OnChange(func() {
				expanded = on.Get()
				a.cfg.SetFileNestingExpand(expanded)
				a.nestingSettingChanged()
			})
		},
	)
	heading(locales.MsgShellCommand())
	a.shellCommandCard()
	heading(locales.MsgRecentFolders())
	recent := ui.NewSignal(len(a.cfg.Recent))
	card(func() {
		ui.Dynamic(func() { labeled(locales.MsgDRecentFolderS(recent.Get()), locales.MsgShownOnTheWelcomeWindow()) })
		ui.Button(locales.MsgClearRecents()).Disabled(func() bool { return recent.Get() == 0 }).OnClick(func() {
			a.cfg.ClearRecent()
			recent.Set(len(a.cfg.Recent))
			a.settingsChanged()
		})
	})
	heading(locales.MsgStartup())
	card(
		func() {
			labeled(locales.MsgOpenAtLogin(), locales.MsgStartSeeWhenYouLogIn())
			open := s.openAtLogin()
			on := ui.NewSignal(open)
			settingsSwitch(on, locales.MsgOpenAtLogin()).OnChange(func() {
				open = on.Get()
				if err := mygo.App.SetOpenAtLogin(open); err != nil {
					// Put the switch back where the system still is, and say
					// why the change did not take.
					s.loginKnown = false
					on.Set(s.openAtLogin())
					a.fail(locales.MsgCouldNotChangeStartAtLogin() + err.Error())
				} else {
					s.loginKnown, s.loginOpen = true, open
					a.settingsChanged()
				}
			})
		},
	)
	heading(locales.MsgUpdates())
	card(
		func() {
			labeled(locales.MsgAutomaticChecks(), locales.MsgCheckForNewVersionsInTheBackground())
			auto := updater.AutomaticChecks()
			on := ui.NewSignal(auto)
			settingsSwitch(on, locales.MsgAutomaticChecks()).OnChange(func() {
				auto = on.Get()
				updater.SetAutomaticChecks(auto)
				a.settingsChanged()
			})
		},
	)
}

func sourceControlSettingsTitle() string {
	return locales.Catalog.Format(i18n.Locale(), "settingsSourceControl", nil)
}

func (a *App) sourceControlPane() {
	card(
		func() {
			settingHint(locales.MsgGitStatusInTheNavigator(), locales.MsgShowEachFileSStatusAndLineCounts())
			on := ui.NewSignal(a.cfg.GitStatus)
			settingsSwitch(on, locales.MsgGitStatus()).OnChange(func() {
				a.cfg.GitStatus = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.AutoDiscoverGitRepositories(), locales.AutoDiscoverGitRepositoriesDescription())
			on := ui.NewSignal(a.cfg.GitAutoDiscover)
			settingsSwitch(on, locales.AutoDiscoverGitRepositories()).OnChange(func() {
				a.cfg.GitAutoDiscover = on.Get()
				a.gitAutoDiscoverSettingChanged()
			})
		},
		func() {
			settingHint(locales.AutoFetchGitRepositories(), locales.AutoFetchGitRepositoriesDescription())
			on := ui.NewSignal(a.cfg.GitAutoFetchEnabled())
			settingsSwitch(on, locales.AutoFetchGitRepositories()).OnChange(func() {
				a.cfg.SetGitAutoFetch(on.Get())
				if on.Get() {
					a.startGitAutoFetch()
				} else {
					a.stopGitAutoFetch()
				}
				a.settingsChanged()
			})
		},
	)
	card(
		func() {
			labeled(locales.MsgDiffLayout(), locales.MsgShowDiffsInlineOrSideBySide())
			layout := 0
			if a.cfg.DiffLayout == "unified" || (a.cfg.DiffLayout == "" && a.cfg.DiffUnified) {
				layout = 1
			} else if a.cfg.DiffLayout == "split" {
				layout = 2
			}
			selection := ui.NewSignal(layout)
			ui.Segmented(selection, locales.MsgAuto(), locales.MsgUnified(), locales.MsgSplit()).Label(locales.MsgDiffLayout()).OnChange(func() {
				layout = selection.Get()
				a.cfg.DiffLayout = []string{"auto", "unified", "split"}[layout]
				a.cfg.DiffUnified = a.cfg.DiffLayout == "unified"
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgShowUnchangedDiffLines(), locales.MsgShowUnchangedDiffLinesDescription())
			on := ui.NewSignal(a.cfg.DiffShowUnchanged)
			settingsSwitch(on, locales.MsgShowUnchangedDiffLines()).OnChange(func() {
				a.cfg.DiffShowUnchanged = on.Get()
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
	)
}

// shellCommandCard is the install and uninstall of the see command, its
// outcome inline in the card besides the feedback the window carries.
// Its own method, not a line of generalPane, so tests can build it
// without the panes that need the running application.
func (a *App) shellCommandCard() {
	s := &a.settings
	message := ui.NewSignal(s.shellCommandMessage)
	card(func() {
		ui.Dynamic(func() {
			detail := message.Get()
			if detail == "" {
				detail = "Install see in ~/.local/bin to open files and folders from a terminal. Add ~/.local/bin to your PATH if needed."
			}
			labeled(locales.MsgSeeCommand(), detail)
		})
		ui.Button(locales.Install()).Key("install-see").Label(locales.MsgInstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.installSee()
			message.Set(s.shellCommandMessage)
		})
		ui.Button(locales.MsgUninstall()).Key("uninstall-see").Label(locales.MsgUninstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.uninstallSee()
			message.Set(s.shellCommandMessage)
		})
	})
}

func (a *App) initFontValues() {
	s := &a.settings
	if s.fontValuesSet {
		return
	}
	s.fontValuesSet = true
	s.termFontSize = a.cfg.TerminalFontSize()
	s.termWeight = float64(a.cfg.TermFontWeight)
	if s.termWeight < 100 || s.termWeight > 900 {
		s.termWeight = 400
	}
	s.termHeight = a.cfg.TermLineHeight
}

func softWrapLanguageNames() []string {
	names := []string{"Plain Text"}
	for _, language := range editor.Languages() {
		names = append(names, language.Name)
	}
	names = append(names, cmakeLanguage.Name)
	slices.Sort(names)
	return slices.Compact(names)
}

func documentLanguageName(buf *editor.Buffer) string {
	if buf == nil || buf.Language() == nil {
		return "Plain Text"
	}
	return buf.Language().Name
}

// languageWrapRow is a language's row of the soft wrap list: its name,
// then whether it wraps as the global setting says, always, or never.
func (a *App) languageWrapRow(language string) {
	mode := 0
	if wrap, ok := a.cfg.SoftWrapByLanguage[language]; ok {
		if wrap {
			mode = 1
		} else {
			mode = 2
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(3, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(language).Style(style.Grow(1), style.Shrink(1), style.SingleLine(true), style.Ellipsis("\u2026"), style.MinWidth(0))
		selection := ui.NewSignal(mode)
		ui.Segmented(selection,
			locales.Catalog.Format(i18n.Locale(), "msgWrapDefault", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapEnabled", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapDisabled", nil),
		).Label(locales.MsgWrapLines() + ": " + language).OnChange(func() {
			mode := selection.Get()
			if mode == 0 {
				delete(a.cfg.SoftWrapByLanguage, language)
			} else {
				if a.cfg.SoftWrapByLanguage == nil {
					a.cfg.SoftWrapByLanguage = make(map[string]bool)
				}
				a.cfg.SoftWrapByLanguage[language] = mode == 1
			}
			a.applyEditorPrefsAll()
			a.settingsChanged()
		})
	})
}

func (a *App) editorPane() {
	s := &a.settings
	a.initFontValues()
	s.lineNumbers = a.cfg.LineNumbers
	heading(locales.EditorDisplay())
	card(
		func() {
			labeled(locales.MsgLineNumbers(), locales.MsgRelativeNumbersCountFromTheCaretSLine())
			selection := ui.NewSignal(s.lineNumbers)
			ui.Segmented(selection, locales.MsgOn(), locales.MsgRelative(), locales.MsgOff()).Label(locales.MsgLineNumbers()).OnChange(func() {
				s.lineNumbers = selection.Get()
				a.cfg.LineNumbers = s.lineNumbers
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgWrapLines(), locales.MsgLongLinesWrapAtTheEditorSWidth())
			on := ui.NewSignal(a.cfg.SoftWrap)
			settingsSwitch(on, locales.MsgWrapLines()).OnChange(func() {
				a.cfg.SoftWrap = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ShowInvisibles(), locales.ShowInvisiblesDescription())
			on := ui.NewSignal(a.cfg.ShowInvisibles)
			settingsSwitch(on, locales.ShowInvisibles()).OnChange(func() {
				a.cfg.ShowInvisibles = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.PageGuide(), locales.PageGuideDescription())
			draft := ui.NewSignal(strconv.Itoa(a.cfg.PageGuideColumn()))
			on := ui.NewSignal(a.cfg.EditorShowPageGuide)
			field := ui.TextInput(draft).Label(locales.PageGuideColumn()).Style(style.Width(64)).
				Disabled(func() bool { return !on.Get() })
			apply := func(n int) {
				n = max(1, min(n, config.MaxPageGuideColumn))
				draft.Set(strconv.Itoa(n))
				if a.cfg.EditorPageGuide != n {
					a.cfg.EditorPageGuide = n
					a.applyEditorPrefsAcrossWindows()
					a.settingsChanged()
				}
			}
			field.OnChange(func() {
				if n, err := strconv.Atoi(strings.TrimSpace(draft.Get())); err == nil && n >= 1 && n <= config.MaxPageGuideColumn {
					if a.cfg.EditorPageGuide != n {
						a.cfg.EditorPageGuide = n
						a.applyEditorPrefsAcrossWindows()
						a.settingsChanged()
					}
				}
			}).OnShortcut(0, ui.KeyUp, func() { apply(a.cfg.PageGuideColumn() + 1) }).
				OnShortcut(0, ui.KeyDown, func() { apply(a.cfg.PageGuideColumn() - 1) }).
				OnFocus(func(focused bool) {
					if !focused {
						draft.Set(strconv.Itoa(a.cfg.PageGuideColumn()))
					}
				})
			settingsSwitch(on, locales.ShowPageGuide()).OnChange(func() {
				a.cfg.EditorShowPageGuide = on.Get()
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
	)
	heading(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
	ui.Text(locales.Catalog.Format(i18n.Locale(), "msgLanguageSoftWrapDescription", nil)).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 0, 4))
	languages := softWrapLanguageNames()
	list := ui.Column().Style(style.Width(style.Fill), style.MaxHeight(280), style.Radius(10), style.Background(settingsCardColor))
	list.Children(func() {
		s.softWrapList = ui.List(languages, func(language string) string { return language }, func(language string, _ ui.ListRow) {
			a.languageWrapRow(language)
		}).Style(style.Grow(1), style.Width(style.Fill)).Label(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
	})
	heading(locales.Appearance())
	card(
		func() {
			labeled(locales.TerminalAppearance(), locales.TerminalAppearanceHint())
			appChoice := 0
			switch a.cfg.TermAppearance {
			case "light":
				appChoice = 1
			case "dark":
				appChoice = 2
			}
			appSig := ui.NewSignal(appChoice)
			ui.Segmented(appSig, locales.TerminalFollowWindow(), locales.Light(), locales.Dark()).Label(locales.TerminalAppearance()).OnChange(func() {
				a.cfg.TermAppearance = []string{"", "light", "dark"}[appSig.Get()]
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.TerminalMinContrast(), locales.TerminalMinContrastHint())
			contrast := ui.NewSignal(a.cfg.EffectiveTermMinContrast())
			ui.Text(func() string { return fmt.Sprintf("%.1f:1", contrast.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(contrast, 1.0, 21.0, 0.5).Label(locales.TerminalMinContrast()).OnChange(func() {
				a.cfg.TermMinContrast = contrast.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgTypography())
	a.fontPreview(false)
	card(
		func() { a.fontPicker(false) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheEditorSFontSize())
			number := ui.NewSignal(a.cfg.EditorFontSize())
			if s.fontRevision != nil {
				ui.Watch(func() float64 {
					s.readFontRevision()
					return a.cfg.EditorFontSize()
				}, func(size, _ float64) { number.Set(size) })
			}
			ui.Text(func() string { return fmt.Sprintf("%g pt", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 9, 28, 1).Label(locales.MsgFontSize()).OnChange(func() {
				a.setEditorFontSize(number.Get())
			})
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularEditorText())
			weight := float64(a.cfg.EditorFontWeight)
			if weight == 0 {
				weight = 400
			}
			number := ui.NewSignal(weight)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 100, 900, 100).Label(locales.MsgEditorFontWeight()).OnChange(func() {
				weight = number.Get()
				a.cfg.EditorFontWeight = int(weight)
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenEditorRows())
			height := a.cfg.EditorLineHeight
			if height == 0 {
				height = 1.5
			}
			number := ui.NewSignal(height)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 1, 3, 0.1).Label(locales.MsgEditorLineHeight()).OnChange(func() {
				height = number.Get()
				a.cfg.EditorLineHeight = height
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.EditorNoLigatures
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgLigatures()).OnChange(func() {
				enabled = on.Get()
				a.cfg.EditorNoLigatures = !enabled
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawEditorTextWithAThickerStrokeOn())
			on := ui.NewSignal(a.cfg.EditorThicken)
			settingsSwitch(on, locales.MsgFontSmoothing()).OnChange(func() {
				a.cfg.EditorThicken = on.Get()
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.editorFeaturesDraft == "" && len(a.cfg.EditorFontFeatures) > 0 {
				a.settings.editorFeaturesDraft = strings.Join(a.cfg.EditorFontFeatures, ", ")
			}
			input := ui.NewSignal(a.settings.editorFeaturesDraft)
			ui.TextInput(input).Label(locales.MsgEditorFontFeatures()).Style(style.Width(170)).OnChange(func() {
				a.settings.editorFeaturesDraft = input.Get()
				var feats []string
				for _, f := range strings.Split(a.settings.editorFeaturesDraft, ",") {
					f = strings.TrimSpace(f)
					if f != "" {
						feats = append(feats, f)
					}
				}
				a.cfg.EditorFontFeatures = feats
				a.applyEditorPrefsAll()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgParameterHelp(), locales.MsgParameterHelpDescription())
			mode := a.cfg.ParameterHelp
			if mode == "" {
				mode = "trigger"
			}
			i := map[string]int{"always": 0, "trigger": 1, "off": 2}[mode]
			selection := ui.NewSignal(i)
			ui.Segmented(selection, locales.MsgAlways(), locales.MsgOnTrigger(), locales.MsgOff()).Label(locales.MsgParameterHelp()).OnChange(func() {
				i = selection.Get()
				a.cfg.ParameterHelp = []string{"always", "trigger", "off"}[i]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.FoldImportsOnOpen(), locales.FoldImportsOnOpenDescription())
			on := ui.NewSignal(a.cfg.EditorFoldImports)
			settingsSwitch(on, locales.FoldImportsOnOpen()).OnChange(func() {
				a.cfg.EditorFoldImports = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.RenderDocComments(), locales.RenderDocCommentsDescription())
			enabled := !a.cfg.HideDocComments
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.RenderDocComments()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideDocComments = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.HighlightSymbolOccurrences(), locales.HighlightSymbolOccurrencesDescription())
			enabled := !a.cfg.HideSymbolHighlights
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.HighlightSymbolOccurrences()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideSymbolHighlights = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ShowMinimap(), locales.MinimapDescription())
			enabled := !a.cfg.HideMinimap
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.ShowMinimap()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideMinimap = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ReadingPositionPin(), locales.ReadingPositionPinDescription())
			enabled := !a.cfg.HideReadingPin
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.ReadingPositionPin()).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideReadingPin = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineBlame"), logText("inlineBlameDescription"))
			enabled := !a.cfg.HideInlineBlame
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showInlineBlame")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideInlineBlame = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showTypeHints"), logText("typeHintsDescription"))
			enabled := !a.cfg.HideTypeHints
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showTypeHints")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideTypeHints = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineDiagnostics"), logText("inlineDiagnosticsDescription"))
			enabled := !a.cfg.HideInlineDiagnostics
			on := ui.NewSignal(enabled)
			settingsSwitch(on, logText("showInlineDiagnostics")).OnChange(func() {
				enabled = on.Get()
				a.cfg.HideInlineDiagnostics = !enabled
				a.settingsChanged()
			})
		},
	)
}

// settingHint keeps explanatory text within reach without expanding every switch row.
func settingHint(label, detail string) {
	ui.Row().Style(style.Grow(1), style.Shrink(1), style.Gap(4), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.Shrink(1))
		info := ui.ButtonBase().Style(style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center)).Label(label + ": " + detail).Tooltip(detail)
		open := ui.NewSignal(false)
		info.OnClick(func() { open.Set(!open.Get()) }).Children(func() {
			symbolIcon(icons.Info, 14, colors().Muted)
		})
		ui.Popover(info, open, func(panel ui.Element) {
			panel.Children(func() { ui.Text(detail).Style(style.MaxWidth(240), style.Padding(8, 10)) })
		})
	})
}

func (a *App) notificationsPane() {
	card(
		func() {
			settingHint(locales.MsgNotifyWhenWaiting(), locales.MsgNotifyWhenATerminalOrAgentNeedsYou())
			on := ui.NewSignal(a.cfg.NotifyWaiting)
			settingsSwitch(on, locales.MsgNotifyWaiting()).OnChange(func() {
				a.cfg.NotifyWaiting = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgNotifyWhenDone(), locales.MsgNotifyWhenATaskFinishes())
			on := ui.NewSignal(a.cfg.NotifyDone)
			settingsSwitch(on, locales.MsgNotifyDone()).OnChange(func() {
				a.cfg.NotifyDone = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgNotifyOnFailure(), locales.MsgNotifyWhenSomethingFails())
			on := ui.NewSignal(a.cfg.NotifyFailed)
			settingsSwitch(on, locales.MsgNotifyFailed()).OnChange(func() {
				a.cfg.NotifyFailed = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgPlaySound(), locales.MsgPlayASoundWithNotifications())
			on := ui.NewSignal(a.cfg.NotifySound)
			settingsSwitch(on, locales.MsgPlaySound()).OnChange(func() {
				a.cfg.NotifySound = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgDockBadge(), locales.MsgShowABadgeOnTheAppIcon())
			on := ui.NewSignal(a.cfg.DockBadge)
			settingsSwitch(on, locales.MsgDockBadge()).OnChange(func() {
				a.cfg.DockBadge = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgDockBounce(), locales.MsgBounceTheAppIconWhenNotifying())
			on := ui.NewSignal(a.cfg.BounceDock)
			settingsSwitch(on, locales.MsgDockBounce()).OnChange(func() {
				a.cfg.BounceDock = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			settingHint(locales.MsgTestNotification(), locales.MsgSendATestNotification())
			ui.Button(locales.MsgTest()).OnClick(func() {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: appName(), Body: "Test notification", Silent: !a.cfg.NotifySound})
				a.safeGo("app/settings/notificationsPane", func() { _ = n.Show() })
			})
		},
	)
}

func (a *App) intelligencePane() {
	heading(locales.LanguageServers())
	ui.Text(locales.IntelligenceDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 4, 4))
	serverState := sampleSettings(a.settingsServerStatus)
	ui.Dynamic(func() {
		a.readSettingsToolState()
		serverState.Get()
		a.languageServerSettings()
	})
	s := &a.settings
	trust := ui.NewSignal(0)
	ui.Dynamic(func() {
		trust.Get()
		heading(locales.TrustedFolders())
		ui.Text(locales.TrustedDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 4, 4))
		if len(a.cfg.Trusted) == 0 {
			card(func() {
				labeled(locales.NoTrustedFolders(), locales.TrustedHint())
			})
			return
		}
		var rows []func()
		for _, p := range a.cfg.Trusted {
			rows = append(rows, func() {
				folderGlyph(false, 18)
				labeled(filepath.Base(p), tildePath(p))
				ui.Button(locales.Remove()).Label(locales.MsgRemoveTrustedFolder() + p).OnClick(func() {
					a.removeTrust(p)
					s.toolFinds = nil
					a.updateSettingsTools()
					trust.Set(trust.Get() + 1)
				})
			})
		}
		card(rows...)
	})
}

func (a *App) settingsServerStatus() string {
	var status strings.Builder
	add := func(state langserver.State, err error) {
		var detail string
		if err != nil {
			detail = shortErr(err)
		}
		fmt.Fprintf(&status, "%d:%q;", state, detail)
	}
	add(a.lspState, a.lspErr)
	add(a.tsState, a.tsErr)
	add(a.clangState, a.clangErr)
	add(a.swiftState, a.swiftErr)
	add(a.cmakeState, a.cmakeErr)
	for i := range a.customLSPSpecs {
		entry := a.customStates[i]
		add(entry.state, entry.err)
	}
	return status.String()
}

func (a *App) readSettingsToolState() {
	s := &a.settings
	if a.serverJobs != nil {
		a.serverJobs.Get()
	}
	if s.toolRevision != nil {
		s.toolRevision.Get()
	}
	if s.jobWasRunning && !a.serverJob {
		s.toolFinds = nil
	}
	s.jobWasRunning = a.serverJob
}

func (a *App) updateSettingsTools() {
	if revision := a.settings.toolRevision; revision != nil {
		revision.Set(revision.Get() + 1)
	}
}

func (a *App) languageServerSettings() {
	s := &a.settings
	goFind := s.toolFindFor("gopls", func() (string, error) { return findGopls(a.root) }, managedGoplsExists)
	tsFind := s.toolFindFor("typescript", func() (string, error) { return languages.FindTypeScript(a.root) }, languages.ManagedTypeScriptExists)
	clangFind := s.toolFindFor("clangd", func() (string, error) { return languages.FindClangd(a.root) }, func() bool { return false })
	swiftFind := s.toolFindFor("sourcekit-lsp", func() (string, error) { return languages.FindSourceKitLSP(a.root) }, func() bool { return false })
	cmakeFind := s.toolFindFor("cmake", func() (string, error) { return languages.FindCMakeServer(a.root) }, func() bool { return false })
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
		a.toolRow(toolRow{
			id: "gopls", language: "Go", server: "gopls",
			path: goFind.path, findErr: goFind.err, state: a.lspState, serverErr: a.lspErr, retry: a.retryLSP,
			managed: goFind.managed, install: a.installManagedGopls, remove: a.removeManagedGopls,
			installLabel: locales.MsgInstallGopls(), removeLabel: locales.MsgRemoveManagedGopls(), hint: goplsInstallCommand(),
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{
			id: "typescript", language: "TypeScript & JavaScript", server: "tsrs",
			path: tsFind.path, findErr: tsFind.err, state: a.tsState, serverErr: a.tsErr, retry: a.retryTypeScriptLSP,
			managed: tsFind.managed, install: a.installManagedTypeScript, remove: a.removeManagedTypeScript,
			installLabel: locales.MsgInstallTypeScriptJavaScript(), removeLabel: locales.MsgRemoveManagedTypeScriptServer(),
			hint: "npm install -g tsrs@0.20.1-ts7.1.0-beta",
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "clangd", language: "C / C++ / Objective-C", server: "clangd", path: clangFind.path, findErr: clangFind.err, state: a.clangState, serverErr: a.clangErr, retry: a.retryClangd, hint: "https://clangd.llvm.org/installation"})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "sourcekit-lsp", language: "Swift", server: "sourcekit-lsp", path: swiftFind.path, findErr: swiftFind.err, state: a.swiftState, serverErr: a.swiftErr, retry: a.retrySwiftLSP, hint: "https://www.swift.org/install/"})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "cmake", language: "CMake", server: "cmake-language-server", path: cmakeFind.path, findErr: cmakeFind.err, state: a.cmakeState, serverErr: a.cmakeErr, retry: a.retryCMake, hint: "pip install cmake-language-server"})
		for i, spec := range a.customLSPSpecs {
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
			st := struct {
				state langserver.State
				err   error
			}{}
			if s, ok := a.customStates[i]; ok {
				st = s
			}
			idx := i
			customFind := s.toolFindFor("custom-"+spec.Name, func() (string, error) { return languages.FindConfigured(a.root, spec) }, func() bool { return false })
			a.toolRow(toolRow{
				id: spec.Name, language: customLanguageLabel(spec), server: spec.Name,
				path: customFind.path, findErr: customFind.err, state: st.state, serverErr: st.err,
				retry: func() { a.retryCustomLSP(idx) },
				hint:  strings.Join(spec.Command, " "),
			})
		}
	})
}

// customLanguageLabel names the files a configured server covers, for its
// Settings row: its extensions, or its languages, or the command's name.
func customLanguageLabel(spec config.LSPConfig) string {
	if len(spec.Extensions) > 0 {
		return strings.Join(spec.Extensions, " ")
	}
	if len(spec.Languages) > 0 {
		return strings.Join(spec.Languages, ", ")
	}
	return spec.Name
}

// toolRow is a tool in Settings: a language server, or ripgrep, with See's
// own installation of it.
type toolRow struct {
	id, language, server string // "gopls", "Go", "gopls"
	path                 string
	findErr              error
	state                langserver.State
	serverErr            error
	retry                func()
	managed              bool   // See's copy is there, even if it cannot run
	install              func() // installs See's copy
	remove               func() // removes See's copy
	installLabel         string // what its Install button says, and is found by
	removeLabel          string // what its Remove button is found by
	hint                 string // how to install it without See
}

func (a *App) toolRow(r toolRow) {
	status, color := locales.Available(), colors().Muted
	switch {
	case r.state == langserver.Failed:
		status, color = locales.Unavailable(), colors().Err
	case r.state == langserver.Starting:
		status = locales.Starting()
	case r.state == langserver.Ready:
		status = locales.Running()
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		// The software may well be installed; it is where it is that
		// cannot run. Saying NotInstalled would send the user to
		// install what they have.
		status, color = locales.Denied(), colors().Err
	case r.findErr != nil:
		status = locales.NotInstalled()
	}
	detail := r.server
	if r.path != "" {
		detail += " · " + tildePath(r.path)
	}
	switch {
	case r.state == langserver.Failed && r.serverErr != nil:
		detail = r.server + " · " + shortErr(r.serverErr)
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		detail = r.server + " · " + shortErr(r.findErr)
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(12, 0), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(3)).Children(func() {
				ui.Text(r.language).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					dot := colors().Muted
					if r.state == langserver.Ready {
						dot = style.Palette.Accent
					} else if r.state == langserver.Failed {
						dot = colors().Err
					}
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
					ui.Text(status).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
					ui.Text("· "+detail).Style(style.FontSize(12), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				})
			})
			a.toolButtons(r)
		})
		a.toolNote(r)
	})
}

// toolButtons are the buttons at the end of a tool's row: that a job is
// running, or Install when the tool was not found, or Remove when See
// installed it.
func (a *App) toolButtons(r toolRow) {
	if a.serverJob && a.serverJobName == r.id {
		ui.Text(locales.Working()).Style(style.FontSize(12), style.TextColor(mutedColor))
		return
	}
	retry := func() {
		if r.state == langserver.Failed {
			ui.Button(locales.Retry()).Key("retry").Label(locales.MsgRetry() + r.server).OnClick(func() {
				r.retry()
				a.updateSettingsTools()
			})
		}
	}
	switch {
	case r.managed:
		retry()
		ui.Button(locales.Remove()).Key("remove").Label(r.removeLabel).OnClick(func() { r.remove() })
	case r.findErr != nil:
		if r.install != nil {
			ui.Button(locales.Install()).Key("install").Label(r.installLabel).OnClick(func() { r.install() })
		}
		if r.hint != "" {
			label := locales.OtherWays()
			if a.settings.serverInstall == r.id {
				label = locales.Done()
			}
			ui.Button(label).Key("ways").Label(locales.MsgOtherWaysToInstall() + r.server).OnClick(func() {
				if a.settings.serverInstall == r.id {
					a.settings.serverInstall = ""
				} else {
					a.settings.serverInstall = r.id
				}
				a.updateSettingsTools()
			})
		}
	default:
		retry()
	}
}

// toolNote shows why an installation failed, and how to install the tool
// without See.
func (a *App) toolNote(r toolRow) {
	c := ui.Current()
	if a.serverJobName == r.id && a.serverJobErr != "" {
		ui.Text(a.serverJobErr).Style(style.FontSize(12), style.TextColor(errColor))
	}
	if a.settings.serverInstall != r.id || r.findErr == nil || r.managed || r.hint == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(2, 0, 2, 0)).Children(func() {
		ui.Text(locales.InstallHint()).Style(style.FontSize(12), style.TextColor(mutedColor))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(r.hint).Style(style.FontSize(12), style.TextColor(textColor), style.Grow(1), style.Shrink(1))
			ui.Button(locales.Copy()).Key("copy").Label(locales.MsgCopy() + r.server + locales.MsgInstallCommand()).OnClick(func() { c.Clipboard().SetText(r.hint) })
		})
	})
}

func (a *App) searchPane() {
	settingsSearchPreview()
	ui.Dynamic(func() {
		a.readSettingsToolState()
		a.ripgrepSettings()
	})
	link := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Padding(10, 14), style.Radius(10), style.Gap(8), style.Align(style.Center)).Label(locales.MsgWhatIsSearched())
	link.Style(style.Background(settingsCardColor), hoverBackground(func() style.Color {
		return settingsCardColor().Mix(textColor(), 0.05)
	})).OnClick(func() { a.settingsGo("search/scope") }).Children(func() {
		iconTile(icons.Search, style.RGB(0xdd, 0x32, 0xb5), 20)
		ui.Text(locales.MsgWhatIsSearched()).Style(style.Grow(1))
		symbolIcon(icons.Forward, 12, colors().Muted)
	})
}

func (a *App) ripgrepSettings() {
	rgFind := a.settings.toolFindFor("ripgrep", func() (string, error) { return findRipgrep(a.root) }, managedRipgrepExists)
	rg, err := rgFind.path, rgFind.err
	status := "Finds text in the workspace · " + tildePath(rg)
	if err != nil {
		status = "Not installed: Open Quickly lists files without it"
		if errors.Is(err, proc.ErrUntrustedExecutable) {
			status = "Denied: executables inside this workspace are never run"
		}
	}
	r := toolRow{
		id: "ripgrep", language: "ripgrep", server: "ripgrep",
		path: rg, findErr: err, state: langserver.Off,
		managed: rgFind.managed, install: a.installManagedRipgrep, remove: a.removeManagedRipgrep,
		installLabel: locales.MsgInstallRipgrep(), removeLabel: locales.MsgRemoveManagedRipgrep(),
		hint: search.InstallHint(),
	}
	statusCard(icons.Search, style.RGB(0xdd, 0x32, 0xb5), "ripgrep", status, func() { a.toolButtons(r) })
	a.toolNote(r)
}

func (a *App) searchScopePane() {
	card(func() {
		labeled(locales.MsgOpenQuickly(), fmt.Sprintf(locales.MsgListsUpToDFilesByName(), maxQuickFiles))
	}, func() {
		ui.Text(".gitignore").Style(style.Grow(1))
		state := locales.MsgOff()
		if a.workspaceSettings.UseIgnoreFiles() {
			state = locales.MsgOn()
		}
		ui.Text(state).Style(style.TextColor(mutedColor))
	})
	heading(locales.MsgIgnoredFolders())
	var rows []func()
	for _, name := range workspace.IgnoredNames() {
		rows = append(rows, func() { symbolIcon(icons.Folder, 16, colors().Folder); ui.Text(name) })
	}
	card(rows...)
}

func (a *App) shortcutsPane() {
	presets := []string{"default", "vscode", "xcode", "sublime"}
	curPreset := 0
	for i, p := range presets {
		if strings.EqualFold(a.cfg.KeymapPreset, p) {
			curPreset = i
			break
		}
	}
	presetSig := ui.NewSignal(curPreset)
	card(
		func() {
			labeled(locales.KeymapPreset(), locales.KeymapPresetHint())
			ui.Segmented(presetSig, "See Default", "VS Code", "Xcode", "Sublime").Label(locales.KeymapPreset()).OnChange(func() {
				a.cfg.KeymapPreset = presets[presetSig.Get()]
				a.settingsChanged()
				a.host.RefreshMenu()
			})
		},
		func() {
			labeled("VS Code Keymap", "Import keybindings from a keybindings.json file")
			ui.Button("Import Keymap…").OnClick(func() {
				pick := a.host.PickFile
				a.safeGo("app/settings/shortcutsPane", func() {
					p, err := pick()
					a.post.Post(func() {
						if err != nil || p == "" {
							return
						}
						n, err := a.ImportVSCodeKeymap(p)
						if err != nil {
							a.fail(err.Error())
							return
						}
						a.flash(fmt.Sprintf("Imported %d shortcuts", n))
					})
				})
			})
		},
	)
	var fns []func()
	for _, cmd := range commands() {
		cmd := cmd
		mods, key, _, _ := a.commandShortcut(cmd)
		fns = append(fns, func() {
			labeled(commandLabel(cmd.id), "")
			if key != "" {
				ui.Text(keyLabel(mods, key)).Style(style.TextColor(mutedColor), style.Padding(2, 8), style.Radius(6), style.Background(pillColor))
			}
		})
	}
	card(fns...)
}

func betaFeatureTitle(id string) string {
	if id == config.BetaMultiRootWorkspaces {
		return locales.BetaMultiRootWorkspaces()
	}
	if id == config.BetaTerminalPanel {
		return locales.BetaTerminalPanel()
	}
	if id == config.BetaSidebarVibrancy {
		return locales.SidebarVibrancy()
	}
	return id
}

func betaFeatureDescription(id string) string {
	if id == config.BetaMultiRootWorkspaces {
		return locales.BetaMultiRootWorkspacesDescription()
	}
	if id == config.BetaTerminalPanel {
		return locales.BetaTerminalPanelDescription()
	}
	if id == config.BetaSidebarVibrancy {
		return locales.SidebarVibrancyDescription()
	}
	return ""
}

func betaSettingTitle(feature, key string) string {
	if feature == config.BetaSidebarVibrancy && key == "material" {
		return locales.BetaVibrancyMaterial()
	}
	return key
}

func betaSettingDescription(feature, key string) string {
	if feature == config.BetaSidebarVibrancy && key == "material" {
		return locales.BetaVibrancyMaterialDescription()
	}
	return ""
}

func betaChoiceTitle(feature, key, choice string) string {
	if feature == config.BetaSidebarVibrancy && key == "material" {
		switch choice {
		case "sidebar":
			return locales.BetaVibrancyMaterialSidebar()
		case "window":
			return locales.BetaVibrancyMaterialWindow()
		case "glass":
			return locales.BetaVibrancyMaterialGlass()
		}
	}
	return choice
}

func (a *App) betaSettingChanged(feature string) {
	if feature == config.BetaSidebarVibrancy {
		a.vibrancySettingChanged()
		return
	}
	if feature == config.BetaMultiRootWorkspaces {
		a.filter.refreshView()
	}
	a.settingsChanged()
}

func (a *App) betaDraft(feature, key, value string) *string {
	id := feature + "\x00" + key
	if a.settings.betaDrafts == nil {
		a.settings.betaDrafts = map[string]*string{}
	}
	if draft := a.settings.betaDrafts[id]; draft != nil {
		return draft
	}
	draft := new(string)
	*draft = value
	a.settings.betaDrafts[id] = draft
	return draft
}

func (a *App) betaSettingControl(feature string, setting config.BetaSettingInfo) {
	label := betaSettingTitle(feature, setting.Key)
	labeled(label, betaSettingDescription(feature, setting.Key))
	switch setting.Kind {
	case config.BetaBoolSetting:
		value := a.cfg.BetaBool(feature, setting.Key)
		on := ui.NewSignal(value)
		settingsSwitch(on, label).OnChange(func() {
			value = on.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaChoiceSetting:
		choice := a.cfg.BetaString(feature, setting.Key)
		index := slices.Index(setting.Choices, choice)
		if index < 0 {
			index = 0
		}
		labels := make([]string, len(setting.Choices))
		for i, choice := range setting.Choices {
			labels[i] = betaChoiceTitle(feature, setting.Key, choice)
		}
		selection := ui.NewSignal(index)
		ui.Segmented(selection, labels...).Label(label).OnChange(func() {
			index = selection.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, setting.Choices[index]) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaStringSetting:
		draft := a.betaDraft(feature, setting.Key, a.cfg.BetaString(feature, setting.Key))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(170)).OnChange(func() {
			*draft = input.Get()
			if a.cfg.SetBetaSetting(feature, setting.Key, *draft) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaNumberSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.FormatFloat(a.cfg.BetaNumber(feature, setting.Key), 'f', -1, 64))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(110)).OnChange(func() {
			*draft = input.Get()
			if value, err := strconv.ParseFloat(strings.TrimSpace(*draft), 64); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	case config.BetaIntSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.Itoa(a.cfg.BetaInt(feature, setting.Key)))
		input := ui.NewSignal(*draft)
		ui.TextInput(input).Label(label).Style(style.Width(110)).OnChange(func() {
			*draft = input.Get()
			if value, err := strconv.Atoi(strings.TrimSpace(*draft)); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		})
	}
}

func (a *App) betaPane() {
	features := config.ActiveBetaFeatures()
	ui.Text(locales.BetaFeaturesDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(14, 4, 2, 4))
	for _, feature := range features {
		heading(betaFeatureTitle(feature.ID))
		on := ui.NewSignal(a.cfg.BetaEnabled(feature.ID))
		ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
			settingsRow(0, func() {
				labeled(betaFeatureTitle(feature.ID), betaFeatureDescription(feature.ID))
				settingsSwitch(on, betaFeatureTitle(feature.ID)).OnChange(func() {
					if a.cfg.SetBetaEnabled(feature.ID, on.Get()) {
						a.betaSettingChanged(feature.ID)
					}
				})
			})
			ui.Show(on, func() {
				for i, setting := range feature.Settings {
					settingsDivider()
					settingsRow(i+1, func() { a.betaSettingControl(feature.ID, setting) })
				}
			})
		})
	}
}

func (a *App) openSettingsConfig(path string) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		configSaveMu.Lock()
		err := a.cfg.Save()
		configSaveMu.Unlock()
		if err != nil {
			a.fail(locales.MsgCouldNotSaveSettings() + err.Error())
			return
		}
	}
	if d := a.openFile(path, nil); d != nil {
		a.showWelcome.Set(false)
		a.host.FocusWorkspace()
	}
}

func (a *App) advancedPane() {
	path := a.cfg.Path()
	if a.portableImportAvailable {
		card(func() {
			labeled(locales.SettingsPortableImportTitle(), locales.SettingsPortableImportHint())
			ui.Button(locales.SettingsPortableImportBtn()).OnClick(func() {
				a.importPortableHostConfig()
			})
		})
	}
	card(
		func() { a.devSettingRow() },
		func() {
			labeled(locales.MsgConfigFile(), locales.MsgOpenSeeSConfigurationFile())
			ui.Button(locales.MsgOpen()).Disabled(path == "").OnClick(func() {
				a.openSettingsConfig(path)
			})
			ui.Text(path).Style(style.TextColor(mutedColor), style.FontSize(12))
		},
		func() {
			labeled(locales.SettingsExportConfig(), locales.SettingsExportImportHint())
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Button(locales.SettingsExportConfig()).OnClick(func() {
					pickNew := a.host.PickNewFile
					dir := ""
					if path != "" {
						dir = filepath.Dir(path)
					}
					a.safeGo("app/settings/advancedPane", func() {
						dst, err := pickNew(dir, "see-settings.json")
						a.post.Post(func() {
							if err != nil || dst == "" {
								return
							}
							a.exportConfigTo(dst)
						})
					})
				})
				ui.Button(locales.SettingsImportConfig()).OnClick(func() {
					pick := a.host.PickFile
					a.safeGo("app/settings/advancedPane", func() {
						src, err := pick()
						a.post.Post(func() {
							if err != nil || src == "" {
								return
							}
							a.importConfigFrom(src)
						})
					})
				})
			})
		},
		func() {
			labeled(locales.MsgDataFolder(), "")
			if path != "" {
				ui.Text(filepath.Dir(path)).Style(style.TextColor(mutedColor), style.FontSize(12))
			}
		},
		func() {
			labeled(locales.MsgResetSettings(), locales.MsgResetAllSettingsToTheirDefaults())
			ui.Button(locales.MsgReset()).OnClick(func() {
				if err := a.cfg.SetWakaTimeKey(""); err != nil {
					a.fail(locales.WakaTimeSaveFailed())
					return
				}
				a.wakaTime.configure("")
				a.settings.wakaLoaded = false
				prevModules := a.cfg.Modules
				a.cfg.ResetPreferences()
				mygo.App.SetLocale("")
				a.settings.languageChoice = 0
				a.settings.betaDrafts = nil
				a.settings.fontValuesSet = false
				a.settings.languageChoiceSet = false
				a.settings.termWheelRows, a.settings.termTrackpadScale = 0, 0
				a.settings.termFeaturesDraft, a.settings.editorFeaturesDraft = "", ""
				a.reloadActiveThemeAcrossWindows()
				a.applyTerminalPrefs()
				a.applyModuleTogglesDiff(prevModules)
				refreshIconThemes(a.cfg, runtime.GOOS)
				refreshSidebarDensity()
				a.applyEditorPrefsAcrossWindows()
				a.vibrancySettingChanged()
				a.saveConfig()
			})
		},
	)
}

func (a *App) aboutPane() {
	ui.Column().Style(style.Width(style.Fill), style.Padding(24, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Image(appIcon()).Style(style.Width(96), style.Height(96))
		ui.Text(appName()).Style(style.FontSize(20), style.FontWeight(style.Bold))
		ui.Text(a.versionLabel()).Style(style.TextColor(mutedColor))
		ui.Text(locales.MsgFastFocusedReadingOfSourceCodeDrawnNatively()).Style(style.FontSize(12), style.TextColor(mutedColor))
	})
	if a.root != "" {
		card(func() { labeled(locales.MsgFolderOpen(), tildePath(a.root)) })
	}
}

func (a *App) terminalPane() {
	s := &a.settings
	a.initFontValues()
	statusCard(icons.Terminal, style.RGB(0x2c, 0x2c, 0x2e), shellName(),
		"Terminals run your login shell in the open folder, with Ghostty's emulator.", nil)
	heading(locales.MsgExternalTerminal())
	selected := ui.NewSignal(externalTerminalName(a.cfg.ExternalTerminal))
	path := ui.NewSignal(a.cfg.ExternalTerminalPath)
	s.terminalPath = path
	ui.OnCleanup(func() {
		if s.terminalPath == path {
			s.terminalPath = nil
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
		settingsRow(0, func() {
			labeled(locales.MsgTerminalApp(), locales.MsgOpenTheCurrentFolderWith()+keyLabel("Cmd+Shift+", "C")+".")
			a.externalTerminalPicker(selected, path)
		})
		ui.Show(func() bool { return selected.Get() == "Custom App" }, func() {
			settingsDivider()
			settingsRow(1, func() {
				labeled(locales.MsgAppPath(), locales.MsgPathToATerminalApplicationThatCanOpen())
				ui.TextInput(path).Placeholder("/Applications/Terminal.app").
					OnSubmit(func() {
						a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
					}).Label(locales.MsgExternalTerminalAppPath()).Style(style.Width(200)).OnChange(func() {
					a.cfg.ExternalTerminalPath = path.Get()
					delete(a.settings.terminalIcons, "Custom App")
					a.settingsChanged()
					if strings.HasSuffix(strings.ToLower(a.cfg.ExternalTerminalPath), ".app") {
						a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
					}
				})

				ui.Button(locales.MsgChoose()).OnClick(func() {
					a.host.PickTerminalApp()
				})
			})
		})
	})
	heading(locales.Appearance())
	card(
		func() {
			labeled(locales.TerminalAppearance(), locales.TerminalAppearanceHint())
			appChoice := 0
			switch a.cfg.TermAppearance {
			case "light":
				appChoice = 1
			case "dark":
				appChoice = 2
			}
			appSig := ui.NewSignal(appChoice)
			ui.Segmented(appSig, locales.TerminalFollowWindow(), locales.Light(), locales.Dark()).Label(locales.TerminalAppearance()).OnChange(func() {
				a.cfg.TermAppearance = []string{"", "light", "dark"}[appSig.Get()]
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.TerminalMinContrast(), locales.TerminalMinContrastHint())
			contrast := ui.NewSignal(a.cfg.EffectiveTermMinContrast())
			ui.Text(func() string { return fmt.Sprintf("%.1f:1", contrast.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(contrast, 1.0, 21.0, 0.5).Label(locales.TerminalMinContrast()).OnChange(func() {
				a.cfg.TermMinContrast = contrast.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgTypography())
	a.fontPreview(true)
	card(
		func() { a.fontPicker(true) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheTerminalFontSize())
			number := ui.NewSignal(s.termFontSize)
			ui.Text(func() string { return fmt.Sprintf("%g pt", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 9, 28, 1).Label(locales.MsgTerminalFontSize()).OnChange(func() {
				s.termFontSize = number.Get()
				a.cfg.TermFontSize = s.termFontSize
				s.updateFontPreview()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFallbackFonts(), locales.MsgCommaSeparatedFamiliesUsedForMissingCharacters())
			input := ui.NewSignal(a.cfg.TermFontFallback)
			ui.TextInput(input).Placeholder(locales.MsgSystemFallback()).Label(locales.MsgFallbackFonts()).Style(style.Width(170)).OnChange(func() {
				a.cfg.TermFontFallback = input.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularTerminalText())
			weight := &s.termWeight
			number := ui.NewSignal(*weight)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 100, 900, 100).Label(locales.MsgTerminalFontWeight()).OnChange(func() {
				*weight = number.Get()
				a.cfg.TermFontWeight = int(*weight)
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawTerminalTextWithAThickerStrokeOn())
			on := ui.NewSignal(a.cfg.TermThicken)
			settingsSwitch(on, locales.MsgFontSmoothing()).OnChange(func() {
				a.cfg.TermThicken = on.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.TermNoLigatures
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgLigatures()).OnChange(func() {
				enabled = on.Get()
				a.cfg.TermNoLigatures = !enabled
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.termFeaturesDraft == "" && len(a.cfg.TermFontFeatures) > 0 {
				a.settings.termFeaturesDraft = strings.Join(a.cfg.TermFontFeatures, ", ")
			}
			input := ui.NewSignal(a.settings.termFeaturesDraft)
			ui.TextInput(input).Label(locales.MsgTerminalFontFeatures()).Style(style.Width(170)).OnChange(func() {
				a.settings.termFeaturesDraft = input.Get()
				// parse comma-separated
				var feats []string
				for _, f := range strings.Split(a.settings.termFeaturesDraft, ",") {
					f = strings.TrimSpace(f)
					if f != "" {
						feats = append(feats, f)
					}
				}
				a.cfg.TermFontFeatures = feats
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenTerminalRows())
			height := &s.termHeight
			number := ui.NewSignal(*height)
			ui.Text(func() string { return fmt.Sprintf("%g %%", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, -20, 100, 5).Label(locales.MsgTerminalLineHeight()).OnChange(func() {
				*height = number.Get()
				a.cfg.TermLineHeight = *height
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgBehavior())
	card(
		func() {
			labeled(locales.MsgCopyOnSelect(), locales.MsgSelectingTextCopiesItToTheClipboardAs())
			on := ui.NewSignal(a.cfg.TermCopyOnSelect)
			settingsSwitch(on, locales.MsgCopyOnSelect()).OnChange(func() {
				a.cfg.TermCopyOnSelect = on.Get()
				a.applyTerminalPrefs()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgCursor(), locales.MsgTheShapeOfTheTerminalCursor())
			cursor := 0
			switch a.cfg.TermCursor {
			case "bar":
				cursor = 1
			case "underline":
				cursor = 2
			}
			selection := ui.NewSignal(cursor)
			ui.Segmented(selection, locales.MsgBlock(), locales.MsgBar(), locales.MsgUnderline()).Label(locales.MsgCursor()).OnChange(func() {
				cursor = selection.Get()
				a.cfg.TermCursor = []string{"block", "bar", "underline"}[cursor]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgCursorBlink(), locales.MsgLetTheCursorBlink())
			enabled := !a.cfg.TermCursorNoBlink
			on := ui.NewSignal(enabled)
			settingsSwitch(on, locales.MsgCursorBlink()).OnChange(func() {
				enabled = on.Get()
				a.cfg.TermCursorNoBlink = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgOptionAsAlt(), locales.MsgMakeOptionTheAltMetaKeyOnMacOS())
			on := ui.NewSignal(a.cfg.TermOptionAsAlt)
			settingsSwitch(on, locales.MsgOptionAsAlt()).OnChange(func() {
				a.cfg.TermOptionAsAlt = on.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgRightClick(), locales.MsgWhatASecondaryClickDoes())
			rc := 0
			switch a.cfg.TermRightClick {
			case "paste":
				rc = 1
			case "copyOrPaste":
				rc = 2
			}
			selection := ui.NewSignal(rc)
			ui.Segmented(selection, locales.MsgMenu(), locales.MsgPaste(), locales.MsgCopyPaste()).Label(locales.MsgRightClick()).OnChange(func() {
				rc = selection.Get()
				a.cfg.TermRightClick = []string{"menu", "paste", "copyOrPaste"}[rc]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgClipboardRead(), locales.MsgWhetherProgramsMayReadTheClipboard())
			cb := 0
			switch a.cfg.TermClipboard {
			case "allow":
				cb = 1
			case "deny":
				cb = 2
			}
			selection := ui.NewSignal(cb)
			ui.Segmented(selection, locales.MsgAsk(), locales.MsgAllow(), locales.MsgDeny()).Label(locales.MsgClipboard()).OnChange(func() {
				cb = selection.Get()
				a.cfg.TermClipboard = []string{"ask", "allow", "deny"}[cb]
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgDimUnfocused(), locales.MsgFadeTerminalsThatDoNotHaveTheFocus())
			on := ui.NewSignal(a.cfg.TermDimUnfocused)
			settingsSwitch(on, locales.MsgDimUnfocused()).OnChange(func() {
				a.cfg.TermDimUnfocused = on.Get()
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgScrolling())
	card(
		func() {
			labeled(locales.MsgWheelScroll(), locales.MsgRowsAMouseWheelNotchScrolls())
			if s.termWheelRows == 0 {
				s.termWheelRows = a.cfg.TermScrollDiscrete
				if s.termWheelRows == 0 {
					s.termWheelRows = 3
				}
			}
			number := ui.NewSignal(s.termWheelRows)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 1, 10, 1).Label(locales.MsgWheelScroll()).OnChange(func() {
				s.termWheelRows = number.Get()
				a.cfg.TermScrollDiscrete = s.termWheelRows
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgTrackpadScroll(), locales.MsgMultiplierForTrackpadScrolling())
			if s.termTrackpadScale == 0 {
				s.termTrackpadScale = a.cfg.TermScrollPrecision
				if s.termTrackpadScale == 0 {
					s.termTrackpadScale = 1
				}
			}
			number := ui.NewSignal(s.termTrackpadScale)
			ui.Text(func() string { return fmt.Sprintf("%g", number.Get()) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 0.25, 3, 0.25).Label(locales.MsgTrackpadScroll()).OnChange(func() {
				s.termTrackpadScale = number.Get()
				a.cfg.TermScrollPrecision = s.termTrackpadScale
				a.settingsChanged()
			})
		},
	)
	heading(locales.MsgShell())
	card(
		func() {
			labeled(locales.MsgShell(), locales.MsgTheShellTerminalsRun())
			input := ui.NewSignal(a.cfg.TermShell)
			ui.TextInput(input).Placeholder(locales.MsgLoginShell()).Label(locales.MsgTerminalShell()).Style(style.Width(200)).OnChange(func() {
				a.cfg.TermShell = input.Get()
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgScrollback(), locales.MsgMegabytesOfOutputKeptAboveTheScreen())
			v := float64(a.cfg.TermScrollback)
			if v == 0 {
				v = 4
			}
			number := ui.NewSignal(v)
			ui.Text(func() string { return fmt.Sprintf("%d MB", int(number.Get())) }).Style(style.TextColor(mutedColor))
			ui.Stepper(number, 0, 64, 1).Label(locales.MsgScrollback()).OnChange(func() {
				v = number.Get()
				a.cfg.TermScrollback = int(v)
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.MsgEnvironment(), locales.MsgExtraEnvironmentVariablesKEYValue())
			env := ui.NewSignalFunc(slices.Clone(a.cfg.TermEnv), slices.Equal)
			ui.Dynamic(func() {
				for i, kv := range env.Get() {
					idx := i
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(kv).Style(style.FontSize(12), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
						ui.Button(locales.Remove()).Label(locales.MsgRemove() + kv).OnClick(func() {
							a.cfg.TermEnv = slices.Delete(slices.Clone(a.cfg.TermEnv), idx, idx+1)
							env.Set(a.cfg.TermEnv)
							a.settingsChanged()
						})
					})
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				draft := ui.NewSignal(s.envDraft)
				ui.TextInput(draft).Placeholder("KEY=value").Label(locales.MsgEnvironmentVariable()).Style(style.Width(200)).OnChange(func() {
					s.envDraft = draft.Get()
				})
				ui.Button(locales.MsgAdd()).OnClick(func() {
					if kv := strings.TrimSpace(a.settings.envDraft); strings.Contains(kv, "=") {
						a.cfg.TermEnv = append(slices.Clone(a.cfg.TermEnv), kv)
						env.Set(a.cfg.TermEnv)
						s.envDraft = ""
						draft.Set("")
						a.settingsChanged()
					}
				})
			})
		},
	)
}

func (a *App) externalTerminalPicker(selected, path *ui.Signal[string]) {
	sel := ui.SelectBase(selected)
	type iconState struct {
		count  int
		custom *ui.Bitmap
	}
	iconsReady := sampleSettings(func() iconState {
		icons := a.settings.terminalIcons
		return iconState{len(icons), icons["Custom App"]}
	})
	label := func(name string) {
		iconsReady.Get()
		if icon := a.settings.terminalIcons[name]; icon != nil {
			ui.Image(icon).Style(style.Width(18), style.Height(18), style.NoShrink(true))
		} else {
			symbolIcon(icons.Terminal, 18, colors().Muted).Style(style.NoShrink(true))
		}
		ui.Text(func() string {
			if name == "Custom App" && path.Get() != "" {
				return strings.TrimSuffix(filepath.Base(path.Get()), ".app")
			}
			return name
		}).Style(style.SingleLine(true), style.Ellipsis("…"))
	}
	sel.Trigger.Label(locales.MsgExternalTerminalApp()).Style(style.Gap(8), style.Padding(6, 10), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center)).Children(func() {
		ui.Dynamic(func() { label(selected.Get()) })
		symbolIcon(icons.Chevron, 10, colors().Muted)
	})
	sel.Trigger.OnChange(func() {
		a.cfg.ExternalTerminal = selected.Get()
		a.settingsChanged()
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(style.Padding(4), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Shadow(style.BoxShadow{Y: 8, Blur: 24, Color: style.RGBA(0, 0, 0, 0.15)})).Material(popoverGlass())
		for _, name := range externalTerminalNames {
			item := sel.Item(name).Style(style.Gap(8), style.Padding(6, 10), style.Radius(6), style.Align(style.Center), style.Focused(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText)))
			item.Children(func() { ui.Dynamic(func() { label(name) }) })
		}
	})
}
