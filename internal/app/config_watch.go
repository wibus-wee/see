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
	if a.configWatchCancel != nil {
		a.configWatchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.configWatchCancel = cancel
	cfgPath := a.cfg.Path()
	statePath := config.StatePath(cfgPath)
	dir := filepath.Dir(cfgPath)
	base := filepath.Base(cfgPath)
	stateBase := ""
	if statePath != "" {
		stateBase = filepath.Base(statePath)
	}
	a.safeGo("app/config_watch/startConfigWatch", func() {
		w, err := watch(ctx, dir, mygo.FileWatchOptions{})
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				a.post.Post(func() {
					if ctx.Err() != nil {
						return
					}
					a.logf("config watch: %v", err)
					a.note(configWatchStoppedNotice)
				})
			}
			return
		}
		defer w.Close()
		for {
			evs, err := w.Next(ctx)
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
					a.post.Post(func() {
						if ctx.Err() != nil {
							return
						}
						a.logf("config watch: %v", err)
						a.note(configWatchStoppedNotice)
					})
				}
				return
			}
			cfgTouched := false
			stateTouched := false
			for _, ev := range evs {
				if ev.Path == base || ev.OldPath == base || filepath.Base(ev.Path) == base {
					cfgTouched = true
				}
				if stateBase != "" && (ev.Path == stateBase || ev.OldPath == stateBase || filepath.Base(ev.Path) == stateBase) {
					stateTouched = true
				}
			}
			if cfgTouched {
				a.post.Post(func() { a.reloadConfigLive(cfgPath) })
			}
			if stateTouched {
				a.post.Post(func() { a.reloadStateLive(statePath) })
			}
		}
	})
}

// reloadStateLive merges non-conflicting external state.json updates written by
// concurrent instances into the running process without overwriting local
// unsaved mutations.
func (a *App) reloadStateLive(statePath string) {
	if statePath == "" || a.cfg == nil {
		return
	}
	configSaveMu.Lock()
	res, err := a.cfg.ReloadStateExternal(statePath)
	configSaveMu.Unlock()
	if err != nil {
		a.logWarnf("see: state reload: %v", err)
		return
	}
	if !res.Changed {
		return
	}
	if res.RecentChanged {
		a.cfg.NotifyRecentChanged()
	}
	if res.TrustedChanged {
		a.syncTrustState()
		a.notifyTrustChanged()
	}
	if res.ModalChanged && a.modalEngine != nil && a.cfg.State() != nil && a.cfg.State().ModalState != nil {
		a.modalEngine.RestoreState(a.cfg.State().ModalState)
	}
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
