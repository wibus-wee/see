package app

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"see/locales"
)

func TestCodeIntelligenceUsesBracesIcon(t *testing.T) {
	for _, pane := range (&App{}).visibleSettings("") {
		if pane.id != "intelligence" {
			continue
		}
		if pane.icon != icons.Braces || symbolNameForTheme(pane.icon, true) != "curlybraces" {
			t.Fatal("Code Intelligence should use braces with a matching SF Symbol")
		}
		return
	}
	t.Fatal("missing Code Intelligence pane")
}

func TestSettingsSearchFindsMovedRowsInTheirNewPanes(t *testing.T) {
	a := &App{}
	for _, tc := range []struct{ query, want string }{
		{locales.Appearance(), "appearance"},
		{locales.SidebarVibrancy(), "appearance"},
		{locales.VibrancyMaterial(), "appearance"},
		{appearanceSettingsText("productIconTheme"), "appearance"},
		{appearanceSettingsText("fileIconTheme"), "appearance"},
		{sourceControlSettingsTitle(), "source-control"},
		{locales.MsgGitStatusInTheNavigator(), "source-control"},
		{locales.AutoDiscoverGitRepositories(), "source-control"},
		{locales.AutoFetchGitRepositories(), "source-control"},
		{locales.MsgShowUnchangedDiffLines(), "source-control"},
		{locales.MsgDiffLayout(), "source-control"},
		{locales.MsgHiddenNames(), "general"},
	} {
		want := []string{tc.want}
		if runtime.GOOS != "darwin" && (tc.query == appearanceSettingsText("productIconTheme") || tc.query == appearanceSettingsText("fileIconTheme")) {
			want = nil
		}
		var got []string
		for _, pane := range a.visibleSettings(tc.query) {
			got = append(got, pane.id)
		}
		if !slices.Equal(got, want) {
			t.Errorf("search %q found %v, want %v", tc.query, got, want)
		}
	}
}

func TestSettingsSidebarOpensAppearanceAndSourceControl(t *testing.T) {
	h, tt := sidebarTester(t)
	for _, tc := range []struct {
		title, pane string
		rows        []string
	}{
		{locales.Appearance(), "appearance", []string{
			locales.System(), locales.Light(), locales.Dark(),
			locales.SidebarVibrancy(), locales.VibrancyMaterial(),
			appearanceSettingsText("productIconTheme"), appearanceSettingsText("fileIconTheme"),
		}},
		{sourceControlSettingsTitle(), "source-control", []string{
			locales.MsgGitStatusInTheNavigator(), locales.AutoDiscoverGitRepositories(), locales.AutoFetchGitRepositories(),
			locales.MsgShowUnchangedDiffLines(), locales.MsgDiffLayout(),
		}},
	} {
		if err := tt.Click(tc.title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		if h.a.settings.pane != tc.pane {
			t.Fatalf("clicking %q opened %q, want %q", tc.title, h.a.settings.pane, tc.pane)
		}
		for _, row := range tc.rows {
			want := runtime.GOOS == "darwin" || (row != appearanceSettingsText("productIconTheme") && row != appearanceSettingsText("fileIconTheme"))
			if _, ok := tt.Find(row); ok != want {
				t.Errorf("%q pane: found %q = %v, want %v", tc.title, row, ok, want)
			}
		}
	}
}

func TestSettingsNavigationFindsIntegrationBySectionAndKeyword(t *testing.T) {
	for _, query := range []string{locales.SettingsIntegrations(), "time tracking", "api key", "wakatime"} {
		a := &App{}
		a.settings.pane = "general"
		a.settingsStep(query, false)
		if a.settings.pane != "wakatime" {
			t.Errorf("search %q navigated to %q", query, a.settings.pane)
		}
	}
}

func TestSettingsSearchFindsFileNesting(t *testing.T) {
	for _, query := range []string{"nesting", "nested files", "嵌套"} {
		a := &App{}
		a.settingsStep(query, false)
		if a.settings.pane != "general" {
			t.Errorf("search %q navigated to %q", query, a.settings.pane)
		}
	}
}

func TestBetaPaneDoesNotAdvertiseVibrancy(t *testing.T) {
	a := &App{}
	for _, query := range []string{"vibrancy", "毛玻璃", "边栏毛玻璃"} {
		for _, pane := range a.visibleSettings(query) {
			if pane.id == "beta" {
				t.Errorf("search %q matched the beta pane", query)
			}
		}
	}
}

func TestSettingsStepFromSearchDetail(t *testing.T) {
	a := &App{}
	a.settings.pane = "search/scope"
	a.settingsStep("", false)
	if a.settings.pane != "terminal" {
		t.Fatalf("Down from a Search detail selected %q", a.settings.pane)
	}
}
