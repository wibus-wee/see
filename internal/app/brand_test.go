package app

import (
	"testing"

	"github.com/egoist/mygo"

	"see/internal/assets"
)

func TestCanaryBranding(t *testing.T) {
	old := mygo.App.Version()
	defer mygo.App.SetVersion(old)

	mygo.App.SetVersion("0.3.18-canary.42")
	if got := appName(); got != "See Canary" {
		t.Errorf("canary appName = %q", got)
	}
	if got := appIcon(); got != assets.CanaryIcon {
		t.Error("canary build does not use the Canary icon")
	}

	mygo.App.SetVersion("0.3.18")
	if got := appName(); got != "See" {
		t.Errorf("stable appName = %q", got)
	}
	if got := appIcon(); got != assets.Icon {
		t.Error("stable build does not use the stable icon")
	}
}
