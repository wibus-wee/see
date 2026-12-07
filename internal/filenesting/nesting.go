// Package filenesting groups sibling files with the rules from
// https://github.com/antfu/vscode-file-nesting-config (updated 2026-06-24).
// The bundled snapshot works offline; its MIT license is in LICENSE. It also
// nests oxlint-suppressions.json as the rules nest eslint-suppressions.json.
package filenesting

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
)

//go:embed patterns.json
var patternsJSON []byte

var bundled = loadPatterns(patternsJSON)

var (
	full    = rules(bundled)
	related = relatedRules(bundled)
)

// Mode selects which bundled rules Parents applies.
type Mode int

const (
	// Related nests a file under a parent its name derives from: a
	// component's tests, styles and stories, a manifest's lockfile. VS Code
	// and JetBrains ship only rules of this kind by default, so what a nest
	// hides is always something its parent stands for.
	Related Mode = iota
	// Full applies the whole bundled config, which also groups files by the
	// role they play in a project rather than by their names: every tool's
	// dotfiles under package.json, a compose file under the Dockerfile that
	// describes it. That tidies a root listing, and hides files that have
	// nothing to do with the parent they hang under.
	Full
	// Off nests nothing, so a directory lists every file in it.
	Off
)

// derivedChildren are the children that keep their own names but still
// belong under their parent: a manifest owns the lockfile its tool writes
// beside it. Every other child with a name of its own — compose.yaml under a
// Dockerfile, LICENSE under README.md — nests only in Full.
var derivedChildren = map[string]string{
	"package.json":     "package-lock.json, npm-shrinkwrap.json, yarn.lock, pnpm-lock.yaml, bun.lock, bun.lockb",
	"rush.json":        "package-lock.json, npm-shrinkwrap.json, yarn.lock, pnpm-lock.yaml, bun.lock, bun.lockb",
	"go.mod":           "go.sum",
	"go.work":          "go.work.sum",
	"Cargo.toml":       "Cargo.lock",
	"composer.json":    "composer.lock",
	"gemfile":          "gemfile.lock",
	"mix.exs":          "mix.lock",
	"pubspec.yaml":     "pubspec.lock",
	"deno.json*":       "deno.lock",
	"pyproject.toml":   "poetry.lock, pdm.lock, uv.lock",
	"build.gradle":     "gradle.lockfile",
	"build.gradle.kts": "gradle.lockfile",
	"flake.nix":        "flake.lock",
	"BUILD.bazel":      "MODULE.bazel.lock",
	"tsconfig.json":    "tsconfig*.tsbuildinfo, tsconfig.*.json",
	"tauri.conf.json":  "tauri.*.conf.json",
	"tauri.conf.json5": "tauri.*.conf.json5",
	"Tauri.toml":       "Tauri.*.toml",
}

type pattern struct {
	prefix, suffix string
	star           bool
}

func compile(s string) pattern {
	prefix, suffix, star := strings.Cut(s, "*")
	return pattern{prefix, suffix, star}
}

func (p pattern) match(name string) (string, bool) {
	if !p.star {
		return "", name == p.prefix
	}
	if len(name) < len(p.prefix)+len(p.suffix) || !strings.HasPrefix(name, p.prefix) || !strings.HasSuffix(name, p.suffix) {
		return "", false
	}
	return name[len(p.prefix) : len(name)-len(p.suffix)], true
}

type rule struct {
	parent   pattern
	source   string // the parent pattern as the config spells it
	children []string
}

func loadPatterns(data []byte) map[string]string {
	var config map[string]string
	if err := json.Unmarshal(data, &config); err != nil {
		panic(err) // a malformed bundled asset
	}
	return config
}

func rules(config map[string]string) []rule {
	var result []rule
	for parent, children := range config {
		result = append(result, rule{compile(parent), parent, split(children)})
	}
	return result
}

// relatedRules keeps the children whose names come from the parent's, adds
// the lockfiles its manifest owns, and drops the rules left with nothing.
func relatedRules(config map[string]string) []rule {
	var result []rule
	for parent, children := range config {
		var keep []string
		for _, child := range split(children) {
			if hasCapture(child) {
				keep = append(keep, child)
			}
		}
		if owned := split(derivedChildren[parent]); len(owned) > 0 {
			keep = append(keep, owned...)
		}
		if len(keep) > 0 {
			result = append(result, rule{compile(parent), parent, keep})
		}
	}
	return result
}

func split(children string) []string {
	var patterns []string
	for child := range strings.SplitSeq(children, ",") {
		if child = strings.TrimSpace(child); child != "" {
			patterns = append(patterns, child)
		}
	}
	return patterns
}

// substitute fills in the part of a child's name the parent's star matched.
// The config spells it $(capture) and VS Code's own default settings spell it
// ${capture}; its matcher takes either bracket, so both work here.
func substitute(s, capture string) string {
	s = strings.ReplaceAll(s, "$(capture)", capture)
	return strings.ReplaceAll(s, "${capture}", capture)
}

func hasCapture(s string) bool {
	return strings.Contains(s, "$(capture)") || strings.Contains(s, "${capture}")
}

// Parents maps each nested filename to its parent, by mode. Pass only files
// in one directory, without their paths. Matching is case-sensitive and
// supports VS Code's single-star patterns and capture substitutions.
// Chains flatten to one level. A file with several roots appears only once,
// under the first root by name, so selection has a unique, stable identity.
// Files without a root (cycles) stay at the top instead of disappearing.
func Parents(names []string, mode Mode) map[string]string {
	switch mode {
	case Full:
		return parents(names, full)
	case Off:
		return map[string]string{}
	}
	return parents(names, related)
}

// FromPatterns maps each nested filename to its parent with a project's own
// explorer.fileNesting.patterns, which replace the bundled rules as they
// replace VS Code's. A pattern using one of the substitutions this package
// does not read, ${basename}, ${dirname} or ${extname}, nests nothing rather
// than nesting the wrong file.
func FromPatterns(names []string, patterns map[string]string) map[string]string {
	return parents(names, rules(patterns))
}

func parents(names []string, rules []rule) map[string]string {
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.Compact(names)
	ancestors := map[string][]string{}
	for _, parent := range names {
		for _, rule := range rules {
			capture, ok := rule.parent.match(parent)
			if !ok {
				continue
			}
			for _, child := range rule.children {
				p := compile(substitute(child, capture))
				// Most rules have a literal prefix; only visit that range
				// of the directory, rather than scan it for every pattern.
				i, _ := slices.BinarySearch(names, p.prefix)
				for ; i < len(names) && strings.HasPrefix(names[i], p.prefix); i++ {
					name := names[i]
					if _, ok := p.match(name); ok && name != parent {
						ancestors[name] = append(ancestors[name], parent)
					}
					if !p.star {
						break
					}
				}
			}
		}
	}
	result := map[string]string{}
	for _, name := range names {
		seen := map[string]bool{}
		root := ""
		var visit func(string)
		visit = func(p string) {
			if seen[p] {
				return
			}
			seen[p] = true
			if len(ancestors[p]) == 0 && (root == "" || p < root) {
				root = p
			}
			for _, parent := range ancestors[p] {
				visit(parent)
			}
		}
		visit(name)
		if root != "" && root != name {
			result[name] = root
		}
	}
	return result
}
