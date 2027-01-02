package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/proc"
	"see/internal/search"
	"see/internal/workspace"
	"see/locales"
)

func (a *App) intelligencePane() {
	heading(locales.LanguageServers())
	ui.Text(locales.IntelligenceDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 4, 4))
	serverState := sampleSettings(a.settingsServerStatus)
	ui.Dynamic(func() {
		a.readSettingsToolState()
		serverState.Get()
		a.languageServerSettings()
	})
	s := &a.settings
	trust := ui.NewSignal(0)
	ui.Dynamic(func() {
		trust.Get()
		heading(locales.TrustedFolders())
		ui.Text(locales.TrustedDescription()).Style(style.FontSize(12), style.TextColor(mutedColor), style.Padding(0, 4, 4, 4))
		if len(a.cfg.Trusted) == 0 {
			card(func() {
				labeled(locales.NoTrustedFolders(), locales.TrustedHint())
			})
			return
		}
		var rows []func()
		for _, p := range a.cfg.Trusted {
			rows = append(rows, func() {
				folderGlyph(false, 18)
				labeled(filepath.Base(p), tildePath(p))
				ui.Button(locales.Remove()).Label(locales.MsgRemoveTrustedFolder() + p).OnClick(func() {
					a.removeTrust(p)
					s.toolFinds = nil
					a.updateSettingsTools()
					trust.Set(trust.Get() + 1)
				})
			})
		}
		card(rows...)
	})
}

func (a *App) settingsServerStatus() string {
	var status strings.Builder
	add := func(state langserver.State, err error) {
		var detail string
		if err != nil {
			detail = shortErr(err)
		}
		fmt.Fprintf(&status, "%d:%q;", state, detail)
	}
	add(a.lspState, a.lspErr)
	add(a.tsState, a.tsErr)
	add(a.clangState, a.clangErr)
	add(a.swiftState, a.swiftErr)
	add(a.cmakeState, a.cmakeErr)
	for i := range a.customLSPSpecs {
		entry := a.customStates[i]
		add(entry.state, entry.err)
	}
	return status.String()
}

func (a *App) readSettingsToolState() {
	s := &a.settings
	if a.serverJobs != nil {
		a.serverJobs.Get()
	}
	if s.toolRevision != nil {
		s.toolRevision.Get()
	}
	if s.jobWasRunning && !a.serverJob {
		s.toolFinds = nil
	}
	s.jobWasRunning = a.serverJob
}

func (a *App) updateSettingsTools() {
	if revision := a.settings.toolRevision; revision != nil {
		revision.Set(revision.Get() + 1)
	}
}

func (a *App) languageServerSettings() {
	s := &a.settings
	goFind := s.toolFindFor("gopls", func() (string, error) { return findGopls(a.root) }, managedGoplsExists)
	tsFind := s.toolFindFor("typescript", func() (string, error) { return languages.FindTypeScript(a.root) }, languages.ManagedTypeScriptExists)
	clangFind := s.toolFindFor("clangd", func() (string, error) { return languages.FindClangd(a.root) }, func() bool { return false })
	swiftFind := s.toolFindFor("sourcekit-lsp", func() (string, error) { return languages.FindSourceKitLSP(a.root) }, func() bool { return false })
	cmakeFind := s.toolFindFor("cmake", func() (string, error) { return languages.FindCMakeServer(a.root) }, func() bool { return false })
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(settingsCardColor), style.Padding(0, 14)).Children(func() {
		a.toolRow(toolRow{
			id: "gopls", language: "Go", server: "gopls",
			path: goFind.path, findErr: goFind.err, state: a.lspState, serverErr: a.lspErr, retry: a.retryLSP,
			managed: goFind.managed, install: a.installManagedGopls, remove: a.removeManagedGopls,
			installLabel: locales.MsgInstallGopls(), removeLabel: locales.MsgRemoveManagedGopls(), hint: goplsInstallCommand(),
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{
			id: "typescript", language: "TypeScript & JavaScript", server: "tsrs",
			path: tsFind.path, findErr: tsFind.err, state: a.tsState, serverErr: a.tsErr, retry: a.retryTypeScriptLSP,
			managed: tsFind.managed, install: a.installManagedTypeScript, remove: a.removeManagedTypeScript,
			installLabel: locales.MsgInstallTypeScriptJavaScript(), removeLabel: locales.MsgRemoveManagedTypeScriptServer(),
			hint: "npm install -g tsrs@0.20.1-ts7.1.0-beta",
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "clangd", language: "C / C++ / Objective-C", server: "clangd", path: clangFind.path, findErr: clangFind.err, state: a.clangState, serverErr: a.clangErr, retry: a.retryClangd, hint: "https://clangd.llvm.org/installation"})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "sourcekit-lsp", language: "Swift", server: "sourcekit-lsp", path: swiftFind.path, findErr: swiftFind.err, state: a.swiftState, serverErr: a.swiftErr, retry: a.retrySwiftLSP, hint: "https://www.swift.org/install/"})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
		a.toolRow(toolRow{id: "cmake", language: "CMake", server: "cmake-language-server", path: cmakeFind.path, findErr: cmakeFind.err, state: a.cmakeState, serverErr: a.cmakeErr, retry: a.retryCMake, hint: "pip install cmake-language-server"})
		for i, spec := range a.customLSPSpecs {
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(separatorColor))
			st := struct {
				state langserver.State
				err   error
			}{}
			if s, ok := a.customStates[i]; ok {
				st = s
			}
			idx := i
			customFind := s.toolFindFor("custom-"+spec.Name, func() (string, error) { return languages.FindConfigured(a.root, spec) }, func() bool { return false })
			a.toolRow(toolRow{
				id: spec.Name, language: customLanguageLabel(spec), server: spec.Name,
				path: customFind.path, findErr: customFind.err, state: st.state, serverErr: st.err,
				retry: func() { a.retryCustomLSP(idx) },
				hint:  strings.Join(spec.Command, " "),
			})
		}
	})
}

// customLanguageLabel names the files a configured server covers, for its
// Settings row: its extensions, or its languages, or the command's name.
func customLanguageLabel(spec config.LSPConfig) string {
	if len(spec.Extensions) > 0 {
		return strings.Join(spec.Extensions, " ")
	}
	if len(spec.Languages) > 0 {
		return strings.Join(spec.Languages, ", ")
	}
	return spec.Name
}

// toolRow is a tool in Settings: a language server, or ripgrep, with See's
// own installation of it.
type toolRow struct {
	id, language, server string // "gopls", "Go", "gopls"
	path                 string
	findErr              error
	state                langserver.State
	serverErr            error
	retry                func()
	managed              bool   // See's copy is there, even if it cannot run
	install              func() // installs See's copy
	remove               func() // removes See's copy
	installLabel         string // what its Install button says, and is found by
	removeLabel          string // what its Remove button is found by
	hint                 string // how to install it without See
}

func (a *App) toolRow(r toolRow) {
	status, color := locales.Available(), colors().Muted
	switch {
	case r.state == langserver.Failed:
		status, color = locales.Unavailable(), colors().Err
	case r.state == langserver.Starting:
		status = locales.Starting()
	case r.state == langserver.Ready:
		status = locales.Running()
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		// The software may well be installed; it is where it is that
		// cannot run. Saying NotInstalled would send the user to
		// install what they have.
		status, color = locales.Denied(), colors().Err
	case r.findErr != nil:
		status = locales.NotInstalled()
	}
	detail := r.server
	if r.path != "" {
		detail += " · " + tildePath(r.path)
	}
	switch {
	case r.state == langserver.Failed && r.serverErr != nil:
		detail = r.server + " · " + shortErr(r.serverErr)
	case r.findErr != nil && errors.Is(r.findErr, proc.ErrUntrustedExecutable):
		detail = r.server + " · " + shortErr(r.findErr)
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(12, 0), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(3)).Children(func() {
				ui.Text(r.language).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					dot := colors().Muted
					if r.state == langserver.Ready {
						dot = style.Palette.Accent
					} else if r.state == langserver.Failed {
						dot = colors().Err
					}
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
					ui.Text(status).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
					ui.Text("· "+detail).Style(style.FontSize(12), style.TextColor(mutedColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				})
			})
			a.toolButtons(r)
		})
		a.toolNote(r)
	})
}

// toolButtons are the buttons at the end of a tool's row: that a job is
// running, or Install when the tool was not found, or Remove when See
// installed it.
func (a *App) toolButtons(r toolRow) {
	if a.serverJob && a.serverJobName == r.id {
		ui.Text(locales.Working()).Style(style.FontSize(12), style.TextColor(mutedColor))
		return
	}
	retry := func() {
		if r.state == langserver.Failed {
			ui.Button(locales.Retry()).Key("retry").Label(locales.MsgRetry() + r.server).OnClick(func() {
				r.retry()
				a.updateSettingsTools()
			})
		}
	}
	switch {
	case r.managed:
		retry()
		ui.Button(locales.Remove()).Key("remove").Label(r.removeLabel).OnClick(func() { r.remove() })
	case r.findErr != nil:
		if r.install != nil {
			ui.Button(locales.Install()).Key("install").Label(r.installLabel).OnClick(func() { r.install() })
		}
		if r.hint != "" {
			label := locales.OtherWays()
			if a.settings.serverInstall == r.id {
				label = locales.Done()
			}
			ui.Button(label).Key("ways").Label(locales.MsgOtherWaysToInstall() + r.server).OnClick(func() {
				if a.settings.serverInstall == r.id {
					a.settings.serverInstall = ""
				} else {
					a.settings.serverInstall = r.id
				}
				a.updateSettingsTools()
			})
		}
	default:
		retry()
	}
}

// toolNote shows why an installation failed, and how to install the tool
// without See.
func (a *App) toolNote(r toolRow) {
	c := ui.Current()
	if a.serverJobName == r.id && a.serverJobErr != "" {
		ui.Text(a.serverJobErr).Style(style.FontSize(12), style.TextColor(errColor))
	}
	if a.settings.serverInstall != r.id || r.findErr == nil || r.managed || r.hint == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(2, 0, 2, 0)).Children(func() {
		ui.Text(locales.InstallHint()).Style(style.FontSize(12), style.TextColor(mutedColor))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(r.hint).Style(style.FontSize(12), style.TextColor(textColor), style.Grow(1), style.Shrink(1))
			ui.Button(locales.Copy()).Key("copy").Label(locales.MsgCopy() + r.server + locales.MsgInstallCommand()).OnClick(func() { c.Clipboard().SetText(r.hint) })
		})
	})
}

func (a *App) searchPane() {
	settingsSearchPreview()
	ui.Dynamic(func() {
		a.readSettingsToolState()
		a.ripgrepSettings()
	})
	link := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Padding(10, 14), style.Radius(10), style.Gap(8), style.Align(style.Center)).Label(locales.MsgWhatIsSearched())
	link.Style(style.Background(settingsCardColor), hoverBackground(func() style.Color {
		return settingsCardColor().Mix(textColor(), 0.05)
	})).OnClick(func() { a.settingsGo("search/scope") }).Children(func() {
		iconTile(icons.Search, style.RGB(0xdd, 0x32, 0xb5), 20)
		ui.Text(locales.MsgWhatIsSearched()).Style(style.Grow(1))
		symbolIcon(icons.Forward, 12, colors().Muted)
	})
}

func (a *App) ripgrepSettings() {
	rgFind := a.settings.toolFindFor("ripgrep", func() (string, error) { return findRipgrep(a.root) }, managedRipgrepExists)
	rg, err := rgFind.path, rgFind.err
	status := "Finds text in the workspace · " + tildePath(rg)
	if err != nil {
		status = "Not installed: Open Quickly lists files without it"
		if errors.Is(err, proc.ErrUntrustedExecutable) {
			status = "Denied: executables inside this workspace are never run"
		}
	}
	r := toolRow{
		id: "ripgrep", language: "ripgrep", server: "ripgrep",
		path: rg, findErr: err, state: langserver.Off,
		managed: rgFind.managed, install: a.installManagedRipgrep, remove: a.removeManagedRipgrep,
		installLabel: locales.MsgInstallRipgrep(), removeLabel: locales.MsgRemoveManagedRipgrep(),
		hint: search.InstallHint(),
	}
	statusCard(icons.Search, style.RGB(0xdd, 0x32, 0xb5), "ripgrep", status, func() { a.toolButtons(r) })
	a.toolNote(r)
}

func (a *App) searchScopePane() {
	card(func() {
		labeled(locales.MsgOpenQuickly(), fmt.Sprintf(locales.MsgListsUpToDFilesByName(), maxQuickFiles))
	}, func() {
		ui.Text(".gitignore").Style(style.Grow(1))
		state := locales.MsgOff()
		if a.workspaceSettings.UseIgnoreFiles() {
			state = locales.MsgOn()
		}
		ui.Text(state).Style(style.TextColor(mutedColor))
	})
	heading(locales.MsgIgnoredFolders())
	var rows []func()
	for _, name := range workspace.IgnoredNames() {
		rows = append(rows, func() { symbolIcon(icons.Folder, 16, colors().Folder); ui.Text(name) })
	}
	card(rows...)
}
