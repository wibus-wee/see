package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

// TargetSpec describes a CLI target resolved with stat-first location parsing.
// Line and Col are 1-based when HasLocation is true (0 means unspecified).
type TargetSpec struct {
	Path        string `json:"path"`
	Line        int    `json:"line,omitempty"`
	Col         int    `json:"col,omitempty"`
	HasLocation bool   `json:"hasLocation,omitempty"`
	Create      bool   `json:"create,omitempty"`
	IsDir       bool   `json:"isDir,omitempty"`
}

var (
	reHashLoc    = regexp.MustCompile(`^(.*?)#L(-?[0-9]+)(?:C(-?[0-9]+))?$`)
	reParenLoc   = regexp.MustCompile(`^(.*?)\((-?[0-9]+)(?:,(-?[0-9]+))?\)$`)
	reColonLoc   = regexp.MustCompile(`^(.*?):(-?[0-9]+)(?::(-?[0-9]+))?:?$`)
	rePureDigits = regexp.MustCompile(`^-?[0-9]+$`)
)

// ResolveTargets parses raw positional CLI arguments using stat-first location
// resolution and separate trailing numeric line/col arguments (`REQ-CLI-010`, `REQ-CLI-020`).
func ResolveTargets(rawArgs []string, wd string) ([]TargetSpec, error) {
	if len(rawArgs) == 0 {
		abs, err := resolvePath(".", wd)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("cannot open .: %w", err)
		}
		return []TargetSpec{{Path: abs, IsDir: fi.IsDir()}}, nil
	}

	var targets []TargetSpec
	for i := 0; i < len(rawArgs); i++ {
		raw := rawArgs[i]
		spec, err := ParseTarget(raw, wd)
		if err != nil {
			return nil, err
		}
		// Support `see file.go 42` or `see file.go 42 7` when the trailing number(s)
		// do NOT resolve to an existing file on disk (stat-first rule).
		if !spec.HasLocation && !spec.IsDir && i+1 < len(rawArgs) && isSeparateLocationToken(rawArgs[i+1], wd) {
			line, ok := parsePositiveCoord(rawArgs[i+1])
			if !ok {
				return nil, fmt.Errorf("invalid line number %q", rawArgs[i+1])
			}
			spec.Line = line
			spec.HasLocation = true
			i++
			if i+1 < len(rawArgs) && isSeparateLocationToken(rawArgs[i+1], wd) {
				col, ok := parsePositiveCoord(rawArgs[i+1])
				if !ok {
					return nil, fmt.Errorf("invalid column number %q", rawArgs[i+1])
				}
				spec.Col = col
				i++
			}
		}
		targets = append(targets, spec)
	}
	return targets, nil
}

func isSeparateLocationToken(tok, wd string) bool {
	if !rePureDigits.MatchString(tok) {
		return false
	}
	abs, err := resolvePath(tok, wd)
	if err == nil {
		if _, serr := os.Stat(abs); serr == nil {
			return false // literal file named e.g. "42" wins (stat-first)
		}
	}
	return true
}

// ParseTarget resolves a single target using strict stat-first precedence:
// if raw exists on disk literally (even with :, (), or # in its name), it opens
// as a literal file/dir. Otherwise it extracts :line[:col], (line[,col]), or
// #L<line>[C<col>] coordinates, allowing non-existent files whose parent exists.
func ParseTarget(raw, wd string) (TargetSpec, error) {
	if raw == "" {
		return TargetSpec{}, fmt.Errorf("cannot open empty path")
	}
	absRaw, err := resolvePath(raw, wd)
	if err != nil {
		return TargetSpec{}, err
	}
	if fi, err := os.Stat(absRaw); err == nil {
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return TargetSpec{}, fmt.Errorf("cannot open %s: expected a file or folder", raw)
		}
		return TargetSpec{Path: absRaw, IsDir: fi.IsDir()}, nil
	}

	if base, line, col, matched := splitLocationSuffix(raw); matched {
		if base == "" {
			return TargetSpec{}, fmt.Errorf("cannot open %s: missing file path", raw)
		}
		if line <= 0 || (col != 0 && col <= 0) {
			absBase, berr := resolvePath(base, wd)
			if berr == nil {
				if _, serr := os.Stat(absBase); serr == nil {
					return TargetSpec{}, fmt.Errorf("invalid line/column coordinate in %s", raw)
				}
				if parentExists(absBase) {
					return TargetSpec{}, fmt.Errorf("invalid line/column coordinate in %s", raw)
				}
			}
		} else {
			spec, ok, err := resolveExistingOrCreatable(base, wd, line, col, true)
			if err != nil {
				return TargetSpec{}, err
			}
			if ok {
				return spec, nil
			}
			return TargetSpec{}, fmt.Errorf("cannot open %s: parent directory does not exist", raw)
		}
	}

	spec, ok, err := resolveExistingOrCreatable(raw, wd, 0, 0, false)
	if err != nil {
		return TargetSpec{}, err
	}
	if ok {
		return spec, nil
	}
	return TargetSpec{}, fmt.Errorf("cannot open %s: parent directory does not exist", raw)
}

func resolveExistingOrCreatable(raw, wd string, line, col int, hasLoc bool) (TargetSpec, bool, error) {
	abs, err := resolvePath(raw, wd)
	if err != nil {
		return TargetSpec{}, false, err
	}
	if fi, err := os.Stat(abs); err == nil {
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return TargetSpec{}, false, fmt.Errorf("cannot open %s: expected a file or folder", raw)
		}
		return TargetSpec{
			Path:        abs,
			Line:        line,
			Col:         col,
			HasLocation: hasLoc && !fi.IsDir(),
			IsDir:       fi.IsDir(),
		}, true, nil
	}
	if parentExists(abs) {
		return TargetSpec{
			Path:        abs,
			Line:        line,
			Col:         col,
			HasLocation: hasLoc,
			Create:      true,
		}, true, nil
	}
	return TargetSpec{}, false, nil
}

func parentExists(abs string) bool {
	parent := filepath.Dir(abs)
	if parent == "" || parent == abs {
		return false
	}
	fi, err := os.Stat(parent)
	return err == nil && fi.IsDir()
}

func splitLocationSuffix(raw string) (base string, line, col int, matched bool) {
	if m := reHashLoc.FindStringSubmatch(raw); m != nil && m[1] != "" {
		l, _ := strconv.Atoi(m[2])
		c := 0
		if m[3] != "" {
			c, _ = strconv.Atoi(m[3])
		}
		return m[1], l, c, true
	}
	if m := reParenLoc.FindStringSubmatch(raw); m != nil && m[1] != "" {
		l, _ := strconv.Atoi(m[2])
		c := 0
		if m[3] != "" {
			c, _ = strconv.Atoi(m[3])
		}
		return m[1], l, c, true
	}
	if m := reColonLoc.FindStringSubmatch(raw); m != nil && m[1] != "" {
		// Guard against Windows drive letter prefixes like C:
		if len(m[1]) == 1 && ((m[1][0] >= 'a' && m[1][0] <= 'z') || (m[1][0] >= 'A' && m[1][0] <= 'Z')) {
			return "", 0, 0, false
		}
		l, _ := strconv.Atoi(m[2])
		c := 0
		if m[3] != "" {
			c, _ = strconv.Atoi(m[3])
		}
		return m[1], l, c, true
	}
	return "", 0, 0, false
}

func parsePositiveCoord(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1
}

func resolvePath(path, wd string) (string, error) {
	if wd != "" && !filepath.IsAbs(path) {
		path = filepath.Join(wd, path)
	}
	return filepath.Abs(path)
}
