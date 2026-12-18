package tasks

import (
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ShellKind identifies target shell quoting semantics (`REQ-RUN-090`).
type ShellKind string

const (
	ShellPOSIX ShellKind = "posix"
	ShellFish  ShellKind = "fish"
	ShellPwsh  ShellKind = "pwsh"
	ShellCmd   ShellKind = "cmd"
)

// DetectShell maps a shell binary name/path to its ShellKind.
func DetectShell(shellPath string) ShellKind {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(shellPath), filepath.Ext(shellPath)))
	switch base {
	case "fish":
		return ShellFish
	case "pwsh", "powershell":
		return ShellPwsh
	case "cmd":
		return ShellCmd
	default:
		return ShellPOSIX
	}
}

// QuoteArg safely quotes a single shell argument without interpolation (`REQ-RUN-090`).
func QuoteArg(shell ShellKind, arg string) string {
	switch shell {
	case ShellFish:
		escaped := strings.ReplaceAll(arg, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		return "'" + escaped + "'"
	case ShellPwsh:
		return "'" + strings.ReplaceAll(arg, "'", "''") + "'"
	case ShellCmd:
		// Guard %VAR%, double quotes, and cmd metacharacters inside double quotes
		s := strings.ReplaceAll(arg, "%", "%%")
		s = strings.ReplaceAll(s, `"`, `\"`)
		return `"` + s + `"`
	default: // POSIX sh/bash/zsh
		return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
}

// FormatShellCommand builds an escaped command string with environment assignments
// suitable for interactive execution in target shell (`REQ-RUN-090`).
func FormatShellCommand(shell ShellKind, command string, args []string, env map[string]string) string {
	var parts []string
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		switch shell {
		case ShellFish:
			for _, k := range keys {
				parts = append(parts, "env "+QuoteArg(shell, k+"="+env[k]))
			}
		case ShellPwsh:
			for _, k := range keys {
				parts = append(parts, "$env:"+k+"="+QuoteArg(shell, env[k])+";")
			}
		case ShellCmd:
			for _, k := range keys {
				parts = append(parts, "set "+QuoteArg(shell, k+"="+env[k])+" &&")
			}
		default:
			for _, k := range keys {
				parts = append(parts, QuoteArg(shell, k+"="+env[k]))
			}
			if len(keys) > 0 {
				parts = append([]string{"env"}, parts...)
			}
		}
	}
	parts = append(parts, QuoteArg(shell, command))
	for _, a := range args {
		parts = append(parts, QuoteArg(shell, a))
	}
	return strings.Join(parts, " ")
}

var (
	reColonLoc  = regexp.MustCompile(`^\s*(?:-->\s*)?([^:\s][^:]*?):([0-9]+)(?::([0-9]+))?(?:[:\s]|$)`)
	rePythonLoc = regexp.MustCompile(`^\s*File "([^"]+)", line ([0-9]+)`)
)

// ParseOutputLocation extracts path:line[:col] (0-based line/col) across Go,
// Rust, C/C++, TypeScript, and Python diagnostic lines (`REQ-RUN-090`).
func ParseOutputLocation(root, line string) (path string, zeroLine, zeroCol int, ok bool) {
	var rawPath string
	var lineNum, colNum int
	if m := rePythonLoc.FindStringSubmatch(line); m != nil {
		rawPath = m[1]
		lineNum, _ = strconv.Atoi(m[2])
		colNum = 1
	} else if m := reColonLoc.FindStringSubmatch(line); m != nil {
		rawPath = m[1]
		lineNum, _ = strconv.Atoi(m[2])
		if m[3] != "" {
			colNum, _ = strconv.Atoi(m[3])
		} else {
			colNum = 1
		}
	} else {
		return "", 0, 0, false
	}
	if lineNum < 1 || colNum < 1 {
		return "", 0, 0, false
	}
	if !filepath.IsAbs(rawPath) && root != "" {
		rawPath = filepath.Join(root, rawPath)
	}
	return filepath.Clean(rawPath), lineNum - 1, colNum - 1, true
}
