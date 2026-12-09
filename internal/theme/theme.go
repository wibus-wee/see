// Package theme is the app's colors, after Xcode's: a palette for each
// appearance, the palette of the appearance a frame draws in, and the ui
// and editor themes built from them.
//
// The palettes are the only colors the app hard-codes; the accent, the
// contrast and the text size stay the desktop's.
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Palette is the app's colors in one appearance. The separators and
// secondary text are AppKit's separatorColor and secondaryLabelColor:
// translucent, so that they read the same over the sidebar, the toolbar
// and the editor. The toolbar is the editor's color, as macOS 27's
// uniform toolbar over the content.
type Palette struct {
	Editor, Sidebar, Toolbar, TabBar, TabActive, TabHover s.Color
	Separator, Hairline                                   s.Color
	Text, Muted, Dim, Err                                 s.Color
	WarnBg, InfoBg, Pill                                  s.Color
	Folder, Link, Match                                   s.Color
	Popover, PopoverEdge, DropZone                        s.Color
	WelcomeLeft, WelcomeRight, WelcomeTile, WelcomeHover  s.Color
	Settings, SettingsCard, Card, SelectedRow             s.Color
}

// Dark and Light are the two appearances the app draws.
var (
	Dark = Palette{
		Editor:       s.RGB(0x1f, 0x1f, 0x24),
		Sidebar:      s.RGB(0x29, 0x29, 0x2d),
		Toolbar:      s.RGB(0x1f, 0x1f, 0x24),
		TabBar:       s.RGB(0x25, 0x25, 0x29),
		TabActive:    s.RGB(0x1f, 0x1f, 0x24),
		TabHover:     s.RGBA(0xff, 0xff, 0xff, 0.04),
		Separator:    s.RGBA(0xff, 0xff, 0xff, 0.10),
		Hairline:     s.RGBA(0xff, 0xff, 0xff, 0.08),
		Text:         s.RGB(0xdf, 0xdf, 0xe0),
		Muted:        s.RGBA(0xff, 0xff, 0xff, 0.55),
		Dim:          s.RGB(0x6c, 0x6c, 0x70),
		Err:          s.RGB(0xff, 0x6b, 0x60),
		WarnBg:       s.RGB(0x3a, 0x30, 0x12),
		InfoBg:       s.RGB(0x13, 0x2f, 0x4f),
		Pill:         s.RGBA(0xff, 0xff, 0xff, 0.07),
		Folder:       s.RGB(0x5a, 0xb0, 0xf7),
		Link:         s.RGBA(0x0a, 0x84, 0xff, 0.28),
		Match:        s.RGBA(0xff, 0xd6, 0x0a, 0.30),
		Popover:      s.RGB(0x2c, 0x2c, 0x30),
		PopoverEdge:  s.RGBA(0xff, 0xff, 0xff, 0.10),
		DropZone:     s.RGBA(0x0a, 0x84, 0xff, 0.22),
		WelcomeLeft:  s.RGB(0x2a, 0x2a, 0x2c),
		WelcomeRight: s.RGB(0x1e, 0x1e, 0x20),
		WelcomeTile:  s.RGB(0x3a, 0x3a, 0x3e),
		WelcomeHover: s.RGBA(0xff, 0xff, 0xff, 0.07),
		Settings:     s.RGB(0x28, 0x27, 0x2a),
		SettingsCard: s.RGBA(0x40, 0x3e, 0x41, 0.72),
		Card:         s.RGBA(0xff, 0xff, 0xff, 0.05),
		SelectedRow:  s.RGBA(0xff, 0xff, 0xff, 0.10),
	}

	Light = Palette{
		Editor:       s.RGB(0xff, 0xff, 0xff),
		Sidebar:      s.RGB(0xf2, 0xf2, 0xf4),
		Toolbar:      s.RGB(0xff, 0xff, 0xff),
		TabBar:       s.RGB(0xeb, 0xeb, 0xed),
		TabActive:    s.RGB(0xff, 0xff, 0xff),
		TabHover:     s.RGBA(0, 0, 0, 0.04),
		Separator:    s.RGBA(0, 0, 0, 0.10),
		Hairline:     s.RGBA(0, 0, 0, 0.08),
		Text:         s.RGB(0x1d, 0x1d, 0x1f),
		Muted:        s.RGBA(0, 0, 0, 0.50),
		Dim:          s.RGB(0xa1, 0xa1, 0xa6),
		Err:          s.RGB(0xd7, 0x00, 0x15),
		WarnBg:       s.RGB(0xff, 0xf4, 0xd4),
		InfoBg:       s.RGB(0xe3, 0xee, 0xfc),
		Pill:         s.RGBA(0, 0, 0, 0.05),
		Folder:       s.RGB(0x2f, 0x8c, 0xe8),
		Link:         s.RGBA(0x00, 0x7a, 0xff, 0.16),
		Match:        s.RGBA(0xff, 0xcc, 0x00, 0.45),
		Popover:      s.RGB(0xff, 0xff, 0xff),
		PopoverEdge:  s.RGBA(0, 0, 0, 0.10),
		DropZone:     s.RGBA(0x00, 0x7a, 0xff, 0.14),
		WelcomeLeft:  s.RGB(0xf5, 0xf5, 0xf7),
		WelcomeRight: s.RGB(0xff, 0xff, 0xff),
		WelcomeTile:  s.RGB(0xe5, 0xe5, 0xea),
		WelcomeHover: s.RGBA(0, 0, 0, 0.05),
		Settings:     s.RGB(0xee, 0xec, 0xea),
		SettingsCard: s.RGBA(0xff, 0xff, 0xff, 0.74),
		Card:         s.RGBA(0, 0, 0, 0.04),
		SelectedRow:  s.RGBA(0, 0, 0, 0.07),
	}
)

// Adaptive is the palette for retained views. Its colors resolve against
// the window's theme at paint time, even when another window is handling input.
var Adaptive = Palette{
	Editor:       s.LightDark(Light.Editor, Dark.Editor),
	Sidebar:      s.LightDark(Light.Sidebar, Dark.Sidebar),
	Toolbar:      s.LightDark(Light.Toolbar, Dark.Toolbar),
	TabBar:       s.LightDark(Light.TabBar, Dark.TabBar),
	TabActive:    s.LightDark(Light.TabActive, Dark.TabActive),
	TabHover:     s.LightDark(Light.TabHover, Dark.TabHover),
	Separator:    s.LightDark(Light.Separator, Dark.Separator),
	Hairline:     s.LightDark(Light.Hairline, Dark.Hairline),
	Text:         s.LightDark(Light.Text, Dark.Text),
	Muted:        s.LightDark(Light.Muted, Dark.Muted),
	Dim:          s.LightDark(Light.Dim, Dark.Dim),
	Err:          s.LightDark(Light.Err, Dark.Err),
	WarnBg:       s.LightDark(Light.WarnBg, Dark.WarnBg),
	InfoBg:       s.LightDark(Light.InfoBg, Dark.InfoBg),
	Pill:         s.LightDark(Light.Pill, Dark.Pill),
	Folder:       s.LightDark(Light.Folder, Dark.Folder),
	Link:         s.LightDark(Light.Link, Dark.Link),
	Match:        s.LightDark(Light.Match, Dark.Match),
	Popover:      s.LightDark(Light.Popover, Dark.Popover),
	PopoverEdge:  s.LightDark(Light.PopoverEdge, Dark.PopoverEdge),
	DropZone:     s.LightDark(Light.DropZone, Dark.DropZone),
	WelcomeLeft:  s.LightDark(Light.WelcomeLeft, Dark.WelcomeLeft),
	WelcomeRight: s.LightDark(Light.WelcomeRight, Dark.WelcomeRight),
	WelcomeTile:  s.LightDark(Light.WelcomeTile, Dark.WelcomeTile),
	WelcomeHover: s.LightDark(Light.WelcomeHover, Dark.WelcomeHover),
	Settings:     s.LightDark(Light.Settings, Dark.Settings),
	SettingsCard: s.LightDark(Light.SettingsCard, Dark.SettingsCard),
	Card:         s.LightDark(Light.Card, Dark.Card),
	SelectedRow:  s.LightDark(Light.SelectedRow, Dark.SelectedRow),
}

// For returns the palette of an appearance.
func For(dark bool) *Palette {
	if dark {
		return &Dark
	}
	return &Light
}

// New takes the desktop's theme, its appearance and accent, and gives the
// app's: the palette's colors, with the desktop's accent, contrast and
// text size, and the editors' theme with them.
func New(base *ui.Theme, textScale float32) (*ui.Theme, *editor.Theme) {
	p := For(base.Dark)
	t := *base // keeps the desktop's accent, contrast and text size
	t.Background = p.Editor
	t.Text = p.Text
	t.TextMuted = p.Muted
	t.Border = p.Separator
	t.Spacing = 3
	t.FontSize = 13 * max(1, textScale)
	t.Radius = 6
	if base.Dark {
		t.Selection = s.RGB(0x3f, 0x63, 0x8b)
		t.Surface = s.RGB(0x3a, 0x3a, 0x3e)
		t.SurfaceHover = s.RGB(0x44, 0x44, 0x48)
		t.SurfacePressed = s.RGB(0x4e, 0x4e, 0x52)
	} else {
		t.Selection = s.RGB(0xb3, 0xd7, 0xff)
		t.Surface = s.RGB(0xff, 0xff, 0xff)
		t.SurfaceHover = s.RGB(0xf3, 0xf3, 0xf5)
		t.SurfacePressed = s.RGB(0xe6, 0xe6, 0xea)
	}
	ed := editor.DefaultTheme(&t)
	ed.Background = p.Editor
	ed.WrapGuide = p.Editor.Mix(p.Text, 0.48)
	return &t, ed
}
