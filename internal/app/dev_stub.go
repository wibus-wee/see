//go:build !dev

package app

import "github.com/egoist/mygo/ui"

// A build without the dev tag has no dev mode: it adds no pane to the
// settings window, no row to turn one on, and draws nothing, whatever the
// environment says. See dev.go for what a dev build adds.

func devEnabled() bool { return false }

func devPanes(bool) []settingsPane { return nil }

func devSettingsSections(bool) []settingsSection { return nil }

func (a *App) devSettingRow(*ui.Context) {}

func (a *App) devPane(*ui.Context) {}
