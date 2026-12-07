package app

import (
	"see/locales"
	"testing"
)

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

func TestSettingsStepFromSearchDetail(t *testing.T) {
	a := &App{}
	a.settings.pane = "search/scope"
	a.settingsStep("", false)
	if a.settings.pane != "terminal" {
		t.Fatalf("Down from a Search detail selected %q", a.settings.pane)
	}
}
