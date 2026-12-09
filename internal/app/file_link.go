package app

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

var fileLinkSuffix = regexp.MustCompile(`^(.+?):([0-9]+)(?::([0-9]+)|-([0-9]+))?$`)

func splitFileLinkSuffix(path string) (string, goTo) {
	m := fileLinkSuffix.FindStringSubmatch(path)
	if m == nil {
		return path, goTo{}
	}
	to := fileLinkPosition(m[2], m[3], m[4])
	if to.pos == nil {
		return path, goTo{}
	}
	return m[1], to
}

func fileLinkPosition(start, column, end string) goTo {
	line, err := strconv.Atoi(start)
	if err != nil || line < 1 {
		return goTo{}
	}
	to := goTo{pos: &editor.Pos{Line: line - 1}}
	if n, err := strconv.Atoi(column); err == nil && n > 0 {
		to.pos.Col = n - 1
	}
	if end != "" {
		last, err := strconv.Atoi(end)
		if err != nil || last < line {
			return goTo{}
		}
		to.endLine = last
	}
	return to
}

func fileLinkAnchor(fragment string) goTo {
	f, ok := strings.CutPrefix(fragment, "L")
	if !ok {
		return goTo{}
	}
	if start, end, ok := strings.Cut(f, "-L"); ok {
		if end == "" {
			return goTo{}
		}
		return fileLinkPosition(start, "", end)
	}
	line, col, ok := strings.Cut(f, ":")
	if !ok {
		if l, c, hasC := strings.Cut(f, "C"); hasC {
			if _, err := strconv.Atoi(c); err == nil {
				line, col = l, c
			}
		}
	}
	return fileLinkPosition(line, col, "")
}

// resolveFileLink preserves literal filenames with a location-like suffix.
func (a *App) resolveFileLink(path, fragment string) (string, goTo) {
	base, suffix := splitFileLinkSuffix(path)
	if suffix.pos != nil {
		if _, err := os.Stat(path); err != nil {
			path = base
		} else {
			suffix = goTo{}
		}
	}
	if to := fileLinkAnchor(fragment); to.pos != nil {
		return path, to
	}
	if fragment != "" && isMarkdown(path) {
		if line := a.markdownHeadingLine(path, fragment); line >= 0 {
			return path, goTo{pos: &editor.Pos{Line: line}}
		}
	}
	return path, suffix
}
