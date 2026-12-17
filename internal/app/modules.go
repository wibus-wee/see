package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/datadir"
	"see/internal/extensions"
	"see/internal/secrets"
	"see/locales"
)

func (a *App) extensionsDir() string {
	if a.extensionsDirOverride != "" {
		return a.extensionsDirOverride
	}
	r, err := datadir.Resolve()
	if err != nil {
		return ""
	}
	return r.ExtensionsDir()
}

func (a *App) secretStore() *secrets.Store {
	if a.secretsStore == nil {
		if st, err := secrets.NewDefaultStore(); err == nil {
			a.secretsStore = st
		}
	}
	return a.secretsStore
}

// applyModuleToggles enforces runtime subsystem switches immediately: disabling a
// module tears down its background processes, watchers, tickers, and caches, and
// hides its UI affordances; re-enabling initializes it lazily on demand.
func (a *App) applyModuleToggles() {
	if a.cfg == nil {
		return
	}
	mods := a.cfg.Modules

	// LSP module: tear down all active servers and clear diagnostics if disabled;
	// lazily restart if enabled in a trusted workspace.
	if !mods.LSPEnabled() {
		a.stopLanguageServers()
		a.cancelNav()
		a.invalidateHover()
		for _, d := range a.docs {
			d.diagnostics = nil
			for _, g := range a.groups() {
				if st := g.eds[d.path]; st != nil && d.buf != nil {
					st.SetDiagnostics(d.buf.Version(), nil)
				}
			}
		}
	} else if a.root != "" && a.lsp == nil && a.workspaceTrusted() {
		a.initLanguageServers()
		a.openServerDocuments(nil)
	}

	// Terminal module: terminate all running PTYs and hide terminal view.
	if !mods.TerminalEnabled() {
		a.closeTerminals()
		if a.term.open && a.term.view == panelTerminal {
			a.term.setLayout(false, false, a.term.view)
		}
	}

	// Git module: stop periodic fetch ticker, watches, clear caches, hide Git tab.
	if !mods.GitEnabled() {
		a.stopGitAutoFetch()
		for dir, w := range a.git.metadataWatches {
			if w != nil && w.cancel != nil {
				w.cancel()
			}
			delete(a.git.metadataWatches, dir)
		}
		for root, w := range a.git.workingTreeWatches {
			if w != nil && w.cancel != nil {
				w.cancel()
			}
			delete(a.git.workingTreeWatches, root)
		}
		a.git.metadataDirs = nil
		a.git.decor = nil
		a.git.changes = nil
		a.git.history = gitHistory{}
		a.git.branch = ""
		a.git.ahead, a.git.behind = 0, 0
		if a.navigator != nil && a.navigator.Peek() == navGit {
			a.navigator.Set(navFiles)
		}
		if a.rightNavigator == navGit {
			a.setRightNavigator(navNone)
		}
		bumpGitView(a.gitViewRevision())
		bumpGitView(a.rightNavigatorRevision())
	} else if a.root != "" && a.wsCtx != nil {
		a.startGit()
		a.reconcileGitMetadataWatches()
		a.reconcileGitWorkingTreeWatches()
	}

	// Remote / PR Review module: close active remote review tabs if disabled.
	if !mods.RemoteEnabled() {
		for _, g := range a.groups() {
			for p, d := range g.diffs {
				if d != nil && d.review != nil {
					if d.review.cancel != nil {
						d.review.cancel()
					}
					a.closeTab(g, p)
				}
			}
		}
		bumpGitView(a.gitViewRevision())
	}

	// Extensions module: unload extension registry if disabled, reload if enabled.
	if !mods.ExtensionsEnabled() {
		a.extensionsLoaded = nil
		a.extensionsErrs = nil
	} else {
		a.reloadExtensions()
	}

	bumpGitView(a.rightNavigatorRevision())
	a.host.RefreshMenu()
}

func (a *App) stopGitAutoFetch() {
	if a.gitFetchCancel != nil {
		a.gitFetchCancel()
		a.gitFetchCancel = nil
	}
}

func (a *App) reloadExtensions() {
	if a.cfg == nil || !a.cfg.Modules.ExtensionsEnabled() {
		a.extensionsLoaded = nil
		a.extensionsErrs = nil
		return
	}
	exts, errs := extensions.LoadDir(a.extensionsDir())
	a.extensionsLoaded = exts
	a.extensionsErrs = errs
}

func (a *App) setModuleEnabled(name string, on bool) {
	val := on
	switch name {
	case "git":
		a.cfg.Modules.Git = &val
	case "terminal":
		a.cfg.Modules.Terminal = &val
	case "remote":
		a.cfg.Modules.Remote = &val
	case "lsp":
		a.cfg.Modules.LSP = &val
	case "extensions":
		a.cfg.Modules.Extensions = &val
	}
	a.applyModuleToggles()
	a.settingsChanged()
}

func (a *App) modulesPane() {
	card(
		a.moduleSwitchRow(locales.ModuleGit(), locales.ModuleGitHint(), "git", a.cfg.Modules.GitEnabled()),
		a.moduleSwitchRow(locales.ModuleTerminal(), locales.ModuleTerminalHint(), "terminal", a.cfg.Modules.TerminalEnabled()),
		a.moduleSwitchRow(locales.ModuleRemote(), locales.ModuleRemoteHint(), "remote", a.cfg.Modules.RemoteEnabled()),
		a.moduleSwitchRow(locales.ModuleLSP(), locales.ModuleLSPHint(), "lsp", a.cfg.Modules.LSPEnabled()),
		a.moduleSwitchRow(locales.ModuleExtensions(), locales.ModuleExtensionsHint(), "extensions", a.cfg.Modules.ExtensionsEnabled()),
	)
}

func (a *App) moduleSwitchRow(label, hint, id string, current bool) func() {
	return func() {
		settingHint(label, hint)
		on := ui.NewSignal(current)
		settingsSwitch(on, label).OnChange(func() {
			a.setModuleEnabled(id, on.Get())
		})
	}
}

func (a *App) extensionsPane() {
	a.reloadExtensions()
	rev := ui.NewSignal(0)
	ui.Dynamic(func() {
		rev.Get()
		if len(a.extensionsLoaded) == 0 {
			card(func() {
				ui.Text(locales.ExtensionsEmpty()).Style(style.FontSize(12), style.TextColor(mutedColor))
			})
			return
		}
		for _, ext := range a.extensionsLoaded {
			ext := ext
			heading(fmt.Sprintf("%s (%s)", ext.Manifest.Name, ext.Manifest.Version))
			caps := ext.EffectiveCapabilities()
			if len(caps) == 0 {
				card(func() {
					ui.Text(ext.Manifest.Description).Style(style.FontSize(12), style.TextColor(mutedColor))
				})
				continue
			}
			var rows []func()
			for _, cap := range caps {
				cap := cap
				status := extensions.Check(a.cfg.State(), ext, cap)
				rows = append(rows, func() {
					statusLabel := string(cap)
					if status == extensions.GrantPartiallySuspended {
						statusLabel += " (suspended — review)"
					}
					labeled(statusLabel, ext.Manifest.ID)
					if status == extensions.GrantAllowed {
						ui.Button(locales.ExtensionsRevoke()).OnClick(func() {
							if err := extensions.RevokeCapability(a.cfg.State(), ext.Manifest.ID, cap); err != nil {
								a.fail(err.Error())
								return
							}
							rev.Set(rev.Peek() + 1)
						})
					} else {
						ui.Button(locales.ExtensionsApprove()).OnClick(func() {
							granted := []extensions.Capability{cap}
							for _, existing := range caps {
								if extensions.Check(a.cfg.State(), ext, existing) == extensions.GrantAllowed {
									granted = append(granted, existing)
								}
							}
							if err := extensions.Approve(a.cfg.State(), ext, granted); err != nil {
								a.fail(err.Error())
								return
							}
							rev.Set(rev.Peek() + 1)
						})
					}
				})
			}
			card(rows...)
		}
	})
}

func (a *App) hasTermEnvConsent(envPath, digest string) bool {
	if a.cfg == nil {
		return false
	}
	st := a.cfg.State()
	if st.TermEnvConsent == nil {
		return false
	}
	return st.TermEnvConsent[envPath] == digest && digest != ""
}

func (a *App) approveTermEnvConsent(envPath, digest string) error {
	st := a.cfg.State()
	if st.TermEnvConsent == nil {
		st.TermEnvConsent = map[string]string{}
	}
	st.TermEnvConsent[envPath] = digest
	return st.Save()
}

func (a *App) commandModuleEnabled(id string) bool {
	if a == nil || a.cfg == nil {
		return true
	}
	mods := a.cfg.Modules
	switch {
	case id == "git.reviewPullRequest":
		return mods.GitEnabled() && mods.RemoteEnabled()
	case strings.HasPrefix(id, "git."):
		return mods.GitEnabled()
	case strings.HasPrefix(id, "terminal."):
		return mods.TerminalEnabled()
	default:
		return true
	}
}

// applyLightweightDefaults configures modular defaults for users skipping onboarding.
func applyLightweightDefaults(cfg *config.Config) {
	on, off := true, false
	cfg.Modules = config.ModulesConfig{
		Git:        &off,
		Terminal:   &on,
		Remote:     &off,
		LSP:        &on,
		Extensions: &off,
	}
}
