package search

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLargeFileQueriesKeepOrderAndHits(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	pool := []string{
		"src/a/aaa.go", "src/b/aaa.go", "src/c/aaa.go",
		"src/目录/你好.go", "src/runtime/other.go", "src/a/a.go",
		"other/readme.md", "src/a/aa.go",
	}
	paths := make([]string, 20_000)
	for i := range paths {
		paths[i] = pool[i%len(pool)]
	}
	for _, query := range []string{"a", "a src/", "src/ a", "src/你好", "你好 目录", "missing src/", "missing"} {
		for _, limit := range []int{1, 60} {
			got := Files(paths, query, limit)
			runtime.GOMAXPROCS(1)
			want := Files(paths, query, limit)
			runtime.GOMAXPROCS(4)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("query %q limit %d: concurrent results differ from serial results: got %v, want %v", query, limit, got, want)
			}
		}
	}
	for i := range paths {
		paths[i] = fmt.Sprintf("one/%05d/a.go", i)
	}
	got := Files(paths, "a one/", 60)
	if len(got) != 60 {
		t.Fatalf("got %d results, want 60", len(got))
	}
	for i, result := range got {
		if result.Path != paths[i] {
			t.Fatalf("equal scores at result %d: got %q, want %q", i, result.Path, paths[i])
		}
	}
}

func TestScanFoldMatches(t *testing.T) {
	pattern := newFoldPattern("ANA")
	scratch := make([]int, len(pattern.runes))
	var got [][]int
	scanFoldMatches("banAna", pattern, scratch, func(hits []int) {
		got = append(got, slices.Clone(hits))
	})
	if !reflect.DeepEqual(got, [][]int{{1, 2, 3}, {3, 4, 5}}) {
		t.Fatalf("overlapping case-folded matches: %v", got)
	}

	pattern = newFoldPattern("好吗")
	scratch = make([]int, len(pattern.runes))
	got = nil
	scanFoldMatches("你好吗", pattern, scratch, func(hits []int) {
		got = append(got, slices.Clone(hits))
	})
	if !reflect.DeepEqual(got, [][]int{{3, 6}}) {
		t.Fatalf("Unicode matches: %v", got)
	}
}

func TestFileQueryRanksMatchingDirectoryAheadOfIncidentalTermMatch(t *testing.T) {
	files := []string{
		"plugins/ssh/package.json",
		"plugins/goal/package.json",
		"packages/e2/package.json",
		"packages/acp/package.json",
		"packages/mcp/package.json",
		"packages/i18n/package.json",
		"packages/eval/package.json",
		"packages/schema/package.json",
	}
	got := Files(files, "package.json acp", 10)
	if len(got) == 0 || got[0].Path != "packages/acp/package.json" {
		t.Fatalf("results: %+v", got)
	}
	if !slices.Equal(got[0].Hits, []int{9, 10, 11, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24}) {
		t.Fatalf("hits: %+v", got[0])
	}
	if single := Files(files, "acp", 10); len(single) == 0 || single[0].Path != "packages/acp/package.json" {
		t.Fatalf("single-term results: %+v", single)
	}
}

func TestFileQueriesMatchFullPaths(t *testing.T) {
	files := []string{"packages/runtime/src/index.ts", "packages/eval/src/runtime-evidence.ts", "other/runtime.ts", "runtime/package.json", "目录/runtime/你好.go"}
	for _, query := range []string{"runtime package", "package runtime", " runtime\tpackage "} {
		got := Files(files, query, 10)
		paths := make([]string, len(got))
		for i, result := range got {
			paths[i] = result.Path
		}
		slices.Sort(paths)
		want := []string{files[0], files[1], files[3]}
		slices.Sort(want)
		if !slices.Equal(paths, want) {
			t.Fatalf("%q: paths=%q want=%q", query, paths, want)
		}
	}
	got := Files(files, "packages/runtime", 10)
	if len(got) == 0 || got[0].Path != files[0] {
		t.Fatalf("ordered path: %+v", got)
	}
	for _, query := range []string{"目录/ru", "你好 目录"} {
		got = Files(files, query, 10)
		if len(got) != 1 || got[0].Path != files[4] {
			t.Fatalf("Unicode %q: %+v", query, got)
		}
		for _, hit := range got[0].Hits {
			if hit < 0 || hit >= len(got[0].Path) || !utf8.RuneStart(got[0].Path[hit]) {
				t.Fatalf("invalid byte hit: %+v", got)
			}
		}
	}
	if got := Files(files, "runtime package absent", 10); len(got) != 0 {
		t.Fatalf("missing term: %+v", got)
	}
	if got := Files(files, "runtime package", 1); len(got) != 1 {
		t.Fatalf("limit: %+v", got)
	}
	if got := Files(files, "runtime", 0); len(got) != 0 {
		t.Fatal("zero limit")
	}
	if got := Files(files, " \t", 2); len(got) != 2 || got[0].Path != files[0] {
		t.Fatal("empty query")
	}
	plain := Files([]string{"packages/main.go", "main.go", "main/other.go"}, "main", 10)
	if plain[0].Path != "main.go" {
		t.Fatalf("basename preference: %+v", plain)
	}
	if across := Files([]string{"internal/app/model.go"}, "appmodel", 10); len(across) != 1 {
		t.Fatalf("path-order slashless term: %+v", across)
	}
	hits := Files([]string{"packages/runtime/src/index.ts"}, "runtime package", 1)[0].Hits
	if !slices.IsSorted(hits) || len(slices.Compact(slices.Clone(hits))) != len(hits) {
		t.Fatalf("unordered/duplicate hits %v", hits)
	}
	var matched strings.Builder
	for _, hit := range hits {
		matched.WriteByte("packages/runtime/src/index.ts"[hit])
	}
	if matched.String() != "packageruntime" {
		t.Fatalf("directory hits %q", matched.String())
	}
}
