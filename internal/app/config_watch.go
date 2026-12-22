package app

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"see/internal/config"
	"see/internal/datadir"
	"see/locales"
)

const configWatchStoppedNotice = "Settings live reload stopped until restart."

func configDiagnosticsNote(cfg *config.Config) string {
	diags := cfg.Diagnostics()
	if len(diags) == 0 {
		return ""
	}
	details := make([]string, len(diags))
	for i, d := range diags {
		details[i] = d.Error()
	}
	return locales.Catalog.Format(i18n.Locale(), "msgConfigLoadProblem", map[string]any{"detail": strings.Join(details, "; ")})
}

func (a *App) startConfigWatch() {
	watch := watchFiles
	if watch == nil || a.cfg == nil || a.cfg.Path() == "" {
		return
	}
	cfgPath := a.cfg.Path()
	a.watchers.stopRetry(watchKindConfig, cfgPath)
	if a.configWatchCancel != nil {
		a.configWatchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.configWatchCancel = cancel
	dir := filepath.Dir(cfgPath)
	base := filepath.Base(cfgPath)
	reportFailure := func(err error) {
		a.post.Post(func() {
			if ctx.Err() != nil {
				return
			}
			prevStatus, _, hadPrev := a.watchers.statusOf(watchKindConfig, cfgPath)
			a.logf("config watch: %v", err)
			if !hadPrev || prevStatus != watchFailed {
				a.note(locales.MsgConfigWatchStopped())
			}
			a.watchers.setStatus(watchKindConfig, cfgPath, watchFailed, err)
			a.watchers.scheduleRetry(ctx, a.post.Post, watchKindConfig, cfgPath, func() {
				if ctx.Err() == nil {
					a.startConfigWatch()
				}
			})
		})
	}
	a.safeGo("app/config_watch/startConfigWatch", func() {
		w, err := watch(ctx, dir, mygo.FileWatchOptions{})
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				reportFailure(err)
			}
			return
		}
		a.post.Post(func() {
			if ctx.Err() == nil {
				a.watchers.setStatus(watchKindConfig, cfgPath, watchActive, nil)
			}
		})
		defer w.Close()
		for {
			evs, err := w.Next(ctx)
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
					reportFailure(err)
				}
				return
			}
			touched := false
			for _, ev := range evs {
				if ev.Path == base || ev.OldPath == base || filepath.Base(ev.Path) == base {
					touched = true
					break
				}
			}
			if touched {
				a.post.Post(func() { a.reloadConfigLive(cfgPath) })
			}
		}
	})
}

// reloadConfigLive reloads user configuration on disk edits while preserving
// active machine state and keeping previous valid settings intact on parse failure.
func (a *App) reloadConfigLive(path string) {
	if path == "" || a.cfg == nil {
		return
	}
	next := config.Load(path)
	if diags := next.Diagnostics(); len(diags) > 0 {
		for _, d := range diags {
			a.logWarnf("see: settings: %s", d.Error())
		}
		a.fail(configDiagnosticsNote(next))
	}
	// If the file itself failed to read or parse, preserve in-memory valid settings.
	for _, issue := range next.Issues() {
		if issue.Kind == config.IssueReadFailed || issue.Kind == config.IssueParseFailed {
			return
		}
	}
	a.applyLoadedConfig(next)
}

func (a *App) applyLoadedConfig(next *config.Config) {
	if next == nil {
		return
	}
	prevLang := a.cfg.Language
	prevApp := a.cfg.Appearance
	prevTheme := a.cfg.ColorTheme
	a.cfg.ReplacePreferences(next)
	if a.cfg.Language != prevLang {
		mygo.App.SetLocale(a.cfg.Language)
		a.settings.languageChoiceSet = false
	}
	if a.cfg.Appearance != prevApp {
		a.host.SetAppearance(a.cfg.Appearance)
	}
	if a.cfg.ColorTheme != prevTheme {
		a.reloadActiveTheme()
	}
	applyIconThemes(a.cfg)
	a.applyModuleToggles()
	a.applyTerminalPrefs()
	a.applyEditorPrefsAcrossWindows()
	a.settings.betaDrafts = nil
	a.settings.fontValuesSet = false
	a.settings.termWheelRows, a.settings.termTrackpadScale = 0, 0
	a.settings.termFeaturesDraft, a.settings.editorFeaturesDraft = "", ""
	refreshIconThemes(a.cfg, runtime.GOOS)
	refreshSidebarDensity()
	bumpGitView(a.editorSettingsRevision)
	a.host.RefreshMenu()
}

func (a *App) exportConfigTo(dstPath string) {
	if err := a.cfg.ExportConfig(dstPath); err != nil {
		a.fail(err.Error())
		return
	}
	a.flash(locales.SettingsConfigExported())
}

func (a *App) importConfigFrom(srcPath string) {
	next, stripped, err := a.cfg.ImportConfig(srcPath)
	if err != nil {
		a.fail(err.Error())
		return
	}
	a.applyLoadedConfig(next)
	if len(stripped) > 0 {
		a.note(locales.SettingsConfigImportStripped(strings.Join(stripped, ", ")))
	} else {
		a.flash(locales.SettingsConfigImported())
	}
}

func (a *App) importPortableHostConfig() {
	r, err := datadir.Resolve()
	if err != nil {
		a.fail(err.Error())
		return
	}
	hostCfgDir := a.portableHostConfigDir
	if hostCfgDir == "" {
		if d, err := datadir.HostUserConfigDir(); err == nil {
			hostCfgDir = d
		}
	}
	if err := datadir.ImportFromHost(r, hostCfgDir); err != nil {
		a.fail(err.Error())
		return
	}
	a.portableImportAvailable = false
	a.reloadConfigLive(r.ConfigFile())
	a.flash(locales.SettingsConfigImported())
}
