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
	"strconv"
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
	"see/internal/filenesting":       nil,
	"see/internal/fileobs":           nil,
	"see/internal/mdhtml":            {"see/internal/safego"},
	"see/internal/nav":               nil,
	"see/internal/operr":             nil,
	"see/internal/platform":          nil,
	"see/internal/preview":           nil,
	"see/internal/regexplayground":   nil,
	"see/internal/safego":            nil,
	"see/internal/syntaxhl":          nil,
	"see/internal/testutil":          nil,
	"see/internal/testutil/randhist": nil,
	"see/internal/theme":             nil,
	"see/internal/uiguard":           nil,
	"see/internal/uri":               nil,

	// Layer 1 adapters & primitives
	"see/internal/grammar":    {"see/internal/safego"},
	"see/internal/logs":       {"see/internal/proc", "see/internal/safego"},
	"see/internal/proc":       {"see/internal/operr", "see/internal/safego", "see/internal/uiguard", "see/internal/workspace"},
	"see/internal/rangeio":    {"see/internal/uiguard"},
	"see/internal/workspace":  {"see/internal/uri"},
	"see/internal/datadir":    {"see/internal/atomicfile", "see/internal/workspace"},
	"see/internal/treefilter": {"see/internal/workspace"},

	// Layer 2 storage, IPC, search, VCS & formatters
	"see/internal/approval":     {"see/internal/atomicfile", "see/internal/datadir"},
	"see/internal/avatar":       {"see/internal/datadir"},
	"see/internal/config":       {"see/internal/atomicfile", "see/internal/datadir", "see/internal/proc"},
	"see/internal/formatter":    {"see/internal/proc"},
	"see/internal/git":          {"see/internal/proc"},
	"see/internal/github":       {"see/internal/proc", "see/internal/safego"},
	"see/internal/hexview":      {"see/internal/rangeio"},
	"see/internal/ipc":          {"see/internal/atomicfile", "see/internal/datadir", "see/internal/safego"},
	"see/internal/largedoc":     {"see/internal/atomicfile", "see/internal/encoding", "see/internal/rangeio", "see/internal/safego"},
	"see/internal/localhistory": {"see/internal/datadir", "see/internal/fileobs"},
	"see/internal/lsp":          {"see/internal/operr", "see/internal/proc", "see/internal/safego", "see/internal/uri"},
	"see/internal/prreview":     {"see/internal/proc", "see/internal/safego"},
	"see/internal/reviewstate":  {"see/internal/atomicfile", "see/internal/datadir"},
	"see/internal/search":       {"see/internal/encoding", "see/internal/proc", "see/internal/safego", "see/internal/workspace"},
	"see/internal/shellpath":    {"see/internal/proc", "see/internal/safego"},
	"see/internal/wakatime":     {"see/internal/datadir", "see/internal/proc", "see/internal/safego"},

	// Layer 3 domain orchestrators
	"see/internal/cli":        {"see/internal/ipc", "see/internal/proc", "see/internal/safego"},
	"see/internal/langserver": {"see/internal/lsp", "see/internal/operr", "see/internal/safego", "see/internal/uri"},
	"see/internal/languages":  {"see/internal/config", "see/internal/datadir", "see/internal/langserver", "see/internal/lsp", "see/internal/proc", "see/internal/shellpath", "see/internal/uri"},
	"see/internal/modal":      {"see/internal/config"},
	"see/internal/staticnav":  {"see/internal/encoding", "see/internal/lsp", "see/internal/safego", "see/internal/workspace"},
	"see/internal/tasks":      {"see/internal/approval", "see/internal/operr", "see/internal/proc"},
	"see/internal/updater":    {"see/internal/proc"},

	// E2E backbone tooling packages
	"see/internal/e2e":            {"see/internal/e2e/automation", "see/internal/e2e/evidence", "see/internal/e2e/process", "see/internal/e2e/video"},
	"see/internal/e2e/automation": nil,
	"see/internal/e2e/evidence":   nil,
	"see/internal/e2e/ops":        {"see/internal/atomicfile", "see/internal/e2e", "see/internal/e2e/automation", "see/internal/e2e/evidence", "see/internal/e2e/process", "see/internal/e2e/video", "see/internal/git", "see/internal/proc"},
	"see/internal/e2e/process":    {"see/internal/e2e/automation", "see/internal/e2e/evidence", "see/internal/proc", "see/internal/safego"},
	"see/internal/e2e/video":      {"see/internal/e2e/automation", "see/internal/e2e/evidence", "see/internal/proc", "see/internal/safego"},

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
		"see/internal/doccomment",
		"see/internal/encoding",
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
		"see/internal/mdhtml",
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

// productionImports lists the internal packages a package's non-test files
// import, whatever build tags those files carry.
func productionImports(t *testing.T, dir string) map[string]bool {
	t.Helper()
	imports := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err == nil && strings.HasPrefix(path, "see/internal/") {
				imports[path] = true
			}
		}
	}
	return imports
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
		// build.ImportDir resolves build constraints for the host, so an
		// edge only a platform file imports (ipc_windows.go) looks unused
		// elsewhere. Parse every non-test file instead: test-only imports
		// stay out while production imports on every platform count.
		used := productionImports(t, dir)
		for _, dep := range allowed {
			if !used[dep] {
				t.Errorf("%s registers %s in allowedInternalDeps, but no production file imports it", pkg, dep)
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
	"internal/app/app.go":        3160,
	"internal/app/settings.go":   2590,
	"internal/app/git.go":        2000,
	"internal/modal/modal.go":    1860,
	"internal/app/git_test.go":   1830,
	"internal/search/matcher.go": 1260,
	"internal/lsp/client.go":     1230,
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

// legacyMyGoReactivityTODOCaps records the post-fix baseline of remaining
// TODO(mygo 1.0) markers per file under internal/. Counts may only decrease;
// introducing new markers or adding markers to unlisted files fails CI.
var legacyMyGoReactivityTODOCaps = map[string]int{
	"internal/app/branch_diff.go":              3,
	"internal/app/branches.go":                 4,
	"internal/app/commit_files.go":             2,
	"internal/app/commit_message.go":           3,
	"internal/app/completion.go":               2,
	"internal/app/git.go":                      4,
	"internal/app/git_conflict.go":             5,
	"internal/app/git_repositories.go":         14,
	"internal/app/git_working_copies.go":       4,
	"internal/app/git_worktrees.go":            3,
	"internal/app/gitlog.go":                   8,
	"internal/app/gitlog_actions.go":           2,
	"internal/app/hex_preview.go":              4,
	"internal/app/history.go":                  9,
	"internal/app/hover.go":                    6,
	"internal/app/local_history_diff.go":       3,
	"internal/app/quickhelp.go":                19,
	"internal/app/regex_playground.go":         28,
	"internal/app/regex_playground_diagram.go": 6,
	"internal/app/revision_diff.go":            4,
	"internal/app/signature.go":                8,
	"internal/app/stash.go":                    1,
	"internal/app/terminal_panel_beta.go":      2,
	"internal/app/terminal_panel_legacy.go":    2,
	"internal/app/terminal_tabs.go":            3,
	"internal/app/terminal_view.go":            3,
}

func countMyGoReactivityTODOs(file *ast.File) int {
	count := 0
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if strings.Contains(c.Text, "TODO(mygo 1.0)") {
				count++
			}
		}
	}
	return count
}

// TestMyGoReactivityTODOBudget tracks and caps TODO(mygo 1.0) markers across
// internal/ via AST comment inspection so new static-mount TODOs fail CI.
func TestMyGoReactivityTODOBudget(t *testing.T) {
	fset := token.NewFileSet()
	seen := make(map[string]int)
	total := 0
	maxTotal := 0
	for _, capCount := range legacyMyGoReactivityTODOCaps {
		maxTotal += capCount
	}

	for _, pkg := range internalPackages(t) {
		dir := filepath.FromSlash(strings.TrimPrefix(pkg, "see/"))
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
			file, err := parser.ParseFile(fset, full, raw, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			count := countMyGoReactivityTODOs(file)
			if count == 0 {
				continue
			}
			rel := filepath.ToSlash(filepath.Join(dir, name))
			seen[rel] = count
			total += count
			capCount, ok := legacyMyGoReactivityTODOCaps[rel]
			if !ok {
				t.Errorf("%s introduces %d TODO(mygo 1.0) marker(s); wrap reactive state in ui.Dynamic/ui.DynamicOn/ui.Show/ui.For instead", rel, count)
			} else if count > capCount {
				t.Errorf("%s has %d TODO(mygo 1.0) markers, exceeding baseline cap %d", rel, count, capCount)
			}
		}
	}
	if total > maxTotal {
		t.Errorf("total TODO(mygo 1.0) markers across internal/ is %d, exceeding baseline cap %d", total, maxTotal)
	}
}

func isReactiveBoundaryCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "ui" {
		return false
	}
	switch sel.Sel.Name {
	case "Dynamic", "DynamicOn", "Show", "For":
		return true
	}
	return false
}

func isCallbackBoundaryCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "OnClick", "OnChange", "OnShortcut", "OverlayShortcut", "OnPinch", "OnKey", "OnPointer",
		"OnFocus", "OnFrame", "OnDragOver", "OnDragMove", "OnDrop", "OnFileDragOver", "OnFileDragMove", "OnFileDrop",
		"Watch", "Effect", "Menu", "PopoverMenuButton", "DrawOver", "ObserveInput":
		return true
	}
	return false
}

func funcContainsReactiveBoundary(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Body == nil {
		return false
	}
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok && isReactiveBoundaryCall(call) {
			found = true
			return false
		}
		return true
	})
	return found
}

func funcBuildsUI(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Body == nil {
		return false
	}
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "ui" {
			return true
		}
		switch sel.Sel.Name {
		case "Row", "Column", "Box", "Text", "Textf", "Button", "ButtonBase", "PrimaryButton",
			"ScrollView", "Overlay", "MenuBase", "Image", "Show", "Dynamic", "DynamicOn", "For":
			found = true
			return false
		}
		return true
	})
	return found
}

func isOverlayOrPanelMethodName(name string) bool {
	for _, suffix := range []string{"Panel", "Dialog", "Menu", "Banner", "Overlay", "Lightbulb", "StatusBar"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func checkReactiveMountsInFiles(fset *token.FileSet, files map[string]*ast.File) []string {
	methods := make(map[string]*ast.FuncDecl)
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil {
				continue
			}
			methods[fn.Name.Name] = fn
		}
	}

	var violations []string
	walkWithDepth := func(body *ast.BlockStmt, visit func(n ast.Node, reactiveDepth, callbackDepth int)) {
		var walk func(n ast.Node, reactiveDepth, callbackDepth int)
		walk = func(n ast.Node, reactiveDepth, callbackDepth int) {
			if n == nil {
				return
			}
			visit(n, reactiveDepth, callbackDepth)
			nextReactive := reactiveDepth
			nextCallback := callbackDepth
			if call, ok := n.(*ast.CallExpr); ok {
				if isReactiveBoundaryCall(call) {
					nextReactive++
				}
				if isCallbackBoundaryCall(call) {
					nextCallback++
				}
			}
			ast.Inspect(n, func(child ast.Node) bool {
				if child == nil || child == n {
					return true
				}
				walk(child, nextReactive, nextCallback)
				return false
			})
		}
		walk(body, 0, 0)
	}

	// 1. Every overlay/panel/dialog/menu/banner mounted in workspaceView must be
	// inside a reactive boundary or wrap its own body in one.
	if ws := methods["workspaceView"]; ws != nil {
		walkWithDepth(ws.Body, func(n ast.Node, reactiveDepth, callbackDepth int) {
			call, ok := n.(*ast.CallExpr)
			if !ok || reactiveDepth > 0 || callbackDepth > 0 {
				return
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !isOverlayOrPanelMethodName(sel.Sel.Name) {
				return
			}
			target := methods[sel.Sel.Name]
			if target == nil || !funcContainsReactiveBoundary(target) {
				violations = append(violations, fset.Position(call.Pos()).String()+": static mount of "+sel.Sel.Name+" in workspaceView bypasses ui.Dynamic/ui.DynamicOn/ui.Show/ui.For")
			}
		})
	}

	// 2. Fixed reactive surfaces must keep their reactive boundaries intact.
	checkCallInsideReactive := func(fnName, pkgOrRecv, targetName string, minDepth int) {
		fn := methods[fnName]
		if fn == nil {
			return
		}
		walkWithDepth(fn.Body, func(n ast.Node, reactiveDepth, _ int) {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != targetName {
				return
			}
			if pkgOrRecv != "" {
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != pkgOrRecv {
					return
				}
			}
			if reactiveDepth < minDepth {
				violations = append(violations, fset.Position(call.Pos()).String()+": "+targetName+" in "+fnName+" must be enclosed in ui.Dynamic/ui.DynamicOn/ui.Show/ui.For")
			}
		})
	}

	checkCallInsideReactive("document", "", "codeActionLightbulb", 1)
	checkCallInsideReactive("workspaceView", "", "trustBanner", 1)
	checkCallInsideReactive("markdownView", "markdown", "View", 1)
	checkCallInsideReactive("imagePreview", "ui", "Image", 1)
	checkCallInsideReactive("logView", "", "Snapshot", 1)

	if bdsb := methods["branchDiffStatusBar"]; bdsb != nil && !funcContainsReactiveBoundary(bdsb) {
		violations = append(violations, fset.Position(bdsb.Pos()).String()+": branchDiffStatusBar must wrap reactive diff status in ui.Dynamic/ui.DynamicOn/ui.Show/ui.For")
	}

	// 3. View-building methods must not read a.trustAsk or a.codeActions directly
	// outside a reactive boundary or event callback.
	for name, fn := range methods {
		if !funcBuildsUI(fn) {
			continue
		}
		walkWithDepth(fn.Body, func(n ast.Node, reactiveDepth, callbackDepth int) {
			if reactiveDepth > 0 || callbackDepth > 0 {
				return
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return
			}
			if sel.Sel.Name != "trustAsk" && sel.Sel.Name != "codeActions" {
				return
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "a" {
				return
			}
			violations = append(violations, fset.Position(sel.Pos()).String()+": static read of a."+sel.Sel.Name+" in "+name+" bypasses ui.Dynamic/ui.DynamicOn/ui.Show/ui.For")
		})
	}

	return violations
}

// TestReactiveViewMounts ensures interactive overlays, panels, and preview
// surfaces stay mounted inside ui.Dynamic, ui.DynamicOn, ui.Show, or ui.For.
func TestReactiveViewMounts(t *testing.T) {
	fset := token.NewFileSet()
	appDir := "internal/app"
	files := make(map[string]*ast.File)
	for _, name := range goFiles(t, appDir) {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		full := filepath.Join(root, appDir, name)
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
		files[name] = file
	}
	for _, v := range checkReactiveMountsInFiles(fset, files) {
		t.Error(v)
	}
}

func TestReactivityGuardsRejectViolations(t *testing.T) {
	src := `package app

func (a *App) workspaceView() {
	a.brokenOverlayPanel()
}

func (a *App) brokenOverlayPanel() {
	ui.Row()
}

func (a *App) document() {
	a.codeActionLightbulb()
}

func (a *App) markdownView() {
	markdown.View("hello", nil)
}

func (a *App) imagePreview() {
	ui.Image(nil)
}

func (a *App) staticTrustBanner() {
	if a.trustAsk {
		ui.Text("trust")
	}
}

// TODO(mygo 1.0): synthetic marker
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "synthetic.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if got := countMyGoReactivityTODOs(file); got != 1 {
		t.Fatalf("countMyGoReactivityTODOs = %d, want 1", got)
	}
	violations := checkReactiveMountsInFiles(fset, map[string]*ast.File{"synthetic.go": file})
	for _, want := range []string{
		"brokenOverlayPanel",
		"codeActionLightbulb in document",
		"View in markdownView",
		"Image in imagePreview",
		"static read of a.trustAsk",
	} {
		found := false
		for _, v := range violations {
			if strings.Contains(v, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected violation containing %q, got %v", want, violations)
		}
	}
}
