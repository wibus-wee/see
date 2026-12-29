package app

import (
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
	"see/locales"
)

// applyModuleToggles enforces runtime subsystem switches immediately: disabling a
// module tears down its background processes, watchers, tickers, and caches, and
// hides its UI affordances; re-enabling initializes it lazily on demand.
func (a *App) applyModuleToggles() {
	disabled := false
	a.applyModuleTogglesDiff(config.ModulesConfig{
		Git:      &disabled,
		Terminal: &disabled,
		Remote:   &disabled,
		LSP:      &disabled,
	})
}

func (a *App) applyModuleTogglesDiff(prev config.ModulesConfig) {
	if a.cfg == nil {
		return
	}
	mods := a.cfg.Modules

	// LSP module: tear down all active servers and clear diagnostics if disabled;
	// lazily restart if enabled in a trusted workspace, or reconcile custom
	// language servers when LSP is already active.
	if !mods.LSPEnabled() {
		a.stopLanguageServers()
		a.cancelNav()
		a.invalidateHover()
		for _, d := range a.docs {
			d.diagnostics = nil
			d.notifyDiagnostics()
			for _, g := range a.groups() {
				if st := g.eds[d.path]; st != nil && d.buf != nil {
					st.SetDiagnostics(d.buf.Version(), nil)
				}
			}
		}
	} else if a.root != "" {
		if a.lsp == nil && a.workspaceTrusted() {
			a.initLanguageServers()
			a.openServerDocuments(nil)
		} else if a.lsp != nil {
			a.reconcileCustomLanguageServers()
		}
	}

	// Terminal module: terminate all running PTYs and hide terminal view.
	if !mods.TerminalEnabled() {
		a.closeTerminals()
		if a.term.open && a.term.view == panelTerminal {
			a.hidePanel()
		}
	}

	// Git module: stop periodic fetch ticker, watches, clear caches, hide Git tab.
	// Start Git only when transitioning from disabled to enabled.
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
	} else if !prev.GitEnabled() && a.root != "" && a.wsCtx != nil {
		a.startGit()
		a.reconcileGitMetadataWatches()
		a.reconcileGitWorkingTreeWatches()
	}

	// Remote / PR Review module: close active remote review tabs if disabled.
	if !mods.RemoteEnabled() || !mods.GitEnabled() {
		if a.navigator != nil && a.navigator.Peek() == navPullRequests {
			a.navigator.Set(navFiles)
		}
		if a.rightNavigator == navPullRequests {
			a.setRightNavigator(navNone)
		}
		a.clearGitHubClient()
		for _, g := range a.groups() {
			for p, d := range g.diffs {
				if d != nil && (d.review != nil || d.prList) {
					if d.review != nil && d.review.cancel != nil {
						d.review.cancel()
					}
					a.closeTab(g, p)
				}
			}
		}
		bumpGitView(a.gitViewRevision())
		bumpGitView(a.rightNavigatorRevision())
	} else if (!prev.RemoteEnabled() || !prev.GitEnabled()) && a.root != "" && a.wsCtx != nil && a.workspaceTrusted() {
		a.refreshPullRequestsIfStale(false)
	}

	bumpGitView(a.rightNavigatorRevision())
	a.host.RefreshMenu()
}

func (a *App) newCustomLanguageServer(spec config.LSPConfig, root string, folders []lsp.WorkspaceFolder, gen int, epoch uint64) *langserver.Server {
	name := spec.Name
	var srvPtr atomic.Pointer[langserver.Server]
	srv := languages.NewConfiguredServer(spec, root, folders, func(s langserver.State, err error) {
		a.post.Post(func() {
			if a.gen == gen && a.serverEpoch == epoch {
				// Log every transition, even after the server was replaced or
				// unregistered, so configured-server lifecycle stays auditable.
				a.serverStateLog(name, s, err)
				a.onServerState(srvPtr.Load(), name, s, err, false)
			}
		})
	}, a.diagnosticsHandler(gen), a.serverLog(name))
	srvPtr.Store(srv)
	a.wireApplyEdit(srv)
	return srv
}

func (a *App) reconcileCustomLanguageServers() {
	if mobileUI || a.cfg == nil || !a.cfg.Modules.LSPEnabled() || a.root == "" || a.lsp == nil {
		return
	}
	nextSpecs := languages.ConfiguredSpecs(a.cfg.LSP)
	if len(nextSpecs) == len(a.customLSPSpecs) {
		same := true
		for i := range nextSpecs {
			if !reflect.DeepEqual(nextSpecs[i], a.customLSPSpecs[i]) || a.customLSPs[i] == nil {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	oldSpecs, oldLSPs, oldCovers, oldStates := a.customLSPSpecs, a.customLSPs, a.customCovers, a.customStates
	reused := make([]bool, len(oldSpecs))
	nextLSPs := make(map[int]*langserver.Server, len(nextSpecs))
	nextCovers := make(map[int]func(string) bool, len(nextSpecs))
	nextStates := make(map[int]struct {
		state langserver.State
		err   error
	}, len(nextSpecs))
	var started []*langserver.Server
	folders := lspWorkspaceFolders(a.workspaceFolders)
	for i, spec := range nextSpecs {
		matched := -1
		for oldIdx, oldSpec := range oldSpecs {
			if !reused[oldIdx] && oldLSPs[oldIdx] != nil && reflect.DeepEqual(oldSpec, spec) {
				matched = oldIdx
				break
			}
		}
		if matched >= 0 {
			reused[matched] = true
			nextLSPs[i] = oldLSPs[matched]
			nextCovers[i] = oldCovers[matched]
			if st, ok := oldStates[matched]; ok {
				nextStates[i] = st
			}
			continue
		}
		nextCovers[i] = languages.ConfiguredCovers(spec)
		srv := a.newCustomLanguageServer(spec, a.root, folders, a.gen, a.serverEpoch)
		nextLSPs[i] = srv
		started = append(started, srv)
	}
	var stoppedCovers []func(string) bool
	for oldIdx, srv := range oldLSPs {
		if oldIdx < len(reused) && reused[oldIdx] {
			continue
		}
		if srv != nil {
			srv.Stop()
		}
		if cov := oldCovers[oldIdx]; cov != nil {
			stoppedCovers = append(stoppedCovers, cov)
		}
	}
	a.customLSPSpecs, a.customLSPs, a.customCovers, a.customStates = nextSpecs, nextLSPs, nextCovers, nextStates
	a.bumpActivity()
	if len(stoppedCovers) > 0 {
		a.invalidateHover()
		for _, d := range a.docs {
			for _, cov := range stoppedCovers {
				if cov(d.path) {
					d.diagnostics = nil
					d.notifyDiagnostics()
					for _, g := range a.groups() {
						if st := g.eds[d.path]; st != nil && d.buf != nil {
							st.SetDiagnostics(d.buf.Version(), nil)
						}
					}
					break
				}
			}
		}
	}
	if a.workspaceTrusted() {
		for _, srv := range started {
			a.openServerDocuments(srv)
		}
	}
}

func (a *App) stopGitAutoFetch() {
	if a.gitFetchCancel != nil {
		a.gitFetchCancel()
		a.gitFetchCancel = nil
	}
}

func (a *App) setModuleEnabled(name string, on bool) {
	prev := a.cfg.Modules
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
	}
	a.applyModuleTogglesDiff(prev)
	a.settingsChanged()
}

func (a *App) modulesPane() {
	card(
		a.moduleSwitchRow(locales.ModuleGit(), locales.ModuleGitHint(), "git", a.cfg.Modules.GitEnabled()),
		a.moduleSwitchRow(locales.ModuleTerminal(), locales.ModuleTerminalHint(), "terminal", a.cfg.Modules.TerminalEnabled()),
		a.moduleSwitchRow(locales.ModuleRemote(), locales.ModuleRemoteHint(), "remote", a.cfg.Modules.RemoteEnabled()),
		a.moduleSwitchRow(locales.ModuleLSP(), locales.ModuleLSPHint(), "lsp", a.cfg.Modules.LSPEnabled()),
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
	case id == "git.reviewPullRequest" || strings.HasPrefix(id, "github."):
		return mods.GitEnabled() && mods.RemoteEnabled()
	case strings.HasPrefix(id, "git."):
		return mods.GitEnabled()
	case strings.HasPrefix(id, "terminal."):
		return mods.TerminalEnabled()
	default:
		return true
	}
}
