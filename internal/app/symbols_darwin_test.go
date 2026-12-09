//go:build darwin

package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSystemSymbolsLoad(t *testing.T) {
	symbols := []*ui.SVG{icons.Add, icons.Folder, icons.NewFolder, icons.WelcomeFolder, icons.WelcomeOpen, icons.WelcomeReopen,
		icons.Search, icons.Sidebar, icons.SplitH, icons.SplitV, icons.Back, icons.Forward, icons.Close, icons.Minus,
		icons.Refresh, icons.Git, icons.Collapse, icons.Markdown, icons.Related, icons.Chevron, icons.Panel,
		icons.Hammer, icons.Bell, icons.Gear, icons.Lines, icons.Sparkle, icons.Command, icons.Plus, icons.Trash,
		icons.Maximize, icons.Restore, icons.Prompt, icons.Link, icons.Check, icons.Key, icons.OpenInTab, icons.Braces}
	symbols = append(symbols, icons.Inspector, icons.Page, icons.Clock, icons.Question)
	for _, icon := range symbols {
		name := symbolName(icon)
		if name == "" {
			t.Fatal("missing system symbol name")
		}
		image := loadSystemSymbol(name)
		if image.bitmap == nil || image.width < 32 || image.height < 4 {
			t.Errorf("system symbol %q failed to load at useful resolution (%v x %v)", name, image.width, image.height)
		}
	}
}

func TestSystemSymbolRendersWithTint(t *testing.T) {
	old := icons
	defer useAppIcons(old)
	set := old
	set.SystemSymbols = true
	useAppIcons(set)
	view := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Children(func() {
			symbolIcon(icons.Search, 32, s.RGB(200, 20, 20))
		})
	}, 40, 40)
	img := view.Image()
	colored := 0
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r > g*2 && r > b*2 {
				colored++
			}
		}
	}
	if colored == 0 {
		t.Fatal("system symbol did not render in the requested color")
	}
}
