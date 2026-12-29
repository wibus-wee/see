package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

const (
	indentDetectSampleSize = 64 << 10
	indentMinWidth         = 1
	indentMaxWidth         = 16
	indentDefaultWidth     = 4
)

// indentSource names where a resolved indentation came from, in the order of
// the source chain: manual override, .editorconfig, the text itself, language
// defaults, and the global settings.
type indentSource string

const (
	indentSourceOverride     indentSource = "override"
	indentSourceEditorConfig indentSource = "editorconfig"
	indentSourceDetected     indentSource = "detected"
	indentSourceLanguage     indentSource = "language"
	indentSourceSettings     indentSource = "settings"
)

// indentChoice is a user's manual selection for one document.
type indentChoice struct {
	style editor.IndentStyle
	width int
}

type indentInput struct {
	override     *indentChoice
	editorConfig editorConfigProps
	detected     editor.Indentation
	lang         *editor.Language
	defaultStyle editor.IndentStyle
	defaultWidth int
}

type resolvedIndent struct {
	style       editor.IndentStyle
	width       int
	styleSource indentSource
	widthSource indentSource
}

// resolveIndent walks the source chain independently for style and width, so
// an .editorconfig that only sets indent_style still keeps the text's width.
func resolveIndent(in indentInput) resolvedIndent {
	style, styleSource := editor.IndentSpaces, indentSourceSettings
	if in.defaultStyle == editor.IndentTabs {
		style = editor.IndentTabs
	}
	width, widthSource := clampIndentWidth(in.defaultWidth), indentSourceSettings

	if in.lang != nil {
		if in.lang.HardTabs {
			style, styleSource = editor.IndentTabs, indentSourceLanguage
		} else {
			style, styleSource = editor.IndentSpaces, indentSourceLanguage
		}
		if in.lang.TabSize > 0 {
			width, widthSource = clampIndentWidth(in.lang.TabSize), indentSourceLanguage
		}
	}
	if in.detected.Style != editor.IndentAuto {
		if in.detected.Style == editor.IndentTabs {
			style, styleSource = editor.IndentTabs, indentSourceDetected
		} else {
			style, styleSource = editor.IndentSpaces, indentSourceDetected
			if in.detected.Width > 0 {
				width, widthSource = clampIndentWidth(in.detected.Width), indentSourceDetected
			}
		}
	}
	if s, ok := editorConfigIndentStyle(in.editorConfig); ok {
		style, styleSource = s, indentSourceEditorConfig
	}
	if w, ok := editorConfigIndentWidth(in.editorConfig); ok {
		width, widthSource = clampIndentWidth(w), indentSourceEditorConfig
	}
	if in.override != nil {
		if in.override.style == editor.IndentSpaces || in.override.style == editor.IndentTabs {
			style, styleSource = in.override.style, indentSourceOverride
		}
		if in.override.width > 0 {
			width, widthSource = clampIndentWidth(in.override.width), indentSourceOverride
		}
	}
	return resolvedIndent{style: style, width: width, styleSource: styleSource, widthSource: widthSource}
}

func editorConfigIndentStyle(props editorConfigProps) (editor.IndentStyle, bool) {
	switch props.indentStyle {
	case "space":
		return editor.IndentSpaces, true
	case "tab":
		return editor.IndentTabs, true
	}
	return editor.IndentAuto, false
}

func editorConfigIndentWidth(props editorConfigProps) (int, bool) {
	if props.indentStyle == "tab" && props.tabWidth > 0 {
		return props.tabWidth, true
	}
	if props.indentSize > 0 {
		return props.indentSize, true
	}
	if props.indentSizeTab && props.tabWidth > 0 {
		return props.tabWidth, true
	}
	if props.tabWidth > 0 {
		return props.tabWidth, true
	}
	return 0, false
}

func clampIndentWidth(width int) int {
	if width <= 0 {
		return indentDefaultWidth
	}
	return min(max(width, indentMinWidth), indentMaxWidth)
}

func indentDefaultsFromConfig(cfg *config.Config) (editor.IndentStyle, int) {
	style := editor.IndentSpaces
	width := indentDefaultWidth
	if cfg == nil {
		return style, width
	}
	if strings.EqualFold(cfg.EditorIndentStyle, "tabs") {
		style = editor.IndentTabs
	}
	if cfg.EditorTabSize > 0 {
		width = cfg.EditorTabSize
	}
	return style, width
}

// indentSample reads at most the first 64 KiB of the buffer, as mygo's own
// IndentDetect does, so a large file is not copied or scanned for its indent.
func indentSample(buf *editor.Buffer) string {
	if buf == nil {
		return ""
	}
	snap := buf.Snapshot()
	n := min(snap.Len(), indentDetectSampleSize)
	var b strings.Builder
	b.Grow(n)
	snap.Chunks(0, n, func(chunk string) bool {
		b.WriteString(chunk)
		return true
	})
	return b.String()
}

func (a *App) resolveDocumentIndent(d *doc) resolvedIndent {
	style, width := indentDefaultsFromConfig(a.cfg)
	in := indentInput{
		override:     d.indentOverride,
		editorConfig: d.editorConfig,
		defaultStyle: style,
		defaultWidth: width,
	}
	if d.buf != nil {
		in.lang = documentLanguage(d)
		in.detected = editor.DetectIndent(indentSample(d.buf))
	}
	return resolveIndent(in)
}

// docIndentState is the indentation source state of one document. The manual
// override lives for the window's session; it is not written to config so a
// stale override cannot shadow a later .editorconfig change.
type docIndentState struct {
	indentOverride      *indentChoice
	indentResolution    resolvedIndent
	indentResolutionSet bool
	indentRevision      *ui.Signal[uint64]
	editorConfig        editorConfigProps
	editorConfigChecked bool
	editorConfigStarted bool
}

func (d *doc) indentSignal() *ui.Signal[uint64] {
	if d.indentRevision == nil {
		d.indentRevision = ui.NewSignal(uint64(0))
	}
	return d.indentRevision
}

func (d *doc) setIndentResolution(res resolvedIndent) {
	if d.indentResolutionSet && d.indentResolution == res {
		return
	}
	d.indentResolution = res
	d.indentResolutionSet = true
	if d.indentRevision != nil {
		d.indentRevision.Set(d.indentRevision.Peek() + 1)
	}
}

func (a *App) applyEditorIndent(d *doc, st *editor.State) {
	if d == nil || st == nil || d.buf == nil || st.Buffer != d.buf {
		return
	}
	res := a.resolveDocumentIndent(d)
	d.setIndentResolution(res)
	changed := false
	if st.Indent != res.style {
		st.Indent = res.style
		changed = true
	}
	if st.TabSize != res.width {
		st.TabSize = res.width
		changed = true
	}
	if changed {
		st.Refresh()
	}
	a.loadDocumentEditorConfig(d)
}

func (a *App) applyEditorIndentAllForDoc(d *doc) {
	if d == nil || a.layout == nil {
		return
	}
	for _, g := range a.groups() {
		if st := g.eds[d.path]; st != nil {
			a.applyEditorIndent(d, st)
		}
	}
}

func (a *App) resetDocumentEditorConfig(d *doc) {
	if d == nil {
		return
	}
	d.editorConfig = editorConfigProps{}
	d.editorConfigChecked = false
	d.editorConfigStarted = false
}

// loadDocumentEditorConfig reads .editorconfig in the background and
// publishes its properties to the UI thread. The search is bounded to the
// document's workspace root (or its own directory in a folderless window);
// it is passive configuration, so untrusted workspaces read it too.
func (a *App) loadDocumentEditorConfig(d *doc) {
	if d == nil || d.editorConfigStarted {
		return
	}
	if d.untitled || d.path == "" || d.buf == nil {
		d.editorConfigChecked = true
		return
	}
	boundary := filepath.Dir(d.path)
	if root := a.workspaceRootForPath(d.path); root != "" {
		boundary = root
	}
	path, gen := d.path, a.gen
	d.editorConfigStarted = true
	a.safeGo("app/editorconfig", func() {
		lookup := lookupEditorConfig(path, boundary, editorConfigOptions{})
		a.post.Post(func() {
			if a.gen != gen || a.docs[path] != d {
				return
			}
			d.editorConfig = lookup.props
			d.editorConfigChecked = true
			a.applyEditorIndentAllForDoc(d)
		})
	})
}

func (a *App) activeIndentDoc() *doc {
	if a.focus == nil {
		return nil
	}
	d := a.docs[a.focus.active]
	if d == nil || d.buf == nil {
		return nil
	}
	if st := a.focus.eds[a.focus.active]; st == nil || st.Buffer != d.buf {
		return nil
	}
	return d
}

func (a *App) setActiveIndent(style editor.IndentStyle, width int) {
	if d := a.activeIndentDoc(); d != nil {
		a.setDocumentIndent(d, style, width)
	}
}

func (a *App) setDocumentIndent(d *doc, style editor.IndentStyle, width int) {
	if d == nil || d.buf == nil {
		return
	}
	var choice indentChoice
	if d.indentOverride != nil {
		choice = *d.indentOverride
	}
	if style == editor.IndentSpaces || style == editor.IndentTabs {
		choice.style = style
	}
	if width > 0 {
		choice.width = clampIndentWidth(width)
	}
	d.indentOverride = &choice
	a.applyEditorIndentAllForDoc(d)
}

func indentLabel(res resolvedIndent) string {
	if res.style == editor.IndentTabs {
		return fmt.Sprintf(locales.MsgIndentTabs(), res.width)
	}
	return fmt.Sprintf(locales.MsgIndentSpaces(), res.width)
}

func indentSourceLabel(source indentSource) string {
	switch source {
	case indentSourceOverride:
		return locales.MsgIndentSourceOverride()
	case indentSourceEditorConfig:
		return locales.MsgIndentSourceEditorConfig()
	case indentSourceDetected:
		return locales.MsgIndentSourceDetected()
	case indentSourceLanguage:
		return locales.MsgIndentSourceLanguage()
	default:
		return locales.MsgIndentSourceSettings()
	}
}

func (a *App) documentIndentMenu(d *doc) {
	c := ui.Current()
	sig := d.indentSignal()
	ui.Dynamic(func() {
		sig.Get()
		a.documentIndentButton(c, d)
	})
}

func (a *App) documentIndentButton(c *ui.Context, d *doc) {
	res := d.indentResolution
	if !d.indentResolutionSet {
		res = a.resolveDocumentIndent(d)
	}
	label := indentLabel(res)
	source := indentSourceLabel(res.styleSource)
	if res.widthSource != res.styleSource {
		source += " · " + indentSourceLabel(res.widthSource)
	}
	button := ui.ButtonBase().Key("editor-indent").Label(label).Tooltip(label+" · "+source).
		Style(style.Height(20), style.Padding(0, 5), style.Radius(4), style.NoShrink(true)).KeepFocus()
	button.Style(hoverBackground(pillColor))
	button.Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true))
	})
	button.PopoverMenuButton(func(m *ui.Menu) {
		m.Item(commandLabel("editor.indentSpaces")).Radio(res.style == editor.IndentSpaces).OnClick(func() {
			a.setDocumentIndent(d, editor.IndentSpaces, 0)
		})
		m.Item(commandLabel("editor.indentTabs")).Radio(res.style == editor.IndentTabs).OnClick(func() {
			a.setDocumentIndent(d, editor.IndentTabs, 0)
		})
		m.Separator()
		for _, option := range []struct {
			id    string
			width int
		}{
			{"editor.indentSize2", 2},
			{"editor.indentSize4", 4},
			{"editor.indentSize8", 8},
		} {
			width := option.width
			m.Item(commandLabel(option.id)).Radio(res.width == width).OnClick(func() {
				a.setDocumentIndent(d, editor.IndentAuto, width)
			})
		}
	}, ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{EdgeMargin: 32},
		Panel:     popoverMenuPanel(),
	})
}

// editorIndentSettingsRow is the Editor pane's default indentation row, used
// when .editorconfig, the text and the language say nothing.
func (a *App) editorIndentSettingsRow() {
	labeled(locales.MsgDefaultIndentation(), locales.MsgDefaultIndentationDescription())
	styleValue := 0
	widthValue := indentDefaultWidth
	if a.cfg != nil {
		if strings.EqualFold(a.cfg.EditorIndentStyle, "tabs") {
			styleValue = 1
		}
		if a.cfg.EditorTabSize > 0 {
			widthValue = clampIndentWidth(a.cfg.EditorTabSize)
		}
	}
	styleSignal := ui.NewSignal(styleValue)
	ui.Segmented(styleSignal, locales.MsgIndentSpacesOption(), locales.MsgIndentTabsOption()).Label(locales.MsgDefaultIndentation()).OnChange(func() {
		if a.cfg == nil {
			return
		}
		if styleSignal.Get() == 1 {
			a.cfg.EditorIndentStyle = "tabs"
		} else {
			a.cfg.EditorIndentStyle = "spaces"
		}
		a.applyEditorPrefsAll()
		a.settingsChanged()
	})
	widthSignal := ui.NewSignal(float64(widthValue))
	ui.Text(func() string { return fmt.Sprintf("%d", int(widthSignal.Get())) }).Style(style.TextColor(mutedColor))
	ui.Stepper(widthSignal, indentMinWidth, indentMaxWidth, 1).Label(locales.MsgTabSize()).OnChange(func() {
		if a.cfg == nil {
			return
		}
		a.cfg.EditorTabSize = clampIndentWidth(int(widthSignal.Get()))
		a.applyEditorPrefsAll()
		a.settingsChanged()
	})
}
