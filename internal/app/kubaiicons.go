package app

import (
	"embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

// The bundled artwork is from kubai-icons-static@0.28.0 (svg-line).
//
//go:embed icons/kubai
var kubaiFiles embed.FS

var kubaiProductIcons = sync.OnceValue(func() map[*ui.SVG]*ui.SVG {
	names := map[*ui.SVG]string{
		icons.Activity:         "activity",
		icons.Add:              "file-plus",
		icons.Back:             "chevron-left",
		icons.Bell:             "bell",
		icons.Bookmark:         "bookmark",
		icons.Braces:           "braces",
		icons.Branches:         "git-graph",
		icons.Callers:          "arrow-down-to-line",
		icons.Chain:            "link",
		icons.ChangeDown:       "chevron-down",
		icons.ChangeUp:         "chevron-up",
		icons.Check:            "check",
		icons.Chevron:          "chevron-right",
		icons.Chip:             "cpu",
		icons.Clock:            "clock",
		icons.Close:            "x",
		icons.Collapse:         "chevrons-down-up",
		icons.Code:             "code",
		icons.Command:          "command",
		icons.CommitArrow:      "arrow-up",
		icons.Copy:             "copy",
		icons.Database:         "database",
		icons.Diff:             "diff",
		icons.DiffInline:       "rows",
		icons.DiffSplit:        "columns-2",
		icons.DiffUnchanged:    "menu",
		icons.DiffWhitespace:   "space",
		icons.Ellipsis:         "more-horizontal",
		icons.Error:            "octagon-x",
		icons.Expand:           "expand",
		icons.External:         "external-link",
		icons.Flask:            "flask-round",
		icons.Folder:           "folder",
		icons.Forward:          "chevron-right",
		icons.Gear:             "settings",
		icons.Git:              "git-branch",
		icons.GitCurrent:       "check",
		icons.GitDiscard:       "undo-2",
		icons.GitOpen:          "file-output",
		icons.GitRemote:        "globe",
		icons.GitTag:           "tag",
		icons.Grid:             "layout-grid",
		icons.Hammer:           "hammer",
		icons.Hex:              "hash",
		icons.Hierarchy:        "network",
		icons.Info:             "info",
		icons.InfoFilled:       "info",
		icons.Key:              "key",
		icons.Layers:           "layers",
		icons.Lightbulb:        "lightbulb",
		icons.Lines:            "align-left",
		icons.Link:             "arrow-up-right",
		icons.List:             "list",
		icons.Maximize:         "chevron-up",
		icons.Minus:            "minus",
		icons.NavBookmark:      "bookmark",
		icons.NavGit:           "git-branch",
		icons.NavOutline:       "list-tree",
		icons.NavProblems:      "triangle-alert",
		icons.Network:          "globe",
		icons.NewFolder:        "folder-plus",
		icons.OpenInTab:        "app-window",
		icons.Outline:          "list-tree",
		icons.Output:           "file-text",
		icons.Package:          "package",
		icons.Page:             "file",
		icons.Panel:            "panel-bottom",
		icons.Pin:              "pin",
		icons.Plus:             "plus",
		icons.Prompt:           "terminal",
		icons.Pull:             "arrow-down",
		icons.Push:             "arrow-up",
		icons.Question:         "circle-help",
		icons.References:       "link",
		icons.Refresh:          "rotate-cw",
		icons.Related:          "link",
		icons.ReplaceMatch:     "arrow-left-right",
		icons.Restore:          "chevron-down",
		icons.ReviewDiscussion: "messages-square",
		icons.ReviewPR:         "git-pull-request",
		icons.RightSidebar:     "panel-right",
		icons.Search:           "search",
		icons.SearchSolid:      "search",
		icons.Sidebar:          "sidebar",
		icons.Sparkle:          "sparkles",
		icons.SplitH:           "square-split-horizontal",
		icons.SplitV:           "square-split-vertical",
		icons.Stash:            "archive",
		icons.Stop:             "square",
		icons.Tasks:            "list-todo",
		icons.Terminal:         "terminal",
		icons.Trash:            "trash",
		icons.Warning:          "triangle-alert",
		icons.WelcomeClone:     "git-fork",
		icons.WelcomeDocument:  "file-plus",
		icons.WelcomeFolder:    "folder",
		icons.WelcomeOpen:      "folder-open",
		icons.WelcomeReopen:    "history",
		icons.Worktree:         "files",
	}
	svgs := make(map[string]*ui.SVG)
	replacements := make(map[*ui.SVG]*ui.SVG, len(names))
	for icon, name := range names {
		svg := svgs[name]
		if svg == nil {
			b, err := kubaiFiles.ReadFile("icons/kubai/" + name + ".svg")
			if err != nil {
				panic(err)
			}
			svg = ui.MustParseSVG(b)
			svgs[name] = svg
		}
		replacements[icon] = svg
	}
	return replacements
})
