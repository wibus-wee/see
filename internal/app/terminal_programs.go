package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A terminal's program shows as Rex's does: its name in the pane's
// header, and a tile of its color in the tab. Without a server to ask
// for the foreground process, the program is read from the title the
// terminal reports, and a title that is still the shell's is the shell.

// termProgram is how a program shows.
type termGlyph uint8

const (
	glyphNone termGlyph = iota
	glyphTerminal
	glyphGlobe
	glyphActivity
	glyphCode
	glyphBox
	glyphCpu
	glyphDatabase
	glyphDiff
	glyphZoomIn
	glyphAllPanes
	glyphGit
)

// icon resolves the glyph through the active set, so a theme restyles the
// terminal tiles too.
func (g termGlyph) icon() *ui.SVG {
	switch g {
	case glyphTerminal:
		return icons.Terminal
	case glyphGlobe:
		return icons.Network
	case glyphActivity:
		return icons.Activity
	case glyphCode:
		return icons.Code
	case glyphBox:
		return icons.Package
	case glyphCpu:
		return icons.Chip
	case glyphDatabase:
		return icons.Database
	case glyphDiff:
		return icons.Diff
	case glyphZoomIn:
		return icons.Expand
	case glyphAllPanes:
		return icons.Grid
	case glyphGit:
		return icons.Git
	}
	return nil
}

type termProgram struct {
	Name  string
	Glyph termGlyph
	// TileBg and TileFg color the tile the tab shows; TileBorder
	// outlines tiles too pale for the window.
	TileBg, TileFg style.Color
	TileBorder     bool
	Shell          bool
}

var (
	tpShellTile = termProgram{Glyph: glyphTerminal, TileBg: style.Hex("#1d2420"), TileFg: style.Hex("#5fd38d"), Shell: true}
	tpPrograms  = map[string]termProgram{
		"vim":       {Name: "Vim", Glyph: glyphCode, TileBg: style.Hex("#019733"), TileFg: style.Hex("#ffffff")},
		"nvim":      {Name: "Neovim", Glyph: glyphCode, TileBg: style.Hex("#2b7a3d"), TileFg: style.Hex("#ffffff")},
		"vi":        {Name: "Vim", Glyph: glyphCode, TileBg: style.Hex("#019733"), TileFg: style.Hex("#ffffff")},
		"view":      {Name: "Vim", Glyph: glyphCode, TileBg: style.Hex("#019733"), TileFg: style.Hex("#ffffff")},
		"emacs":     {Name: "Emacs", Glyph: glyphCode, TileBg: style.Hex("#7f5ab6"), TileFg: style.Hex("#ffffff")},
		"hx":        {Name: "Helix", Glyph: glyphCode, TileBg: style.Hex("#281733"), TileFg: style.Hex("#c7a3f5")},
		"lazygit":   {Name: "Git Changes", Glyph: glyphDiff, TileBg: style.Hex("#3f8f4f"), TileFg: style.Hex("#ffffff")},
		"tig":       {Name: "Git Log", Glyph: glyphGit, TileBg: style.Hex("#f05032"), TileFg: style.Hex("#ffffff")},
		"git":       {Name: "Git", Glyph: glyphGit, TileBg: style.Hex("#f05032"), TileFg: style.Hex("#ffffff")},
		"node":      {Name: "Node", Glyph: glyphBox, TileBg: style.Hex("#5fa04e"), TileFg: style.Hex("#ffffff")},
		"bun":       {Name: "Bun", Glyph: glyphBox, TileBg: style.Hex("#fbf0df"), TileFg: style.Hex("#3b2a20"), TileBorder: true},
		"deno":      {Name: "Deno", Glyph: glyphBox, TileBg: style.Hex("#1b1b1b"), TileFg: style.Hex("#ffffff")},
		"npm":       {Name: "npm", Glyph: glyphBox, TileBg: style.Hex("#cb3837"), TileFg: style.Hex("#ffffff")},
		"pnpm":      {Name: "pnpm", Glyph: glyphBox, TileBg: style.Hex("#f69220"), TileFg: style.Hex("#ffffff")},
		"yarn":      {Name: "Yarn", Glyph: glyphBox, TileBg: style.Hex("#2c8ebb"), TileFg: style.Hex("#ffffff")},
		"python":    {Name: "Python", Glyph: glyphCode, TileBg: style.Hex("#3776ab"), TileFg: style.Hex("#ffd43b")},
		"python3":   {Name: "Python", Glyph: glyphCode, TileBg: style.Hex("#3776ab"), TileFg: style.Hex("#ffd43b")},
		"ipython":   {Name: "Python", Glyph: glyphCode, TileBg: style.Hex("#3776ab"), TileFg: style.Hex("#ffd43b")},
		"ruby":      {Name: "Ruby", Glyph: glyphCode, TileBg: style.Hex("#cc342d"), TileFg: style.Hex("#ffffff")},
		"irb":       {Name: "Ruby", Glyph: glyphCode, TileBg: style.Hex("#cc342d"), TileFg: style.Hex("#ffffff")},
		"go":        {Name: "Go", Glyph: glyphCode, TileBg: style.Hex("#00add8"), TileFg: style.Hex("#ffffff")},
		"cargo":     {Name: "Cargo", Glyph: glyphCpu, TileBg: style.Hex("#2b2b2b"), TileFg: style.Hex("#f4a261")},
		"rustc":     {Name: "Rust", Glyph: glyphCpu, TileBg: style.Hex("#2b2b2b"), TileFg: style.Hex("#f4a261")},
		"make":      {Name: "Make", Glyph: glyphCpu, TileBg: style.Hex("#6b7280"), TileFg: style.Hex("#ffffff")},
		"docker":    {Name: "Docker", Glyph: glyphBox, TileBg: style.Hex("#2496ed"), TileFg: style.Hex("#ffffff")},
		"ssh":       {Name: "SSH", Glyph: glyphGlobe, TileBg: style.Hex("#5b4bd6"), TileFg: style.Hex("#ffffff")},
		"mosh":      {Name: "Mosh", Glyph: glyphGlobe, TileBg: style.Hex("#5b4bd6"), TileFg: style.Hex("#ffffff")},
		"htop":      {Name: "Activity", Glyph: glyphActivity, TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"btop":      {Name: "Activity", Glyph: glyphActivity, TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"top":       {Name: "Activity", Glyph: glyphActivity, TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"tmux":      {Name: "tmux", Glyph: glyphTerminal, TileBg: style.Hex("#1bb91f"), TileFg: style.Hex("#ffffff")},
		"psql":      {Name: "PostgreSQL", Glyph: glyphDatabase, TileBg: style.Hex("#336791"), TileFg: style.Hex("#ffffff")},
		"mysql":     {Name: "MySQL", Glyph: glyphDatabase, TileBg: style.Hex("#00758f"), TileFg: style.Hex("#ffffff")},
		"redis-cli": {Name: "Redis", Glyph: glyphDatabase, TileBg: style.Hex("#d82c20"), TileFg: style.Hex("#ffffff")},
		"less":      {Name: "Pager", Glyph: glyphCode, TileBg: style.Hex("#475569"), TileFg: style.Hex("#ffffff")},
		"man":       {Name: "Pager", Glyph: glyphCode, TileBg: style.Hex("#475569"), TileFg: style.Hex("#ffffff")},
	}
)

// termProgramFor tells how a terminal's program shows, by the title the
// terminal reported and the shell a tab starts with.
func termProgramFor(title, shell string) termProgram {
	fields := titleFields(title)
	// The program a title ends with names it, as "file.go - NVIM" does;
	// earlier words may be the file's name, as "main.go".
	for i := len(fields) - 1; i >= 0; i-- {
		if p, ok := tpPrograms[fields[i]]; ok {
			return p
		}
	}
	if titleLooksLikeShell(title, shell) {
		p := tpShellTile
		p.Name = shell
		return p
	}
	name := strings.TrimSpace(title)
	if name == "" {
		p := tpShellTile
		p.Name = shell
		return p
	}
	return termProgram{Name: strings.ToValidUTF8(name, ""), Glyph: glyphTerminal, TileBg: termHashColor(name), TileFg: style.Hex("#ffffff")}
}

// titleFields splits a title into the lowercase words a program may name:
// letters, digits and the dashes inside a name, as "cursor-agent" keeps.
func titleFields(title string) []string {
	return strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	})
}

// agentTokens name the agent CLIs whose completion rings even with the
// notification switches off. A title that holds one of these words is an
// agent's, as "✳ Claude Code" and "codex" are; the terminal reports no
// other sign of one.
var agentTokens = map[string]bool{
	"claude":       true,
	"codex":        true,
	"gemini":       true,
	"aider":        true,
	"opencode":     true,
	"cursor-agent": true,
	"copilot":      true,
	"goose":        true,
	"crush":        true,
	"qwen":         true,
	"droid":        true,
}

// isAgentTitle reports whether a terminal title names an agent CLI.
func isAgentTitle(title string) bool {
	for _, f := range titleFields(title) {
		if agentTokens[f] {
			return true
		}
	}
	return false
}

// titleLooksLikeShell tells a title a shell prints — the user and host,
// the directory — from one a program set.
func titleLooksLikeShell(title, shell string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return true
	}
	l := strings.ToLower(t)
	if l == strings.ToLower(shell) {
		return true
	}
	if strings.HasPrefix(t, "~") || strings.HasPrefix(t, "/") || strings.HasPrefix(t, ".") {
		return true
	}
	if i := strings.Index(t, "@"); i > 0 {
		if j := strings.Index(t[i:], ":"); j > 0 {
			return true
		}
	}
	return false
}

// termHashColor picks a color for a name, the same every time.
func termHashColor(s string) style.Color {
	palette := []string{"#6d5bd0", "#2f80ed", "#0f9d8a", "#d9822b", "#c2417d", "#3a7d44", "#8a5a44", "#4e5d94"}
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return style.Hex(palette[h%uint32(len(palette))])
}

// termShortDir names a directory the way a tab has room for: its home as
// ~, a workspace folder as its name, and a deeper one by its last part.
func (a *App) termShortDir(dir string) string {
	if dir == "" {
		return ""
	}
	clean := filepath.Clean(dir)
	if home, err := os.UserHomeDir(); err == nil {
		if clean == home {
			return "~"
		}
		if rel, ok := strings.CutPrefix(clean, home+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}
	if a.root != "" {
		if rel, ok := strings.CutPrefix(clean, a.root+string(filepath.Separator)); ok {
			return rel
		}
		if clean == a.root {
			return filepath.Base(clean)
		}
	}
	return filepath.Base(clean)
}
