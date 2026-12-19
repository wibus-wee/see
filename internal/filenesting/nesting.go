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

type childKind uint8

const (
	childExact childKind = iota
	childPrefix
	childSuffix
	childCaptureExact
	childCapturePrefix
	childDynamic
)

type childPattern struct {
	kind      childKind
	prefix    string // exact filename, static prefix, or capture prefix before token
	mid       string // text between capture token and '*' for childCapturePrefix
	suffix    string // static suffix, capture suffix after token, or suffix after '*'
	revSuffix string // byte-reversed suffix for childSuffix
	raw       string // original pattern for dynamic/fallback substitution
}

type rule struct {
	parent   pattern
	source   string // the parent pattern as the config spells it
	children []childPattern
}

type ruleSet struct {
	exact       map[string][]childPattern
	suffixByExt map[string][]rule
	suffixOther []rule
	prefix      []rule
}

func (rs *ruleSet) empty() bool {
	return len(rs.exact) == 0 && len(rs.suffixByExt) == 0 && len(rs.suffixOther) == 0 && len(rs.prefix) == 0
}

func (rs *ruleSet) add(parentSource string, children []string) {
	if len(children) == 0 {
		return
	}
	compiled := make([]childPattern, len(children))
	for i, c := range children {
		compiled[i] = compileChild(c)
	}
	p := compile(parentSource)
	if !p.star {
		if rs.exact == nil {
			rs.exact = make(map[string][]childPattern)
		}
		rs.exact[p.prefix] = compiled
		return
	}
	r := rule{parent: p, source: parentSource, children: compiled}
	if p.prefix != "" {
		rs.prefix = append(rs.prefix, r)
		return
	}
	if i := strings.LastIndexByte(p.suffix, '.'); i >= 0 {
		if rs.suffixByExt == nil {
			rs.suffixByExt = make(map[string][]rule)
		}
		ext := p.suffix[i:]
		rs.suffixByExt[ext] = append(rs.suffixByExt[ext], r)
		return
	}
	rs.suffixOther = append(rs.suffixOther, r)
}

func compileChild(s string) childPattern {
	idx := findCapture(s)
	if idx < 0 {
		p := compile(s)
		if !p.star {
			return childPattern{kind: childExact, prefix: p.prefix}
		}
		if p.prefix != "" {
			return childPattern{kind: childPrefix, prefix: p.prefix, suffix: p.suffix}
		}
		return childPattern{
			kind:      childSuffix,
			suffix:    p.suffix,
			revSuffix: reverseBytes(p.suffix),
		}
	}
	const tokenLen = len("$(capture)")
	before := s[:idx]
	after := s[idx+tokenLen:]
	if findCapture(after) >= 0 || strings.IndexByte(before, '*') >= 0 {
		return childPattern{kind: childDynamic, raw: s}
	}
	mid, suf, star := strings.Cut(after, "*")
	if !star {
		return childPattern{kind: childCaptureExact, prefix: before, suffix: after, raw: s}
	}
	return childPattern{kind: childCapturePrefix, prefix: before, mid: mid, suffix: suf, raw: s}
}

func findCapture(s string) int {
	a := strings.Index(s, "$(capture)")
	b := strings.Index(s, "${capture}")
	if a < 0 {
		return b
	}
	if b < 0 || a < b {
		return a
	}
	return b
}

func reverseBytes(s string) string {
	if len(s) <= 1 {
		return s
	}
	b := make([]byte, len(s))
	for i := range len(s) {
		b[i] = s[len(s)-1-i]
	}
	return string(b)
}

func loadPatterns(data []byte) map[string]string {
	var config map[string]string
	if err := json.Unmarshal(data, &config); err != nil {
		panic(err) // a malformed bundled asset
	}
	return config
}

func rules(config map[string]string) *ruleSet {
	rs := &ruleSet{}
	for parent, children := range config {
		rs.add(parent, split(children))
	}
	return rs
}

// relatedRules keeps the children whose names come from the parent's, adds
// the lockfiles its manifest owns, and drops the rules left with nothing.
func relatedRules(config map[string]string) *ruleSet {
	rs := &ruleSet{}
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
			rs.add(parent, keep)
		}
	}
	return rs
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
	if len(names) < 2 || len(patterns) == 0 {
		return map[string]string{}
	}
	return parents(names, rules(patterns))
}

type revEntry struct {
	rev string
	idx int
}

type ancestorEdge struct {
	parent int
	next   int
}

type matchState struct {
	names        []string
	nameIndex    map[string]int
	revNames     []revEntry
	head         []int
	edges        []ancestorEdge
	hasAncestors int
}

func (s *matchState) addEdge(childIdx, parentIdx int) {
	if childIdx == parentIdx {
		return
	}
	if s.head[childIdx] == 0 {
		s.hasAncestors++
	}
	s.edges = append(s.edges, ancestorEdge{parent: parentIdx, next: s.head[childIdx]})
	s.head[childIdx] = len(s.edges)
}

func (s *matchState) ensureRevNames() {
	if s.revNames != nil {
		return
	}
	s.revNames = make([]revEntry, len(s.names))
	for i, name := range s.names {
		s.revNames[i] = revEntry{rev: reverseBytes(name), idx: i}
	}
	slices.SortFunc(s.revNames, func(a, b revEntry) int {
		return strings.Compare(a.rev, b.rev)
	})
}

func (s *matchState) matchPrefix(prefix, suffix string, parentIdx int) {
	i, _ := slices.BinarySearch(s.names, prefix)
	if suffix == "" {
		for ; i < len(s.names) && strings.HasPrefix(s.names[i], prefix); i++ {
			s.addEdge(i, parentIdx)
		}
		return
	}
	minLen := len(prefix) + len(suffix)
	for ; i < len(s.names) && strings.HasPrefix(s.names[i], prefix); i++ {
		name := s.names[i]
		if len(name) >= minLen && strings.HasSuffix(name, suffix) {
			s.addEdge(i, parentIdx)
		}
	}
}

func (s *matchState) matchSuffix(suffix, revSuffix string, parentIdx int) {
	if suffix == "" {
		for i := range s.names {
			s.addEdge(i, parentIdx)
		}
		return
	}
	s.ensureRevNames()
	i, _ := slices.BinarySearchFunc(s.revNames, revSuffix, func(e revEntry, target string) int {
		return strings.Compare(e.rev, target)
	})
	for ; i < len(s.revNames) && strings.HasPrefix(s.revNames[i].rev, revSuffix); i++ {
		s.addEdge(s.revNames[i].idx, parentIdx)
	}
}

func (s *matchState) matchPattern(p pattern, parentIdx int) {
	if !p.star {
		if childIdx, ok := s.nameIndex[p.prefix]; ok {
			s.addEdge(childIdx, parentIdx)
		}
		return
	}
	if p.prefix != "" {
		s.matchPrefix(p.prefix, p.suffix, parentIdx)
		return
	}
	s.matchSuffix(p.suffix, reverseBytes(p.suffix), parentIdx)
}

func (s *matchState) applyChildren(children []childPattern, capture string, parentIdx int) {
	captureHasStar := len(capture) > 0 && strings.IndexByte(capture, '*') >= 0
	for i := range children {
		c := &children[i]
		switch c.kind {
		case childExact:
			if childIdx, ok := s.nameIndex[c.prefix]; ok {
				s.addEdge(childIdx, parentIdx)
			}
		case childPrefix:
			s.matchPrefix(c.prefix, c.suffix, parentIdx)
		case childSuffix:
			s.matchSuffix(c.suffix, c.revSuffix, parentIdx)
		case childCaptureExact:
			if captureHasStar {
				s.matchPattern(compile(substitute(c.raw, capture)), parentIdx)
				continue
			}
			if c.prefix == "" {
				if childIdx, ok := s.nameIndex[capture+c.suffix]; ok {
					s.addEdge(childIdx, parentIdx)
				}
			} else {
				if childIdx, ok := s.nameIndex[c.prefix+capture+c.suffix]; ok {
					s.addEdge(childIdx, parentIdx)
				}
			}
		case childCapturePrefix:
			if captureHasStar {
				s.matchPattern(compile(substitute(c.raw, capture)), parentIdx)
				continue
			}
			var prefix string
			if c.prefix == "" {
				prefix = capture + c.mid
			} else {
				prefix = c.prefix + capture + c.mid
			}
			if prefix == "" {
				s.matchSuffix(c.suffix, reverseBytes(c.suffix), parentIdx)
			} else {
				s.matchPrefix(prefix, c.suffix, parentIdx)
			}
		case childDynamic:
			s.matchPattern(compile(substitute(c.raw, capture)), parentIdx)
		}
	}
}

func visitRoot(idx, root int, head []int, edges []ancestorEdge, stamps []int, stamp int) int {
	if stamps[idx] == stamp {
		return root
	}
	stamps[idx] = stamp
	e := head[idx]
	if e == 0 {
		if root < 0 || idx < root {
			return idx
		}
		return root
	}
	for ; e != 0; e = edges[e-1].next {
		root = visitRoot(edges[e-1].parent, root, head, edges, stamps, stamp)
	}
	return root
}

func parents(names []string, rs *ruleSet) map[string]string {
	if len(names) < 2 || rs == nil || rs.empty() {
		return map[string]string{}
	}
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) < 2 {
		return map[string]string{}
	}

	nameIndex := make(map[string]int, len(names))
	for i, name := range names {
		nameIndex[name] = i
	}

	state := matchState{
		names:     names,
		nameIndex: nameIndex,
		head:      make([]int, len(names)),
	}

	// Exact parent rules: iterate the smaller of rs.exact and names.
	if len(rs.exact) > 0 {
		if len(rs.exact) <= len(names) {
			for parentName, children := range rs.exact {
				if parentIdx, ok := nameIndex[parentName]; ok {
					state.applyChildren(children, "", parentIdx)
				}
			}
		} else {
			for parentIdx, parentName := range names {
				if children, ok := rs.exact[parentName]; ok {
					state.applyChildren(children, "", parentIdx)
				}
			}
		}
	}

	// Prefix-bearing parent rules (e.g. next.config.*, I*.cs).
	for i := range rs.prefix {
		r := &rs.prefix[i]
		idx, _ := slices.BinarySearch(names, r.parent.prefix)
		for ; idx < len(names) && strings.HasPrefix(names[idx], r.parent.prefix); idx++ {
			if capture, ok := r.parent.match(names[idx]); ok {
				state.applyChildren(r.children, capture, idx)
			}
		}
	}

	// Suffix-only parent rules bucketed by final extension, plus dotless suffixes.
	if len(rs.suffixByExt) > 0 || len(rs.suffixOther) > 0 {
		for parentIdx, parentName := range names {
			if len(rs.suffixByExt) > 0 {
				if dot := strings.LastIndexByte(parentName, '.'); dot >= 0 {
					if bucket := rs.suffixByExt[parentName[dot:]]; len(bucket) > 0 {
						for i := range bucket {
							if capture, ok := bucket[i].parent.match(parentName); ok {
								state.applyChildren(bucket[i].children, capture, parentIdx)
							}
						}
					}
				}
			}
			for i := range rs.suffixOther {
				if capture, ok := rs.suffixOther[i].parent.match(parentName); ok {
					state.applyChildren(rs.suffixOther[i].children, capture, parentIdx)
				}
			}
		}
	}

	if state.hasAncestors == 0 {
		return map[string]string{}
	}

	result := make(map[string]string, state.hasAncestors)
	stamps := make([]int, len(names))
	stamp := 0
	for idx, name := range names {
		if state.head[idx] == 0 {
			continue
		}
		stamp++
		root := visitRoot(idx, -1, state.head, state.edges, stamps, stamp)
		if root >= 0 && root != idx {
			result[name] = names[root]
		}
	}
	return result
}
