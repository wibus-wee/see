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
	"see/internal/theme"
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
			{"beta", locales.BetaFeatures, icons.Flask, style.RGB(0xff, 0x2d, 0x92), "beta experimental unfinished vibrancy material glass sidebar multi-root workspace folders terminal panel 测试 实验 边栏 毛玻璃 材质 多根 工作区 文件夹 终端 面板"},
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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
func (a *App) settingsView() {
	c := ui.Current()
	a.applyAppearance()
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
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if c.Vibrancy() {
		c.Root().Style(style.Background(style.Transparent))
	} else {
		// TODO(mygo 1.0): .Background(theme.Of().Settings) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		c.Root().Style(style.Background(theme.Of().Settings))
	}
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		a.host.CloseSettings()
	})
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	bar := c.TitleBar()
	a.feedbackView()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		// TODO(mygo 1.0): .Padding(max(bar.Height, 40)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		side := ui.Column().Style(style.Width(204), style.NoShrink(true), style.Padding(max(bar.Height, 40), 8, 10, 8)).DragWindow()
		side.Children(func() { a.settingsSidebar() })
		// TODO(mygo 1.0): .BorderColor(theme.Of().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		content := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.BorderColor(theme.Of().Hairline), style.BorderWidth(0, 0, 0, 1))
		content.Children(func() { a.settingsContent(bar) })
	})
}

func (a *App) settingsSidebar() {
	c := ui.Current()
	s := &a.settings
	q := strings.TrimSpace(s.query)
	ui.ScrollView().Key("settings-sections").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		list := ui.Column().Style(style.Width(style.Fill), style.Gap(1))
		// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
		previousPane := ui.Local(list, "sidebar-selection", func() string { return "" })
		list.Children(func() {
			last := ""
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for section, p := range a.visibleSettings(q) {
				if section != last {
					// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(section).Style(style.FontSize(11), style.TextColor(theme.Of().Muted), style.Padding(9, 7, 3, 7))
					last = section
				}
				chosen := s.sectionPane() == p.id
				title := p.title()
				// TODO(mygo 1.0): sidebarRow no longer takes a context: give the key to the element it makes with .Key
				row := sidebarRow(chosen, title, func() { a.settingsGo(p.id) })
				if chosen && *previousPane != s.pane {
					// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
					row.ScrollIntoView()
				}
				row.Children(func() {
					p.badge(20)
					// TODO(mygo 1.0): .TextColor(theme.Of().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(title).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.TextColor(theme.Of().Text))
				})
			}
			*previousPane = s.pane
			if last == "" {
				ui.Column().Style(style.Width(style.Fill), style.Padding(24, 8), style.Gap(4), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgNoResults()).Style(style.FontWeight(style.Bold), style.TextColor(theme.Of().Muted))
					// TODO(mygo 1.0): .TextColor(theme.Of().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgFor()+strings.TrimSpace(s.query)+"”").Style(style.FontSize(11), style.TextColor(theme.Of().Dim), style.SingleLine(true), style.Ellipsis("…"))
				})
			}
		})
	})
	// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep s.query in a *ui.Signal and pass it
	ui.SearchField(&s.query).Placeholder(locales.Search()).Label(locales.MsgSearchSettings()).Style(style.Width(style.Fill), style.Height(28), style.Radius(14), style.Margin(8, 0, 0, 0))
	// Up and Down go from pane to pane, as in System Settings, unless
	// something else takes them, as a field being typed in.
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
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

func sidebarRow(chosen bool, label string, fn func()) ui.Element {
	row := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Justify(style.Start), style.Width(style.Fill), style.Padding(5, 7), style.Gap(8), style.Radius(7), style.Align(style.Center), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Label(label).Role(ui.RoleRow).AccessSelected(chosen)

	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case chosen:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(theme.Of().SelectedRow)
	case row.Pressed():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(theme.Of().Pill.Mix(theme.Of().Text, 0.08))
	case row.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(theme.Of().Pill)
	}
	row.OnClick(fn)
	return row
}

// iconTile draws an icon white on a rounded tile of color, as System
// Settings' panes have them: lit from above, with a fine rim and shadow.
func iconTile(icon *ui.SVG, color style.Color, size float32) {
	// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{From: color.Mix(style.RGB(0xff, 0xff, 0xff), 0.22), To: color.Mix(style.RGB(0, 0, 0), 0.06), Angle: 180}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, ui.GradientFill(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.26), style.Align(style.Center), style.Justify(style.Center), ui.GradientFill(ui.LinearGradient{From: color.Mix(style.RGB(0xff, 0xff, 0xff), 0.22), To: color.Mix(style.RGB(0, 0, 0), 0.06), Angle: 180}), style.Shadow(style.BoxShadow{X: 0, Y: 0.5, Blur: 0, Spread: 0, Color: style.RGBA(0xff, 0xff, 0xff, 0.28), Inset: true}, style.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Spread: 0, Color: style.RGBA(0, 0, 0, 0.22)})).
		Children(func() { symbolIcon(icon, size*0.62, style.RGB(0xff, 0xff, 0xff)) })
}

func (a *App) versionLabel() string {
	if a.version == "" {
		return locales.Settings()
	}
	return locales.MsgVersion() + a.version
}

func (a *App) settingsContent(bar ui.TitleBar) {
	s := &a.settings
	title := appName()
	var pane settingsPane
	for _, p := range a.visibleSettings("") {
		if p.id == s.sectionPane() {
			title, pane = p.title(), p
			break
		}
	}
	// TODO(mygo 1.0): .Height(max(bar.Height, settingsBarHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Height(max(bar.Height, settingsBarHeight)), style.Padding(0, 16), style.Gap(8), style.Align(style.Center)).DragWindow().Children(func() {
		pane.badge(23)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.pane == "search/scope" {
			ui.ButtonBase().Label(title).OnClick(func() {
				if len(s.back) > 0 && s.back[len(s.back)-1] == "search" {
					s.goBack()
				} else {
					a.settingsGo("search")
				}
			}).Children(func() {
				// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(title).Style(style.TextColor(theme.Of().Muted))
			})
			symbolIcon(icons.Forward, 12, theme.Of().Muted)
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
		})
	})
	// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
	enter := ui.Motion{Opacity: 0.5, X: 24 * float32(s.motionDir)}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
	ui.ScrollView().Key(s.pane).Style(style.Grow(1), style.Width(style.Fill)).Transition(ui.ElementTransition{Colors: true, Enter: &enter, Duration: 180 * time.Millisecond}).Children(func() {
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
}

// ----- Groups and rows -----

// card is a rounded group of settings; its rows are divided by lines.
func card(rows ...func()) {
	// TODO(mygo 1.0): .Background(theme.Of().SettingsCard) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(theme.Of().SettingsCard), style.Padding(0, 14)).Children(func() {
		for i, row := range rows {
			if i > 0 {
				// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
			}
			ui.Row().Key(i).Style(style.Width(style.Fill), style.MinHeight(38), style.Padding(6, 0), style.Gap(12), style.Align(style.Center)).Children(row)
		}
	})
}

// heading heads a group, as System Settings' section titles.
func heading(s string) {
	// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(s).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.Padding(6, 4, 0, 4))
}

// labeled is a row's label and its description, which take the room
// before its control.
func labeled(label, detail string) {
	ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
		ui.Text(label)
		if detail != "" {
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
		}
	})
}

// statusCard is a card with a tile, a name, a status, and an action, as
// the server's at the top of the picture this follows.
func statusCard(icon *ui.SVG, tile style.Color, name, status string, action func()) {
	// TODO(mygo 1.0): .Background(theme.Of().SettingsCard) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Radius(10), style.Background(theme.Of().SettingsCard), style.Padding(12, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		iconTile(icon, tile, 38)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(name).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
		})
		if action != nil {
			action()
		}
	})
}

// ----- Panes -----

func (a *App) wakaTimePane() {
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
	card(func() {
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
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(locales.WakaTimeKey())
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hint).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
		})
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.wakaDraft in a *ui.Signal and pass it
		ui.TextInput(&s.wakaDraft).Password(true).Label(locales.WakaTimeKey()).Style(style.Width(160))
		ui.Button(locales.MsgSave()).Key("save-wakatime").OnClick(func() {
			key := strings.TrimSpace(s.wakaDraft)
			s.wakaSaveFailed = a.cfg.SetWakaTimeKey(key) != nil
			if !s.wakaSaveFailed {
				s.wakaDraft = key
				a.wakaTime.configure(key)
			}
		})
	})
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
				}
				s.languageChoiceSet = true
			}
			labeled(locales.Language(), locales.LanguageDescription())
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep s.languageChoice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&s.languageChoice, locales.System(), "English", "简体中文").Label(locales.Language()).Changed() {
				a.cfg.Language = []string{"", "en", "zh-Hans"}[s.languageChoice]
				mygo.App.SetLocale(a.cfg.Language)
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgReopenTheLastFolderAtLaunch(), locales.MsgOtherwiseTheWelcomeWindowShowsWithTheFolders())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.ReopenLast in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.ReopenLast).Label(locales.MsgReopenTheLastFolderAtLaunch()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgAskBeforeClosingUnsavedFiles(), locales.MsgSeeAsksBeforeClosingATabOrWindow())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.ConfirmClose in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.ConfirmClose).Label(locales.MsgAskBeforeClosing()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgHiddenNames(), locales.MsgHideMatchingFilesAndFoldersInTheProject())
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.cfg.HiddenNames in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&a.cfg.HiddenNames).Placeholder(".DS_Store").Label(locales.MsgHiddenNames()).Style(style.Width(200)).Changed() {
				a.filter.forQuery = ""
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep nesting in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&nesting, locales.MsgNestRelated(), locales.MsgNestFull(), locales.MsgOff()).Label(locales.MsgFileNesting()).Changed() {
				a.cfg.FileNesting = []string{"related", "full", "off"}[nesting]
				a.nestingSettingChanged()
			}
		},
		func() {
			settingHint(locales.MsgExpandNestedFiles(), locales.MsgExpandNestedFilesHint())
			expanded := a.cfg.FileNestingExpanded()
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep expanded in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&expanded).Label(locales.MsgExpandNestedFiles()).Changed() {
				a.cfg.SetFileNestingExpand(expanded)
				a.nestingSettingChanged()
			}
		},
	)
	heading(locales.MsgShellCommand())
	a.shellCommandCard()
	heading(locales.MsgRecentFolders())
	card(func() {
		n := len(a.cfg.Recent)
		labeled(locales.MsgDRecentFolderS(n), locales.MsgShownOnTheWelcomeWindow())
		ui.Button(locales.MsgClearRecents()).Disabled(n == 0).OnClick(func() {
			a.cfg.ClearRecent()
			a.settingsChanged()
		})
	})
	heading(locales.MsgStartup())
	card(
		func() {
			labeled(locales.MsgOpenAtLogin(), locales.MsgStartSeeWhenYouLogIn())
			open := s.openAtLogin()
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&open).Label(locales.MsgOpenAtLogin()).Changed() {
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
	heading(locales.MsgUpdates())
	card(
		func() {
			labeled(locales.MsgAutomaticChecks(), locales.MsgCheckForNewVersionsInTheBackground())
			auto := updater.AutomaticChecks()
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep auto in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&auto).Label(locales.MsgAutomaticChecks()).Changed() {
				updater.SetAutomaticChecks(auto)
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.GitStatus in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.GitStatus).Label(locales.MsgGitStatus()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.AutoDiscoverGitRepositories(), locales.AutoDiscoverGitRepositoriesDescription())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.GitAutoDiscover in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.GitAutoDiscover).Label(locales.AutoDiscoverGitRepositories()).Changed() {
				a.gitAutoDiscoverSettingChanged()
			}
		},
		func() {
			settingHint(locales.AutoFetchGitRepositories(), locales.AutoFetchGitRepositoriesDescription())
			enabled := a.cfg.GitAutoFetchEnabled()
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.AutoFetchGitRepositories()).OnClick(func() {
				a.cfg.SetGitAutoFetch(!a.cfg.GitAutoFetchEnabled())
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
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep layout in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&layout, locales.MsgAuto(), locales.MsgUnified(), locales.MsgSplit()).Label(locales.MsgDiffLayout()).Changed() {
				a.cfg.DiffLayout = []string{"auto", "unified", "split"}[layout]
				a.cfg.DiffUnified = a.cfg.DiffLayout == "unified"
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgShowUnchangedDiffLines(), locales.MsgShowUnchangedDiffLinesDescription())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.DiffShowUnchanged in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.DiffShowUnchanged).Label(locales.MsgShowUnchangedDiffLines()).Changed() {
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
func (a *App) shellCommandCard() {
	s := &a.settings
	card(func() {
		detail := "Install see in ~/.local/bin to open files and folders from a terminal. Add ~/.local/bin to your PATH if needed."
		if s.shellCommandMessage != "" {
			detail = s.shellCommandMessage
		}
		labeled(locales.MsgSeeCommand(), detail)
		ui.Button(locales.Install()).Key("install-see").Label(locales.MsgInstallSeeCommand()).OnClick(func() {
			s.shellCommandMessage = a.installSee()
		})
		ui.Button(locales.MsgUninstall()).Key("uninstall-see").Label(locales.MsgUninstallSeeCommand()).OnClick(func() {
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
	ui.Row(c).Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(3, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(c, language).Style(style.Grow(1), style.Shrink(1), style.SingleLine(true), style.Ellipsis("\u2026"), style.MinWidth(0))
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep mode in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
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

func (a *App) editorPane() {
	s := &a.settings
	a.initFontValues()
	s.lineNumbers = a.cfg.LineNumbers
	heading(locales.EditorDisplay())
	card(
		func() {
			labeled(locales.MsgLineNumbers(), locales.MsgRelativeNumbersCountFromTheCaretSLine())
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep s.lineNumbers in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&s.lineNumbers, locales.MsgOn(), locales.MsgRelative(), locales.MsgOff()).Label(locales.MsgLineNumbers()).Changed() {
				a.cfg.LineNumbers = s.lineNumbers
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgWrapLines(), locales.MsgLongLinesWrapAtTheEditorSWidth())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.SoftWrap in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.SoftWrap).Label(locales.MsgWrapLines()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.ShowInvisibles(), locales.ShowInvisiblesDescription())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.ShowInvisibles in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.ShowInvisibles).Label(locales.ShowInvisibles()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.PageGuide(), locales.PageGuideDescription())
			column := a.cfg.PageGuideColumn()
			if s.pageGuideShown == 0 || s.pageGuideShown != column {
				s.pageGuideDraft, s.pageGuideShown = fmt.Sprint(column), column
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.pageGuideDraft in a *ui.Signal and pass it
			field := ui.TextInput(&s.pageGuideDraft).Label(locales.PageGuideColumn()).Style(style.Width(64)).
				Disabled(!a.cfg.EditorShowPageGuide)
			apply := func(n int) {
				n = max(1, min(n, config.MaxPageGuideColumn))
				s.pageGuideDraft, s.pageGuideShown = fmt.Sprint(n), n
				if a.cfg.EditorPageGuide != n {
					a.cfg.EditorPageGuide = n
					a.settingsChanged()
				}
			}
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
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
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.EditorShowPageGuide in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.EditorShowPageGuide).Label(locales.ShowPageGuide()).Changed() {
				a.settingsChanged()
			}
		},
	)
	heading(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil))
	// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.Catalog.Format(i18n.Locale(), "msgLanguageSoftWrapDescription", nil)).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.Padding(0, 4, 0, 4))
	languages := softWrapLanguageNames()
	// TODO(mygo 1.0): .Background(theme.Of().SettingsCard) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	list := ui.Column().Style(style.Width(style.Fill), style.MaxHeight(280), style.Radius(10), style.Background(theme.Of().SettingsCard))
	list.Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
		// TODO(mygo 1.0): ItemKey is gone: a collection's key is its second argument (ui.List(items, key, row))
		ui.List(&s.softWrapList, len(languages)).ItemKey(func(i int) any { return languages[i] }).Style(style.Grow(1), style.Width(style.Fill)).Label(locales.Catalog.Format(i18n.Locale(), "msgWrapLinesByLanguage", nil)).Rows(func(item ui.ListRow) {
			a.languageWrapRow(item, languages[item.Index])
		})
	})
	heading(locales.MsgTypography())
	a.fontPreview(false)
	card(
		func() { a.fontPicker(false) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheEditorSFontSize())
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g pt", s.fontSize).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep s.fontSize in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&s.fontSize, 9, 28, 1).Label(locales.MsgFontSize()).Changed() {
				a.cfg.FontSize = s.fontSize
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularEditorText())
			weight := float64(a.cfg.EditorFontWeight)
			if weight == 0 {
				weight = 400
			}
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g", weight).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep weight in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&weight, 100, 900, 100).Label(locales.MsgEditorFontWeight()).Changed() {
				a.cfg.EditorFontWeight = int(weight)
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenEditorRows())
			height := a.cfg.EditorLineHeight
			if height == 0 {
				height = 1.5
			}
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g", height).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep height in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&height, 1, 3, 0.1).Label(locales.MsgEditorLineHeight()).Changed() {
				a.cfg.EditorLineHeight = height
				a.applyEditorPrefsAcrossWindows()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.EditorNoLigatures
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.MsgLigatures()).OnClick(func() { a.cfg.EditorNoLigatures = !enabled; a.applyEditorPrefsAll(); a.settingsChanged() })
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawEditorTextWithAThickerStrokeOn())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.EditorThicken in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.EditorThicken).Label(locales.MsgFontSmoothing()).Changed() {
				a.applyEditorPrefsAll()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.editorFeaturesDraft == "" && len(a.cfg.EditorFontFeatures) > 0 {
				a.settings.editorFeaturesDraft = strings.Join(a.cfg.EditorFontFeatures, ", ")
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.editorFeaturesDraft in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&a.settings.editorFeaturesDraft).Label(locales.MsgEditorFontFeatures()).Style(style.Width(170)).Changed() {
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
			labeled(locales.MsgParameterHelp(), locales.MsgParameterHelpDescription())
			mode := a.cfg.ParameterHelp
			if mode == "" {
				mode = "trigger"
			}
			i := map[string]int{"always": 0, "trigger": 1, "off": 2}[mode]
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep i in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&i, locales.MsgAlways(), locales.MsgOnTrigger(), locales.MsgOff()).Label(locales.MsgParameterHelp()).Changed() {
				a.cfg.ParameterHelp = []string{"always", "trigger", "off"}[i]
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.FoldImportsOnOpen(), locales.FoldImportsOnOpenDescription())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.EditorFoldImports in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.EditorFoldImports).Label(locales.FoldImportsOnOpen()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.RenderDocComments(), locales.RenderDocCommentsDescription())
			enabled := !a.cfg.HideDocComments
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&enabled).Label(locales.RenderDocComments()).Changed() {
				a.cfg.HideDocComments = !enabled
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.HighlightSymbolOccurrences(), locales.HighlightSymbolOccurrencesDescription())
			enabled := !a.cfg.HideSymbolHighlights
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.HighlightSymbolOccurrences()).OnClick(func() {
				a.cfg.HideSymbolHighlights = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ShowMinimap(), locales.MinimapDescription())
			enabled := !a.cfg.HideMinimap
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.ShowMinimap()).OnClick(func() {
				a.cfg.HideMinimap = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(locales.ReadingPositionPin(), locales.ReadingPositionPinDescription())
			enabled := !a.cfg.HideReadingPin
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.ReadingPositionPin()).OnClick(func() {
				a.cfg.HideReadingPin = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineBlame"), logText("inlineBlameDescription"))
			enabled := !a.cfg.HideInlineBlame
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(logText("showInlineBlame")).OnClick(func() {
				a.cfg.HideInlineBlame = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showTypeHints"), logText("typeHintsDescription"))
			enabled := !a.cfg.HideTypeHints
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(logText("showTypeHints")).OnClick(func() {
				a.cfg.HideTypeHints = !enabled
				a.settingsChanged()
			})
		},
		func() {
			labeled(logText("showInlineDiagnostics"), logText("inlineDiagnosticsDescription"))
			enabled := !a.cfg.HideInlineDiagnostics
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(logText("showInlineDiagnostics")).OnClick(func() {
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
		// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
		open := ui.Local(info, "open", func() bool { return false })
		info.OnClick(func() { *open = !*open }).Children(func() {
			symbolIcon(icons.Info, 14, theme.Of().Muted)
		})
		ui.Popover(info, open, func() { ui.Text(detail).Style(style.MaxWidth(240), style.Padding(8, 10)) })
	})
}

func (a *App) notificationsPane() {
	card(
		func() {
			settingHint(locales.MsgNotifyWhenWaiting(), locales.MsgNotifyWhenATerminalOrAgentNeedsYou())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.NotifyWaiting in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.NotifyWaiting).Label(locales.MsgNotifyWaiting()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgNotifyWhenDone(), locales.MsgNotifyWhenATaskFinishes())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.NotifyDone in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.NotifyDone).Label(locales.MsgNotifyDone()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgNotifyOnFailure(), locales.MsgNotifyWhenSomethingFails())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.NotifyFailed in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.NotifyFailed).Label(locales.MsgNotifyFailed()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgPlaySound(), locales.MsgPlayASoundWithNotifications())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.NotifySound in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.NotifySound).Label(locales.MsgPlaySound()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgDockBadge(), locales.MsgShowABadgeOnTheAppIcon())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.DockBadge in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.DockBadge).Label(locales.MsgDockBadge()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgDockBounce(), locales.MsgBounceTheAppIconWhenNotifying())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.BounceDock in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.BounceDock).Label(locales.MsgDockBounce()).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			settingHint(locales.MsgTestNotification(), locales.MsgSendATestNotification())
			ui.Button(locales.MsgTest()).OnClick(func() {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: appName(), Body: "Test notification", Silent: !a.cfg.NotifySound})
				go func() { _ = n.Show() }()
			})
		},
	)
}

func (a *App) intelligencePane() {
	heading(locales.LanguageServers())
	// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.IntelligenceDescription()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.Padding(0, 4, 4, 4))
	s := &a.settings
	goFind := s.toolFindFor("gopls", func() (string, error) { return findGopls(a.root) }, managedGoplsExists)
	tsFind := s.toolFindFor("typescript", func() (string, error) { return languages.FindTypeScript(a.root) }, languages.ManagedTypeScriptExists)
	clangFind := s.toolFindFor("clangd", func() (string, error) { return languages.FindClangd(a.root) }, func() bool { return false })
	swiftFind := s.toolFindFor("sourcekit-lsp", func() (string, error) { return languages.FindSourceKitLSP(a.root) }, func() bool { return false })
	cmakeFind := s.toolFindFor("cmake", func() (string, error) { return languages.FindCMakeServer(a.root) }, func() bool { return false })
	// TODO(mygo 1.0): .Background(theme.Of().SettingsCard) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(theme.Of().SettingsCard), style.Padding(0, 14)).Children(func() {
		// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
		a.toolRow(toolRow{
			id: "gopls", language: "Go", server: "gopls",
			path: goFind.path, findErr: goFind.err, state: a.lspState, serverErr: a.lspErr, retry: a.retryLSP,
			managed: goFind.managed, install: a.installManagedGopls, remove: a.removeManagedGopls,
			installLabel: locales.MsgInstallGopls(), removeLabel: locales.MsgRemoveManagedGopls(), hint: goplsInstallCommand(),
		})
		// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
		// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
		a.toolRow(toolRow{
			id: "typescript", language: "TypeScript & JavaScript", server: "tsrs",
			path: tsFind.path, findErr: tsFind.err, state: a.tsState, serverErr: a.tsErr, retry: a.retryTypeScriptLSP,
			managed: tsFind.managed, install: a.installManagedTypeScript, remove: a.removeManagedTypeScript,
			installLabel: locales.MsgInstallTypeScriptJavaScript(), removeLabel: locales.MsgRemoveManagedTypeScriptServer(),
			hint: "npm install -g tsrs@0.20.1-ts7.1.0-beta",
		})
		// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
		// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
		a.toolRow(toolRow{id: "clangd", language: "C / C++ / Objective-C", server: "clangd", path: clangFind.path, findErr: clangFind.err, state: a.clangState, serverErr: a.clangErr, retry: a.retryClangd, hint: "https://clangd.llvm.org/installation"})
		// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
		// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
		a.toolRow(toolRow{id: "sourcekit-lsp", language: "Swift", server: "sourcekit-lsp", path: swiftFind.path, findErr: swiftFind.err, state: a.swiftState, serverErr: a.swiftErr, retry: a.retrySwiftLSP, hint: "https://www.swift.org/install/"})
		// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
		// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
		a.toolRow(toolRow{id: "cmake", language: "CMake", server: "cmake-language-server", path: cmakeFind.path, findErr: cmakeFind.err, state: a.cmakeState, serverErr: a.cmakeErr, retry: a.retryCMake, hint: "pip install cmake-language-server"})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, spec := range a.customLSPSpecs {
			// TODO(mygo 1.0): .Background(theme.Of().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(theme.Of().Separator))
			st := struct {
				state langserver.State
				err   error
			}{}
			if s, ok := a.customStates[i]; ok {
				st = s
			}
			idx := i
			customFind := s.toolFindFor("custom-"+spec.Name, func() (string, error) { return languages.FindConfigured(a.root, spec) }, func() bool { return false })
			// TODO(mygo 1.0): toolRow no longer takes a context: give the key to the element it makes with .Key
			a.toolRow(toolRow{
				id: spec.Name, language: customLanguageLabel(spec), server: spec.Name,
				path: customFind.path, findErr: customFind.err, state: st.state, serverErr: st.err,
				retry: func() { a.retryCustomLSP(idx) },
				hint:  strings.Join(spec.Command, " "),
			})
		}
	})
	heading(locales.TrustedFolders())
	// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.TrustedDescription()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.Padding(0, 4, 4, 4))
	if len(a.cfg.Trusted) == 0 {
		card(func() {
			labeled(locales.NoTrustedFolders(), locales.TrustedHint())
		})
		return
	}
	var rows []func()
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, p := range a.cfg.Trusted {
		rows = append(rows, func() {
			folderGlyph(false, 18)
			labeled(filepath.Base(p), tildePath(p))
			ui.Button(locales.Remove()).Label(locales.MsgRemoveTrustedFolder() + p).OnClick(func() {
				a.removeTrust(p)
			})
		})
	}
	card(rows...)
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

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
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

func (a *App) toolRow(r toolRow) {
	status, color := locales.Available(), theme.Of().Muted
	switch {
	case r.state == langserver.Failed:
		status, color = locales.Unavailable(), theme.Of().Err
	case r.state == langserver.Starting:
		status = locales.Starting()
	case r.state == langserver.Ready:
		status = locales.Running()
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		// The software may well be installed; it is where it is that
		// cannot run. Saying NotInstalled would send the user to
		// install what they have.
		status, color = locales.Denied(), theme.Of().Err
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
					dot := theme.Of().Muted
					if r.state == langserver.Ready {
						dot = style.Palette.Accent
					} else if r.state == langserver.Failed {
						dot = theme.Of().Err
					}
					// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
					// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(status).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
					// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("· "+detail).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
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
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.serverJob && a.serverJobName == r.id {
		// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.Working()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
		return
	}
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	services := c.Services()
	retry := func() {
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if r.state == langserver.Failed && ui.Button(locales.Retry()).Key("retry").Label(locales.MsgRetry()+r.server).Clicked() {
			r.retry()
		}
	}
	switch {
	case r.managed:
		retry()
		ui.Button(locales.Remove()).Key("remove").Label(r.removeLabel).OnClick(func() { r.remove(services) })
	case r.findErr != nil:
		if r.install != nil {
			ui.Button(locales.Install()).Key("install").Label(r.installLabel).OnClick(func() { r.install(services) })
		}
		if r.hint != "" {
			label := locales.OtherWays()
			if a.settings.serverInstall == r.id {
				label = locales.Done()
			}
			// TODO(mygo 1.0): this handler changes a.settings.serverInstall, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(label).Key("ways").Label(locales.MsgOtherWaysToInstall() + r.server).OnClick(func() {
				if a.settings.serverInstall == r.id {
					a.settings.serverInstall = ""
				} else {
					a.settings.serverInstall = r.id
				}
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.serverJobName == r.id && a.serverJobErr != "" {
		// TODO(mygo 1.0): .TextColor(theme.Of().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.serverJobErr).Style(style.FontSize(12), style.TextColor(theme.Of().Err))
	}
	if a.settings.serverInstall != r.id || r.findErr == nil || r.managed || r.hint == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(2, 0, 2, 0)).Children(func() {
		// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.InstallHint()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(theme.Of().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(r.hint).Style(style.FontSize(12), style.TextColor(theme.Of().Text), style.Grow(1), style.Shrink(1))
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			services := c.Services()
			ui.Button(locales.Copy()).Key("copy").Label(locales.MsgCopy() + r.server + locales.MsgInstallCommand()).OnClick(func() { services.WriteClipboard(r.hint) })
		})
	})
}

func (a *App) searchPane() {
	settingsSearchPreview()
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
	link := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Padding(10, 14), style.Radius(10), style.Gap(8), style.Align(style.Center)).Label(locales.MsgWhatIsSearched())
	fill := theme.Of().SettingsCard
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if link.Hovered() {
		fill = fill.Mix(theme.Of().Text, 0.05)
	}
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	link.Background(fill).OnClick(func() { a.settingsGo("search/scope") }).Children(func() {
		iconTile(icons.Search, style.RGB(0xdd, 0x32, 0xb5), 20)
		ui.Text(locales.MsgWhatIsSearched()).Style(style.Grow(1))
		symbolIcon(icons.Forward, 12, theme.Of().Muted)
	})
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
		// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(state).Style(style.TextColor(theme.Of().Muted))
	})
	heading(locales.MsgIgnoredFolders())
	var rows []func()
	for _, name := range workspace.IgnoredNames() {
		rows = append(rows, func() { symbolIcon(icons.Folder, 16, theme.Of().Folder); ui.Text(name) })
	}
	card(rows...)
}

func (a *App) shortcutsPane() {
	rows := []struct{ what, mods, key string }{}
	for _, cmd := range commands() {
		rows = append(rows, struct{ what, mods, key string }{commandLabel(cmd.id), cmd.mods, cmd.key})
	}
	var fns []func()
	for _, r := range rows {
		fns = append(fns, func() {
			labeled(r.what, "")
			if r.key != "" {
				// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(theme.Of().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(keyLabel(r.mods, r.key)).Style(style.TextColor(theme.Of().Muted), style.Padding(2, 8), style.Radius(6), style.Background(theme.Of().Pill))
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
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		ui.Switch(&value).Label(label).OnClick(func() {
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
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep index in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Segmented(&index, labels...).Label(label).Changed() {
			if a.cfg.SetBetaSetting(feature, setting.Key, setting.Choices[index]) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaStringSetting:
		draft := a.betaDraft(feature, setting.Key, a.cfg.BetaString(feature, setting.Key))
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(draft).Label(label).Style(style.Width(170)).Changed() {
			if a.cfg.SetBetaSetting(feature, setting.Key, *draft) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaNumberSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.FormatFloat(a.cfg.BetaNumber(feature, setting.Key), 'f', -1, 64))
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(draft).Label(label).Style(style.Width(110)).Changed() {
			if value, err := strconv.ParseFloat(strings.TrimSpace(*draft), 64); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		}
	case config.BetaIntSetting:
		draft := a.betaDraft(feature, setting.Key, strconv.Itoa(a.cfg.BetaInt(feature, setting.Key)))
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(draft).Label(label).Style(style.Width(110)).Changed() {
			if value, err := strconv.Atoi(strings.TrimSpace(*draft)); err == nil && a.cfg.SetBetaSetting(feature, setting.Key, value) {
				a.betaSettingChanged(feature)
			}
		}
	}
}

func (a *App) betaPane() {
	features := config.ActiveBetaFeatures()
	// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.BetaFeaturesDescription()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted), style.Padding(14, 4, 2, 4))
	for _, feature := range features {
		heading(betaFeatureTitle(feature.ID))
		rows := []func(){func() {
			labeled(betaFeatureTitle(feature.ID), betaFeatureDescription(feature.ID))
			enabled := a.cfg.BetaEnabled(feature.ID)
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(betaFeatureTitle(feature.ID)).OnClick(func() {
				if a.cfg.SetBetaEnabled(feature.ID, enabled) {
					a.betaSettingChanged(feature.ID)
				}
			})
		}}
		if a.cfg.BetaEnabled(feature.ID) {
			for _, setting := range feature.Settings {
				rows = append(rows, func() { a.betaSettingControl(feature.ID, setting) })
			}
		}
		card(rows...)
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

func (a *App) advancedPane() {
	path := a.cfg.Path()
	card(
		func() { a.devSettingRow() },
		func() {
			labeled(locales.MsgConfigFile(), locales.MsgOpenSeeSConfigurationFile())
			ui.Button(locales.MsgOpen()).Disabled(path == "").OnClick(func() {
				a.openSettingsConfig(path)
			})
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(path).Style(style.TextColor(theme.Of().Muted), style.FontSize(12))
		},
		func() {
			labeled(locales.MsgDataFolder(), "")
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if path != "" {
				// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(filepath.Dir(path)).Style(style.TextColor(theme.Of().Muted), style.FontSize(12))
			}
		},
		func() {
			labeled(locales.MsgResetSettings(), locales.MsgResetAllSettingsToTheirDefaults())
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Button(locales.MsgReset()).Clicked() {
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

func (a *App) aboutPane() {
	ui.Column().Style(style.Width(style.Fill), style.Padding(24, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Image(appIcon()).Style(style.Width(96), style.Height(96))
		ui.Text(appName()).Style(style.FontSize(20), style.FontWeight(style.Bold))
		// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.versionLabel()).Style(style.TextColor(theme.Of().Muted))
		// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.MsgFastFocusedReadingOfSourceCodeDrawnNatively()).Style(style.FontSize(12), style.TextColor(theme.Of().Muted))
	})
	if a.root != "" {
		card(func() { labeled(locales.MsgFolderOpen(), tildePath(a.root)) })
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (a *App) terminalPane() {
	s := &a.settings
	a.initFontValues()
	statusCard(icons.Terminal, style.RGB(0x2c, 0x2c, 0x2e), shellName(),
		"Terminals run your login shell in the open folder, with Ghostty's emulator.", nil)
	a.cfg.ExternalTerminal = externalTerminalName(a.cfg.ExternalTerminal)
	heading(locales.MsgExternalTerminal())
	rows := []func(){func() {
		labeled(locales.MsgTerminalApp(), locales.MsgOpenTheCurrentFolderWith()+keyLabel("Cmd+Shift+", "C")+".")
		a.externalTerminalPicker()
	}}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.cfg.ExternalTerminal == "Custom App" {
		rows = append(rows, func() {
			labeled(locales.MsgAppPath(), locales.MsgPathToATerminalApplicationThatCanOpen())
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.cfg.ExternalTerminalPath in a *ui.Signal and pass it
			ui.TextInput(&a.cfg.ExternalTerminalPath).Placeholder("/Applications/Terminal.app").
				OnSubmit(func() {
					a.host.LoadTerminalIcon(a.cfg.ExternalTerminalPath)
				}).Label(locales.MsgExternalTerminalAppPath()).Style(style.Width(200)).OnChange(func() {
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
	}
	card(rows...)
	heading(locales.MsgTypography())
	a.fontPreview(true)
	card(
		func() { a.fontPicker(true) },
		func() {
			labeled(locales.MsgFontSize(), locales.MsgTheTerminalFontSize())
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g pt", s.termFontSize).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep s.termFontSize in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&s.termFontSize, 9, 28, 1).Label(locales.MsgTerminalFontSize()).Changed() {
				a.cfg.TermFontSize = s.termFontSize
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgFallbackFonts(), locales.MsgCommaSeparatedFamiliesUsedForMissingCharacters())
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.cfg.TermFontFallback in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&a.cfg.TermFontFallback).Placeholder(locales.MsgSystemFallback()).Label(locales.MsgFallbackFonts()).Style(style.Width(170)).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgFontWeight(), locales.MsgTheWeightOfRegularTerminalText())
			weight := &s.termWeight
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g", *weight).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(weight, 100, 900, 100).Label(locales.MsgTerminalFontWeight()).Changed() {
				a.cfg.TermFontWeight = int(*weight)
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgFontSmoothing(), locales.MsgDrawTerminalTextWithAThickerStrokeOn())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.TermThicken in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.TermThicken).Label(locales.MsgFontSmoothing()).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgLigatures(), locales.MsgCombineSupportedCharacterSequences())
			enabled := !a.cfg.TermNoLigatures
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(&enabled).Label(locales.MsgLigatures()).OnClick(func() { a.cfg.TermNoLigatures = !enabled; a.applyTerminalPrefs(); a.settingsChanged() })
		},
		func() {
			labeled(locales.MsgFontFeatures(), locales.MsgCommaSeparatedOpenTypeFeatures())
			if a.settings.termFeaturesDraft == "" && len(a.cfg.TermFontFeatures) > 0 {
				a.settings.termFeaturesDraft = strings.Join(a.cfg.TermFontFeatures, ", ")
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.termFeaturesDraft in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&a.settings.termFeaturesDraft).Label(locales.MsgTerminalFontFeatures()).Style(style.Width(170)).Changed() {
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
			labeled(locales.MsgLineHeight(), locales.MsgExtraSpaceBetweenTerminalRows())
			height := &s.termHeight
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g %%", *height).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(height, -20, 100, 5).Label(locales.MsgTerminalLineHeight()).Changed() {
				a.cfg.TermLineHeight = *height
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
		},
	)
	heading(locales.MsgBehavior())
	card(
		func() {
			labeled(locales.MsgCopyOnSelect(), locales.MsgSelectingTextCopiesItToTheClipboardAs())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.TermCopyOnSelect in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.TermCopyOnSelect).Label(locales.MsgCopyOnSelect()).Changed() {
				a.applyTerminalPrefs()
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep cursor in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&cursor, locales.MsgBlock(), locales.MsgBar(), locales.MsgUnderline()).Label(locales.MsgCursor()).Changed() {
				a.cfg.TermCursor = []string{"block", "bar", "underline"}[cursor]
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgCursorBlink(), locales.MsgLetTheCursorBlink())
			enabled := !a.cfg.TermCursorNoBlink
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&enabled).Label(locales.MsgCursorBlink()).Changed() {
				a.cfg.TermCursorNoBlink = !enabled
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgOptionAsAlt(), locales.MsgMakeOptionTheAltMetaKeyOnMacOS())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.TermOptionAsAlt in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.TermOptionAsAlt).Label(locales.MsgOptionAsAlt()).Changed() {
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep rc in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&rc, locales.MsgMenu(), locales.MsgPaste(), locales.MsgCopyPaste()).Label(locales.MsgRightClick()).Changed() {
				a.cfg.TermRightClick = []string{"menu", "paste", "copyOrPaste"}[rc]
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep cb in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Segmented(&cb, locales.MsgAsk(), locales.MsgAllow(), locales.MsgDeny()).Label(locales.MsgClipboard()).Changed() {
				a.cfg.TermClipboard = []string{"ask", "allow", "deny"}[cb]
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgDimUnfocused(), locales.MsgFadeTerminalsThatDoNotHaveTheFocus())
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.cfg.TermDimUnfocused in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&a.cfg.TermDimUnfocused).Label(locales.MsgDimUnfocused()).Changed() {
				a.settingsChanged()
			}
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
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g", s.termWheelRows).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep s.termWheelRows in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&s.termWheelRows, 1, 10, 1).Label(locales.MsgWheelScroll()).Changed() {
				a.cfg.TermScrollDiscrete = s.termWheelRows
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgTrackpadScroll(), locales.MsgMultiplierForTrackpadScrolling())
			if s.termTrackpadScale == 0 {
				s.termTrackpadScale = a.cfg.TermScrollPrecision
				if s.termTrackpadScale == 0 {
					s.termTrackpadScale = 1
				}
			}
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%g", s.termTrackpadScale).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep s.termTrackpadScale in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&s.termTrackpadScale, 0.25, 3, 0.25).Label(locales.MsgTrackpadScroll()).Changed() {
				a.cfg.TermScrollPrecision = s.termTrackpadScale
				a.settingsChanged()
			}
		},
	)
	heading(locales.MsgShell())
	card(
		func() {
			labeled(locales.MsgShell(), locales.MsgTheShellTerminalsRun())
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.cfg.TermShell in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&a.cfg.TermShell).Placeholder(locales.MsgLoginShell()).Label(locales.MsgTerminalShell()).Style(style.Width(200)).Changed() {
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgScrollback(), locales.MsgMegabytesOfOutputKeptAboveTheScreen())
			v := float64(a.cfg.TermScrollback)
			if v == 0 {
				v = 4
			}
			// TODO(mygo 1.0): .TextColor(theme.Of().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%d MB", int(v)).Style(style.TextColor(theme.Of().Muted))
			// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Stepper(&v, 0, 64, 1).Label(locales.MsgScrollback()).Changed() {
				a.cfg.TermScrollback = int(v)
				a.settingsChanged()
			}
		},
		func() {
			labeled(locales.MsgEnvironment(), locales.MsgExtraEnvironmentVariablesKEYValue())
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, kv := range a.cfg.TermEnv {
				idx := i
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(kv).Style(style.FontSize(12), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					// TODO(mygo 1.0): this handler changes a.cfg.TermEnv, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.Remove()).Label(locales.MsgRemove() + kv).OnClick(func() {
						a.cfg.TermEnv = slices.Delete(slices.Clone(a.cfg.TermEnv), idx, idx+1)
						a.settingsChanged()
					})
				})
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.envDraft in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.TextInput(&a.settings.envDraft).Placeholder("KEY=value").Label(locales.MsgEnvironmentVariable()).Style(style.Width(200)).Changed() {
				}
				// TODO(mygo 1.0): this handler changes a.settings.envDraft, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.MsgAdd()).OnClick(func() {
					if kv := strings.TrimSpace(a.settings.envDraft); strings.Contains(kv, "=") {
						a.cfg.TermEnv = append(slices.Clone(a.cfg.TermEnv), kv)
						a.settings.envDraft = ""
						a.settingsChanged()
					}
				})
			})
		},
	)
}

func (a *App) externalTerminalPicker() {
	// TODO(mygo 1.0): ui.SelectBase takes a signal in 1.0, not a pointer: keep a.cfg.ExternalTerminal in a *ui.Signal and pass it
	sel := ui.SelectBase(&a.cfg.ExternalTerminal)
	label := func(name string) {
		if icon := a.settings.terminalIcons[name]; icon != nil {
			ui.Image(icon).Style(style.Width(18), style.Height(18), style.NoShrink(true))
		} else {
			symbolIcon(icons.Terminal, 18, theme.Of().Muted).Style(style.NoShrink(true))
		}
		display := name
		if name == "Custom App" && a.cfg.ExternalTerminalPath != "" {
			display = strings.TrimSuffix(filepath.Base(a.cfg.ExternalTerminalPath), ".app")
		}
		ui.Text(display).Style(style.SingleLine(true), style.Ellipsis("…"))
	}
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	sel.Trigger.Label(locales.MsgExternalTerminalApp()).Gap(8).Padding(6, 10).Radius(8).Background(style.Palette.Surface).Border(1, style.Palette.Border).AlignItems(style.Center).Children(func() {
		label(a.cfg.ExternalTerminal)
		symbolIcon(icons.Chevron, 10, theme.Of().Muted)
	})
	sel.Trigger.OnChange(a.settingsChanged)
	sel.Popup(func(panel ui.Element) {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		panel.Padding(4).Radius(10).Material(popoverGlass()).Border(1, style.Palette.Border).Shadow(0, 8, 24, 0, style.RGBA(0, 0, 0, 0.15))
		for _, name := range externalTerminalNames {
			// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			item := sel.Item(name).Gap(8).Padding(6, 10).Radius(6).AlignItems(style.Center)
			if item.Highlighted() {
				item.Background(style.Palette.Accent).TextColor(style.Palette.AccentText)
			}
			item.Children(func() { label(name) })
		}
	})
}
