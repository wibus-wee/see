package arch

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// allowedInternalDeps encodes the explicit acyclic layer DAG for every package
// under internal/. Any new internal package MUST register its allowed downward
// internal dependencies here.
var allowedInternalDeps = map[string][]string{
	// Layer 0 leaves (no see/internal dependencies)
	"see/internal/arch":              nil,
	"see/internal/assets":            nil,
	"see/internal/atomicfile":        nil,
	"see/internal/colorliteral":      nil,
	"see/internal/diffview":          nil,
	"see/internal/doccomment":        nil,
	"see/internal/encoding":          nil,
	"see/internal/filekind":          nil,
	"see/internal/filenesting":       nil,
	"see/internal/fileobs":           nil,
	"see/internal/nav":               nil,
	"see/internal/operr":             nil,
	"see/internal/platform":          nil,
	"see/internal/preview":           nil,
	"see/internal/regexplayground":   nil,
	"see/internal/safego":            nil,
	"see/internal/syntaxhl":          nil,
	"see/internal/testutil/randhist": nil,
	"see/internal/uiguard":           nil,
	"see/internal/uri":               nil,

	// Layer 1 adapters & primitives
	"see/internal/grammar":    {"see/internal/safego"},
	"see/internal/logs":       {"see/internal/safego"},
	"see/internal/proc":       {"see/internal/operr", "see/internal/safego", "see/internal/uiguard", "see/internal/workspace"},
	"see/internal/rangeio":    {"see/internal/uiguard"},
	"see/internal/workspace":  {"see/internal/uri"},
	"see/internal/datadir":    {"see/internal/atomicfile", "see/internal/workspace"},
	"see/internal/treefilter": {"see/internal/workspace"},
	"see/internal/theme":      {"see/internal/atomicfile", "see/internal/workspace"},

	// Layer 2 storage, IPC, search, VCS & formatters
	"see/internal/approval":     {"see/internal/atomicfile", "see/internal/datadir"},
	"see/internal/avatar":       {"see/internal/datadir"},
	"see/internal/config":       {"see/internal/atomicfile", "see/internal/datadir", "see/internal/proc"},
	"see/internal/formatter":    {"see/internal/proc"},
	"see/internal/git":          {"see/internal/proc"},
	"see/internal/hexview":      {"see/internal/rangeio"},
	"see/internal/ipc":          {"see/internal/atomicfile", "see/internal/datadir", "see/internal/safego"},
	"see/internal/largedoc":     {"see/internal/atomicfile", "see/internal/encoding", "see/internal/rangeio", "see/internal/safego"},
	"see/internal/localhistory": {"see/internal/datadir", "see/internal/fileobs"},
	"see/internal/lsp":          {"see/internal/operr", "see/internal/proc", "see/internal/safego", "see/internal/uri"},
	"see/internal/prreview":     {"see/internal/proc", "see/internal/safego"},
	"see/internal/reviewstate":  {"see/internal/atomicfile", "see/internal/datadir"},
	"see/internal/search":       {"see/internal/encoding", "see/internal/proc", "see/internal/safego", "see/internal/workspace"},
	"see/internal/secrets":      {"see/internal/atomicfile", "see/internal/datadir"},
	"see/internal/shellpath":    {"see/internal/proc", "see/internal/safego"},
	"see/internal/wakatime":     {"see/internal/datadir", "see/internal/proc", "see/internal/safego"},

	// Layer 3 domain orchestrators
	"see/internal/cli":        {"see/internal/datadir", "see/internal/ipc", "see/internal/proc", "see/internal/safego"},
	"see/internal/extensions": {"see/internal/config", "see/internal/proc", "see/internal/secrets", "see/internal/workspace"},
	"see/internal/langserver": {"see/internal/lsp", "see/internal/operr", "see/internal/safego", "see/internal/uri"},
	"see/internal/languages":  {"see/internal/config", "see/internal/datadir", "see/internal/langserver", "see/internal/lsp", "see/internal/proc", "see/internal/shellpath", "see/internal/uri"},
	"see/internal/modal":      {"see/internal/config"},
	"see/internal/staticnav":  {"see/internal/encoding", "see/internal/lsp", "see/internal/safego", "see/internal/workspace"},
	"see/internal/tasks":      {"see/internal/approval", "see/internal/operr", "see/internal/proc"},
	"see/internal/updater":    {"see/internal/proc"},

	// Layer 4 top-level composition (app sits strictly at top)
	"see/internal/app": {
		"see/internal/approval",
		"see/internal/assets",
		"see/internal/atomicfile",
		"see/internal/avatar",
		"see/internal/cli",
		"see/internal/colorliteral",
		"see/internal/config",
		"see/internal/datadir",
		"see/internal/diffview",
		"see/internal/doccomment",
		"see/internal/encoding",
		"see/internal/extensions",
		"see/internal/filekind",
		"see/internal/filenesting",
		"see/internal/fileobs",
		"see/internal/formatter",
		"see/internal/git",
		"see/internal/grammar",
		"see/internal/hexview",
		"see/internal/ipc",
		"see/internal/langserver",
		"see/internal/languages",
		"see/internal/largedoc",
		"see/internal/localhistory",
		"see/internal/logs",
		"see/internal/lsp",
		"see/internal/modal",
		"see/internal/nav",
		"see/internal/operr",
		"see/internal/platform",
		"see/internal/preview",
		"see/internal/proc",
		"see/internal/prreview",
		"see/internal/rangeio",
		"see/internal/regexplayground",
		"see/internal/reviewstate",
		"see/internal/safego",
		"see/internal/search",
		"see/internal/secrets",
		"see/internal/shellpath",
		"see/internal/staticnav",
		"see/internal/syntaxhl",
		"see/internal/tasks",
		"see/internal/theme",
		"see/internal/treefilter",
		"see/internal/uiguard",
		"see/internal/updater",
		"see/internal/uri",
		"see/internal/wakatime",
		"see/internal/workspace",
	},
}

func TestPackageLayerDAG(t *testing.T) {
	pkgs := internalPackages(t)
	graph := make(map[string][]string, len(pkgs))
	for _, pkg := range pkgs {
		allowed, registered := allowedInternalDeps[pkg]
		if !registered {
			t.Errorf("%s is missing from allowedInternalDeps DAG in internal/arch/guards_test.go", pkg)
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(pkg, "see/")))
		info, err := build.ImportDir(dir, 0)
		if err != nil {
			t.Fatalf("%s: %v", pkg, err)
		}
		for _, imp := range info.Imports {
			if !strings.HasPrefix(imp, "see/internal/") {
				continue
			}
			graph[pkg] = append(graph[pkg], imp)
			if !slices.Contains(allowed, imp) {
				t.Errorf("%s imports %s, which is not permitted in allowedInternalDeps", pkg, imp)
			}
		}
	}

	// Ensure no stale registrations linger and the allowlist itself is acyclic.
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(allowedInternalDeps))
	var visit func(string, []string)
	visit = func(node string, stack []string) {
		switch state[node] {
		case visiting:
			t.Errorf("cycle detected in internal dependency graph: %s -> %s", strings.Join(stack, " -> "), node)
			return
		case done:
			return
		}
		state[node] = visiting
		for _, dep := range graph[node] {
			visit(dep, append(stack, node))
		}
		state[node] = done
	}
	for _, pkg := range pkgs {
		visit(pkg, nil)
	}
}

func TestNoRawConfigOrStateWritesAndPrefixNormalization(t *testing.T) {
	fset := token.NewFileSet()
	for _, pkg := range internalPackages(t) {
		dir := filepath.FromSlash(strings.TrimPrefix(pkg, "see/"))
		exempt := pkg == "see/internal/config" || pkg == "see/internal/datadir" || pkg == "see/internal/atomicfile"
		for _, name := range goFiles(t, dir) {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			full := filepath.Join(root, dir, name)
			raw, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.HasPrefix(raw, []byte("// Code generated")) {
				continue
			}
			if pkg == "see/internal/datadir" && name == "datadir.go" {
				if !bytes.Contains(raw, []byte("StripWindowsExtendedPrefix")) {
					t.Errorf("%s must normalize Windows extended path prefixes via workspace.StripWindowsExtendedPrefix", full)
				}
			}
			if exempt {
				continue
			}
			file, err := parser.ParseFile(fset, full, raw, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != "os" {
					return true
				}
				if sel.Sel.Name != "WriteFile" && sel.Sel.Name != "Create" && sel.Sel.Name != "OpenFile" {
					return true
				}
				// Verify no config.json/state.json or ConfigFile()/StateFile() bypasses internal/config.
				for _, arg := range call.Args {
					src := string(raw[fset.Position(arg.Pos()).Offset:fset.Position(arg.End()).Offset])
					if strings.Contains(src, "config.json") || strings.Contains(src, "state.json") ||
						strings.Contains(src, "ConfigFile(") || strings.Contains(src, "StateFile(") {
						t.Errorf("%s: raw %s.%s targeting config/state file %s; use internal/config atomic save",
							fset.Position(call.Pos()), id.Name, sel.Sel.Name, src)
					}
				}
				return true
			})
		}
	}
}

var legacyFileLineCaps = map[string]int{
	"internal/app/app.go":         3160,
	"internal/app/settings.go":    2590,
	"internal/app/git.go":         2000,
	"internal/modal/modal.go":     1860,
	"internal/app/git_test.go":    1830,
	"internal/app/find.go":        1560,
	"internal/search/matcher.go":  1260,
	"internal/app/editor_area.go": 1240,
	"internal/lsp/client.go":      1230,
}

func TestGoFileSizeBudget(t *testing.T) {
	const defaultMaxLines = 1200
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(raw, []byte("// Code generated")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		lines := bytes.Count(raw, []byte{'\n'}) + 1
		capLines := defaultMaxLines
		if legacy, ok := legacyFileLineCaps[rel]; ok {
			capLines = legacy
		}
		if lines > capLines {
			t.Errorf("%s has %d lines, exceeding budget %d (split large modules instead of growing files)", rel, lines, capLines)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCISyncGuards(t *testing.T) {
	workflowRaw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	verifyRaw, err := os.ReadFile(filepath.Join(root, "scripts", "verify.sh"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(workflowRaw)
	verify := string(verifyRaw)

	for _, needle := range []string{
		"go tool mygo vet .",
		"./internal/arch",
		"./locales",
		"./scripts/perfbench",
		"gofmt",
		"-race",
		"verifyapp",
		"go build -tags dev ./...",
		"go build -tags e2e ./...",
		"go test -tags dev -count=1 ./internal/app -run '^TestDev'",
	} {
		if !strings.Contains(verify, needle) {
			t.Errorf("scripts/verify.sh missing required CI/local guard %q", needle)
		}
	}
	for _, needle := range []string{
		"name: CI",
		"./internal/arch",
		"./locales",
		"mygo vet",
		"-race",
		"./scripts/verify.sh",
	} {
		if !strings.Contains(workflow, needle) {
			t.Errorf(".github/workflows/test.yml missing required guard/aggregator %q", needle)
		}
	}
	for _, forbidden := range []string{
		"vet . || true",
		"verifyapp || true",
		"-race || true",
		"-tags dev ./... || true",
		"-tags e2e ./... || true",
		"TestDev' || true",
		"TestDev || true",
	} {
		if strings.Contains(verify, forbidden) || strings.Contains(workflow, forbidden) {
			t.Errorf("found fail-open pattern %q in CI/verify scripts", forbidden)
		}
	}
	for _, line := range strings.Split(verify, "\n") {
		if (strings.Contains(line, "-tags dev") || strings.Contains(line, "-tags e2e")) && strings.Contains(line, "|| true") {
			t.Errorf("found fail-open build-tag check in scripts/verify.sh: %q", strings.TrimSpace(line))
		}
	}
}

// TestNoUnrecoveredGoroutines verifies that production packages launch
// goroutines through internal/safego (or an inline deferred recover() handler)
// rather than raw unrecovered `go` statements.
func TestNoUnrecoveredGoroutines(t *testing.T) {
	dirs := []string{"."}
	for _, pkg := range internalPackages(t) {
		if pkg == "see/internal/safego" {
			continue
		}
		dirs = append(dirs, filepath.FromSlash(strings.TrimPrefix(pkg, "see/")))
	}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		for _, name := range goFiles(t, dir) {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			full := filepath.Join(root, dir, name)
			raw, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.HasPrefix(raw, []byte("// Code generated")) {
				continue
			}
			file, err := parser.ParseFile(fset, full, raw, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				goStmt, ok := n.(*ast.GoStmt)
				if !ok {
					return true
				}
				if hasDirectRecoverDefer(goStmt.Call) {
					return true
				}
				t.Errorf("%s: raw unrecovered go statement; use safego.Go or a.safeGo", fset.Position(goStmt.Pos()))
				return true
			})
		}
	}
}

func hasDirectRecoverDefer(call *ast.CallExpr) bool {
	fn, ok := call.Fun.(*ast.FuncLit)
	if !ok || fn.Body == nil {
		return false
	}
	for _, stmt := range fn.Body.List {
		deferStmt, ok := stmt.(*ast.DeferStmt)
		if !ok {
			continue
		}
		if sel, ok := deferStmt.Call.Fun.(*ast.SelectorExpr); ok {
			if sel.Sel.Name == "RecoverAndLog" || sel.Sel.Name == "RecoverAndLogWithCallback" {
				return true
			}
		}
		if deferFn, ok := deferStmt.Call.Fun.(*ast.FuncLit); ok && deferFn.Body != nil {
			found := false
			ast.Inspect(deferFn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
					found = true
					return false
				}
				return true
			})
			if found {
				return true
			}
		}
	}
	return false
}
