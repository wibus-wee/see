package app

import (
	"context"
	"fmt"
	"os"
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
	open          bool
	url, dir, err string
	cloning       bool
}

// welcomeWindow fills the welcome window (welcomeWindowSize), its title
// bar hidden behind the left side, as Xcode's.
func (a *App) welcomeWindow() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).DragWindow().Children(func() {
		// The window drains feedback too (windows.go): the toasts of the
		// welcome window's own actions, as a folder that does not open,
		// must not wait for a workspace to appear under.
		ui.Row().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.welcomeIntro()
			a.welcomeRecent()
		})
	})
	if a.clone.open {
		a.clonePanel()
	}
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
	// TODO(mygo 1.0): .Background(colors().WelcomeLeft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Grow(1), s.Shrink(1), s.Height(s.Fill), s.Background(colors().WelcomeLeft), s.Padding(16, 28, 18, 28)).Children(func() {
		ui.Box().Style(s.Height(26)) // under the window's buttons
		// The center scrolls rather than run into the checkbox below when the
		// actions and the note outgrow the window.
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Image(appIcon()).Style(s.Width(96), s.Height(96))
				// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(appName()).Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(colors().Text), s.TextAlign(s.Center))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.version != "" {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.MsgVersion()+a.version).Style(s.FontSize(13), s.TextColor(colors().Muted))
				}
				ui.Box().Style(s.Height(6))
				ui.Column().Style(s.Gap(2), s.Width(300)).Children(func() {
					a.welcomeAction(icons.WelcomeDocument, locales.MsgNewFile2(), welcomeText("welcomeNewFileDetail"), shortcutLabel("N"), true, a.newFile)
					a.welcomeAction(icons.WelcomeOpen, locales.MsgOpenFile2(), welcomeText("welcomeOpenFileDetail"), "", false, a.openFileDialog)
					a.welcomeAction(icons.WelcomeOpen, locales.MsgOpenFolder2(), welcomeText("welcomeOpenFolderDetail"), shortcutLabel("O"), false, a.openFolderDialog)
					a.welcomeAction(icons.WelcomeClone, welcomeText("welcomeCloneRepository"), welcomeText("welcomeCloneDetail"), "", false, func() {
						a.clone = welcomeClone{open: true}
					})
					if last := a.lastFolder(); last != "" {
						a.welcomeAction(icons.WelcomeReopen, welcomeText("welcomeReopenRecent"), filepath.Base(last)+" — "+tildePath(last), "", false, func() { a.openRecent(last) })
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.welcomeNote != "" {
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(a.welcomeNote).Style(s.FontSize(12), s.TextColor(colors().Err), s.MaxWidth(380), s.TextAlign(s.Center), s.Padding(8, 0, 0, 0))
				}
			})
		})
		showWelcome := !a.cfg.ReopenLast
		// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep showWelcome in a *ui.Signal and pass it
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Checkbox(&showWelcome, welcomeText("welcomeShowOnLaunch")).Style(s.FontSize(12), s.TextColor(colors().Muted)).OnClick(func() {
			a.cfg.ReopenLast = !showWelcome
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

func (a *App) welcomeAction(icon *ui.SVG, title, detail, shortcut string, autofocus bool, fn func()) {
	row := ui.ButtonBase().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center), s.Radius(8)).Label(title)
	if autofocus {
		row.AutoFocus()
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().WelcomeHover)
	}
	if shortcut != "" {
		row.Tooltip(shortcut)
	}
	row.OnClick(fn).Children(func() {
		// TODO(mygo 1.0): .Background(colors().WelcomeTile) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(7), s.Background(colors().WelcomeTile), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			symbolIcon(icon, 16, colors().Text)
		})
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(1)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colors().Text), s.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
		})
		if shortcut != "" {
			// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(shortcut).Style(s.FontSize(11), s.TextColor(colors().Dim), s.NoShrink(true))
		}
	})
}

// welcomeRecent is the right side: the folders opened lately, newest
// first.
func (a *App) welcomeRecent() {
	c := ui.Current()
	// TODO(mygo 1.0): .Background(colors().WelcomeRight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(280), s.NoShrink(true), s.Height(s.Fill), s.Background(colors().WelcomeRight), s.BorderColor(colors().Separator), s.Padding(10, 8), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		// The window's buttons sit over the top-right on Linux and
		// Windows; keep the first row clear of them.
		// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bar := c.TitleBar(); bar.Right > 0 {
			// TODO(mygo 1.0): .Height(max(bar.Bottom-10, 0)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Height(max(bar.Bottom-10, 0)))
		}
		recent := a.cfg.Recent
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(recent) == 0 {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgNoRecentFolders()).Style(s.FontSize(13), s.TextColor(colors().Dim))
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(welcomeText("welcomeNoRecentFoldersDetail")).Style(s.FontSize(11), s.TextColor(colors().Muted))
			})
			return
		}
		var forget string
		clear := false
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, p := range recent {
					// TODO(mygo 1.0): recentRow no longer takes a context: give the key to the element it makes with .Key
					a.recentRow(p, &forget, &clear)
				}
			})
		})
		switch {
		case clear:
			a.cfg.ClearRecent()
		case forget != "":
			a.cfg.RemoveRecent(forget)
			a.saveConfig()
		}
	})
}

func (a *App) recentRow(p string, forget *string, clear *bool) {
	current := p == a.root
	row := ui.Row().Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(10), s.Align(s.Center), s.Radius(7), s.Cursor(s.CursorPointer)).Label(p).Tooltip(p)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case current:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(a.theme.Selection)
	case row.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().WelcomeHover)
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
		// TODO(mygo 1.0): this handler changes *forget, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.Item(welcomeText("welcomeRemoveFromRecents")).OnClick(func() {
			*forget = p
		})
		// TODO(mygo 1.0): this handler changes *clear, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.Item(locales.MsgClearRecents()).OnClick(func() {
			*clear = true
		})
	})
	row.Children(func() {
		symbolIcon(icons.WelcomeFolder, 22, colors().Folder)
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(1)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(filepath.Base(p)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colors().Text), s.SingleLine(true), s.Ellipsis("…")).TruncateMiddle()
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tildePath(filepath.Dir(p))).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…")).TruncateMiddle()
		})
	})
}

// clonePanel is the Clone Repository dialog: an address to clone and the
// folder to put it in, over the welcome window as the quick-open panel is
// over the editor.
func (a *App) clonePanel() {
	c := ui.Current()
	q := &a.clone
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(0, ui.KeyEscape) && !q.cloning {
		q.open = false
		return
	}
	ui.Overlay(func() {
		backdrop := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.18)))
		backdrop.OnClick(func() {
			if !q.cloning {
				q.open = false
			}
		})
		backdrop.Children(func() {
			// TODO(mygo 1.0): .Background(colors().Popover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(colors().PopoverEdge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel := ui.Column().Style(s.Width(420), s.Radius(12), s.Padding(14), s.Gap(8), s.Background(colors().Popover), s.BorderWidth(1), s.BorderColor(colors().PopoverEdge), s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Spread: 0, Color: s.RGBA(0, 0, 0, 0.5)}))
			panel.OnClick(func() {}) // clicks on the panel stay on it
			panel.Children(func() {
				// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(welcomeText("welcomeCloneRepository")).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colors().Text))
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(welcomeText("welcomeCloneURL")).Style(s.FontSize(11), s.TextColor(colors().Muted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep q.url in a *ui.Signal and pass it
				urlField := ui.TextInput(&q.url).Placeholder("https://github.com/owner/repo.git").Label(welcomeText("welcomeCloneURL")).
					Style(s.FontSize(13), s.Width(s.Fill), s.Height(28), s.Padding(0, 8)).AutoFocus()
				urlField.OnSubmit(func() {
					a.cloneRepository()
				})
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(welcomeText("welcomeCloneLocation")).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, 0, 0, 0))
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep q.dir in a *ui.Signal and pass it
					dirField := ui.TextInput(&q.dir).Placeholder(tildePath(cloneDirSuggestion(q.url))).Label(welcomeText("welcomeCloneLocation")).
						Style(s.FontSize(13), s.Grow(1), s.Height(28), s.Padding(0, 8))
					dirField.OnSubmit(func() {
						a.cloneRepository()
					})
					ui.Button(welcomeText("welcomeCloneChoose")).Label(welcomeText("welcomeCloneChoose")).Style(s.Height(28)).Disabled(q.cloning).OnClick(func() {
						a.pickCloneDir()
					})
				})
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case q.cloning:
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spinner()
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf(welcomeText("welcomeCloning"), q.url).Style(s.FontSize(12), s.TextColor(colors().Muted))
					})
				case q.err != "":
					// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(q.err).Style(s.FontSize(12), s.TextColor(colors().Err))
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Grow(1))
					// TODO(mygo 1.0): this handler changes q.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.Cancel()).Label(locales.Cancel()).Style(s.Height(26)).Disabled(q.cloning).OnClick(func() {
						q.open = false
					})
					ui.Button(welcomeText("welcomeCloneButton")).Label(welcomeText("welcomeCloneButton")).Style(s.Height(26)).Disabled(q.cloning).OnClick(func() {
						a.cloneRepository()
					})
				})
			})
		})
	})
}

// pickCloneDir asks for the folder to clone into, off the UI thread.
func (a *App) pickCloneDir() {
	pick := a.host.PickFolder
	go func() {
		p, err := pick()
		a.post.Post(func() {
			switch {
			case err != nil:
				a.clone.err = locales.MsgCouldNotShowTheFolderDialog() + err.Error()
			case p != "":
				a.clone.dir = p
			}
		})
	}()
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
	if q.cloning {
		return
	}
	url := strings.TrimSpace(q.url)
	dir := strings.TrimSpace(q.dir)
	switch {
	case url == "":
		q.err = welcomeText("welcomeCloneEnterURL")
		return
	case dir == "":
		dir = cloneDirSuggestion(url)
	case strings.HasPrefix(dir, "~"):
		dir = expandTilde(dir)
	}
	q.cloning, q.err = true, ""
	post := a.post.Post
	go func() {
		target := filepath.Join(dir, cloneRepoName(url))
		err := gitClone(url, target)
		post(func() {
			q.cloning = false
			if err != nil {
				q.err = welcomeText("welcomeCloneFailed") + gitErrLine(err)
				return
			}
			q.open = false
			a.openProject(target)
		})
	}()
}

// gitClone clones url into target. Unlike git.Command a clone may run for
// longer than its 30-second timeout, so it is run here with the same
// prompt-suppressing environment rather than through it. It is a variable
// so tests can see the call without a network.
var gitClone = func(url, target string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := proc.CommandContext(ctx, "git", "clone", "--progress", "--", url, target)
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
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
		a.showWelcome = false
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
