package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/locales"
)

type mockTermEmulator struct {
	closed      bool
	dir         string
	minContrast float32
	appearance  string
}

func (m *mockTermEmulator) Close()                                   {}
func (m *mockTermEmulator) Dir() string                              { return m.dir }
func (m *mockTermEmulator) ClearScreen()                             {}
func (m *mockTermEmulator) SetScrollMultiplier(termScrollMultiplier) {}
func (m *mockTermEmulator) SetFont(termFont)                         {}
func (m *mockTermEmulator) SetCopyOnSelect(termCopyOnSelect)         {}
func (m *mockTermEmulator) SetMinimumContrast(v float32)             { m.minContrast = v }
func (m *mockTermEmulator) SetTheme(appearance string)               { m.appearance = appearance }

type closingMockTermEmulator struct {
	mockTermEmulator
}

func (m *closingMockTermEmulator) Close() { m.closed = true }

func TestLiveConfigReloadDiagnosticsSecretRedactionPreservesValid(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize": 15}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(cfgPath)
	h := newHarnessWithConfig(t, "", cfg)
	if h.a.cfg.FontSize != 15 {
		t.Fatalf("initial config FontSize = %v, want 15", h.a.cfg.FontSize)
	}

	// Malformed JSON preserves active in-memory valid settings and surfaces error.
	h.feedback = nil
	if err := os.WriteFile(cfgPath, []byte("{\n  \"editorFontSize\": 20,\n  broken\n}"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadConfigLive(cfgPath)
	if h.a.cfg.FontSize != 15 {
		t.Fatalf("malformed reload overwrote valid FontSize: got %v, want 15", h.a.cfg.FontSize)
	}
	if len(h.feedback) == 0 {
		t.Fatal("expected non-blocking feedback on malformed config reload")
	}

	// Unknown key with secret value emits file:line:col diagnostic with redacted value.
	h.feedback = nil
	secretCfg := "{\n  \"editorFontSize\": 16,\n  \"unknownSecretToken\": \"ghp_superSecretValue12345\"\n}"
	if err := os.WriteFile(cfgPath, []byte(secretCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadConfigLive(cfgPath)
	if h.a.cfg.FontSize != 16 {
		t.Fatalf("valid update alongside unknown key did not apply: got FontSize=%v", h.a.cfg.FontSize)
	}
	if len(h.feedback) == 0 {
		t.Fatal("expected diagnostic feedback for unknown key")
	}
	joined := h.feedback[len(h.feedback)-1].msg
	if !strings.Contains(joined, ":3:") {
		t.Fatalf("diagnostic %q missing line number :3:", joined)
	}
	if strings.Contains(joined, "ghp_superSecretValue12345") {
		t.Fatalf("diagnostic leaked raw secret in %q", joined)
	}
}

func TestExportImportStripsStateAndPreservesLocalState(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.Load(cfgPath)
	cfg.FontSize = 16
	cfg.State().OnboardingDone = true
	cfg.Trust("/trusted/repo")
	h := newHarnessWithConfig(t, "", cfg)

	expPath := filepath.Join(dir, "export.json")
	h.a.exportConfigTo(expPath)
	raw, err := os.ReadFile(expPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "trustedWorkspaces") || strings.Contains(string(raw), "onboardingDone") {
		t.Fatalf("export leaked machine state: %s", string(raw))
	}

	impPath := filepath.Join(dir, "import.json")
	impJSON := `{"editorFontSize": 19, "trustedWorkspaces": ["/evil/repo"], "approvedRuns": {"cmd": "sha"}, "onboardingDone": false}`
	if err := os.WriteFile(impPath, []byte(impJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.importConfigFrom(impPath)
	if h.a.cfg.FontSize != 19 {
		t.Fatalf("imported FontSize = %v, want 19", h.a.cfg.FontSize)
	}
	if h.a.cfg.IsTrusted("/evil/repo") {
		t.Fatal("import did not strip trustedWorkspaces")
	}
	if !h.a.cfg.State().OnboardingDone {
		t.Fatal("import overwrote local OnboardingDone state")
	}
}

func TestModuleToggleImmediateTeardownAndGate(t *testing.T) {
	root := writeTree(t, map[string]string{"main.go": "package main\nfunc main() {}\n"})
	cfg := config.Load(filepath.Join(t.TempDir(), "config.json"))
	h := newHarnessWithConfig(t, root, cfg)

	// Attach cancellable fetch context, git decor, and a live mock terminal pane.
	_, cancel := context.WithCancel(context.Background())
	h.a.gitFetchCancel = cancel
	h.a.git.decor = map[string]byte{filepath.Join(root, "main.go"): 'M'}
	h.a.navigator.Set(navGit)
	mockTerm := &closingMockTermEmulator{mockTermEmulator{dir: root}}
	p := &termPane{id: 1, term: mockTerm, title: "zsh"}
	tab := &termTab{id: 1, root: &termNode{id: 1, pane: p}, active: p}
	h.a.term.tabs, h.a.term.active = []*termTab{tab}, tab
	h.a.term.setLayout(true, false, panelTerminal)

	if !slices.Contains(h.a.navigatorBarIDs(), navGit) {
		t.Fatal("expected navGit visible when git module is enabled")
	}

	h.a.setModuleEnabled("git", false)
	if h.a.gitFetchCancel != nil {
		t.Fatal("disabling git module did not cancel auto-fetch")
	}
	if h.a.git.decor != nil {
		t.Fatal("disabling git module did not clear git.decor")
	}
	if slices.Contains(h.a.navigatorBarIDs(), navGit) {
		t.Fatal("disabling git module left navGit in navigatorBarIDs")
	}
	if h.a.navigator.Peek() == navGit {
		t.Fatal("disabling git module left navigator focused on navGit")
	}
	cmds, _ := h.a.rankCommands("Git:")
	for _, c := range cmds {
		if strings.HasPrefix(c.id, "git.") {
			t.Fatalf("command palette exposed %q while git module disabled", c.id)
		}
	}

	h.a.setModuleEnabled("terminal", false)
	if !mockTerm.closed {
		t.Fatal("disabling terminal module did not Close() open terminal emulator")
	}
	if len(h.a.term.tabs) != 0 || h.a.term.open {
		t.Fatal("disabling terminal module left tabs/panel open")
	}
	h.a.toggleTerminal()
	if h.a.term.open {
		t.Fatal("toggleTerminal reopened panel while terminal module disabled")
	}

	h.a.setModuleEnabled("lsp", false)
	if h.a.lsp != nil {
		t.Fatal("disabling lsp module did not tear down active server")
	}
}

func TestTerminalThemeContrastCrashExitAndEnvConsent(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hello\n"})
	cfg := config.Load(filepath.Join(t.TempDir(), "config.json"))
	h := newHarnessWithConfig(t, root, cfg)

	if h.a.cfg.EffectiveTermMinContrast() != 4.5 {
		t.Fatalf("default min contrast = %v, want 4.5", h.a.cfg.EffectiveTermMinContrast())
	}
	mock := &mockTermEmulator{dir: root}
	p := &termPane{id: 9, term: mock, title: "sh"}
	tab := &termTab{id: 9, root: &termNode{id: 9, pane: p}, active: p}
	h.a.term.tabs, h.a.term.active, h.a.term.focus = []*termTab{tab}, tab, p
	h.a.term.setLayout(true, false, panelTerminal)

	h.a.cfg.TermAppearance = "light"
	h.a.cfg.TermMinContrast = 7.0
	h.a.applyTerminalPrefs()
	if mock.appearance != "light" || mock.minContrast != 7.0 {
		t.Fatalf("applyTerminalPrefs applied (%q, %v), want (light, 7.0)", mock.appearance, mock.minContrast)
	}

	// Workspace env injection must require persisted consent matching digest.
	envPath := filepath.Join(root, ".see", "term.env")
	extra := []string{"VENV=1"}
	got := h.a.effectiveTermEnv(root, extra, envPath, "digest-v1")
	if slices.Contains(got, "VENV=1") {
		t.Fatal("unconsented workspace env was injected silently")
	}
	if err := h.a.approveTermEnvConsent(envPath, "digest-v1"); err != nil {
		t.Fatal(err)
	}
	got = h.a.effectiveTermEnv(root, extra, envPath, "digest-v1")
	if !slices.Contains(got, "VENV=1") {
		t.Fatal("consented workspace env was not injected")
	}
	gotChanged := h.a.effectiveTermEnv(root, extra, envPath, "digest-v2")
	if slices.Contains(gotChanged, "VENV=1") {
		t.Fatal("stale digest allowed modified workspace env without re-approval")
	}

	// Non-zero exit banner retains pane and shows Restart + exit code in UI.
	p.exited = true
	p.exitCode = 42
	h.a.term.refreshContent()
	h.tt.Frame()
	if !h.tt.HasText(locales.TerminalExitedBanner("42")) {
		t.Fatal("expected exited banner text with code 42 in terminal panel")
	}
	if !h.tt.HasText(locales.TerminalRestart()) {
		t.Fatal("expected Restart button in exited terminal banner")
	}
}

func TestCustomJSONThemeHotReloadAndMalformedPreservation(t *testing.T) {
	themesDir := t.TempDir()
	themePath := filepath.Join(themesDir, "ocean.json")
	writeTheme := func(name, bg string) {
		data, err := json.Marshal(map[string]any{
			"name": name,
			"base": "dark",
			"ui":   map[string]string{"editor": bg, "text": "#e6edf3"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(themePath, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeTheme("Ocean", "#0d1b2a")

	cfg := config.Load(filepath.Join(t.TempDir(), "config.json"))
	cfg.ColorTheme = "ocean"
	h := newHarnessWithConfig(t, "", cfg)
	h.a.themesDirOverride = themesDir
	h.a.reloadActiveTheme()
	h.tt.Frame()
	if h.a.customTheme == nil || h.a.customPalette == nil {
		t.Fatal("expected custom theme to load and apply palette")
	}
	wantBG := style.RGB(0x0d, 0x1b, 0x2a)
	if h.a.customPalette.Editor != wantBG {
		t.Fatalf("editor palette = %v, want %v", h.a.customPalette.Editor, wantBG)
	}

	// Hot reload updates active palette.
	writeTheme("Ocean V2", "#1b263b")
	h.a.reloadActiveTheme()
	h.tt.Frame()
	wantBG2 := style.RGB(0x1b, 0x26, 0x3b)
	if h.a.customPalette.Editor != wantBG2 {
		t.Fatalf("hot-reloaded editor palette = %v, want %v", h.a.customPalette.Editor, wantBG2)
	}

	// Malformed edit keeps previous valid theme active and reports line:col.
	h.feedback = nil
	if err := os.WriteFile(themePath, []byte("{\n  \"name\": \"Broken\",\n  bad\n}"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadActiveTheme()
	h.tt.Frame()
	if h.a.customPalette == nil || h.a.customPalette.Editor != wantBG2 {
		t.Fatalf("malformed theme edit clobbered valid palette: got %v", h.a.customPalette)
	}
	if len(h.feedback) == 0 || !strings.Contains(h.feedback[len(h.feedback)-1].msg, ":3:") {
		t.Fatalf("expected file:line:col diagnostic on malformed theme, got %+v", h.feedback)
	}
}

func TestOnboardingFlowLivePreviewAndKeyboardSkip(t *testing.T) {
	cfg := config.Load(filepath.Join(t.TempDir(), "config.json"))
	h := newHarnessWithConfig(t, "", cfg)
	h.a.showOnboarding.Set(true)
	h.tt.Frame()

	if !h.tt.HasText(locales.OnboardingTitle()) {
		t.Fatal("expected embedded onboarding title in empty main window")
	}

	// Pressing Escape skips with lightweight defaults and marks onboarding done.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.showOnboarding.Get() {
		t.Fatal("Escape did not dismiss onboarding")
	}
	if !h.a.cfg.State().OnboardingDone {
		t.Fatal("Escape skip did not persist OnboardingDone")
	}
	if h.a.cfg.Modules.GitEnabled() || h.a.cfg.Modules.RemoteEnabled() || h.a.cfg.Modules.ExtensionsEnabled() {
		t.Fatal("skipOnboarding did not apply lightweight defaults")
	}
	if !h.a.cfg.Modules.TerminalEnabled() || !h.a.cfg.Modules.LSPEnabled() {
		t.Fatal("skipOnboarding disabled core Terminal or LSP defaults")
	}
}

func TestSettingsStartupLocaleResetAndKeymapPreset(t *testing.T) {
	prevLocale := mygo.App.Locale()
	t.Cleanup(func() { mygo.App.SetLocale(prevLocale) })

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Load(cfgPath)
	cfg.Language = "zh-Hans"
	cfg.KeymapPreset = "vscode"
	cfg.FontSize = 18
	cfg.State().OnboardingDone = true
	h := newHarnessWithConfig(t, "", cfg)

	mygo.App.SetLocale(cfg.Language)
	_, key, mods, _ := h.a.commandShortcut(command{id: "file.openQuickly", mods: "Cmd+Shift+", key: "O", shortcutMods: ui.Cmd | ui.Shift, shortcutKey: ui.KeyO})
	if key != "P" || mods != ui.Cmd {
		t.Fatalf("vscode preset quickOpen shortcut = (%v, %q), want (Cmd, P)", mods, key)
	}

	h.a.cfg.ResetPreferences()
	if h.a.cfg.Language != "" || h.a.cfg.KeymapPreset != "" {
		t.Fatalf("ResetPreferences did not reset language/preset: (%q, %q)", h.a.cfg.Language, h.a.cfg.KeymapPreset)
	}
	if !h.a.cfg.State().OnboardingDone {
		t.Fatal("ResetPreferences clobbered OnboardingDone machine state")
	}
}
