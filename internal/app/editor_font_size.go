package app

import (
	"github.com/egoist/mygo"
)

func (a *App) editorFontSizeMenu(run func(func())) []*mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, cmd := range commands() {
		switch cmd.id {
		case "font.bigger", "font.smaller", "font.reset":
		default:
			continue
		}
		cmd := cmd
		items = append(items, &mygo.MenuItem{
			Label: commandLabel(cmd.id), Accelerator: a.menuAccelerator(cmd.id),
			Click: func(*mygo.MenuItem, *mygo.Window) { run(func() { cmd.run(a) }) },
		})
	}
	return items
}
