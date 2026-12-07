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

func BenchmarkParents(b *testing.B) {
	var files []string
	for i := range 2000 {
		for _, ext := range []string{".tsx", ".ts", ".js", ".test.ts", ".module.css"} {
			files = append(files, fmt.Sprintf("component%04d%s", i, ext))
		}
	}
	for b.Loop() {
		Parents(files, Related)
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
