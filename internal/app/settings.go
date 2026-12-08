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
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/proc"
	"see/internal/search"
	"see/internal/wakatime"
	"see/internal/workspace"

	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/theme"
	"see/locales"
)

type settingsPane struct {
	id       string
	title    func() string
	icon     *ui.SVG
	tile     ui.Color
	keywords string
}

func (p settingsPane) badge(c *ui.Context, size float32) {
	if p.icon == nil {
		ui.Image(c, appIcon()).Size(size, size).Shrink(0)
		return
	}
	iconTile(c, p.icon, p.tile, size)
}

// settingsSection is a group of panes under one title in the sidebar.
type settingsSection struct {
	title func() string
	panes []settingsPane
}

func settingsSections() []settingsSection {
	return []settingsSection{
		{locales.SettingsApplication, []settingsPane{
			{"general", locales.General, icons.Sidebar, ui.RGB(0x19, 0x9e, 0xee), strings.Join([]string{
				locales.Language(), locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgHiddenNames(), locales.MsgFileNesting(),
				"reopen launch recent folders shell command install uninstall path cli nesting nested files related full off expand collapsed open 嵌套 展开 文件",
			}, " ")},
			{"appearance", locales.Appearance, icons.SplitH, ui.RGB(0x68, 0x56, 0xc8), strings.Join(appearanceSearchTerms(runtime.GOOS), " ")},
			{"notifications", locales.Notifications, icons.Bell, ui.RGB(0xff, 0x95, 0x00), "notify waiting done failed sound dock badge bounce"},
			{"shortcuts", locales.Shortcuts, icons.Command, ui.RGB(0x63, 0x63, 0x66), "keys keyboard"},
		}},
		{locales.SettingsWorkspace, []settingsPane{
			{"editor", locales.Editor, icons.Lines, ui.RGB(0x0a, 0x84, 0xff), "font size line numbers relative soft wrap minimap page guide column 页面参考线"},
			{"intelligence", locales.CodeIntelligence, icons.Braces, ui.RGB(0xaf, 0x52, 0xde), "gopls tsrs typescript javascript language server go to definition hover trusted folders trust"},
			{"source-control", sourceControlSettingsTitle, icons.Git, ui.RGB(0xe9, 0x65, 0x3c), strings.Join([]string{
				locales.MsgGitStatusInTheNavigator(), locales.AutoDiscoverGitRepositories(), locales.AutoFetchGitRepositories(),
				locales.MsgShowUnchangedDiffLines(), locales.MsgDiffLayout(), "git status repositories auto fetch diff unchanged lines",
			}, " ")},
			{"search", locales.Search, icons.Search, ui.RGB(0xdd, 0x32, 0xb5), "ripgrep rg find open quickly files"},
			{"terminal", locales.Terminal, icons.Terminal, ui.RGB(0x2c, 0x2c, 0x2e), "shell font size copy on select panel external ghostty rex seedmux"},
		}},
		{locales.SettingsIntegrations, []settingsPane{
			{"wakatime", func() string { return "WakaTime" }, icons.Clock, ui.RGB(0x46, 0x57, 0x68), "api key time tracking heartbeat 密钥 时间统计"},
		}},
		{locales.SettingsMaintenance, []settingsPane{
			{"beta", locales.BetaFeatures, icons.Flask, ui.RGB(0xff, 0x2d, 0x92), "beta experimental unfinished vibrancy material glass sidebar multi-root workspace folders terminal panel 测试 实验 边栏 毛玻璃 材质 多根 工作区 文件夹 终端 面板"},
			{"advanced", locales.Advanced, icons.Gear, ui.RGB(0x8e, 0x8e, 0x93), "config reset data folder"},
			{"about", locales.About, nil, ui.Transparent, "see version about"},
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
	query               string
	back, forward       []string
	fontOpen            bool
	fontButton          ui.Handle
	fontQuery           string
	fontFilter          int
	fontFamilies        []ui.FontFamily
	fontLoading         chan []ui.FontFamily
	fontValuesSet       bool
	termWheelRows       float64
	termTrackpadScale   float64
	termWeight          float64
	termHeight          float64
	fontSize            float64
	termFontSize        float64
	lineNumbers         int
	pageGuideDraft      string
	pageGuideShown      int
	softWrapList        ui.ListState
	serverInstall       string
	appearance          int
	languageChoice      int
	languageChoiceSet   bool
	terminalIcons       map[string]*ui.Bitmap
	betaDrafts          map[string]*string
	motionDir           settingsNavigationDirection
	jobWasRunning       bool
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
	a.applyEditorPrefsAll()
	a.settingsChanged()
}

// changed tells the main window that a setting changed what it shows.
func (a *App) settingsChanged() {
	a.saveConfig()
	a.post.Post(func() {})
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
	st.Font = ui.Font{
		Family:   a.cfg.FontFamily,
		Size:     float32(a.cfg.EditorFontSize()),
		Weight:   a.cfg.EditorFontWeight,
		Thicken:  a.cfg.EditorThicken,
		Features: strings.Join(a.cfg.EditorFontFeatures, ", "),
	}
	if a.cfg.EditorLineHeight > 0 {
		st.Font.LineHeight = float32(a.cfg.EditorLineHeight)
	}
	st.LineHeight = float32(a.cfg.EditorLineHeight)
	st.SoftWrap = a.cfg.SoftWrapForLanguage(documentLanguageName(st.Buffer))
	st.Whitespace = editor.WhitespaceSelection
	if a.cfg.ShowInvisibles {
		st.Whitespace = editor.WhitespaceAll
	}
	st.LineNumbers = editor.LineNumbers(min(max(a.cfg.LineNumbers, 0), 2))
	if a.cfg.EditorNoLigatures {
		if st.Font.Features == "" {
			st.Font.Features = "-liga, -calt"
		} else {
			st.Font.Features = "-liga, -calt, " + st.Font.Features
		}
	}
}

func (a *App) applyEditorPrefsAll() {
	for _, g := range a.groups() {
		for _, st := range g.eds {
			a.applyEditorPrefs(st)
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
	diff.Font = ui.Font{
		Family:   a.cfg.FontFamily,
		Size:     float32(a.cfg.EditorFontSize()),
		Weight:   a.cfg.EditorFontWeight,
		Thicken:  a.cfg.EditorThicken,
		Features: strings.Join(a.cfg.EditorFontFeatures, ", "),
	}
	if a.cfg.EditorLineHeight > 0 {
		diff.Font.LineHeight = float32(a.cfg.EditorLineHeight)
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
func (a *App) settingsView(c *ui.Context) {
	a.applyAppearance(c)
	c.SetTheme(a.theme)
	s := &a.settings
	if s.pane == "" {
		s.pane = "general"
	}
	if a.serverJob {
		s.jobWasRunning = true
	} else if s.jobWasRunning {
		s.jobWasRunning = false
		s.toolFinds = nil
	}
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(theme.Of(c).Settings)
	}
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		a.host.CloseSettings()
	}
	bar := c.TitleBar()
	a.feedbackView(c)
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		side := ui.Column(c).Width(204).Shrink(0).Padding(max(bar.Height, 40), 8, 10, 8).DragWindow()
		side.Children(func() { a.settingsSidebar(c) })
		content := ui.Column(c).Grow(1).MinWidth(0).Clip().BorderWidth(0, 0, 0, 1).BorderColor(theme.Of(c).Hairline)
		content.Children(func() { a.settingsContent(c, bar) })
	})
}

func (a *App) settingsSidebar(c *ui.Context) {
	s := &a.settings
	q := strings.TrimSpace(s.query)
	ui.Scroll(c.Key("settings-sections")).Grow(1).FillWidth().Children(func() {
		list := ui.Column(c).FillWidth().Gap(1)
		previousPane := ui.Local(list, "sidebar-selection", func() string { return "" })
		list.Children(func() {
			last := ""
			for section, p := range a.visibleSettings(q) {
				if section != last {
					ui.Text(c, section).FontSize(11).TextColor(theme.Of(c).Muted).Padding(9, 7, 3, 7)
					last = section
				}
				chosen := s.sectionPane() == p.id
				title := p.title()
				row := sidebarRow(c.Key(p.id), chosen, title, func() { a.settingsGo(p.id) })
				if chosen && *previousPane != s.pane {
					row.ScrollIntoView()
				}
				row.Children(func() {
					p.badge(c, 20)
					ui.Text(c, title).FontSize(13).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).TextColor(theme.Of(c).Text)
				})
			}
			*previousPane = s.pane
			if last == "" {
				ui.Column(c).FillWidth().Padding(24, 8).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.MsgNoResults()).Bold().TextColor(theme.Of(c).Muted)
					ui.Text(c, locales.MsgFor()+strings.TrimSpace(s.query)+"”").FontSize(11).TextColor(theme.Of(c).Dim).SingleLine().Ellipsis("…")
				})
			}
		})
	})
	ui.SearchField(c, &s.query).Label(locales.MsgSearchSettings()).Placeholder(locales.Search()).FillWidth().Height(28).Radius(14).Margin(8, 0, 0, 0)
	// Up and Down go from pane to pane, as in System Settings, unless
	// something else takes them, as a field being typed in.
	if up, down := c.Shortcut(0, ui.KeyUp), c.Shortcut(0, ui.KeyDown); up || down {
		a.settingsStep(q, up)
	}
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

func sidebarRow(c *ui.Context, chosen bool, label string, fn func()) ui.Element {
	row := ui.ButtonBase(c).Row().Justify(ui.Start).FillWidth().Padding(5, 7).Gap(8).Radius(7).AlignItems(ui.Center).Label(label).Role(ui.RoleRow).AccessSelected(chosen).
		Transition(ui.ElementTransition{Colors: true, Duration: 90 * time.Millisecond})
	switch {
	case chosen:
		row.Background(theme.Of(c).SelectedRow)
	case row.Pressed():
		row.Background(theme.Of(c).Pill.Mix(theme.Of(c).Text, 0.08))
	case row.Hovered():
		row.Background(theme.Of(c).Pill)
	}
	row.OnClick(fn)
	return row
}

// iconTile draws an icon white on a rounded tile of color, as System
// Settings' panes have them: lit from above, with a fine rim and shadow.
func iconTile(c *ui.Context, icon *ui.SVG, color ui.Color, size float32) {
	ui.Box(c).Size(size, size).Shrink(0).Radius(size*0.26).Center().
		LinearGradient(ui.LinearGradient{From: color.Mix(ui.RGB(0xff, 0xff, 0xff), 0.22), To: color.Mix(ui.RGB(0, 0, 0), 0.06), Angle: 180}).
		InsetShadow(0, 0.5, 0, 0, ui.RGBA(0xff, 0xff, 0xff, 0.28)).
		Shadow(0, 0.5, 1.5, 0, ui.RGBA(0, 0, 0, 0.22)).
		Children(func() { symbolIcon(c, icon, size*0.62, ui.RGB(0xff, 0xff, 0xff)) })
}

func (a *App) versionLabel() string {
	if a.version == "" {
		return locales.Settings()
	}
	return locales.MsgVersion() + a.version
}

func (a *App) settingsContent(c *ui.Context, bar ui.TitleBar) {
	s := &a.settings
	title := appName()
	var pane settingsPane
	for _, p := range a.visibleSettings("") {
		if p.id == s.sectionPane() {
			title, pane = p.title(), p
			break
		}
	}
	ui.Row(c).FillWidth().Height(max(bar.Height, settingsBarHeight)).Padding(0, 16).Gap(8).AlignItems(ui.Center).DragWindow().Children(func() {
		pane.badge(c, 23)
		if s.pane == "search/scope" {
			ui.ButtonBase(c).Label(title).OnClick(func() {
				if len(s.back) > 0 && s.back[len(s.back)-1] == "search" {
					s.goBack()
				} else {
					a.settingsGo("search")
				}
			}).Children(func() { ui.Text(c, title).TextColor(theme.Of(c).Muted) })
			symbolIcon(c, icons.Forward, 12, theme.Of(c).Muted)
			title = locales.MsgWhatIsSearched()
		}
		ui.Text(c, title).FontSize(16).Bold().SingleLine().Grow(1).Shrink(1).Ellipsis("…")
		back := iconButtonWithState(c, icons.Back, locales.MsgBack(), locales.MsgBack(), false, len(s.back) == 0, 13)
		back.OnClick(s.goBack)
		fwd := iconButtonWithState(c, icons.Forward, locales.MsgForward(), locales.MsgForward(), false, len(s.forward) == 0, 13)
		fwd.OnClick(func() {
			s.back = append(s.back, s.pane)
			target := s.forward[len(s.forward)-1]
			s.motionDir = a.settingsDirectionFor(s.pane, target, false)
			s.pane, s.forward = target, s.forward[:len(s.forward)-1]
			s.fontOpen = false
		})
	})
	enter := ui.Motion{Opacity: 0.5, X: 24 * float32(s.motionDir)}
	ui.Scroll(c.Key(s.pane)).Grow(1).FillWidth().Transition(ui.ElementTransition{Colors: true, Enter: &enter, Duration: 180 * time.Millisecond}).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 16, 20, 16).Gap(10).Children(func() {
			switch s.pane {
			case "wakatime":
				a.wakaTimePane(c)
			case "general":
				a.generalPane(c)
			case "appearance":
				a.appearancePane(c)
			case "editor":
				a.editorPane(c)
			case "source-control":
				a.sourceControlPane(c)
			case "terminal":
				a.terminalPane(c)
			case "notifications":
				a.notificationsPane(c)
			case "intelligence":
				a.intelligencePane(c)
			case "beta":
				a.betaPane(c)
			case "search":
				a.searchPane(c)
			case "search/scope":
				a.searchScopePane(c)
			case "shortcuts":
				a.shortcutsPane(c)
			case "advanced":
				a.advancedPane(c)
			case "dev":
				a.devPane(c)
			default:
				a.aboutPane(c)
			}
		})
	})
}

// ----- Groups and rows -----

// card is a rounded group of settings; its rows are divided by lines.
func card(c *ui.Context, rows ...func()) {
	ui.Column(c).FillWidth().Radius(10).Background(theme.Of(c).SettingsCard).Padding(0, 14).Children(func() {
		for i, row := range rows {
			if i > 0 {
				ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
			}
			ui.Row(c.Key(i)).FillWidth().MinHeight(38).Padding(6, 0).Gap(12).AlignItems(ui.Center).Children(row)
		}
	})
}

// heading heads a group, as System Settings' section titles.
func heading(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(12).TextColor(theme.Of(c).Muted).Padding(6, 4, 0, 4)
}

// labeled is a row's label and its description, which take the room
// before its control.
func labeled(c *ui.Context, label, detail string) {
	ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
		ui.Text(c, label)
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(theme.Of(c).Muted)
		}
	})
}

// statusCard is a card with a tile, a name, a status, and an action, as
// the server's at the top of the picture this follows.
func statusCard(c *ui.Context, icon *ui.SVG, tile ui.Color, name, status string, action func()) {
	ui.Row(c).FillWidth().Radius(10).Background(theme.Of(c).SettingsCard).Padding(12, 14).Gap(12).AlignItems(ui.Center).Children(func() {
		iconTile(c, icon, tile, 38)
		ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
			ui.Text(c, name).Bold()
			ui.Text(c, status).FontSize(12).TextColor(theme.Of(c).Muted)
		})
		if action != nil {
			action()
		}
	})
}

// ----- Panes -----

func (a *App) wakaTimePane(c *ui.Context) {
	s := &a.settings
	if !s.wakaLoaded || (a.wakaTime != nil && s.wakaRevision != a.wakaTime.revision) {
		if a.wakaTime != nil {
			s.wakaRevision = a.wakaTime.revision
		}
		s.wakaSaveFailed = false
		s.wakaDraft = a.cfg.WakaTimeKey()
		s.wakaLoaded = true
		s.wakaCLIMissing = !a.activityEnabled() && wakatime.CLIMissing()
	}
	status, hint := locales.WakaTimeDisabled(), locales.WakaTimeHint()
	if a.activityEnabled() {
		status, hint = locales.WakaTimeEnabled(), locales.WakaTimeEnabledHint()
	} else if s.wakaCLIMissing {
		status = locales.WakaTimeNotDownloaded()
	}
	card(c, func() {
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
		ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
			ui.Text(c, locales.WakaTimeKey())
			ui.Text(c, status).FontSize(12).TextColor(theme.Of(c).Muted)
			ui.Text(c, hint).FontSize(12).TextColor(theme.Of(c).Muted)
		})
		ui.TextInput(c, &s.wakaDraft).Password().Label(locales.WakaTimeKey()).Width(160)
		ui.Button(c.Key("save-wakatime"), locales.MsgSave()).OnClick(func() {
			key := strings.TrimSpace(s.wakaDraft)
			s.wakaSaveFailed = a.cfg.SetWakaTimeKey(key) != nil
			if !s.wakaSaveFailed {
				s.wakaDraft = key
				a.wakaTime.configure(key)
			}
		})
	})
}

func (a *App) generalPane(c *ui.Context) {
	s := &a.settings
	card(c,
		func() {
			if !s.languageChoiceSet {
				switch a.cfg.Language {
				case "en":
					s.languageChoice = 1
				case "zh-Hans":
					s.languageChoice = 2
				}
				s.languageChoiceSet = true
			}
			labeled(c, locales.Language(), locales.LanguageDescription())
			if ui.Segmented(c, &s.languageChoice, locales.System(), "English", "简体中文").Label(locales.Language()).Changed() {
				a.cfg.Language = []string{"", "en", "zh-Hans"}[s.languageChoice]
				mygo.App.SetLocale(a.cfg.Language)
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgOtherwiseTheWelcomeWindowShowsWithTheFolders())
			if ui.Switch(c, &a.cfg.ReopenLast).Label(locales.MsgReopenTheLastFolderAtLaunch()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgSeeAsksBeforeClosingATabOrWindow())
			if ui.Switch(c, &a.cfg.ConfirmClose).Label(locales.MsgAskBeforeClosing()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgHiddenNames(), locales.MsgHideMatchingFilesAndFoldersInTheProject())
			if ui.TextInput(c, &a.cfg.HiddenNames).Label(locales.MsgHiddenNames()).Placeholder(".DS_Store").Width(200).Changed() {
				a.filter.forQuery = ""
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFileNesting(), locales.MsgFileNestingHint())
			nesting := 0
			switch a.cfg.FileNesting {
			case "full":
				nesting = 1
			case "off":
				nesting = 2
			}
			if ui.Segmented(c, &nesting, locales.MsgNestRelated(), locales.MsgNestFull(), locales.MsgOff()).Label(locales.MsgFileNesting()).Changed() {
				a.cfg.FileNesting = []string{"related", "full", "off"}[nesting]
				a.nestingSettingChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgExpandNestedFiles(), locales.MsgExpandNestedFilesHint())
			expanded := a.cfg.FileNestingExpanded()
			if ui.Switch(c, &expanded).Label(locales.MsgExpandNestedFiles()).Changed() {
				a.cfg.SetFileNestingExpand(expanded)
				a.nestingSettingChanged()
			}
		},
	)
	heading(c, locales.MsgShellCommand())
	a.shellCommandCard(c)
	heading(c, locales.MsgRecentFolders())
	card(c, func() {
		n := len(a.cfg.Recent)
		labeled(c, locales.MsgDRecentFolderS(n), locales.MsgShownOnTheWelcomeWindow())
		if ui.Button(c, locales.MsgClearRecents()).Disabled(n == 0).Clicked() {
			a.cfg.ClearRecent()
			a.settingsChanged()
		}
	})
	heading(c, locales.MsgStartup())
	card(c,
		func() {
			labeled(c, locales.MsgOpenAtLogin(), locales.MsgStartSeeWhenYouLogIn())
			open := s.openAtLogin()
			if ui.Switch(c, &open).Label(locales.MsgOpenAtLogin()).Changed() {
				if err := mygo.App.SetOpenAtLogin(open); err != nil {
					// Put the switch back where the system still is, and say
					// why the change did not take.
					s.loginKnown = false
					open = s.openAtLogin()
					a.fail(locales.MsgCouldNotChangeStartAtLogin() + err.Error())
				} else {
					s.loginKnown, s.loginOpen = true, open
					a.settingsChanged()
				}
			}
		},
	)
	heading(c, locales.MsgUpdates())
	card(c,
		func() {
			labeled(c, locales.MsgAutomaticChecks(), locales.MsgCheckForNewVersionsInTheBackground())
			auto := updater.AutomaticChecks()
			if ui.Switch(c, &auto).Label(locales.MsgAutomaticChecks()).Changed() {
				updater.SetAutomaticChecks(auto)
				a.settingsChanged()
			}
		},
	)
}

func sourceControlSettingsTitle() string {
	return locales.Catalog.Format(i18n.Locale(), "settingsSourceControl", nil)
}

func (a *App) sourceControlPane(c *ui.Context) {
	card(c,
		func() {
			settingHint(c, locales.MsgGitStatusInTheNavigator(), locales.MsgShowEachFileSStatusAndLineCounts())
			if ui.Switch(c, &a.cfg.GitStatus).Label(locales.MsgGitStatus()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.AutoDiscoverGitRepositories(), locales.AutoDiscoverGitRepositoriesDescription())
			if ui.Switch(c, &a.cfg.GitAutoDiscover).Label(locales.AutoDiscoverGitRepositories()).Changed() {
				a.gitAutoDiscoverSettingChanged()
			}
		},
		func() {
			settingHint(c, locales.AutoFetchGitRepositories(), locales.AutoFetchGitRepositoriesDescription())
			enabled := a.cfg.GitAutoFetchEnabled()
			ui.Switch(c, &enabled).Label(locales.AutoFetchGitRepositories()).OnClick(func() {
				a.cfg.SetGitAutoFetch(!a.cfg.GitAutoFetchEnabled())
				a.settingsChanged()
			})
		},
	)
	card(c,
		func() {
			labeled(c, locales.MsgDiffLayout(), locales.MsgShowDiffsInlineOrSideBySide())
			layout := 0
			if a.cfg.DiffLayout == "unified" || (a.cfg.DiffLayout == "" && a.cfg.DiffUnified) {
				layout = 1
			} else if a.cfg.DiffLayout == "split" {
				layout = 2
			}
			if ui.Segmented(c, &layout, locales.MsgAuto(), locales.MsgUnified(), locales.MsgSplit()).Label(locales.MsgDiffLayout()).Changed() {
				a.cfg.DiffLayout = []string{"auto", "unified", "split"}[layout]
				a.cfg.DiffUnified = a.cfg.DiffLayout == "unified"
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgShowUnchangedDiffLines(), locales.MsgShowUnchangedDiffLinesDescription())
			if ui.Switch(c, &a.cfg.DiffShowUnchanged).Label(locales.MsgShowUnchangedDiffLines()).Changed() {
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			}
		},
	)
}

// shellCommandCard is the install and uninstall of the see command, its
// outcome inline in the card besides the feedback the window carries.
// Its own method, not a line of generalPane, so tests can build it
// without the panes that need the running application.
func (a *App) shellCommandCard(c *ui.Context) {
	s := &a.settings
	card(c, func() {
		detail := "Install see in ~/.local/bin to open files and folders from a terminal. Add ~/.local/bin to your PATH if needed."
		if s.shellCommandMessage != "" {
			detail = s.shellCommandMessage
		}
		labeled(c, locales.MsgSeeCommand(), detail)
		ui.Button(c.Key("install-see"), locales.Install()).Label(locales.MsgInstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.installSee()
		})
		ui.Button(c.Key("uninstall-see"), locales.MsgUninstall()).Label(locales.MsgUninstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.uninstallSee()
		})
	})
}

func (a *App) initFontValues() {
	s := &a.settings
	if s.fontValuesSet {
		return
	}
	s.fontValuesSet = true
	s.fontSize = a.cfg.EditorFontSize()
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
func (a *App) languageWrapRow(item ui.ListRow, language string) {
	c := item.Context
	mode := 0
	if wrap, ok := a.cfg.SoftWrapByLanguage[language]; ok {
		if wrap {
			mode = 1
		} else {
			mode = 2
		}
	}
	ui.Row(c).FillWidth().MinHeight(32).Padding(3, 14).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, language).Grow(1).Shrink(1).SingleLine().Ellipsis("\u2026").MinWidth(0)
		if ui.Segmented(c, &mode,
			locales.Catalog.Format(i18n.Locale(), "msgWrapDefault", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapEnabled", nil),
			locales.Catalog.Format(i18n.Locale(), "msgWrapDisabled", nil),
		).Label(locales.MsgWrapLines() + ": " + language).Changed() {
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
		}
	})
}

func (a *App) editorPane(c *ui.Context) {
	s := &a.settings
	a.initFontValues()
	s.lineNumbers = a.cfg.LineNumbers
	heading(c, locales.EditorDisplay())
	card(c,
		func() {
			labeled(c, locales.MsgLineNumbers(), locales.MsgRelativeNumbersCountFromTheCaretSLine())
			if ui.Segmented(c, &s.lineNumbers, locales.MsgOn(), locales.MsgRelative(), locales.MsgOff()).Label(locales.MsgLineNumbers()).Changed() {
				a.cfg.LineNumbers = s.lineNumbers
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgWrapLines(), locales.MsgLongLinesWrapAtTheEditorSWidth())
			if ui.Switch(c, &a.cfg.SoftWrap).Label(locales.MsgWrapLines()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.ShowInvisibles(), locales.ShowInvisiblesDescription())
			if ui.Switch(c, &a.cfg.ShowInvisibles).Label(locales.ShowInvisibles()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.PageGuide(), locales.PageGuideDescription())
			column := a.cfg.PageGuideColumn()
			if s.pageGuideShown == 0 || s.pageGuideShown != column {
				s.pageGuideDraft, s.pageGuideShown = fmt.Sprint(column), column
			}
			field := ui.TextInput(c, &s.pageGuideDraft).Label(locales.PageGuideColumn()).Width(64).
				Disabled(!a.cfg.EditorShowPageGuide)
			apply := func(n int) {
				n = max(1, min(n, config.MaxPageGuideColumn))
				s.pageGuideDraft, s.pageGuideShown = fmt.Sprint(n), n
				if a.cfg.EditorPageGuide != n {
					a.cfg.EditorPageGuide = n
					a.settingsChanged()
				}
			}
			switch {
			case field.Changed():
				if n, err := strconv.Atoi(strings.TrimSpace(s.pageGuideDraft)); err == nil && n >= 1 && n <= config.MaxPageGuideColumn {
					if a.cfg.EditorPageGuide != n {
						s.pageGuideShown = n
						a.cfg.EditorPageGuide = n
						a.settingsChanged()
					}
				}
			case field.Shortcut(0, ui.KeyUp):
				apply(column + 1)
			case field.Shortcut(0, ui.KeyDown):
				apply(column - 1)
			}
			if !field.Focused() && s.pageGuideDraft != fmt.Sprint(column) {
				// What was typed and left, invalid, shows the value again.
				s.pageGuideDraft, s.pageGuideShown = fmt.Sprint(column), column
			}
			if ui.Switch(c, &a.cfg.EditorShowPageGuide).Label(locales.ShowPageGuide()).Changed() {
				a.settingsChanged()
			}
		},
	)
	heading(c, locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
	ui.Text(c, locales.Catalog.Format(i18n.Locale(), "msgLanguageSoftWrapDescription", nil)).FontSize(12).TextColor(theme.Of(c).Muted).Padding(0, 4, 0, 4)
	languages := softWrapLanguageNames()
	list := ui.Column(c).FillWidth().MaxHeight(280).Radius(10).Background(theme.Of(c).SettingsCard)
	list.Children(func() {
		ui.List(c, &s.softWrapList, len(languages)).ItemKey(func(i int) any { return languages[i] }).Grow(1).FillWidth().Label(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil)).Rows(func(item ui.ListRow) {
			a.languageWrapRow(item, languages[item.Index])
		})
	})
	heading(c, locales.MsgTypography())
	a.fontPreview(c, false)
	card(c,
		func() { a.fontPicker(c, false) },
		func() {
			labeled(c, locales.MsgFontSize(), locales.MsgTheEditorSFontSize())
			ui.Text(c, fmt.Sprintf("%g pt", s.fontSize)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &s.fontSize, 9, 28, 1).Label(locales.MsgFontSize()).Changed() {
				a.cfg.FontSize = s.fontSize
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFontWeight(), locales.MsgTheWeightOfRegularEditorText())
			weight := float64(a.cfg.EditorFontWeight)
			if weight == 0 {
				weight = 400
			}
			ui.Text(c, fmt.Sprintf("%g", weight)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &weight, 100, 900, 100).Label(locales.MsgEditorFontWeight()).Changed() {
				a.cfg.EditorFontWeight = int(weight)
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenEditorRows())
			height := a.cfg.EditorLineHeight
			if height == 0 {
				height = 1.5
			}
			ui.Text(c, fmt.Sprintf("%g", height)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &height, 1, 3, 0.1).Label(locales.MsgEditorLineHeight()).Changed() {
				a.cfg.EditorLineHeight = height
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.EditorNoLigatures
			ui.Switch(c, &enabled).Label(locales.MsgLigatures()).OnClick(func() { a.cfg.EditorNoLigatures = !enabled; a.applyEditorPrefsAll(); a.settingsChanged() })
		},
		func() {
			labeled(c, locales.MsgFontSmoothing(), locales.MsgDrawEditorTextWithAThickerStrokeOn())
			if ui.Switch(c, &a.cfg.EditorThicken).Label(locales.MsgFontSmoothing()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.editorFeaturesDraft == "" && len(a.cfg.EditorFontFeatures) > 0 {
				a.settings.editorFeaturesDraft = strings.Join(a.cfg.EditorFontFeatures, ", ")
			}
			if ui.TextInput(c, &a.settings.editorFeaturesDraft).Label(locales.MsgEditorFontFeatures()).Width(170).Changed() {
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
			}
		},
		func() {
			labeled(c, locales.MsgParameterHelp(), locales.MsgParameterHelpDescription())
			mode := a.cfg.ParameterHelp
			if mode == "" {
				mode = "trigger"
			}
			i := map[string]int{"always": 0, "trigger": 1, "off": 2}[mode]
			if ui.Segmented(c, &i, locales.MsgAlways(), locales.MsgOnTrigger(), locales.MsgOff()).Label(locales.MsgParameterHelp()).Changed() {
				a.cfg.ParameterHelp = []string{"always", "trigger", "off"}[i]
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.FoldImportsOnOpen(), locales.FoldImportsOnOpenDescription())
			if ui.Switch(c, &a.cfg.EditorFoldImports).Label(locales.FoldImportsOnOpen()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.RenderDocComments(), locales.RenderDocCommentsDescription())
			enabled := !a.cfg.HideDocComments
			if ui.Switch(c, &enabled).Label(locales.RenderDocComments()).Changed() {
				a.cfg.HideDocComments = !enabled
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.HighlightSymbolOccurrences(), locales.HighlightSymbolOccurrencesDescription())
			enabled := !a.cfg.HideSymbolHighlights
			ui.Switch(c, &enabled).Label(locales.HighlightSymbolOccurrences()).OnClick(func() {
				a.cfg.HideSymbolHighlights = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(c, locales.MsgQuickHelpInspector(), locales.MsgShowsDeclarationAndDocumentationForTheSymbolUnderTheCaret())
			if ui.Switch(c, &a.cfg.QuickHelpInspector).Label(locales.MsgQuickHelpInspector()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.ShowMinimap(), locales.MinimapDescription())
			enabled := !a.cfg.HideMinimap
			ui.Switch(c, &enabled).Label(locales.ShowMinimap()).OnClick(func() {
				a.cfg.HideMinimap = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(c, locales.ReadingPositionPin(), locales.ReadingPositionPinDescription())
			enabled := !a.cfg.HideReadingPin
			ui.Switch(c, &enabled).Label(locales.ReadingPositionPin()).OnClick(func() {
				a.cfg.HideReadingPin = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(c, logText("showInlineBlame"), logText("inlineBlameDescription"))
			enabled := !a.cfg.HideInlineBlame
			ui.Switch(c, &enabled).Label(logText("showInlineBlame")).OnClick(func() {
				a.cfg.HideInlineBlame = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(c, logText("showTypeHints"), logText("typeHintsDescription"))
			enabled := !a.cfg.HideTypeHints
			ui.Switch(c, &enabled).Label(logText("showTypeHints")).OnClick(func() {
				a.cfg.HideTypeHints = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(c, logText("showInlineDiagnostics"), logText("inlineDiagnosticsDescription"))
			enabled := !a.cfg.HideInlineDiagnostics
			ui.Switch(c, &enabled).Label(logText("showInlineDiagnostics")).OnClick(func() {
				a.cfg.HideInlineDiagnostics = !enabled
				a.settingsChanged()
			})
		},
	)
}

// settingHint keeps explanatory text within reach without expanding every switch row.
func settingHint(c *ui.Context, label, detail string) {
	ui.Row(c).Grow(1).Shrink(1).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Shrink(1)
		info := ui.ButtonBase(c).Size(22, 22).Center().Label(label + ": " + detail).Tooltip(detail)
		open := ui.Local(info, "open", func() bool { return false })
		info.OnClick(func() { *open = !*open }).Children(func() {
			symbolIcon(c, icons.Info, 14, theme.Of(c).Muted)
		})
		ui.Popover(c, info, open, func() { ui.Text(c, detail).MaxWidth(240).Padding(8, 10) })
	})
}

func (a *App) notificationsPane(c *ui.Context) {
	card(c,
		func() {
			settingHint(c, locales.MsgNotifyWhenWaiting(), locales.MsgNotifyWhenATerminalOrAgentNeedsYou())
			if ui.Switch(c, &a.cfg.NotifyWaiting).Label(locales.MsgNotifyWaiting()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgNotifyWhenDone(), locales.MsgNotifyWhenATaskFinishes())
			if ui.Switch(c, &a.cfg.NotifyDone).Label(locales.MsgNotifyDone()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgNotifyOnFailure(), locales.MsgNotifyWhenSomethingFails())
			if ui.Switch(c, &a.cfg.NotifyFailed).Label(locales.MsgNotifyFailed()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgPlaySound(), locales.MsgPlayASoundWithNotifications())
			if ui.Switch(c, &a.cfg.NotifySound).Label(locales.MsgPlaySound()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgDockBadge(), locales.MsgShowABadgeOnTheAppIcon())
			if ui.Switch(c, &a.cfg.DockBadge).Label(locales.MsgDockBadge()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgDockBounce(), locales.MsgBounceTheAppIconWhenNotifying())
			if ui.Switch(c, &a.cfg.BounceDock).Label(locales.MsgDockBounce()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(c, locales.MsgTestNotification(), locales.MsgSendATestNotification())
			if ui.Button(c, locales.MsgTest()).Clicked() {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: appName(), Body: "Test notification", Silent: !a.cfg.NotifySound})
				go func() { _ = n.Show() }()
			}
		},
	)
}

func (a *App) intelligencePane(c *ui.Context) {
	heading(c, locales.LanguageServers())
	ui.Text(c, locales.IntelligenceDescription()).FontSize(12).TextColor(theme.Of(c).Muted).Padding(0, 4, 4, 4)
	s := &a.settings
	goFind := s.toolFindFor("gopls", func() (string, error) { return findGopls(a.root) }, managedGoplsExists)
	tsFind := s.toolFindFor("typescript", func() (string, error) { return languages.FindTypeScript(a.root) }, languages.ManagedTypeScriptExists)
	clangFind := s.toolFindFor("clangd", func() (string, error) { return languages.FindClangd(a.root) }, func() bool { return false })
	swiftFind := s.toolFindFor("sourcekit-lsp", func() (string, error) { return languages.FindSourceKitLSP(a.root) }, func() bool { return false })
	cmakeFind := s.toolFindFor("cmake", func() (string, error) { return languages.FindCMakeServer(a.root) }, func() bool { return false })
	ui.Column(c).FillWidth().Radius(10).Background(theme.Of(c).SettingsCard).Padding(0, 14).Children(func() {
		a.toolRow(c.Key("go"), toolRow{
			id: "gopls", language: "Go", server: "gopls",
			path: goFind.path, findErr: goFind.err, state: a.lspState, serverErr: a.lspErr, retry: a.retryLSP,
			managed: goFind.managed, install: a.installManagedGopls, remove: a.removeManagedGopls,
			installLabel: locales.MsgInstallGopls(), removeLabel: locales.MsgRemoveManagedGopls(), hint: goplsInstallCommand(),
		})
		ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
		a.toolRow(c.Key("typescript"), toolRow{
			id: "typescript", language: "TypeScript & JavaScript", server: "tsrs",
			path: tsFind.path, findErr: tsFind.err, state: a.tsState, serverErr: a.tsErr, retry: a.retryTypeScriptLSP,
			managed: tsFind.managed, install: a.installManagedTypeScript, remove: a.removeManagedTypeScript,
			installLabel: locales.MsgInstallTypeScriptJavaScript(), removeLabel: locales.MsgRemoveManagedTypeScriptServer(),
			hint: "npm install -g tsrs@0.20.1-ts7.1.0-beta",
		})
		ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
		a.toolRow(c.Key("clangd"), toolRow{id: "clangd", language: "C / C++ / Objective-C", server: "clangd", path: clangFind.path, findErr: clangFind.err, state: a.clangState, serverErr: a.clangErr, retry: a.retryClangd, hint: "https://clangd.llvm.org/installation"})
		ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
		a.toolRow(c.Key("swift"), toolRow{id: "sourcekit-lsp", language: "Swift", server: "sourcekit-lsp", path: swiftFind.path, findErr: swiftFind.err, state: a.swiftState, serverErr: a.swiftErr, retry: a.retrySwiftLSP, hint: "https://www.swift.org/install/"})
		ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
		a.toolRow(c.Key("cmake"), toolRow{id: "cmake", language: "CMake", server: "cmake-language-server", path: cmakeFind.path, findErr: cmakeFind.err, state: a.cmakeState, serverErr: a.cmakeErr, retry: a.retryCMake, hint: "pip install cmake-language-server"})
		for i, spec := range a.customLSPSpecs {
			ui.Box(c).Height(1).FillWidth().Background(theme.Of(c).Separator)
			st := struct {
				state langserver.State
				err   error
			}{}
			if s, ok := a.customStates[i]; ok {
				st = s
			}
			idx := i
			customFind := s.toolFindFor("custom-"+spec.Name, func() (string, error) { return languages.FindConfigured(a.root, spec) }, func() bool { return false })
			a.toolRow(c.Key("custom-"+spec.Name), toolRow{
				id: spec.Name, language: customLanguageLabel(spec), server: spec.Name,
				path: customFind.path, findErr: customFind.err, state: st.state, serverErr: st.err,
				retry: func() { a.retryCustomLSP(idx) },
				hint:  strings.Join(spec.Command, " "),
			})
		}
	})
	heading(c, locales.TrustedFolders())
	ui.Text(c, locales.TrustedDescription()).FontSize(12).TextColor(theme.Of(c).Muted).Padding(0, 4, 4, 4)
	if len(a.cfg.Trusted) == 0 {
		card(c, func() {
			labeled(c, locales.NoTrustedFolders(), locales.TrustedHint())
		})
		return
	}
	var rows []func()
	for _, p := range a.cfg.Trusted {
		rows = append(rows, func() {
			folderGlyph(c, false, 18)
			labeled(c, filepath.Base(p), tildePath(p))
			if ui.Button(c, locales.Remove()).Label(locales.MsgRemoveTrustedFolder() + p).Clicked() {
				a.removeTrust(p)
			}
		})
	}
	card(c, rows...)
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
	managed              bool              // See's copy is there, even if it cannot run
	install              func(ui.Services) // installs See's copy
	remove               func(ui.Services) // removes See's copy
	installLabel         string            // what its Install button says, and is found by
	removeLabel          string            // what its Remove button is found by
	hint                 string            // how to install it without See
}

func (a *App) toolRow(c *ui.Context, r toolRow) {
	status, color := locales.Available(), theme.Of(c).Muted
	switch {
	case r.state == langserver.Failed:
		status, color = locales.Unavailable(), theme.Of(c).Err
	case r.state == langserver.Starting:
		status = locales.Starting()
	case r.state == langserver.Ready:
		status = locales.Running()
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		// The software may well be installed; it is where it is that
		// cannot run. Saying NotInstalled would send the user to
		// install what they have.
		status, color = locales.Denied(), theme.Of(c).Err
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
	ui.Column(c).FillWidth().Padding(12, 0).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).Gap(3).Children(func() {
				ui.Text(c, r.language).Bold().SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					dot := theme.Of(c).Muted
					if r.state == langserver.Ready {
						dot = c.Theme().Accent
					} else if r.state == langserver.Failed {
						dot = theme.Of(c).Err
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
					ui.Text(c, status).FontSize(12).TextColor(color).SingleLine().Shrink(0)
					ui.Text(c, "· "+detail).FontSize(12).TextColor(theme.Of(c).Muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				})
			})
			a.toolButtons(c, r)
		})
		a.toolNote(c, r)
	})
}

// toolButtons are the buttons at the end of a tool's row: that a job is
// running, or Install when the tool was not found, or Remove when See
// installed it.
func (a *App) toolButtons(c *ui.Context, r toolRow) {
	if a.serverJob && a.serverJobName == r.id {
		ui.Text(c, locales.Working()).FontSize(12).TextColor(theme.Of(c).Muted)
		return
	}
	services := c.Services()
	retry := func() {
		if r.state == langserver.Failed && ui.Button(c.Key("retry"), locales.Retry()).Label(locales.MsgRetry()+r.server).Clicked() {
			r.retry()
		}
	}
	switch {
	case r.managed:
		retry()
		ui.Button(c.Key("remove"), locales.Remove()).Label(r.removeLabel).OnClick(func() { r.remove(services) })
	case r.findErr != nil:
		if r.install != nil {
			ui.Button(c.Key("install"), locales.Install()).Label(r.installLabel).OnClick(func() { r.install(services) })
		}
		if r.hint != "" {
			label := locales.OtherWays()
			if a.settings.serverInstall == r.id {
				label = locales.Done()
			}
			if ui.Button(c.Key("ways"), label).Label(locales.MsgOtherWaysToInstall() + r.server).Clicked() {
				if a.settings.serverInstall == r.id {
					a.settings.serverInstall = ""
				} else {
					a.settings.serverInstall = r.id
				}
			}
		}
	default:
		retry()
	}
}

// toolNote shows why an installation failed, and how to install the tool
// without See.
func (a *App) toolNote(c *ui.Context, r toolRow) {
	if a.serverJobName == r.id && a.serverJobErr != "" {
		ui.Text(c, a.serverJobErr).FontSize(12).TextColor(theme.Of(c).Err)
	}
	if a.settings.serverInstall != r.id || r.findErr == nil || r.managed || r.hint == "" {
		return
	}
	ui.Column(c).FillWidth().Gap(6).Padding(2, 0, 2, 0).Children(func() {
		ui.Text(c, locales.InstallHint()).FontSize(12).TextColor(theme.Of(c).Muted)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, r.hint).FontSize(12).TextColor(theme.Of(c).Text).Grow(1).Shrink(1)
			services := c.Services()
			ui.Button(c.Key("copy"), locales.Copy()).Label(locales.MsgCopy() + r.server + locales.MsgInstallCommand()).OnClick(func() { services.WriteClipboard(r.hint) })
		})
	})
}

func (a *App) searchPane(c *ui.Context) {
	settingsSearchPreview(c)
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
	statusCard(c, icons.Search, ui.RGB(0xdd, 0x32, 0xb5), "ripgrep", status, func() { a.toolButtons(c, r) })
	a.toolNote(c, r)
	link := ui.ButtonBase(c).Row().FillWidth().Padding(10, 14).Radius(10).Gap(8).AlignItems(ui.Center).Label(locales.MsgWhatIsSearched())
	fill := theme.Of(c).SettingsCard
	if link.Hovered() {
		fill = fill.Mix(theme.Of(c).Text, 0.05)
	}
	link.Background(fill).OnClick(func() { a.settingsGo("search/scope") }).Children(func() {
		iconTile(c, icons.Search, ui.RGB(0xdd, 0x32, 0xb5), 20)
		ui.Text(c, locales.MsgWhatIsSearched()).Grow(1)
		symbolIcon(c, icons.Forward, 12, theme.Of(c).Muted)
	})
}

func (a *App) searchScopePane(c *ui.Context) {
	card(c, func() {
		labeled(c, locales.MsgOpenQuickly(), fmt.Sprintf(locales.MsgListsUpToDFilesByName(), maxQuickFiles))
	}, func() {
		ui.Text(c, ".gitignore").Grow(1)
		state := locales.MsgOff()
		if a.workspaceSettings.UseIgnoreFiles() {
			state = locales.MsgOn()
		}
		ui.Text(c, state).TextColor(theme.Of(c).Muted)
	})
	heading(c, locales.MsgIgnoredFolders())
	var rows []func()
	for _, name := range workspace.IgnoredNames() {
		rows = append(rows, func() { symbolIcon(c, icons.Folder, 16, theme.Of(c).Folder); ui.Text(c, name) })
	}
	card(c, rows...)
}

func (a *App) shortcutsPane(c *ui.Context) {
	rows := []struct{ what, mods, key string }{}
	for _, cmd := range commands() {
		rows = append(rows, struct{ what, mods, key string }{commandLabel(cmd.id), cmd.mods, cmd.key})
	}
	var fns []func()
	for _, r := range rows {
		fns = append(fns, func() {
			labeled(c, r.what, "")
			if r.key != "" {
				ui.Text(c, keyLabel(r.mods, r.key)).TextColor(theme.Of(c).Muted).Padding(2, 8).Radius(6).Background(theme.Of(c).Pill)
			}
		})
	}
	card(c, fns...)
}

func betaFeatureTitle(id string) string {
	if id == config.BetaMermaidPreview {
		return locales.BetaMermaidPreview()
	}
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
	if id == config.BetaMermaidPreview {
		return locales.BetaMermaidPreviewDescription()
	}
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
	if feature == config.BetaMermaidPreview && !a.cfg.BetaEnabled(feature) {
		a.revertMermaidPreviews()
	}
	if feature == config.BetaSidebarVibrancy {
		a.vibrancySettingChanged()
		return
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

func (a *App) betaSettingControl(c *ui.Context, feature string, setting config.BetaSettingInfo) {
	label := betaSettingTitle(feature, setting.Key)
	labeled(c, label, betaSettingDescription(feature, setting.Key))
	switch setting.Kind {
	case config.BetaBoolSetting:
		value := a.cfg.BetaBool(feature, setting.Key)
		ui.Switch(c, &value).Label(label).OnClick(func() {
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
		if ui.Segmented(c, &index, labels...).Label(label).Changed() {
			if a.cfg.SetBetaSetting(feature, setting.Key, setting.Choices[index]) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaStringSetting:
		draft := a.betaDraft(feature, setting.Key, a.cfg.BetaString(feature, setting.Key))
		if ui.TextInput(c, draft).Label(label).Width(170).Changed() {
			if a.cfg.SetBetaSetting(feature, setting.Key, *draft) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaNumberSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.FormatFloat(a.cfg.BetaNumber(feature, setting.Key), 'f', -1, 64))
		if ui.TextInput(c, draft).Label(label).Width(110).Changed() {
			if value, err := strconv.ParseFloat(strings.TrimSpace(*draft), 64); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaIntSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.Itoa(a.cfg.BetaInt(feature, setting.Key)))
		if ui.TextInput(c, draft).Label(label).Width(110).Changed() {
			if value, err := strconv.Atoi(strings.TrimSpace(*draft)); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		}
	}
}

func (a *App) betaPane(c *ui.Context) {
	features := config.ActiveBetaFeatures()
	ui.Text(c, locales.BetaFeaturesDescription()).FontSize(12).TextColor(theme.Of(c).Muted).Padding(14, 4, 2, 4)
	for _, feature := range features {
		heading(c, betaFeatureTitle(feature.ID))
		rows := []func(){func() {
			labeled(c, betaFeatureTitle(feature.ID), betaFeatureDescription(feature.ID))
			enabled := a.cfg.BetaEnabled(feature.ID)
			ui.Switch(c, &enabled).Label(betaFeatureTitle(feature.ID)).OnClick(func() {
				if a.cfg.SetBetaEnabled(feature.ID, enabled) {
					a.betaSettingChanged(feature.ID)
				}
			})
		}}
		if a.cfg.BetaEnabled(feature.ID) {
			for _, setting := range feature.Settings {
				rows = append(rows, func() { a.betaSettingControl(c, feature.ID, setting) })
			}
		}
		card(c, rows...)
	}
}

func (a *App) openSettingsConfig(path string) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := a.cfg.Save(); err != nil {
			a.fail(locales.MsgCouldNotSaveSettings() + err.Error())
			return
		}
	}
	if d := a.openFile(path, nil); d != nil {
		a.showWelcome = false
		a.host.FocusWorkspace()
	}
}

func (a *App) advancedPane(c *ui.Context) {
	path := a.cfg.Path()
	card(c,
		func() { a.devSettingRow(c) },
		func() {
			labeled(c, locales.MsgConfigFile(), locales.MsgOpenSeeSConfigurationFile())
			if ui.Button(c, locales.MsgOpen()).Disabled(path == "").Clicked() {
				a.openSettingsConfig(path)
			}
			ui.Text(c, path).TextColor(theme.Of(c).Muted).FontSize(12)
		},
		func() {
			labeled(c, locales.MsgDataFolder(), "")
			if path != "" {
				ui.Text(c, filepath.Dir(path)).TextColor(theme.Of(c).Muted).FontSize(12)
			}
		},
		func() {
			labeled(c, locales.MsgResetSettings(), locales.MsgResetAllSettingsToTheirDefaults())
			if ui.Button(c, locales.MsgReset()).Clicked() {
				if err := a.cfg.SetWakaTimeKey(""); err != nil {
					a.fail(locales.WakaTimeSaveFailed())
					return
				}
				a.wakaTime.configure("")
				a.settings.wakaLoaded = false
				def := config.Load("")
				def.SetPath(a.cfg.Path())
				def.SavedFindQueries = a.cfg.SavedFindQueries
				*a.cfg = *def
				a.settings.betaDrafts = nil
				refreshIconThemes(a.cfg, runtime.GOOS)
				a.applyEditorPrefsAcrossWindows()
				a.vibrancySettingChanged()
			}
		},
	)
}

func (a *App) aboutPane(c *ui.Context) {
	ui.Column(c).FillWidth().Padding(24, 0).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Image(c, appIcon()).Size(96, 96)
		ui.Text(c, appName()).FontSize(20).Bold()
		ui.Text(c, a.versionLabel()).TextColor(theme.Of(c).Muted)
		ui.Text(c, locales.MsgFastFocusedReadingOfSourceCodeDrawnNatively()).FontSize(12).TextColor(theme.Of(c).Muted)
	})
	if a.root != "" {
		card(c, func() { labeled(c, locales.MsgFolderOpen(), tildePath(a.root)) })
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (a *App) terminalPane(c *ui.Context) {
	s := &a.settings
	a.initFontValues()
	statusCard(c, icons.Terminal, ui.RGB(0x2c, 0x2c, 0x2e), shellName(),
		"Terminals run your login shell in the open folder, with Ghostty's emulator.", nil)
	a.cfg.ExternalTerminal = externalTerminalName(a.cfg.ExternalTerminal)
	heading(c, locales.MsgExternalTerminal())
	rows := []func(){func() {
		labeled(c, locales.MsgTerminalApp(), locales.MsgOpenTheCurrentFolderWith()+keyLabel("Cmd+Shift+", "C")+".")
		a.externalTerminalPicker(c)
	}}
	if a.cfg.ExternalTerminal == "Custom App" {
		rows = append(rows, func() {
			labeled(c, locales.MsgAppPath(), locales.MsgPathToATerminalApplicationThatCanOpen())
			ui.TextInput(c, &a.cfg.ExternalTerminalPath).Label(locales.MsgExternalTerminalAppPath()).Placeholder("/Applications/Terminal.app").Width(200).OnChange(func() {
				delete(a.settings.terminalIcons, "Custom App")
				a.settingsChanged()
				if strings.HasSuffix(strings.ToLower(a.cfg.ExternalTerminalPath), ".app") {
					a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
				}
			}).OnSubmit(func() {
				a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
			})
			if ui.Button(c, locales.MsgChoose()).Clicked() {
				a.host.PickTerminalApp()
			}
		})
	}
	card(c, rows...)
	heading(c, locales.MsgTypography())
	a.fontPreview(c, true)
	card(c,
		func() { a.fontPicker(c, true) },
		func() {
			labeled(c, locales.MsgFontSize(), locales.MsgTheTerminalFontSize())
			ui.Text(c, fmt.Sprintf("%g pt", s.termFontSize)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &s.termFontSize, 9, 28, 1).Label(locales.MsgTerminalFontSize()).Changed() {
				a.cfg.TermFontSize = s.termFontSize
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFallbackFonts(), locales.MsgCommaSeparatedFamiliesUsedForMissingCharacters())
			if ui.TextInput(c, &a.cfg.TermFontFallback).Label(locales.MsgFallbackFonts()).Placeholder(locales.MsgSystemFallback()).Width(170).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFontWeight(), locales.MsgTheWeightOfRegularTerminalText())
			weight := &s.termWeight
			ui.Text(c, fmt.Sprintf("%g", *weight)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, weight, 100, 900, 100).Label(locales.MsgTerminalFontWeight()).Changed() {
				a.cfg.TermFontWeight = int(*weight)
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgFontSmoothing(), locales.MsgDrawTerminalTextWithAThickerStrokeOn())
			if ui.Switch(c, &a.cfg.TermThicken).Label(locales.MsgFontSmoothing()).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.TermNoLigatures
			ui.Switch(c, &enabled).Label(locales.MsgLigatures()).OnClick(func() { a.cfg.TermNoLigatures = !enabled; a.applyTerminalPrefs(); a.settingsChanged() })
		},
		func() {
			labeled(c, locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.termFeaturesDraft == "" && len(a.cfg.TermFontFeatures) > 0 {
				a.settings.termFeaturesDraft = strings.Join(a.cfg.TermFontFeatures, ", ")
			}
			if ui.TextInput(c, &a.settings.termFeaturesDraft).Label(locales.MsgTerminalFontFeatures()).Width(170).Changed() {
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
			}
		},
		func() {
			labeled(c, locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenTerminalRows())
			height := &s.termHeight
			ui.Text(c, fmt.Sprintf("%g %%", *height)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, height, -20, 100, 5).Label(locales.MsgTerminalLineHeight()).Changed() {
				a.cfg.TermLineHeight = *height
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
	)
	heading(c, locales.MsgBehavior())
	card(c,
		func() {
			labeled(c, locales.MsgCopyOnSelect(), locales.MsgSelectingTextCopiesItToTheClipboardAs())
			if ui.Switch(c, &a.cfg.TermCopyOnSelect).Label(locales.MsgCopyOnSelect()).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgCursor(), locales.MsgTheShapeOfTheTerminalCursor())
			cursor := 0
			switch a.cfg.TermCursor {
			case "bar":
				cursor = 1
			case "underline":
				cursor = 2
			}
			if ui.Segmented(c, &cursor, locales.MsgBlock(), locales.MsgBar(), locales.MsgUnderline()).Label(locales.MsgCursor()).Changed() {
				a.cfg.TermCursor = []string{"block", "bar", "underline"}[cursor]
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgCursorBlink(), locales.MsgLetTheCursorBlink())
			enabled := !a.cfg.TermCursorNoBlink
			if ui.Switch(c, &enabled).Label(locales.MsgCursorBlink()).Changed() {
				a.cfg.TermCursorNoBlink = !enabled
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgOptionAsAlt(), locales.MsgMakeOptionTheAltMetaKeyOnMacOS())
			if ui.Switch(c, &a.cfg.TermOptionAsAlt).Label(locales.MsgOptionAsAlt()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgRightClick(), locales.MsgWhatASecondaryClickDoes())
			rc := 0
			switch a.cfg.TermRightClick {
			case "paste":
				rc = 1
			case "copyOrPaste":
				rc = 2
			}
			if ui.Segmented(c, &rc, locales.MsgMenu(), locales.MsgPaste(), locales.MsgCopyPaste()).Label(locales.MsgRightClick()).Changed() {
				a.cfg.TermRightClick = []string{"menu", "paste", "copyOrPaste"}[rc]
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgClipboardRead(), locales.MsgWhetherProgramsMayReadTheClipboard())
			cb := 0
			switch a.cfg.TermClipboard {
			case "allow":
				cb = 1
			case "deny":
				cb = 2
			}
			if ui.Segmented(c, &cb, locales.MsgAsk(), locales.MsgAllow(), locales.MsgDeny()).Label(locales.MsgClipboard()).Changed() {
				a.cfg.TermClipboard = []string{"ask", "allow", "deny"}[cb]
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgDimUnfocused(), locales.MsgFadeTerminalsThatDoNotHaveTheFocus())
			if ui.Switch(c, &a.cfg.TermDimUnfocused).Label(locales.MsgDimUnfocused()).Changed() {
				a.settingsChanged()
			}
		},
	)
	heading(c, locales.MsgScrolling())
	card(c,
		func() {
			labeled(c, locales.MsgWheelScroll(), locales.MsgRowsAMouseWheelNotchScrolls())
			if s.termWheelRows == 0 {
				s.termWheelRows = a.cfg.TermScrollDiscrete
				if s.termWheelRows == 0 {
					s.termWheelRows = 3
				}
			}
			ui.Text(c, fmt.Sprintf("%g", s.termWheelRows)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &s.termWheelRows, 1, 10, 1).Label(locales.MsgWheelScroll()).Changed() {
				a.cfg.TermScrollDiscrete = s.termWheelRows
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgTrackpadScroll(), locales.MsgMultiplierForTrackpadScrolling())
			if s.termTrackpadScale == 0 {
				s.termTrackpadScale = a.cfg.TermScrollPrecision
				if s.termTrackpadScale == 0 {
					s.termTrackpadScale = 1
				}
			}
			ui.Text(c, fmt.Sprintf("%g", s.termTrackpadScale)).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &s.termTrackpadScale, 0.25, 3, 0.25).Label(locales.MsgTrackpadScroll()).Changed() {
				a.cfg.TermScrollPrecision = s.termTrackpadScale
				a.settingsChanged()
			}
		},
	)
	heading(c, locales.MsgShell())
	card(c,
		func() {
			labeled(c, locales.MsgShell(), locales.MsgTheShellTerminalsRun())
			if ui.TextInput(c, &a.cfg.TermShell).Label(locales.MsgTerminalShell()).Placeholder(locales.MsgLoginShell()).Width(200).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgScrollback(), locales.MsgMegabytesOfOutputKeptAboveTheScreen())
			v := float64(a.cfg.TermScrollback)
			if v == 0 {
				v = 4
			}
			ui.Text(c, fmt.Sprintf("%d MB", int(v))).TextColor(theme.Of(c).Muted)
			if ui.Stepper(c, &v, 0, 64, 1).Label(locales.MsgScrollback()).Changed() {
				a.cfg.TermScrollback = int(v)
				a.settingsChanged()
			}
		},
		func() {
			labeled(c, locales.MsgEnvironment(), locales.MsgExtraEnvironmentVariablesKEYValue())
			for i, kv := range a.cfg.TermEnv {
				idx := i
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, kv).FontSize(12).Grow(1).SingleLine().Ellipsis("…").MinWidth(0)
					if ui.Button(c, locales.Remove()).Label(locales.MsgRemove() + kv).Clicked() {
						a.cfg.TermEnv = slices.Delete(slices.Clone(a.cfg.TermEnv), idx, idx+1)
						a.settingsChanged()
					}
				})
			}
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if ui.TextInput(c, &a.settings.envDraft).Label(locales.MsgEnvironmentVariable()).Placeholder("KEY=value").Width(200).Changed() {
				}
				if ui.Button(c, locales.MsgAdd()).Clicked() {
					if kv := strings.TrimSpace(a.settings.envDraft); strings.Contains(kv, "=") {
						a.cfg.TermEnv = append(slices.Clone(a.cfg.TermEnv), kv)
						a.settings.envDraft = ""
						a.settingsChanged()
					}
				}
			})
		},
	)
}

func (a *App) externalTerminalPicker(c *ui.Context) {
	t := c.Theme()
	sel := ui.SelectBase(c, &a.cfg.ExternalTerminal)
	label := func(name string) {
		if icon := a.settings.terminalIcons[name]; icon != nil {
			ui.Image(c, icon).Size(18, 18).Shrink(0)
		} else {
			symbolIcon(c, icons.Terminal, 18, theme.Of(c).Muted).Shrink(0)
		}
		display := name
		if name == "Custom App" && a.cfg.ExternalTerminalPath != "" {
			display = strings.TrimSuffix(filepath.Base(a.cfg.ExternalTerminalPath), ".app")
		}
		ui.Text(c, display).SingleLine().Ellipsis("…")
	}
	sel.Trigger.Label(locales.MsgExternalTerminalApp()).Gap(8).Padding(6, 10).Radius(8).Background(t.Surface).Border(1, t.Border).AlignItems(ui.Center).Children(func() {
		label(a.cfg.ExternalTerminal)
		symbolIcon(c, icons.Chevron, 10, theme.Of(c).Muted)
	})
	sel.Trigger.OnChange(a.settingsChanged)
	sel.Popup(func(panel ui.Element) {
		panel.Padding(4).Radius(10).Material(popoverGlass()).Border(1, t.Border).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.15))
		for _, name := range externalTerminalNames {
			item := sel.Item(name).Gap(8).Padding(6, 10).Radius(6).AlignItems(ui.Center)
			if item.Highlighted() {
				item.Background(t.Accent).TextColor(t.AccentText)
			}
			item.Children(func() { label(name) })
		}
	})
}
