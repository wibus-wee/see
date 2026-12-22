package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/datadir"
	"see/internal/theme"
)

const themeWatchStoppedNotice = "Theme live reload stopped until restart."

func colors() *theme.Palette { return &theme.Adaptive }

// popoverGlass is the material of the app's floating popovers: large
// enough for the glass's Clarity, their content reads through them.
func popoverGlass() glass.Glass { return glass.Glass{Clarity: 0.5} }

// popoverMenuPanel styles the panel of a drawn menu — and of each of its
// submenus — with the edge of the app's popovers
// (PopoverMenuButtonOptions.Panel). A style takes no material: the panel
// keeps the theme's surface.
func popoverMenuPanel() style.Attr { return style.BorderColor(colors().PopoverEdge) }

// colors returns the palette of the appearance the app last drew in, for
// what is not drawn in a frame of its own.
func (a *App) colors() *theme.Palette {
	if a.customPalette != nil {
		return a.customPalette
	}
	if a.theme != nil && !a.theme.Dark {
		return &theme.Light
	}
	return &theme.Dark
}

func (a *App) themesDir() string {
	if a.themesDirOverride != "" {
		return a.themesDirOverride
	}
	r, err := datadir.Resolve()
	if err != nil {
		return ""
	}
	return r.ThemesDir()
}

func (a *App) availableCustomThemes() []*theme.CustomTheme {
	themes, _ := theme.ListThemes(a.themesDir())
	return themes
}

func (a *App) activeCustomTheme() *theme.CustomTheme {
	if a.previewTheme != nil {
		return a.previewTheme
	}
	return a.customTheme
}

// reloadActiveTheme loads the configured JSON color theme from disk. If the file
// is temporarily malformed while editing, the last valid palette stays active
// and the line:col diagnostic is reported non-blockingly.
func (a *App) reloadActiveTheme() {
	if a.cfg == nil || strings.TrimSpace(a.cfg.ColorTheme) == "" {
		a.customTheme = nil
		a.customPalette = nil
		bumpGitView(a.themeRev)
		return
	}
	dir := a.themesDir()
	if dir == "" {
		return
	}
	p := filepath.Join(dir, a.cfg.ColorTheme+".json")
	ct, err := theme.LoadThemeFile(p)
	if err != nil {
		a.logErrorf("theme reload: %v", err)
		a.fail(err.Error())
		return
	}
	a.customTheme = ct
	bumpGitView(a.themeRev)
}

func (a *App) reloadActiveThemeAcrossWindows() {
	if a.themeChanged != nil {
		a.themeChanged()
		return
	}
	a.reloadActiveTheme()
}

func (a *App) startThemeWatch() {
	watch := watchFiles
	dir := a.themesDir()
	if watch == nil || dir == "" {
		return
	}
	if a.themeWatchCancel != nil {
		a.themeWatchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.themeWatchCancel = cancel
	a.safeGo("app/theme/startThemeWatch", func() {
		w, err := watch(ctx, dir, mygo.FileWatchOptions{})
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				a.post.Post(func() {
					if ctx.Err() != nil {
						return
					}
					a.logf("theme watch: %v", err)
					a.note(themeWatchStoppedNotice)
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
						a.logf("theme watch: %v", err)
						a.note(themeWatchStoppedNotice)
					})
				}
				return
			}
			for _, ev := range evs {
				if strings.HasSuffix(strings.ToLower(ev.Path), ".json") {
					a.post.Post(a.reloadActiveThemeAcrossWindows)
					break
				}
			}
		}
	})
}

// applyAppearance takes the window's appearance, light or dark, which
// follows the system unless the user chose one, and its accent color:
// the app's theme and colors follow, and the editors' themes with them.
// It does the work only when the appearance or custom theme changes.
//
// The theme objects never change: their contents are replaced, so every
// editor and diff holding them — a preview pinned in a panel or a peek
// as much as a tab's editor — follows without being found and re-pointed.
func (a *App) applyAppearance(c *ui.Context) {
	ui.Effect(func() {
		p := c.Preferences()
		if a.themeRev != nil {
			a.themeRev.Get()
		}
		lightBase := ui.LightTheme().WithPreferences(p)
		darkBase := ui.DarkTheme().WithPreferences(p)
		if custom := a.activeCustomTheme(); custom != nil {
			lu, _, _ := theme.ApplyCustom(lightBase, p.TextScale, custom)
			du, _, _ := theme.ApplyCustom(darkBase, p.TextScale, custom)
			c.SetThemes(lu, du)
			return
		}
		light, _ := theme.New(lightBase, p.TextScale)
		dark, _ := theme.New(darkBase, p.TextScale)
		c.SetThemes(light, dark)
	})
	ui.Effect(func() {
		if a.themeRev != nil {
			a.themeRev.Get()
		}
		base := c.Theme()
		custom := a.activeCustomTheme()
		if a.theme != nil && a.themeDark == base.Dark && a.themeAccent == base.Accent && custom == a.themeCustomApplied {
			return
		}
		a.themeDark, a.themeAccent = base.Dark, base.Accent
		a.themeCustomApplied = custom
		a.themeGen++
		if custom != nil {
			ut, ed, pal := theme.ApplyCustom(base, c.Preferences().TextScale, custom)
			a.customPalette = &pal
			if a.theme == nil {
				a.theme, a.edTheme = ut, ed
				return
			}
			*a.theme, *a.edTheme = *ut, *ed
			return
		}
		a.customPalette = nil
		ut, ed := theme.New(base, c.Preferences().TextScale)
		if a.theme == nil {
			a.theme, a.edTheme = ut, ed
			return
		}
		*a.theme, *a.edTheme = *ut, *ed
	})
}

// chooseAppearance forces light or dark, or "" follows the system, and
// remembers it.
func (a *App) chooseAppearance(s string) {
	a.cfg.Appearance = s
	a.saveConfig()
	a.host.SetAppearance(s)
	a.host.RefreshMenu() // its radio items show the choice
}
