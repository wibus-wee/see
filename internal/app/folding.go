package app

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// foldingCommands returns the fold.* commands of the running platform,
// the subset of the editor action table the Folding menu and its tests
// use.
func foldingCommands() []command {
	return foldingCommandsFor(runtime.GOOS)
}

func foldingCommandsFor(goos string) []command {
	var cmds []command
	for _, cmd := range editorActionCommandsFor(goos) {
		if strings.HasPrefix(cmd.id, "fold.") {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

func (a *App) foldingMenu(update func(func())) []*mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, cmd := range foldingCommands() {
		switch cmd.id {
		case "fold.fold", "fold.unfold", "fold.all", "fold.unfoldAll", "fold.imports":
			items = append(items, &mygo.MenuItem{Label: commandLabel(cmd.id), Click: func(*mygo.MenuItem, *mygo.Window) {
				update(func() { cmd.run(a) })
			}})
		}
	}
	return items
}
