package search

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func walkFilesAt(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRunWalkFindsLinesAndOptions(t *testing.T) {
	root := walkFilesAt(t, map[string]string{
		"a.go":              "Seed\nseedling\nSEED\n",
		"docs/b.md":         "a seed here\n",
		"node_modules/x.js": "seed\n",
	})
	var found []File
	st, err := RunWalk(context.Background(), root, Options{Query: "seed"}, nil, func(f File) { found = append(found, f) })
	if err != nil {
		t.Fatal(err)
	}
	if st.Matches != 4 || len(found) != 2 {
		t.Fatalf("matches %d files %d: %+v", st.Matches, len(found), found)
	}

	found = nil
	st, err = RunWalk(context.Background(), root, Options{Query: "seed", WholeWord: true, CaseSensitive: true}, nil, func(f File) { found = append(found, f) })
	if err != nil {
		t.Fatal(err)
	}
	if st.Matches != 1 {
		t.Fatalf("whole-word case-sensitive matches %d", st.Matches)
	}

	found = nil
	st, err = RunWalk(context.Background(), root, Options{Query: "SEED", CaseSensitive: true}, nil, func(f File) { found = append(found, f) })
	if err != nil {
		t.Fatal(err)
	}
	if st.Matches != 1 || len(found) != 1 || found[0].Matches[0].Line != 2 {
		t.Fatalf("case-sensitive result: %+v %+v", st, found)
	}
}

func TestRunWalkStopsAtTheMatchLimit(t *testing.T) {
	root := walkFilesAt(t, map[string]string{"a.txt": "x\nx\nx\n"})
	st, err := RunWalk(context.Background(), root, Options{Query: "x", MaxMatches: 2}, nil, func(File) {})
	if err != nil {
		t.Fatal(err)
	}
	if st.Matches != 2 || !st.Truncated {
		t.Fatalf("stats %+v", st)
	}
}

func TestMatchFilterSplitCSVGlobsMatchAnyGlobAndWalkExcludes(t *testing.T) {
	// splitCSVGlobs
	gotGlobs := splitCSVGlobs(" *.go , docs/ , , internal/** ")
	wantGlobs := []string{"*.go", "docs", "internal/**"}
	if !reflect.DeepEqual(gotGlobs, wantGlobs) {
		t.Fatalf("splitCSVGlobs = %v, want %v", gotGlobs, wantGlobs)
	}
	if got := splitCSVGlobs(" , , "); len(got) != 0 {
		t.Fatalf("splitCSVGlobs(empty) = %v, want empty", got)
	}

	// matchAnyGlob
	if matchAnyGlob(nil, "a.go") {
		t.Error("matchAnyGlob(nil) = true, want false")
	}
	globCases := []struct {
		globs []string
		rel   string
		want  bool
	}{
		{[]string{"a/b.go"}, "a/b.go", true},
		{[]string{"b.go"}, "a/b.go", true},
		{[]string{"*.go"}, "a/b.go", true},
		{[]string{"a/*.go"}, "a/b.go", true},
		{[]string{"vendor/**"}, "vendor", true},
		{[]string{"vendor/**"}, "vendor/pkg/x.go", true},
		{[]string{"vendor/**"}, "src/vendor/x.go", false},
		{[]string{"/dist"}, "dist", true},
		{[]string{"/dist"}, "dist/a.go", true},
		{[]string{"/dist"}, "sub/dist", false},
		{[]string{"/dist"}, "sub/dist/b.go", false},
		{[]string{"/dist"}, "./dist/a.go", true},
		{[]string{"**/build"}, "a/build/x.go", true},
		{[]string{"*.rs"}, "a/b.go", false},
	}
	for _, tc := range globCases {
		if got := matchAnyGlob(tc.globs, tc.rel); got != tc.want {
			t.Errorf("matchAnyGlob(%v, %q) = %v, want %v", tc.globs, tc.rel, got, tc.want)
		}
	}

	// MatchFilter (returns true when path should be SKIPPED)
	filterCases := []struct {
		rel     string
		include string
		exclude string
		want    bool
	}{
		{"./src/app.go", "", "", false},
		{"./src/app.go", "*.go", "", false},
		{"./src/app.ts", "*.go", "", true},
		{"src/app.go", "*.go", "src/**", true},
		{"pkg/app.go", "*.go", "src/**", false},
		{"docs/readme.md", "", "docs/**", true},
	}
	for _, tc := range filterCases {
		if got := MatchFilter(tc.rel, tc.include, tc.exclude); got != tc.want {
			t.Errorf("MatchFilter(%q, %q, %q) = %v, want %v", tc.rel, tc.include, tc.exclude, got, tc.want)
		}
	}

	// walkExcludes
	emptySkip := walkExcludes(nil)
	if emptySkip("anything.go") {
		t.Error("walkExcludes(nil) skipped a file")
	}
	skip := walkExcludes([]string{"--hidden", "-g", "*.go", "-g", "!dist/", "-g", "!*.min.js"})
	if !skip("dist") || !skip("web/app.min.js") || skip("src/app.go") {
		t.Error("walkExcludes did not match expected negated globs")
	}
	rawSkip := walkExcludes([]string{"/dist/", "gen/**", "ignored_dir", "  "})
	if !rawSkip("dist") || !rawSkip("dist/a.go") || rawSkip("sub/dist") || rawSkip("sub/dist/b.go") ||
		!rawSkip("gen") || !rawSkip("gen/deep/d.go") || !rawSkip("ignored_dir") || !rawSkip("sub/ignored_dir") || rawSkip("keep.go") {
		t.Error("walkExcludes did not match expected raw globs")
	}
}

func TestRunWalkFiltersBinaryNonUTF8AndErrors(t *testing.T) {
	root := walkFilesAt(t, map[string]string{
		"keep.go":     "target\n",
		"skip.txt":    "target\n",
		"ign/skip.go": "target\n",
		"bin.dat":     "target\x00binary",
	})
	// Add a non-UTF-8 GB18030 file containing Chinese text.
	gbBytes, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), []byte("你好 target 世界\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "legacy.go"), gbBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty query returns empty stats cleanly.
	if st, err := RunWalk(context.Background(), root, Options{Query: ""}, nil, func(File) {}); err != nil || st.Matches != 0 {
		t.Fatalf("RunWalk(empty query) = (%+v, %v)", st, err)
	}
	// Invalid regex returns error.
	if _, err := RunWalk(context.Background(), root, Options{Query: "[invalid", Regexp: true}, nil, func(File) {}); err == nil {
		t.Fatal("RunWalk(invalid regex) expected error")
	}

	// Include *.go, exclude ign/ via both legacy "-g !ign/" and raw "ign/" extraExcludes, skip binary, decode GB18030.
	for _, excludes := range [][]string{{"-g", "!ign/"}, {"ign/"}} {
		var files []File
		st, err := RunWalk(context.Background(), root, Options{
			Query:   "target",
			Include: "*.go",
		}, excludes, func(f File) {
			files = append(files, f)
		})
		if err != nil {
			t.Fatalf("RunWalk filtered (%v) error: %v", excludes, err)
		}
		if st.Files != 2 || st.Matches != 2 || len(files) != 2 {
			t.Fatalf("RunWalk filtered (%v) = (st=%+v, files=%+v), want 2 files / 2 matches", excludes, st, files)
		}
	}

	// Cancelled context returns context.Canceled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunWalk(ctx, root, Options{Query: "target"}, nil, func(File) {}); err != context.Canceled {
		t.Fatalf("RunWalk(canceled) err = %v, want context.Canceled", err)
	}
}

func TestRunWalkRawAndAnchoredExcludes(t *testing.T) {
	// Use "out" rather than "dist" because "dist" is unconditionally skipped
	// by workspace.IgnoredNames() at any depth.
	root := walkFilesAt(t, map[string]string{
		"keep.go":          "target\n",
		"out/a.go":         "target\n",
		"sub/out/b.go":     "target\n",
		"nested/c.go":      "target\n",
		"gen/deep/d.go":    "target\n",
		"ignored_dir/e.go": "target\n",
	})
	var got []string
	st, err := RunWalk(context.Background(), root, Options{
		Query:      "target",
		MaxMatches: 2,
	}, []string{"/out", "/nested", "gen/**", "ignored_dir"}, func(f File) {
		rel, err := filepath.Rel(root, f.Path)
		if err != nil {
			t.Errorf("filepath.Rel(%q, %q): %v", root, f.Path, err)
			return
		}
		got = append(got, filepath.ToSlash(rel))
	})
	if err != nil {
		t.Fatalf("RunWalk error: %v", err)
	}
	slices.Sort(got)
	want := []string{"keep.go", "sub/out/b.go"}
	if st.Files != 2 || st.Matches != 2 || st.Truncated || !reflect.DeepEqual(got, want) {
		t.Fatalf("RunWalk = (st=%+v, files=%v), want Files=2 Matches=2 Truncated=false files=%v", st, got, want)
	}
}

func TestWalkExcludesPlainRootAnchoredAndVSCodeGlobs(t *testing.T) {
	skip := walkExcludes([]string{
		"--hidden",
		"-g", "*.go",
		"-g", "!legacy/",
		"/dist",
		"/packages/sub",
		"**/generated",
		"src/{gen,tmp}",
	})

	cases := []struct {
		rel  string
		want bool
	}{
		{"dist", true},
		{"dist/a.go", true},
		{"dist/nested/b.go", true},
		{"src/dist", false},
		{"src/dist/a.go", false},
		{"dist2/a.go", false},
		{"packages", false},
		{"packages/sub", true},
		{"packages/sub/a.go", true},
		{"packages/other/a.go", false},
		{"other/packages/sub/a.go", false},
		{"generated", true},
		{"generated/a.go", true},
		{"a/b/generated", true},
		{"a/b/generated/c.go", true},
		{"src/gen", true},
		{"src/gen/a.go", true},
		{"src/tmp/b.go", true},
		{"src/keep/a.go", false},
		{"legacy", true},
		{"sub/legacy/a.go", true},
		{"src/app.go", false},
	}
	for _, tc := range cases {
		if got := skip(tc.rel); got != tc.want {
			t.Errorf("skip(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
}

func TestRunWalkPlainExcludesPruneBeforeMaxMatches(t *testing.T) {
	root := walkFilesAt(t, map[string]string{
		"out/a.go":           "target\ntarget\ntarget\n",
		"packages/sub/a.go":  "target\ntarget\ntarget\n",
		"pkg/generated/x.go": "target\ntarget\ntarget\n",
		"src/out/keep.go":    "target\n",
		"src/keep.go":        "target\n",
	})
	var files []string
	st, err := RunWalk(context.Background(), root, Options{
		Query:      "target",
		MaxMatches: 2,
	}, []string{"/out", "/packages/sub", "**/generated"}, func(f File) {
		rel, relErr := filepath.Rel(root, f.Path)
		if relErr != nil {
			t.Errorf("Rel(%q): %v", f.Path, relErr)
			return
		}
		files = append(files, filepath.ToSlash(rel))
	})
	if err != nil {
		t.Fatalf("RunWalk error: %v", err)
	}
	if st.Files != 2 || st.Matches != 2 || st.Truncated {
		t.Fatalf("RunWalk stats = %+v, want Files=2 Matches=2 Truncated=false (files=%v)", st, files)
	}
	want := []string{"src/out/keep.go", "src/keep.go"}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("missing expected file %q in %v", w, files)
		}
	}
}
