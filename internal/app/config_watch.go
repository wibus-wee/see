package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"see/internal/config"
	"see/internal/datadir"
	"see/locales"
)

const configWatchStoppedNotice = "Settings live reload stopped until restart."

type configPrefsSnapshot struct {
	language            string
	appearance          string
	colorTheme          string
	modules             config.ModulesConfig
	gitAutoFetch        bool
	gitAutoDiscover     bool
	vibrancy            mygo.Vibrancy
	termFontSize        float64
	termFontWeight      int
	termLineHeight      float64
	termScrollDiscrete  float64
	termScrollPrecision float64
	termFontFeatures    []string
	editorFontFeatures  []string
	betaCfg             *config.Config
}

type configReloadDiff struct {
	languageChanged            bool
	appearanceChanged          bool
	colorThemeChanged          bool
	vibrancyChanged            bool
	gitAutoFetchChanged        bool
	gitAutoDiscoverChanged     bool
	termFontValuesChanged      bool
	termScrollDiscreteChanged  bool
	termScrollPrecisionChanged bool
	termFeaturesChanged        bool
	editorFeaturesChanged      bool
	prevModules                config.ModulesConfig
	prevBetaCfg                *config.Config
}

func cloneBetaConfig(src map[string]config.BetaFeature) *config.Config {
	if len(src) == 0 {
		return &config.Config{}
	}
	cloned := make(map[string]config.BetaFeature, len(src))
	for id, feat := range src {
		f := config.BetaFeature{Enabled: feat.Enabled}
		if len(feat.Settings) > 0 {
			f.Settings = maps.Clone(feat.Settings)
		}
		cloned[id] = f
	}
	return &config.Config{Beta: cloned}
}

func snapshotConfigPrefs(cfg *config.Config) configPrefsSnapshot {
	if cfg == nil {
		return configPrefsSnapshot{betaCfg: &config.Config{}}
	}
	return configPrefsSnapshot{
		language:            cfg.Language,
		appearance:          cfg.Appearance,
		colorTheme:          cfg.ColorTheme,
		modules:             cfg.Modules,
		gitAutoFetch:        cfg.GitAutoFetchEnabled(),
		gitAutoDiscover:     cfg.GitAutoDiscover,
		vibrancy:            projectWindowVibrancy(cfg),
		termFontSize:        cfg.TerminalFontSize(),
		termFontWeight:      cfg.TermFontWeight,
		termLineHeight:      cfg.TermLineHeight,
		termScrollDiscrete:  cfg.TermScrollDiscrete,
		termScrollPrecision: cfg.TermScrollPrecision,
		termFontFeatures:    slices.Clone(cfg.TermFontFeatures),
		editorFontFeatures:  slices.Clone(cfg.EditorFontFeatures),
		betaCfg:             cloneBetaConfig(cfg.Beta),
	}
}

func diffConfigPrefs(prev configPrefsSnapshot, next *config.Config) configReloadDiff {
	if next == nil {
		return configReloadDiff{prevModules: prev.modules, prevBetaCfg: prev.betaCfg}
	}
	return configReloadDiff{
		languageChanged:            next.Language != prev.language,
		appearanceChanged:          next.Appearance != prev.appearance,
		colorThemeChanged:          next.ColorTheme != prev.colorTheme,
		vibrancyChanged:            projectWindowVibrancy(next) != prev.vibrancy,
		gitAutoFetchChanged:        next.GitAutoFetchEnabled() != prev.gitAutoFetch,
		gitAutoDiscoverChanged:     next.GitAutoDiscover != prev.gitAutoDiscover,
		termFontValuesChanged:      next.TerminalFontSize() != prev.termFontSize || next.TermFontWeight != prev.termFontWeight || next.TermLineHeight != prev.termLineHeight,
		termScrollDiscreteChanged:  next.TermScrollDiscrete != prev.termScrollDiscrete,
		termScrollPrecisionChanged: next.TermScrollPrecision != prev.termScrollPrecision,
		termFeaturesChanged:        !slices.Equal(next.TermFontFeatures, prev.termFontFeatures),
		editorFeaturesChanged:      !slices.Equal(next.EditorFontFeatures, prev.editorFontFeatures),
		prevModules:                prev.modules,
		prevBetaCfg:                prev.betaCfg,
	}
}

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
	statePath := config.StatePath(cfgPath)
	dir := filepath.Dir(cfgPath)
	base := filepath.Base(cfgPath)
	stateBase := ""
	if statePath != "" {
		stateBase = filepath.Base(statePath)
	}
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
			cfgTouched := false
			stateTouched := false
			wakaTouched := false
			for _, ev := range evs {
				if ev.Path == base || ev.OldPath == base || filepath.Base(ev.Path) == base {
					cfgTouched = true
				}
				if stateBase != "" && (ev.Path == stateBase || ev.OldPath == stateBase || filepath.Base(ev.Path) == stateBase) {
					stateTouched = true
				}
				if ev.Path == "wakatime.key" || ev.OldPath == "wakatime.key" || filepath.Base(ev.Path) == "wakatime.key" {
					wakaTouched = true
				}
			}
			if cfgTouched {
				a.post.Post(func() { a.reloadConfigLive(cfgPath) })
			}
			if stateTouched {
				a.post.Post(func() { a.reloadStateLive(statePath) })
			}
			if wakaTouched {
				a.post.Post(a.syncWakaTimeKey)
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
	if res.ModalChanged && a.modal.store != nil && a.cfg.State() != nil && a.cfg.State().ModalState != nil {
		a.modal.store.RestoreState(a.cfg.State().ModalState)
	}
}

func (a *App) syncWakaTimeKey() {
	if a.wakaTime == nil || a.cfg == nil {
		return
	}
	key := strings.TrimSpace(a.cfg.WakaTimeKey())
	if key != a.wakaTime.configuredKey {
		a.wakaTime.configure(key)
	}
}

// reloadConfigLive reloads user configuration on disk edits while preserving
// active machine state and keeping previous valid settings intact on parse failure.
func (a *App) reloadConfigLive(path string) {
	configSaveMu.Lock()
	if path == "" || a.cfg == nil {
		configSaveMu.Unlock()
		return
	}
	if raw, err := os.ReadFile(path); err == nil && a.cfg.MatchesDiskDigest(raw) {
		configSaveMu.Unlock()
		return
	}
	configSaveMu.Unlock()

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
	if next == nil || a.cfg == nil {
		return
	}
	configSaveMu.Lock()
	prev := snapshotConfigPrefs(a.cfg)
	a.cfg.ReplacePreferences(next)
	diff := diffConfigPrefs(prev, a.cfg)
	configSaveMu.Unlock()

	if diff.languageChanged {
		mygo.App.SetLocale(a.cfg.Language)
	}
	if diff.appearanceChanged {
		a.host.SetAppearance(a.cfg.Appearance)
	}
	applyIconThemes(a.cfg)
	refreshIconThemes(a.cfg, runtime.GOOS)
	refreshSidebarDensity()
	if diff.vibrancyChanged && a.vibrancyChanged != nil {
		a.vibrancyChanged()
	}
	a.syncWakaTimeKey()
	a.host.RefreshMenu()

	if a.configReloaded != nil {
		a.configReloaded(diff)
		return
	}
	a.applyConfigReloadWindow(diff)
	if a.editorPrefsChanged != nil {
		a.editorPrefsChanged()
	}
}

func (a *App) applyConfigReloadWindow(diff configReloadDiff) {
	if a.cfg == nil {
		return
	}
	if diff.colorThemeChanged {
		a.reloadActiveTheme()
	}
	a.applyModuleTogglesDiff(diff.prevModules)
	if diff.gitAutoFetchChanged && a.cfg.Modules.GitEnabled() && diff.prevModules.GitEnabled() {
		a.startGitAutoFetch()
	}
	if diff.gitAutoDiscoverChanged && a.cfg.Modules.GitEnabled() && diff.prevModules.GitEnabled() {
		a.refreshGitDiscovery()
	}
	a.applyTerminalPrefs()
	a.applyEditorPrefsAll()
	a.clearChangedSettingsDrafts(diff)
	bumpGitView(a.editorSettingsRevision)
	a.host.RefreshMenu()
}

func (a *App) clearChangedSettingsDrafts(diff configReloadDiff) {
	if diff.languageChanged {
		a.settings.languageChoiceSet = false
	}
	for id := range a.settings.betaDrafts {
		feature, key, ok := strings.Cut(id, "\x00")
		if !ok {
			delete(a.settings.betaDrafts, id)
			continue
		}
		if diff.prevBetaCfg == nil || diff.prevBetaCfg.BetaString(feature, key) != a.cfg.BetaString(feature, key) {
			delete(a.settings.betaDrafts, id)
		}
	}
	if diff.termFontValuesChanged {
		a.settings.fontValuesSet = false
	}
	if diff.termScrollDiscreteChanged {
		a.settings.termWheelRows = 0
	}
	if diff.termScrollPrecisionChanged {
		a.settings.termTrackpadScale = 0
	}
	if diff.termFeaturesChanged {
		a.settings.termFeaturesDraft = ""
	}
	if diff.editorFeaturesChanged {
		a.settings.editorFeaturesDraft = ""
	}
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
