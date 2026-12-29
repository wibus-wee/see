package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

func indentInputDefaults() indentInput {
	return indentInput{defaultStyle: editor.IndentSpaces, defaultWidth: 4}
}

func TestResolveIndentPriority(t *testing.T) {
	goLang := &editor.Language{Name: "Go", HardTabs: true, TabSize: 4}
	python := &editor.Language{Name: "Python", TabSize: 4}
	cases := []struct {
		name string
		in   indentInput
		want resolvedIndent
	}{
		{
			"manual override wins over everything",
			indentInput{
				override:     &indentChoice{style: editor.IndentSpaces, width: 2},
				editorConfig: editorConfigProps{indentStyle: "tab", indentSize: 8},
				detected:     editor.Indentation{Style: editor.IndentTabs},
				lang:         goLang,
				defaultStyle: editor.IndentTabs, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentSpaces, 2, indentSourceOverride, indentSourceOverride},
		},
		{
			"editorconfig wins over detection, language and settings",
			indentInput{
				editorConfig: editorConfigProps{indentStyle: "space", indentSize: 2},
				detected:     editor.Indentation{Style: editor.IndentTabs},
				lang:         goLang,
				defaultStyle: editor.IndentTabs, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentSpaces, 2, indentSourceEditorConfig, indentSourceEditorConfig},
		},
		{
			"editorconfig tab style uses tab_width",
			indentInput{
				editorConfig: editorConfigProps{indentStyle: "tab", indentSize: 4, tabWidth: 8},
				defaultStyle: editor.IndentSpaces, defaultWidth: 4,
			},
			resolvedIndent{editor.IndentTabs, 8, indentSourceEditorConfig, indentSourceEditorConfig},
		},
		{
			"editorconfig style only falls through width",
			indentInput{
				editorConfig: editorConfigProps{indentStyle: "space"},
				detected:     editor.Indentation{Style: editor.IndentSpaces, Width: 2},
				lang:         goLang,
				defaultStyle: editor.IndentTabs, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentSpaces, 2, indentSourceEditorConfig, indentSourceDetected},
		},
		{
			"detection wins over language defaults",
			indentInput{
				detected:     editor.Indentation{Style: editor.IndentSpaces, Width: 2},
				lang:         python,
				defaultStyle: editor.IndentTabs, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentSpaces, 2, indentSourceDetected, indentSourceDetected},
		},
		{
			"tab detection keeps language width",
			indentInput{
				detected:     editor.Indentation{Style: editor.IndentTabs},
				lang:         goLang,
				defaultStyle: editor.IndentSpaces, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentTabs, 4, indentSourceDetected, indentSourceLanguage},
		},
		{
			"language defaults win over settings",
			indentInput{
				lang:         python,
				defaultStyle: editor.IndentTabs, defaultWidth: 8,
			},
			resolvedIndent{editor.IndentSpaces, 4, indentSourceLanguage, indentSourceLanguage},
		},
		{
			"settings are the last fallback",
			indentInput{
				defaultStyle: editor.IndentTabs, defaultWidth: 3,
			},
			resolvedIndent{editor.IndentTabs, 3, indentSourceSettings, indentSourceSettings},
		},
		{
			"width is clamped to a usable range",
			indentInput{
				editorConfig: editorConfigProps{indentStyle: "space", indentSize: 99},
				defaultStyle: editor.IndentSpaces, defaultWidth: 4,
			},
			resolvedIndent{editor.IndentSpaces, indentMaxWidth, indentSourceEditorConfig, indentSourceEditorConfig},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveIndent(c.in); got != c.want {
				t.Fatalf("resolveIndent = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestIndentDetectionSamplesStartOfLargeBuffer(t *testing.T) {
	var text strings.Builder
	for text.Len() < indentDetectSampleSize {
		text.WriteString("  x\n")
	}
	for i := 0; i < 30000; i++ {
		text.WriteString("\ty\n")
	}
	buf := editor.NewBuffer(text.String())
	if got := editor.DetectIndent(text.String()); got.Style != editor.IndentTabs {
		t.Fatalf("whole-text detection = %+v, want tabs to prove the fixture differs", got)
	}
	sample := indentSample(buf)
	if len(sample) > indentDetectSampleSize {
		t.Fatalf("sample length = %d, want at most %d", len(sample), indentDetectSampleSize)
	}
	d := &doc{name: "large.py", buf: buf}
	a := &App{}
	got := a.resolveDocumentIndent(d)
	if got.style != editor.IndentSpaces || got.width != 2 || got.styleSource != indentSourceDetected {
		t.Fatalf("resolution = %+v, want detected spaces 2 from the sample", got)
	}
}

func settleEditorConfig(h *harness, d *doc) {
	h.t.Helper()
	h.settle(func() bool { return d.editorConfigChecked })
	h.tt.Frame()
}

func TestEditorConfigIndentAppliesOnOpenAndShowsInStatusBar(t *testing.T) {
	root := writeTree(t, map[string]string{
		".editorconfig": "root = true\n\n[*]\nindent_style = space\nindent_size = 2\n",
		"main.go":       "package main\n\nfunc main() {\n    x := 1\n    _ = x\n}\n",
	})
	h := newHarness(t, root)
	d := h.open("main.go")
	if d.editorConfigChecked {
		t.Fatal("editorconfig lookup ran before background work was released")
	}
	settleEditorConfig(h, d)
	st := h.a.activeEditor()
	if st.Indent != editor.IndentSpaces || st.TabSize != 2 {
		t.Fatalf("editor indent = (%v, %d), want (Spaces, 2)", st.Indent, st.TabSize)
	}
	if d.indentResolution.styleSource != indentSourceEditorConfig || d.indentResolution.widthSource != indentSourceEditorConfig {
		t.Fatalf("resolution sources = %+v, want editorconfig", d.indentResolution)
	}
	label := fmt.Sprintf(locales.MsgIndentSpaces(), 2)
	if !h.tt.HasText(label) {
		t.Fatalf("status bar missing %q: %v", label, h.tt.Texts())
	}

	st.GoTo(editor.Pos{Line: 1, Col: 0})
	h.tt.Frame()
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	if got := d.buf.Line(1); got != "  " {
		t.Fatalf("Tab inserted %q, want two spaces", got)
	}
}

func TestIndentChainDetectedLanguageAndSettingsFallbacks(t *testing.T) {
	t.Run("detected over language", func(t *testing.T) {
		root := writeTree(t, map[string]string{"notes.py": "def a():\n  return 1\n"})
		h := newHarness(t, root)
		d := h.open("notes.py")
		settleEditorConfig(h, d)
		st := h.a.activeEditor()
		if st.Indent != editor.IndentSpaces || st.TabSize != 2 {
			t.Fatalf("editor indent = (%v, %d), want detected spaces 2", st.Indent, st.TabSize)
		}
		if d.indentResolution.styleSource != indentSourceDetected {
			t.Fatalf("source = %q, want detected", d.indentResolution.styleSource)
		}
		if !h.tt.HasText(fmt.Sprintf(locales.MsgIndentSpaces(), 2)) {
			t.Fatalf("status bar missing detected label: %v", h.tt.Texts())
		}
	})
	t.Run("language default", func(t *testing.T) {
		root := writeTree(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
		h := newHarness(t, root)
		d := h.open("main.go")
		settleEditorConfig(h, d)
		st := h.a.activeEditor()
		if st.Indent != editor.IndentTabs || st.TabSize != 4 {
			t.Fatalf("editor indent = (%v, %d), want Go language tabs 4", st.Indent, st.TabSize)
		}
		if d.indentResolution.styleSource != indentSourceLanguage {
			t.Fatalf("source = %q, want language", d.indentResolution.styleSource)
		}
		if !h.tt.HasText(fmt.Sprintf(locales.MsgIndentTabs(), 4)) {
			t.Fatalf("status bar missing language label: %v", h.tt.Texts())
		}
	})
	t.Run("settings default", func(t *testing.T) {
		root := writeTree(t, map[string]string{"notes.txt": "one\ntwo\n"})
		h := newHarnessWithConfig(t, root, &config.Config{ConfirmClose: true, EditorIndentStyle: "tabs", EditorTabSize: 3})
		d := h.open("notes.txt")
		settleEditorConfig(h, d)
		st := h.a.activeEditor()
		if st.Indent != editor.IndentTabs || st.TabSize != 3 {
			t.Fatalf("editor indent = (%v, %d), want settings tabs 3", st.Indent, st.TabSize)
		}
		if d.indentResolution.styleSource != indentSourceSettings || d.indentResolution.widthSource != indentSourceSettings {
			t.Fatalf("resolution = %+v, want settings", d.indentResolution)
		}
		if !h.tt.HasText(fmt.Sprintf(locales.MsgIndentTabs(), 3)) {
			t.Fatalf("status bar missing settings label: %v", h.tt.Texts())
		}
	})
}

func TestStatusBarIndentMenuOverridesWithoutLosingDocumentState(t *testing.T) {
	root := writeTree(t, map[string]string{
		".editorconfig": "root = true\n\n[*]\nindent_style = space\nindent_size = 2\n",
		"main.go":       "package main\n\nfunc main() {}\n",
	})
	h := newHarness(t, root)
	d := h.open("main.go")
	settleEditorConfig(h, d)
	st := h.a.activeEditor()
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	h.tt.Frame()
	h.tt.Type("x")
	h.tt.Frame()
	if !d.buf.Modified() {
		t.Fatal("typing did not modify the document")
	}
	before := d.buf.String()
	cursor := st.Cursor()

	if err := h.tt.Click(fmt.Sprintf(locales.MsgIndentSpaces(), 2)); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.Click(commandLabel("editor.indentTabs")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if st.Indent != editor.IndentTabs || st.TabSize != 2 {
		t.Fatalf("indent = (%v, %d), want manual tabs 2", st.Indent, st.TabSize)
	}
	if d.indentResolution.styleSource != indentSourceOverride || d.indentResolution.widthSource != indentSourceEditorConfig {
		t.Fatalf("resolution = %+v, want manual style over editorconfig width", d.indentResolution)
	}
	if !h.tt.HasText(fmt.Sprintf(locales.MsgIndentTabs(), 2)) {
		t.Fatalf("status bar did not show override label: %v", h.tt.Texts())
	}
	if got := d.buf.String(); got != before {
		t.Fatalf("override changed buffer text: got %q, want %q", got, before)
	}
	if got := st.Cursor(); got != cursor {
		t.Fatalf("override moved caret: got %d, want %d", got, cursor)
	}

	commandByID(t, "editor.indentSize4").run(h.a)
	h.tt.Frame()
	if st.Indent != editor.IndentTabs || st.TabSize != 4 {
		t.Fatalf("indent after size command = (%v, %d), want tabs 4", st.Indent, st.TabSize)
	}
	if !h.tt.HasText(fmt.Sprintf(locales.MsgIndentTabs(), 4)) {
		t.Fatalf("status bar did not show updated width: %v", h.tt.Texts())
	}
	ids := rankedCommandIDs(t, h, "Indent Using Spaces")
	if len(ids) == 0 || ids[0] != "editor.indentSpaces" {
		t.Fatalf("palette did not rank indent commands first: %v", ids)
	}
	h.a.chooseQuick(0)
	h.tt.Frame()
	if st.Indent != editor.IndentSpaces || st.TabSize != 4 {
		t.Fatalf("indent after palette command = (%v, %d), want spaces 4", st.Indent, st.TabSize)
	}
	st.GoTo(editor.Pos{Line: 1, Col: 0})
	h.tt.Frame()
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	if got := d.buf.Line(1); got != "    " {
		t.Fatalf("Tab after palette override inserted %q, want four spaces", got)
	}
}

func TestDefaultIndentSettingUpdatesOpenEditors(t *testing.T) {
	root := writeTree(t, map[string]string{"notes.txt": "one\ntwo\n"})
	h := newHarness(t, root)
	d := h.open("notes.txt")
	settleEditorConfig(h, d)
	st := h.a.activeEditor()
	if st.Indent != editor.IndentSpaces || st.TabSize != 4 {
		t.Fatalf("initial indent = (%v, %d), want spaces 4", st.Indent, st.TabSize)
	}
	a := h.a
	tt := ui.NewTester(func() {
		ui.Row().Children(a.editorIndentSettingsRow)
	}, 600, 120)
	if err := tt.Click(locales.MsgIndentTabsOption()); err != nil {
		t.Fatal(err)
	}
	if a.cfg.EditorIndentStyle != "tabs" {
		t.Fatalf("EditorIndentStyle = %q, want tabs", a.cfg.EditorIndentStyle)
	}
	if st.Indent != editor.IndentTabs || st.TabSize != 4 {
		t.Fatalf("editor after Tabs setting = (%v, %d), want tabs 4", st.Indent, st.TabSize)
	}
	if err := tt.Focus(locales.MsgTabSize()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	if a.cfg.EditorTabSize != 5 {
		t.Fatalf("EditorTabSize = %d, want 5 after increment", a.cfg.EditorTabSize)
	}
	if st.TabSize != 5 {
		t.Fatalf("editor TabSize = %d, want 5 after settings change", st.TabSize)
	}
}

func TestEditorConfigBoundaryAndUntrustedWorkspace(t *testing.T) {
	t.Run("parent outside workspace is not read even untrusted", func(t *testing.T) {
		base := writeTree(t, map[string]string{
			".editorconfig": "[*]\nindent_style = tab\nindent_size = 8\n",
			"ws/main.go":    "package main\n\nfunc main() {\n    x := 1\n}\n",
		})
		h := newHarness(t, filepath.Join(base, "ws"))
		d := h.open("main.go")
		settleEditorConfig(h, d)
		res := d.indentResolution
		if res.style == editor.IndentTabs && res.width == 8 {
			t.Fatalf("parent .editorconfig escaped the workspace boundary: %+v", res)
		}
		if res.style != editor.IndentSpaces || res.width != 4 || res.styleSource != indentSourceDetected {
			t.Fatalf("resolution = %+v, want detected spaces 4", res)
		}
	})
	t.Run("untrusted workspace reads its own editorconfig", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			".editorconfig": "root = true\n\n[*]\nindent_style = space\nindent_size = 2\n",
			"main.go":       "package main\n\nfunc main() {\n    x := 1\n}\n",
		})
		h := newHarness(t, root)
		if h.a.workspaceTrusted() {
			t.Fatal("harness workspace should start untrusted")
		}
		d := h.open("main.go")
		settleEditorConfig(h, d)
		if d.indentResolution.styleSource != indentSourceEditorConfig || d.indentResolution.width != 2 {
			t.Fatalf("untrusted workspace editorconfig resolution = %+v, want editorconfig space 2", d.indentResolution)
		}
	})
}
