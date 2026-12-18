package modal

import (
	"strconv"
	"strings"
)

// ExActionType classifies an action produced by the `:` or `/` command line.
type ExActionType uint8

const (
	ExNone ExActionType = iota
	ExSave
	ExQuit
	ExSaveAndQuit
	ExForceQuit
	ExJumpLine
	ExSearch
	ExSubstitute
	ExMessage
)

// ExAction describes a parsed command-line directive for the editor shell to execute.
type ExAction struct {
	Type        ExActionType
	Line        int
	Pattern     string
	Replacement string
	Global      bool
	Message     string
}

// ParseExCommand parses standard Vim Ex commands (`:w`, `:q`, `:wq`, `:q!`,
// `:<line>`, `:%s/pat/rep/g`) cleanly.
func ParseExCommand(raw string) ExAction {
	cmd := strings.TrimSpace(strings.TrimPrefix(raw, ":"))
	if cmd == "" {
		return ExAction{Type: ExNone}
	}
	if n, err := strconv.Atoi(cmd); err == nil && n >= 1 {
		return ExAction{Type: ExJumpLine, Line: n}
	}
	switch cmd {
	case "w", "write":
		return ExAction{Type: ExSave}
	case "q", "quit":
		return ExAction{Type: ExQuit}
	case "wq", "x", "exit":
		return ExAction{Type: ExSaveAndQuit}
	case "q!", "quit!":
		return ExAction{Type: ExForceQuit}
	}
	if strings.HasPrefix(cmd, "%s") && len(cmd) >= 3 {
		delim := cmd[2]
		rest := cmd[3:]
		parts := splitUnescaped(rest, delim)
		if len(parts) >= 2 {
			global := len(parts) >= 3 && strings.Contains(parts[2], "g")
			return ExAction{
				Type:        ExSubstitute,
				Pattern:     parts[0],
				Replacement: parts[1],
				Global:      global,
			}
		}
	}
	return ExAction{Type: ExMessage, Message: "unknown command: " + cmd}
}

func splitUnescaped(s string, delim byte) []string {
	var parts []string
	var cur strings.Builder
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == delim {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	parts = append(parts, cur.String())
	return parts
}
