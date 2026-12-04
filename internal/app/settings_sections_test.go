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
