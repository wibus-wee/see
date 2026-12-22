package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/proc"
	"see/internal/workspace"
)

// The welcome window, after Xcode's: the app's icon, name and actions on
// the left, the folders opened lately on the right.

// welcomeClone is the Clone Repository dialog of the welcome window: the
// address and the folder to clone into, and while git runs its error.
type welcomeClone struct {
	open, cloning *ui.Signal[bool]
	url, dir, err *ui.Signal[string]
}

func newWelcomeClone() welcomeClone {
	return welcomeClone{open: ui.NewSignal(false), cloning: ui.NewSignal(false), url: ui.NewSignal(""), dir: ui.NewSignal(""), err: ui.NewSignal("")}
}

// show opens the dialog empty.
func (q *welcomeClone) show() {
	q.url.Set("")
	q.dir.Set("")
	q.err.Set("")
	q.cloning.Set(false)
	q.open.Set(true)
}

// welcomeWindow fills the welcome window (welcomeWindowSize), its title
// bar hidden behind the left side, as Xcode's.
func (a *App) welcomeWindow() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).DragWindow().Children(func() {
		ui.Row().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.welcomeIntro()
			a.welcomeRecent()
		})
	})
	ui.Show(a.clone.open, a.clonePanel)
}

// welcomeText gets welcome-window copy from the catalog without requiring the
// generated convenience methods, which may lag newly added catalog entries.
func welcomeText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

// showInFolderLabel names the file manager's reveal command, as the
// platform calls it.
func showInFolderLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return welcomeText("welcomeShowInFinder")
	case "windows":
		return welcomeText("welcomeShowInExplorer")
	default:
		return welcomeText("welcomeShowInFileManager")
	}
}

// The welcome window's size, which does not change, as Xcode's.
const welcomeWidth, welcomeHeight = 740, 480

// welcomeIntro is the left side: the icon, the name, the version and what
// to do.
func (a *App) welcomeIntro() {
	ui.Column().Style(s.Grow(1), s.Shrink(1), s.Height(s.Fill), s.Background(func() s.Color { return colors().WelcomeLeft }), s.Padding(16, 28, 18, 28)).Children(func() {
		ui.Box().Style(s.Height(26)) // under the window's buttons
		// The center scrolls rather than run into the checkbox below when the
		// actions and the note outgrow the window.
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Image(appIcon()).Style(s.Width(96), s.Height(96))
				ui.Text(appName()).Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(textColor), s.TextAlign(s.Center))
				if a.version != "" {
					ui.Text(locales.MsgVersion()+a.version).Style(s.FontSize(13), s.TextColor(mutedColor))
				}
				ui.Box().Style(s.Height(6))
				ui.Column().Style(s.Gap(2), s.Width(300)).Children(func() {
					a.welcomeAction(icons.WelcomeDocument, locales.MsgNewFile2(), welcomeText("welcomeNewFileDetail"), shortcutLabel("N"), a.newFile)
					a.welcomeAction(icons.WelcomeOpen, locales.MsgOpenFile2(), welcomeText("welcomeOpenFileDetail"), "", a.openFileDialog)
					a.welcomeAction(icons.WelcomeOpen, locales.MsgOpenFolder2(), welcomeText("welcomeOpenFolderDetail"), shortcutLabel("O"), a.openFolderDialog)
					if a.cfg == nil || (a.cfg.Modules.GitEnabled() && a.cfg.Modules.RemoteEnabled()) {
						a.welcomeAction(icons.WelcomeClone, welcomeText("welcomeCloneRepository"), welcomeText("welcomeCloneDetail"), "", a.clone.show)
					}
					ui.DynamicOn(func() string { a.workspace.Get(); a.recentRev.Get(); return a.lastFolder() }, func(last string) {
						if last != "" {
							a.welcomeAction(icons.WelcomeReopen, welcomeText("welcomeReopenRecent"), filepath.Base(last)+" — "+tildePath(last), "", func() { a.openRecent(last) })
						}
					})
				})
				ui.Text(a.welcomeNote).Hidden(func() bool { return a.welcomeNote.Get() == "" }).
					Style(s.FontSize(12), s.TextColor(errColor), s.MaxWidth(380), s.TextAlign(s.Center), s.Padding(8, 0, 0, 0))
			})
		})
		showOnLaunch := ui.NewSignal(!a.cfg.ReopenLast)
		ui.Checkbox(showOnLaunch, welcomeText("welcomeShowOnLaunch")).Style(s.FontSize(12), s.TextColor(mutedColor)).OnChange(func() {
			a.cfg.ReopenLast = !showOnLaunch.Peek()
			a.saveConfig()
		})
	})
}

// lastFolder is the folder opened last, unless it is the one open now.
func (a *App) lastFolder() string {
	if len(a.cfg.Recent) == 0 || a.cfg.Recent[0] == a.root {
		return ""
	}
	return a.cfg.Recent[0]
}

func (a *App) welcomeAction(icon *ui.SVG, title, detail, shortcut string, fn func()) {
	row := ui.ButtonBase().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center), s.Radius(8), hoverBackground(func() s.Color { return colors().WelcomeHover })).Label(title)
	if shortcut != "" {
		row.Tooltip(shortcut)
	}
	row.OnClick(fn).Children(func() {
		ui.Box().Style(s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(7), s.Background(func() s.Color { return colors().WelcomeTile }), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			symbolIcon(icon, 16, colors().Text)
		})
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(1)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(textColor), s.SingleLine(true))
			ui.Text(detail).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		})
		if shortcut != "" {
			ui.Text(shortcut).Style(s.FontSize(11), s.TextColor(dimColor), s.NoShrink(true))
		}
	})
}

// welcomeRecent is the right side: the folders opened lately, newest
// first. The list is built again as the folder open changes, and as one
// is removed from it.
func (a *App) welcomeRecent() {
	bar := ui.Current().TitleBar()
	edited := ui.NewSignal(0) // bumped as the list is edited here
	ui.Column().Style(s.Width(280), s.NoShrink(true), s.Height(s.Fill), s.Background(func() s.Color { return colors().WelcomeRight }), s.BorderColor(separatorColor), s.Padding(10, 8), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		// The window's buttons sit over the top-right on Linux and
		// Windows; keep the first row clear of them.
		ui.Box().Style(s.Height(func() float32 { return max(bar.Get().Bottom-10, 0) })).Hidden(func() bool { return bar.Get().Right <= 0 })
		ui.Dynamic(func() {
			a.workspace.Get()
			a.recentRev.Get()
			edited.Get()
			recent := a.cfg.Recent
			if len(recent) == 0 {
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
					ui.Text(locales.MsgNoRecentFolders()).Style(s.FontSize(13), s.TextColor(dimColor))
					ui.Text(welcomeText("welcomeNoRecentFoldersDetail")).Style(s.FontSize(11), s.TextColor(mutedColor))
				})
				return
			}
			edit := func(fn func()) {
				fn()
				edited.Set(edited.Peek() + 1)
			}
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, p := range recent {
						a.recentRow(p, edit)
					}
				})
			})
		})
	})
}

func (a *App) recentRow(p string, edit func(func())) {
	row := ui.Row().Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(10), s.Align(s.Center), s.Radius(7), s.Cursor(s.CursorPointer)).Label(p).Tooltip(p)
	if p == a.root {
		row.Style(s.Background(func() s.Color { return ui.Current().Theme().Selection }))
	} else {
		row.Style(hoverBackground(func() s.Color { return colors().WelcomeHover }))
	}
	row.OnClick(func() { a.openRecent(p) })
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.MsgOpen()).OnClick(func() {
			a.openRecent(p)
		})
		m.Item(showInFolderLabel()).OnClick(func() {
			mygo.Shell.ShowItemInFolder(p)
		})
		m.Separator()
		m.Item(welcomeText("welcomeRemoveFromRecents")).OnClick(func() {
			edit(func() {
				a.cfg.RemoveRecent(p)
				a.saveConfig()
			})
		})
		m.Item(locales.MsgClearRecents()).OnClick(func() {
			edit(a.cfg.ClearRecent)
		})
	})
	row.Children(func() {
		symbolIcon(icons.WelcomeFolder, 22, colors().Folder)
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(1)).Children(func() {
			ui.Text(filepath.Base(p)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(textColor), s.SingleLine(true), s.Ellipsis("…")).TruncateMiddle()
			ui.Text(tildePath(filepath.Dir(p))).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Ellipsis("…")).TruncateMiddle()
		})
	})
}

// clonePanel is the Clone Repository dialog: an address to clone and the
// folder to put it in, over the welcome window as the quick-open panel is
// over the editor. Escape and a click outside close it unless git runs.
func (a *App) clonePanel() {
	q := &a.clone
	dismiss := func() {
		if !q.cloning.Peek() {
			q.open.Set(false)
		}
	}
	ui.Overlay(func() {
		backdrop := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.18)))
		backdrop.OverlayShortcut(0, ui.KeyEscape, dismiss)
		backdrop.OnClick(dismiss)
		backdrop.Children(func() {
			panel := ui.Column().Style(s.Width(420), s.Radius(12), s.Padding(14), s.Gap(8), s.Background(func() s.Color { return colors().Popover }), s.BorderWidth(1), s.BorderColor(func() s.Color { return colors().PopoverEdge }), s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.5)}))
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.Children(func() {
				ui.Text(welcomeText("welcomeCloneRepository")).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(textColor))
				ui.Text(welcomeText("welcomeCloneURL")).Style(s.FontSize(11), s.TextColor(mutedColor))
				ui.TextInput(q.url).Placeholder("https://github.com/owner/repo.git").OnSubmit(a.cloneRepository).Label(welcomeText("welcomeCloneURL")).
					Style(s.FontSize(13), s.Width(s.Fill), s.Height(28), s.Padding(0, 8)).AutoFocus()
				ui.Text(welcomeText("welcomeCloneLocation")).Style(s.FontSize(11), s.TextColor(mutedColor), s.Padding(4, 0, 0, 0))
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.TextInput(q.dir).Placeholder(func() string { return tildePath(cloneDirSuggestion(q.url.Get())) }).OnSubmit(a.cloneRepository).Label(welcomeText("welcomeCloneLocation")).
						Style(s.FontSize(13), s.Grow(1), s.Height(28), s.Padding(0, 8))
					ui.Button(welcomeText("welcomeCloneChoose")).Label(welcomeText("welcomeCloneChoose")).Style(s.Height(28)).Disabled(q.cloning).OnClick(a.pickCloneDir)
				})
				ui.Show(q.cloning, func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spinner()
						ui.Text(func() string { return fmt.Sprintf(welcomeText("welcomeCloning"), q.url.Get()) }).Style(s.FontSize(12), s.TextColor(mutedColor))
					})
				}, func() {
					ui.Text(q.err).Hidden(func() bool { return q.err.Get() == "" }).Style(s.FontSize(12), s.TextColor(errColor))
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Grow(1))
					ui.Button(locales.Cancel()).Label(locales.Cancel()).Style(s.Height(26)).Disabled(q.cloning).OnClick(func() {
						q.open.Set(false)
					})
					ui.Button(welcomeText("welcomeCloneButton")).Label(welcomeText("welcomeCloneButton")).Style(s.Height(26)).Disabled(q.cloning).OnClick(a.cloneRepository)
				})
			})
		})
	})
}

// pickCloneDir asks for the folder to clone into, off the UI thread.
func (a *App) pickCloneDir() {
	pick := a.host.PickFolder
	a.safeGo("app/welcome/pickCloneDir", func() {
		p, err := pick()
		a.post.Post(func() {
			switch {
			case err != nil:
				a.clone.err.Set(locales.MsgCouldNotShowTheFolderDialog() + err.Error())
			case p != "":
				a.clone.dir.Set(p)
			}
		})
	})
}

// cloneDirSuggestion is where a clone of url would go: the repository's
// name under ~/Projects, or the home folder when it cannot be told.
func cloneDirSuggestion(url string) string {
	name := cloneRepoName(url)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return name
	}
	return filepath.Join(home, "Projects", name)
}

// cloneRepoName is the folder name a clone of url takes, as git chooses
// it: the path's last part, without .git.
func cloneRepoName(url string) string {
	url = strings.TrimSpace(url)
	url = strings.TrimSuffix(url, "/")
	if i := strings.LastIndexAny(url, "/:"); i >= 0 {
		url = url[i+1:]
	}
	return strings.TrimSuffix(url, ".git")
}

// cloneRepository runs git clone and opens the cloned folder, as the
// dialog says it does. While it runs, Escape and the dialog's buttons
// stay quiet; a failure leaves the dialog open with git's message.
func (a *App) cloneRepository() {
	q := &a.clone
	if q.cloning.Peek() {
		return
	}
	url := strings.TrimSpace(q.url.Peek())
	dir := strings.TrimSpace(q.dir.Peek())
	switch {
	case url == "":
		q.err.Set(welcomeText("welcomeCloneEnterURL"))
		return
	case dir == "":
		dir = cloneDirSuggestion(url)
	case strings.HasPrefix(dir, "~"):
		dir = expandTilde(dir)
	}
	q.cloning.Set(true)
	q.err.Set("")
	post := a.post.Post
	roots := a.workspaceFolderPaths()
	a.safeGo("app/welcome/cloneRepository", func() {
		target := filepath.Join(dir, cloneRepoName(url))
		var err error
		if len(roots) > 0 {
			_, err = resolveValidatedGit(cloneValidationRoots(target, roots))
		}
		if err == nil {
			err = gitClone(url, target)
		}
		post(func() {
			q.cloning.Set(false)
			if err != nil {
				q.err.Set(welcomeText("welcomeCloneFailed") + gitErrLine(err))
				return
			}
			q.open.Set(false)
			a.openProject(target)
		})
	})
}

// gitClone clones url into target. Unlike git.Command a clone may run for
// longer than its 30-second timeout, so it is run here with the same
// prompt-suppressing environment rather than through it. It is a variable
// so tests can see the call without a network.
var gitClone = func(url, target string) error {
	return gitCloneWithRoots(url, target, nil)
}

func gitCloneWithRoots(url, target string, extraRoots []string) error {
	gitBin, err := resolveValidatedGit(cloneValidationRoots(target, extraRoots))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := proc.CommandContext(ctx, gitBin,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"clone", "--progress", "--", url, target,
	)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func resolveValidatedGit(roots []string) (string, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(gitBin) {
		abs, absErr := filepath.Abs(gitBin)
		if absErr != nil {
			return "", absErr
		}
		gitBin = abs
	}
	if err := proc.ValidateExecutableRoots(roots, gitBin); err != nil {
		return "", err
	}
	return gitBin, nil
}

func cloneValidationRoots(target string, extraRoots []string) []string {
	roots := existingWorkspaceRoots(extraRoots)
	if target != "" {
		if parent := nearestExistingDir(filepath.Dir(target)); parent != "" {
			roots = append(roots, parent)
		}
	}
	return roots
}

// nearestExistingDir walks up from dir to the closest existing directory,
// stopping before the filesystem root so a missing top-level path does not
// treat the entire volume as an untrusted root.
func nearestExistingDir(dir string) string {
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for cur := filepath.Clean(abs); ; {
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		cur = parent
	}
}

// expandTilde makes a path under the user's home of a leading ~.
func expandTilde(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~"+string(filepath.Separator)) && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, strings.TrimLeft(p[2:], "/\\"))
}

// openRecent opens a recent folder, or goes back to it when it is open.
func (a *App) openRecent(p string) {
	if p == a.root {
		a.showWelcome.Set(false)
		return
	}
	a.openProject(p)
}

// tildePath shows a path in the home directory with ~.
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || !workspace.Within(home, p) {
		return p
	}
	if p == home {
		return "~"
	}
	return "~" + string(filepath.Separator) + strings.TrimPrefix(p, home+string(filepath.Separator))
}
