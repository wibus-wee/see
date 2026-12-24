package app

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"see/internal/assets"
)

func canaryBuild() bool {
	return strings.Contains(mygo.App.Version(), "-canary.")
}

func appName() string {
	if canaryBuild() {
		return "See Canary"
	}
	return "See"
}

func appIcon() *ui.SVG {
	if canaryBuild() {
		return assets.CanaryIcon
	}
	return assets.Icon
}
