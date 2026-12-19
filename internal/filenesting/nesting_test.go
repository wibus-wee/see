package filenesting

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestParents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		want  map[string]string
	}{
		{"go", []string{"go.mod", "go.sum", "main.go", "main_test.go", "other_test.go"}, map[string]string{"go.sum": "go.mod", "main_test.go": "main.go"}},
		{"package", []string{"package.json", "pnpm-lock.yaml", ".npmrc", "README.md"}, map[string]string{"pnpm-lock.yaml": "package.json", ".npmrc": "package.json"}},
		{"chain", []string{"a.tsx", "a.ts", "a.js", "a.js.map", "a.module.css", "a.test.ts", "b.ts"}, map[string]string{"a.ts": "a.tsx", "a.js": "a.tsx", "a.js.map": "a.tsx", "a.module.css": "a.tsx", "a.test.ts": "a.tsx"}},
		{"overlap", []string{"a.c", "a.cpp", "a.h"}, map[string]string{"a.h": "a.c"}},
		{"self", []string{"Dockerfile", "Dockerfile.dev", "pyproject.toml", "uv.lock"}, map[string]string{"Dockerfile.dev": "Dockerfile", "uv.lock": "pyproject.toml"}},
		{"case", []string{"Go.mod", "go.sum"}, map[string]string{}},
		{"literal brackets", []string{"[id].tsx", "[id].test.ts", "id.test.ts"}, map[string]string{"[id].test.ts": "[id].tsx"}},
		{"empty", nil, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				if got := Parents(tc.files, Full); !maps.Equal(got, tc.want) {
					t.Fatalf("Parents(%q) = %v, want %v", tc.files, got, tc.want)
				}
				slices.Reverse(tc.files)
			}
		})
	}
}

// The full config groups by project role, so it hides files that have
// nothing to do with their parent; the default must not.
func TestModes(t *testing.T) {
	files := []string{
		"Dockerfile", "docker-compose.yml", "package.json", "tsconfig.json",
		"next.config.mjs", "postcss.config.js", "README.md", "LICENSE",
		"index.tsx", "index.test.tsx", "index.module.css", "go.mod", "go.sum",
	}
	t.Run("related", func(t *testing.T) {
		got := Parents(files, Related)
		want := map[string]string{
			"index.test.tsx":   "index.tsx",
			"index.module.css": "index.tsx",
			"go.sum":           "go.mod",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("Parents(Related) = %v, want %v", got, want)
		}
	})
	t.Run("full", func(t *testing.T) {
		got := Parents(files, Full)
		for child, parent := range map[string]string{
			"docker-compose.yml": "Dockerfile",
			"LICENSE":            "README.md",
			"postcss.config.js":  "next.config.mjs",
		} {
			if got[child] != parent {
				t.Errorf("%s nests under %q, want %q", child, got[child], parent)
			}
		}
	})
	t.Run("off", func(t *testing.T) {
		if got := Parents(files, Off); len(got) != 0 {
			t.Fatalf("Parents(Off) = %v, want nothing", got)
		}
	})
}

// A manifest's lockfile is not derived from its name, and is still the one
// thing beside it a project means to see.
func TestRelatedKeepsLockfiles(t *testing.T) {
	got := Parents([]string{"package.json", "pnpm-lock.yaml", "yarn.lock", ".npmrc", "package.nls.json"}, Related)
	want := map[string]string{"pnpm-lock.yaml": "package.json", "yarn.lock": "package.json"}
	if !maps.Equal(got, want) {
		t.Fatalf("Parents = %v, want %v", got, want)
	}
}

// A manifest whose rule upstream renames would quietly stop keeping its
// lockfile, so the pins are checked against the bundled config.
func TestDerivedChildrenFindTheirParent(t *testing.T) {
	for parent := range derivedChildren {
		if _, ok := bundled[parent]; !ok {
			t.Errorf("%q has no rule in the bundled config, so its lockfiles stop nesting", parent)
		}
	}
}

// A project's own rules replace the bundled ones, in either spelling of the
// capture token.
func TestFromPatterns(t *testing.T) {
	for _, config := range []map[string]string{
		{"*.ts": "${capture}.js"},
		{"*.ts": "$(capture).js"},
	} {
		got := FromPatterns([]string{"a.ts", "a.js", "b.js", "Dockerfile", "docker-compose.yml"}, config)
		if want := map[string]string{"a.js": "a.ts"}; !maps.Equal(got, want) {
			t.Fatalf("FromPatterns(%v) = %v, want %v", config, got, want)
		}
	}
	if got := FromPatterns([]string{"a.ts", "a.js"}, nil); len(got) != 0 {
		t.Fatalf("FromPatterns(nil) = %v, want nothing", got)
	}
}

func TestCycles(t *testing.T) {
	config := rules(map[string]string{"a": "b", "b": "a, c", "root": "a"})
	if got := parents([]string{"a", "b", "c"}, config); len(got) != 0 {
		t.Fatalf("cycle lost files: %v", got)
	}
	want := map[string]string{"a": "root", "b": "root", "c": "root"}
	if got := parents([]string{"a", "b", "c", "root"}, config); !maps.Equal(got, want) {
		t.Fatalf("cycle with a root: %v, want %v", got, want)
	}
}

// Updating the bundled asset must not silently introduce unsupported syntax.
func TestBundledPatterns(t *testing.T) {
	var config map[string]string
	if err := json.Unmarshal(patternsJSON, &config); err != nil {
		t.Fatal(err)
	}
	for parent, children := range config {
		for _, p := range append(strings.Split(children, ","), parent) {
			if strings.Count(p, "*") > 1 || strings.Contains(substitute(p, ""), "$") {
				t.Errorf("unsupported pattern %q", p)
			}
		}
	}
}

func benchmarkFiles() []string {
	files := make([]string, 0, 10000)
	for i := range 2000 {
		for _, ext := range []string{".tsx", ".ts", ".js", ".test.ts", ".module.css"} {
			files = append(files, fmt.Sprintf("component%04d%s", i, ext))
		}
	}
	return files
}

func BenchmarkParents(b *testing.B) {
	files := benchmarkFiles()
	for b.Loop() {
		Parents(files, Related)
	}
}

func BenchmarkParentsFull(b *testing.B) {
	files := benchmarkFiles()
	for b.Loop() {
		Parents(files, Full)
	}
}

func TestWildcardLeadingChildren(t *testing.T) {
	files := []string{
		".env", "dev.env", "prod.env", "日本語.env", "env.txt",
		"BUILD.bazel", "defs.bzl", "extra.bazel", "custom.bazelrc",
		"CMakeLists.txt", "FindFoo.cmake", "Config.cmake.in",
	}
	got := Parents(files, Full)
	want := map[string]string{
		"dev.env":         ".env",
		"prod.env":        ".env",
		"日本語.env":         ".env",
		"defs.bzl":        "BUILD.bazel",
		"extra.bazel":     "BUILD.bazel",
		"custom.bazelrc":  "BUILD.bazel",
		"FindFoo.cmake":   "CMakeLists.txt",
		"Config.cmake.in": "CMakeLists.txt",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("Parents(Full) = %v, want %v", got, want)
	}

	gotCustom := FromPatterns(
		[]string{"root", "a.log", "b.log", "log.txt"},
		map[string]string{"root": "*.log"},
	)
	if wantCustom := map[string]string{"a.log": "root", "b.log": "root"}; !maps.Equal(gotCustom, wantCustom) {
		t.Fatalf("FromPatterns(*.log) = %v, want %v", gotCustom, wantCustom)
	}

	gotAll := FromPatterns(
		[]string{"root", "a.txt", "b.txt"},
		map[string]string{"root": "*"},
	)
	if wantAll := map[string]string{"a.txt": "root", "b.txt": "root"}; !maps.Equal(gotAll, wantAll) {
		t.Fatalf("FromPatterns(*) = %v, want %v", gotAll, wantAll)
	}
}

func TestMultiDotSuffixRules(t *testing.T) {
	files := []string{
		"counter.bloc.dart", "counter.event.dart", "counter.state.dart",
		"main.dart", "main.g.dart", "main.event.dart",
		"hero.component.ts", "hero.component.html", "hero.component.spec.ts",
		"util.ts", "util.component.html",
	}
	got := Parents(files, Related)
	want := map[string]string{
		"counter.event.dart":     "counter.bloc.dart",
		"counter.state.dart":     "counter.bloc.dart",
		"main.g.dart":            "main.dart",
		"hero.component.html":    "hero.component.ts",
		"hero.component.spec.ts": "hero.component.ts",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("Parents(Related) = %v, want %v", got, want)
	}
}

func TestFromPatternsEdgeCases(t *testing.T) {
	t.Run("dotless suffix parent", func(t *testing.T) {
		got := FromPatterns(
			[]string{"foo_test", "foo_helper", "bar_fixture", "plain"},
			map[string]string{"*_test": "$(capture)_helper, *_fixture"},
		)
		want := map[string]string{"foo_helper": "foo_test", "bar_fixture": "foo_test"}
		if !maps.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("bare star parent", func(t *testing.T) {
		got := FromPatterns(
			[]string{"notes", "notes.bak", "other.bak"},
			map[string]string{"*": "$(capture).bak"},
		)
		want := map[string]string{"notes.bak": "notes"}
		if !maps.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("prefix and suffix parent", func(t *testing.T) {
		got := FromPatterns(
			[]string{"IService.cs", "Service.cs", "Index.cs", "IService.ts"},
			map[string]string{"I*.cs": "$(capture).cs"},
		)
		want := map[string]string{"Service.cs": "IService.cs"}
		if !maps.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("multiple captures and capture after star", func(t *testing.T) {
		got := FromPatterns(
			[]string{"a.src", "a_a.out", "pre_a.extra", "pre_b.extra"},
			map[string]string{"*.src": "$(capture)_$(capture).out, *$(capture).extra"},
		)
		want := map[string]string{"a_a.out": "a.src", "pre_a.extra": "a.src"}
		if !maps.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("empty children list", func(t *testing.T) {
		if got := FromPatterns([]string{"a.txt", "b.txt"}, map[string]string{"a.txt": " , "}); len(got) != 0 {
			t.Fatalf("got %v, want empty", got)
		}
	})
}

func TestCyclesMultipleRoots(t *testing.T) {
	config := map[string]string{
		"a":      "b",
		"b":      "a, leaf",
		"z_root": "a",
		"m_root": "b",
	}
	files := []string{"z_root", "leaf", "a", "b", "m_root"}
	want := map[string]string{"a": "m_root", "b": "m_root", "leaf": "m_root"}
	for range 2 {
		if got := FromPatterns(files, config); !maps.Equal(got, want) {
			t.Fatalf("FromPatterns(%v) = %v, want %v", files, got, want)
		}
		slices.Reverse(files)
	}
}

func TestIndexedMatchesReference(t *testing.T) {
	reference := func(names []string, config map[string]string) map[string]string {
		sorted := slices.Clone(names)
		slices.Sort(sorted)
		sorted = slices.Compact(sorted)
		ancestors := map[string][]string{}
		for _, parent := range sorted {
			for pSrc, cSrc := range config {
				pp := compile(pSrc)
				capture, ok := pp.match(parent)
				if !ok {
					continue
				}
				for _, child := range split(cSrc) {
					cp := compile(substitute(child, capture))
					for _, name := range sorted {
						if _, ok := cp.match(name); ok && name != parent {
							ancestors[name] = append(ancestors[name], parent)
						}
					}
				}
			}
		}
		res := map[string]string{}
		for _, name := range sorted {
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
				res[name] = root
			}
		}
		return res
	}

	files := []string{
		"package.json", "pnpm-lock.yaml", ".npmrc", "eslint-suppressions.json", "oxlint-suppressions.json",
		".env", "local.env", "日本語.env",
		"BUILD.bazel", "rules.bzl", "MODULE.bazel.lock",
		"CMakeLists.txt", "foo.cmake",
		"next.config.mjs", "postcss.config.js",
		"IWidget.cs", "Widget.cs",
		"counter.bloc.dart", "counter.event.dart", "counter.state.dart",
		"app.component.ts", "app.component.html", "app.component.spec.ts",
		"a.tsx", "a.ts", "a.js", "a.js.map", "a.test.ts", "a.module.css",
		"a.c", "a.cpp", "a.h",
		"Dockerfile", "Dockerfile.dev", "docker-compose.yml",
		"README.md", "LICENSE",
		"go.mod", "go.sum", "main.go", "main_test.go",
		"package.json", // duplicate input
	}

	if got, want := Parents(files, Full), reference(files, bundled); !maps.Equal(got, want) {
		t.Fatalf("Full mismatch:\ngot:  %v\nwant: %v", got, want)
	}

	relatedConfig := map[string]string{}
	for parent, children := range bundled {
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
			relatedConfig[parent] = strings.Join(keep, ", ")
		}
	}
	if got, want := Parents(files, Related), reference(files, relatedConfig); !maps.Equal(got, want) {
		t.Fatalf("Related mismatch:\ngot:  %v\nwant: %v", got, want)
	}
}

func TestLintSuppressions(t *testing.T) {
	got := Parents([]string{"package.json", "eslint-suppressions.json", "oxlint-suppressions.json"}, Full)
	for _, name := range []string{"eslint-suppressions.json", "oxlint-suppressions.json"} {
		if got[name] != "package.json" {
			t.Errorf("%s nests under %q, want package.json", name, got[name])
		}
	}
}
