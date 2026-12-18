package workspace

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// IgnoreRule holds one parsed .gitignore-compatible pattern scoped to a base
// directory inside a workspace root.
type IgnoreRule struct {
	BaseDir  string // workspace-relative slash path, "" for root
	Pattern  string
	Negate   bool
	DirOnly  bool
	Anchored bool
}

// ParseGitIgnore parses raw .gitignore content scoped to baseDir (slash-separated
// relative directory from workspace root, "" at root).
func ParseGitIgnore(baseDir string, data []byte) []IgnoreRule {
	baseDir = strings.Trim(filepath.ToSlash(baseDir), "/")
	lines := strings.Split(string(data), "\n")
	var rules []IgnoreRule
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Unescape leading \# or \! if needed; simple negate prefix check:
		negate := false
		if strings.HasPrefix(line, "!") {
			negate = true
			line = line[1:]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		dirOnly := strings.HasSuffix(line, "/")
		line = strings.TrimSuffix(line, "/")
		anchored := strings.HasPrefix(line, "/") || strings.Contains(line, "/")
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			continue
		}
		rules = append(rules, IgnoreRule{
			BaseDir:  baseDir,
			Pattern:  line,
			Negate:   negate,
			DirOnly:  dirOnly,
			Anchored: anchored,
		})
	}
	return rules
}

// GitIgnoreStack accumulates nested .gitignore files per directory level so
// nested subdirectories or sub-repos respect both ancestor and local overrides.
type GitIgnoreStack struct {
	rules []IgnoreRule
}

// Clone returns an independent copy for descending into a subdirectory.
func (s *GitIgnoreStack) Clone() *GitIgnoreStack {
	if s == nil {
		return &GitIgnoreStack{}
	}
	cp := make([]IgnoreRule, len(s.rules))
	copy(cp, s.rules)
	return &GitIgnoreStack{rules: cp}
}

// PushDir reads dir/.gitignore (if present) scoped to relDir and appends its rules.
func (s *GitIgnoreStack) PushDir(dir, relDir string) {
	p := filepath.Join(dir, ".gitignore")
	data, err := os.ReadFile(p)
	if err != nil || len(data) == 0 {
		return
	}
	s.rules = append(s.rules, ParseGitIgnore(relDir, data)...)
}

// Match reports whether workspace-relative path rel should be ignored according
// to the stacked .gitignore rules (last matching rule wins).
func (s *GitIgnoreStack) Match(rel string, isDir bool) bool {
	if s == nil || len(s.rules) == 0 {
		return false
	}
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	if rel == "" {
		return false
	}
	ignored := false
	for _, r := range s.rules {
		if r.DirOnly && !isDir {
			// Still match files under an ignored dir path segment cleanly below,
			// or match direct dir entry.
		}
		target := rel
		if r.BaseDir != "" {
			prefix := r.BaseDir + "/"
			if !strings.HasPrefix(rel, prefix) {
				continue
			}
			target = rel[len(prefix):]
		}
		if matchGitIgnoreRule(r, target, isDir) {
			ignored = !r.Negate
		}
	}
	return ignored
}

func matchGitIgnoreRule(r IgnoreRule, target string, isDir bool) bool {
	if r.Anchored {
		if r.DirOnly {
			if isDir && MatchVSCodeGlob(r.Pattern, target) {
				return true
			}
			return strings.HasPrefix(target, r.Pattern+"/")
		}
		return MatchVSCodeGlob(r.Pattern, target)
	}
	// Unanchored pattern matches basename or any path component.
	base := path.Base(target)
	if r.DirOnly {
		parts := strings.Split(target, "/")
		for i, part := range parts {
			last := i == len(parts)-1
			if last && !isDir {
				continue
			}
			if ok, _ := path.Match(r.Pattern, part); ok {
				return true
			}
		}
		return false
	}
	if ok, _ := path.Match(r.Pattern, base); ok {
		return true
	}
	return MatchVSCodeGlob(r.Pattern, target)
}

// UnifiedExcluder enforces consistent exclusion across tree view, quick open,
// workspace search, filesystem watching, and static navigation.
//
// Policy for hidden entries / config dotfiles:
// Built-in ignores exclude VCS internals (.git, node_modules, .DS_Store, etc.),
// while dot-files/folders such as .github and .editorconfig stay visible and
// searchable unless excluded by config patterns or .gitignore rules.
type UnifiedExcluder struct {
	Root         string
	Patterns     map[string]bool
	Clauses      map[string]string
	IgnoreFiles  bool
	HiddenNames  map[string]bool
	SiblingCheck func(rel string) bool
}

// NewUnifiedExcluder constructs a unified filter combining workspace exclusions,
// optional user hiddenNames, and sibling clause detection under root.
func NewUnifiedExcluder(root string, patterns map[string]bool, clauses map[string]string, hiddenNames string, honorGitIgnore bool) *UnifiedExcluder {
	hidden := map[string]bool{}
	for name := range strings.SplitSeq(hiddenNames, ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			hidden[name] = true
		}
	}
	return &UnifiedExcluder{
		Root:        root,
		Patterns:    patterns,
		Clauses:     clauses,
		IgnoreFiles: honorGitIgnore,
		HiddenNames: hidden,
		SiblingCheck: func(siblingRel string) bool {
			if root == "" {
				return false
			}
			_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(siblingRel)))
			return err == nil
		},
	}
}

// ShouldSkip reports whether workspace-relative path rel should be skipped
// given the active exclude settings, hidden names, sibling clauses, and stack.
func (u *UnifiedExcluder) ShouldSkip(rel string, isDir bool, stack *GitIgnoreStack) bool {
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	if rel == "" {
		return false
	}
	base := path.Base(rel)
	if isDir && Ignored(base) {
		return true
	}
	if u.HiddenNames[base] {
		return true
	}
	if ExcludedWithSiblings(u.Patterns, u.Clauses, rel, u.SiblingCheck) {
		return true
	}
	if u.IgnoreFiles && stack != nil && stack.Match(rel, isDir) {
		return true
	}
	return false
}
