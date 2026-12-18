package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/cli"
	"see/internal/workspace"
	"see/locales"
)

// openCLIPath opens what the app was started with: a folder, or a file in
// its folder. Returns the opened tab key (or workspace path) when applicable.
func (a *App) openCLIPath(path string) {
	a.openCLITarget(cli.TargetSpec{Path: path})
}

func (a *App) openCLITarget(spec cli.TargetSpec) string {
	path, err := filepath.Abs(spec.Path)
	if err != nil {
		a.welcomeNote.Set(locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{"path": spec.Path, "reason": describeErr(err)}))
		return ""
	}
	fi, err := os.Stat(path)
	if err != nil {
		if spec.Create || errors.Is(err, os.ErrNotExist) {
			if pinfo, perr := os.Stat(filepath.Dir(path)); perr == nil && pinfo.IsDir() {
				return a.openCreatableFile(path, spec)
			}
		}
		a.welcomeNote.Set(locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{"path": path, "reason": describeErr(err)}))
		return ""
	}
	if fi.IsDir() {
		a.openWorkspace(path)
		return ""
	}
	if a.multiRootWorkspacesEnabled() && strings.EqualFold(filepath.Ext(path), ".code-workspace") {
		a.openWorkspace(path)
		return ""
	}
	root := filepath.Dir(path)
	a.openWorkspace(root)
	if a.root == root {
		to := cliTargetGoTo(spec)
		d := a.openFileAt(path, to)
		a.recordSourceOpen(d)
		if d != nil {
			return d.path
		}
	}
	return ""
}

// revealCLIPath brings what `see` named forward in a window that has its
// folder open: a file opens in a tab, the folder itself only shows.
func (a *App) revealCLIPath(path string) {
	a.revealCLITarget(cli.TargetSpec{Path: path})
}

func (a *App) revealCLITarget(spec cli.TargetSpec) string {
	a.showWelcome.Set(false)
	fi, err := os.Stat(spec.Path)
	if err == nil && !fi.IsDir() {
		d := a.openFileAt(spec.Path, cliTargetGoTo(spec))
		a.recordSourceOpen(d)
		if d != nil {
			return d.path
		}
		return ""
	}
	if errors.Is(err, os.ErrNotExist) && spec.Create {
		return a.openCreatableFile(spec.Path, spec)
	}
	return ""
}

func (a *App) openCreatableFile(path string, spec cli.TargetSpec) string {
	a.showWelcome.Set(false)
	norm := workspace.DiskSpelling(a.docPath(path))
	if a.root == "" {
		dir := filepath.Dir(norm)
		if a.root == "" {
			// Open folder only if app doesn't hold standalone docs yet.
			if len(a.docs) == 0 {
				a.openWorkspace(dir)
			}
		}
	}
	d := a.docs[norm]
	if d == nil {
		buf := editor.NewBuffer("")
		buf.SetLanguage(languageFor(filepath.Base(norm), ""))
		d = &doc{
			path:          norm,
			uri:           uriOf(norm),
			name:          filepath.Base(norm),
			pendingCreate: true,
			buf:           buf,
			kind:          workspace.Text,
		}
		a.docs[norm] = d
	}
	g := a.focus
	if g != nil && !g.has(norm) {
		at := len(g.order)
		if i := slices.Index(g.order, g.active); i >= 0 {
			at = i + 1
		}
		g.addTab(norm, at)
	}
	if spec.HasLocation {
		g.pending[norm] = cliTargetGoTo(spec)
	}
	a.activateIn(g, norm)
	a.showLoaded(g, d)
	a.recordSourceOpen(d)
	return norm
}

func (a *App) addCLIWorkspaceFolder(path string) {
	root, err := workspace.CanonicalRoot(path)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + path + ": " + describeErr(err))
		return
	}
	if a.root == "" {
		a.openWorkspace(root)
		return
	}
	if a.multiRootWorkspacesEnabled() {
		a.addWorkspaceFolder(root)
		return
	}
	for _, f := range a.workspaceFolders {
		if f.Path == root {
			return
		}
	}
	folders := append(slices.Clone(a.workspaceFolders), workspace.Folder{Path: root, Name: filepath.Base(root)})
	a.syncWorkspaceFolders(folders)
}

func cliTargetGoTo(spec cli.TargetSpec) goTo {
	if !spec.HasLocation {
		return goTo{}
	}
	line := max(spec.Line-1, 0)
	col := max(spec.Col-1, 0)
	return goTo{pos: &editor.Pos{Line: line, Col: col}}
}
