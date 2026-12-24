package app

import (
	"context"
	"errors"
	"os"
	"time"

	"see/internal/langserver"
	"see/internal/languages"
)

// installManagedTypeScript installs tsrs into See's own data folder, as
// any other tool: one job at a time, its error on the row that asked.
func (a *App) installManagedTypeScript() {
	roots := a.workspaceFolderPaths()
	if len(roots) == 0 && a.root != "" {
		roots = []string{a.root}
	}
	a.runInstallJob("typescript", func(ctx context.Context) error {
		return languages.InstallTypeScript(ctx, languages.ManagedTypeScriptDir(), roots)
	}, func() {
		if a.serverJobErr == "" {
			a.retryTypeScriptLSP()
		}
	})
}

// removeManagedTypeScript deletes See's installation, stopping the server
// that runs from it first.
func (a *App) removeManagedTypeScript() {
	if a.serverJob {
		return
	}
	a.serverJob, a.serverJobName, a.serverJobErr = true, "typescript", ""
	a.serverJobs.Set(a.serverJobs.Peek() + 1)
	old := a.tsLSP
	a.tsEpoch++
	a.tsLSP = nil
	a.tsState, a.tsErr = langserver.Off, nil
	a.bumpActivity()
	gen := a.gen
	dest := languages.ManagedTypeScriptDir()
	a.safeGo("app/install/removeManagedTypeScript", func() {
		if old != nil {
			old.StopWait(2 * time.Second)
		}
		var err error
		if dest == "" {
			err = errors.New("cannot locate the application data folder")
		} else {
			err = os.RemoveAll(dest)
		}
		a.post.Post(func() {
			a.serverJob = false
			if a.gen == gen {
				a.resetTypeScriptServer()
			}
			if err != nil {
				a.serverJobErr = err.Error()
			}
			a.serverJobs.Set(a.serverJobs.Peek() + 1)
		})
	})
}
