package app

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"see/internal/search"
)

func newFindBenchApp(root string, compactTree bool) *App {
	a := &App{root: root}
	a.find.init()
	a.find.compactTree.Set(compactTree)
	return a
}

func makeSyntheticFindFiles(root string, n int, seed int64) []search.File {
	files := make([]search.File, 0, n)
	for i := 0; i < n; i++ {
		var rel string
		switch {
		case i%50 == 0:
			rel = fmt.Sprintf("root_%04d.go", i)
		case i%17 == 0:
			rel = fmt.Sprintf("solo/chain_%03d/deep/leaf_%04d.go", i/17, i)
		default:
			rel = fmt.Sprintf("pkg/mod_%02d/sub_%02d/file_%04d.go", i%20, (i/20)%10, i)
		}
		files = append(files, search.File{
			Path: filepath.Join(root, filepath.FromSlash(rel)),
			Matches: []search.Match{
				{Line: i % 100, Col: 0, End: 4, Preview: "hit"},
				{Line: (i % 100) + 1, Col: 2, End: 6, Preview: "hit"},
			},
		})
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(files), func(i, j int) { files[i], files[j] = files[j], files[i] })
	return files
}

func assertCompactTreesEqual(t *testing.T, got, want *findCompactTree) {
	t.Helper()
	if !slices.Equal(got.roots, want.roots) {
		t.Fatalf("roots mismatch:\n got: %v\nwant: %v", got.roots, want.roots)
	}
	if len(got.nodes) != len(want.nodes) {
		t.Fatalf("node count mismatch: got %d, want %d", len(got.nodes), len(want.nodes))
	}
	for k, wn := range want.nodes {
		gn := got.nodes[k]
		if gn == nil {
			t.Fatalf("missing node for key %+v", k)
		}
		if gn.key != wn.key || gn.label != wn.label || gn.totalMatches != wn.totalMatches {
			t.Fatalf("node %+v mismatch:\n got: key=%+v label=%q total=%d\nwant: key=%+v label=%q total=%d",
				k, gn.key, gn.label, gn.totalMatches, wn.key, wn.label, wn.totalMatches)
		}
		if !slices.Equal(gn.files, wn.files) {
			t.Fatalf("node %+v files mismatch:\n got: %v\nwant: %v", k, gn.files, wn.files)
		}
		if len(gn.dirs) != len(wn.dirs) {
			t.Fatalf("node %+v dirs len mismatch: got %d, want %d", k, len(gn.dirs), len(wn.dirs))
		}
		for i := range wn.dirs {
			if gn.dirs[i].key != wn.dirs[i].key {
				t.Fatalf("node %+v dir[%d] mismatch: got %+v, want %+v", k, i, gn.dirs[i].key, wn.dirs[i].key)
			}
		}
	}
}

func TestAddFindResultsBatchMergeOrderAndDedup(t *testing.T) {
	root := t.TempDir()
	a := newFindBenchApp(root, false)

	pA := filepath.Join(root, "a.go")
	pB := filepath.Join(root, "pkg", "b.go")
	pC := filepath.Join(root, "pkg", "c.go")
	pD := filepath.Join(root, "z.go")

	// Batch 1: unsorted with intra-batch duplicate (pB appears twice with overlapping + distinct matches)
	a.addFindResults([]search.File{
		{Path: pC, Matches: []search.Match{{Line: 2, Col: 0, End: 3}}},
		{Path: pB, Matches: []search.Match{{Line: 5, Col: 1, End: 4}, {Line: 1, Col: 0, End: 3}}},
		{Path: pB, FromUnsaved: true, Matches: []search.Match{{Line: 1, Col: 0, End: 3}, {Line: 3, Col: 2, End: 5}}},
		{Path: pA, Matches: []search.Match{{Line: 0, Col: 0, End: 2}}},
	})

	wantPaths := []string{pA, pB, pC}
	if len(a.find.results) != len(wantPaths) {
		t.Fatalf("batch 1 len(results) = %d, want %d", len(a.find.results), len(wantPaths))
	}
	for i, wp := range wantPaths {
		if a.find.results[i].Path != wp {
			t.Fatalf("batch 1 results[%d].Path = %q, want %q", i, a.find.results[i].Path, wp)
		}
	}
	if !a.find.results[1].FromUnsaved {
		t.Fatal("expected intra-batch merge to preserve FromUnsaved=true")
	}
	if got := len(a.find.results[1].Matches); got != 3 {
		t.Fatalf("expected 3 deduplicated matches in pB, got %d: %+v", got, a.find.results[1].Matches)
	}
	if a.find.stats.Files != 3 || a.find.stats.Matches != 5 {
		t.Fatalf("batch 1 stats = %+v, want Files=3 Matches=5", a.find.stats)
	}

	// Batch 2: cross-batch merge on pB (1 dup, 1 new) + new file pD
	a.addFindResults([]search.File{
		{Path: pD, Matches: []search.Match{{Line: 10, Col: 0, End: 3}}},
		{Path: pB, Matches: []search.Match{{Line: 3, Col: 2, End: 5}, {Line: 9, Col: 0, End: 3}}},
	})
	wantPaths = []string{pA, pB, pC, pD}
	if len(a.find.results) != len(wantPaths) {
		t.Fatalf("batch 2 len(results) = %d, want %d", len(a.find.results), len(wantPaths))
	}
	for i, wp := range wantPaths {
		if a.find.results[i].Path != wp {
			t.Fatalf("batch 2 results[%d].Path = %q, want %q", i, a.find.results[i].Path, wp)
		}
	}
	if got := len(a.find.results[1].Matches); got != 4 {
		t.Fatalf("expected 4 merged matches in pB, got %d", got)
	}
	if a.find.stats.Files != 4 || a.find.stats.Matches != 7 {
		t.Fatalf("batch 2 stats = %+v, want Files=4 Matches=7", a.find.stats)
	}
	if a.find.compactCache != nil {
		t.Fatal("expected compactCache to remain nil when compactTree is disabled")
	}
}

func TestCompactFindTreeIncrementalEquivalence(t *testing.T) {
	root := t.TempDir()
	a := newFindBenchApp(root, true)
	files := makeSyntheticFindFiles(root, 250, 42)

	// Mix in duplicate file updates at various batches.
	for start := 0; start < len(files); start += 25 {
		end := min(start+25, len(files))
		batch := slices.Clone(files[start:end])
		if start > 0 {
			dup := files[start-1]
			dup.Matches = []search.Match{
				dup.Matches[0],
				{Line: 999, Col: 1, End: 4, Preview: "extra"},
			}
			batch = append(batch, dup)
		}
		a.addFindResults(batch)

		// Compare incremental tree against a fresh full rebuild.
		got := a.ensureCompactFindTree()
		ref := newFindBenchApp(root, true)
		ref.find.results = slices.Clone(a.find.results)
		want := ref.ensureCompactFindTree()
		assertCompactTreesEqual(t, got, want)

		// Verify f.results stays strictly sorted by Path.
		for i := 1; i < len(a.find.results); i++ {
			if a.find.results[i-1].Path >= a.find.results[i].Path {
				t.Fatalf("results not strictly sorted at %d: %q >= %q", i, a.find.results[i-1].Path, a.find.results[i].Path)
			}
		}
	}
}

func TestCompactFindTreeDirectorySplitAndManualFoldPreservation(t *testing.T) {
	root := t.TempDir()
	a := newFindBenchApp(root, true)

	// Add an unrelated sibling subtree to verify pointer reuse.
	a.addFindResults([]search.File{
		{Path: filepath.Join(root, "other/sub/keep.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}}},
		{Path: filepath.Join(root, "pkg/alpha/deep/one.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}}},
	})
	pkgKey := findKey{path: "pkg", match: -2, dir: true}
	otherKey := findKey{path: "other", match: -2, dir: true}

	tree := a.ensureCompactFindTree()
	otherNodeBefore := tree.nodes[otherKey]
	if otherNodeBefore == nil {
		t.Fatal("expected other compact node")
	}
	if n := tree.nodes[pkgKey]; n == nil || n.label != "pkg/alpha/deep" || n.totalMatches != 1 {
		t.Fatalf("unexpected initial pkg node: %+v", n)
	}

	// Manually fold pkg.
	a.find.toggleFindKey(pkgKey)
	if a.find.expanded.Has(pkgKey) || !a.find.manualFolded[pkgKey] {
		t.Fatal("expected pkg to be manually folded")
	}

	// Split pkg/alpha/deep by adding pkg/beta/three.go.
	a.addFindResults([]search.File{
		{Path: filepath.Join(root, "pkg/beta/three.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}, {Line: 1, Col: 0, End: 3}}},
	})

	if a.find.expanded.Has(pkgKey) {
		t.Fatal("manual fold on pkg was lost across directory split")
	}
	tree = a.ensureCompactFindTree()
	if n := tree.nodes[pkgKey]; n == nil || n.label != "pkg" || n.totalMatches != 3 || len(n.dirs) != 2 {
		t.Fatalf("unexpected split pkg node: %+v", n)
	}
	alphaKey := findKey{path: "pkg/alpha", match: -2, dir: true}
	betaKey := findKey{path: "pkg/beta", match: -2, dir: true}
	if n := tree.nodes[alphaKey]; n == nil || n.label != "alpha/deep" || n.totalMatches != 1 {
		t.Fatalf("unexpected split alpha node: %+v", n)
	}
	if n := tree.nodes[betaKey]; n == nil || n.label != "beta" || n.totalMatches != 2 {
		t.Fatalf("unexpected split beta node: %+v", n)
	}
	if !a.find.expanded.Has(alphaKey) || !a.find.expanded.Has(betaKey) {
		t.Fatal("expected newly split child directories to be expanded")
	}
	if tree.nodes[otherKey] != otherNodeBefore {
		t.Fatal("expected untouched sibling compact node pointer to be reused")
	}

	// Duplicate path update on pkg/alpha/deep/one.go updates totalMatches on both alpha and pkg.
	a.addFindResults([]search.File{
		{Path: filepath.Join(root, "pkg/alpha/deep/one.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}, {Line: 5, Col: 0, End: 3}}},
	})
	tree = a.ensureCompactFindTree()
	if n := tree.nodes[alphaKey]; n == nil || n.totalMatches != 2 {
		t.Fatalf("expected alpha totalMatches=2 after merge, got %+v", n)
	}
	if n := tree.nodes[pkgKey]; n == nil || n.totalMatches != 4 {
		t.Fatalf("expected pkg totalMatches=4 after merge, got %+v", n)
	}
}

func TestCompactFindTreeCollapseAllExpandAllAndCollapseNew(t *testing.T) {
	root := t.TempDir()
	a := newFindBenchApp(root, true)

	a.addFindResults([]search.File{
		{Path: filepath.Join(root, "dir1/a.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}}},
	})
	a.find.collapseAll()
	if !a.find.collapseNew || a.find.expanded.Len() != 0 {
		t.Fatalf("expected collapseAll state, collapseNew=%v expanded=%d", a.find.collapseNew, a.find.expanded.Len())
	}

	// Stream while collapsed: cache stays updated incrementally, nothing expands.
	cachePtr := a.find.compactCache
	a.addFindResults([]search.File{
		{Path: filepath.Join(root, "dir2/b.go"), Matches: []search.Match{{Line: 0, Col: 0, End: 3}}},
	})
	if a.find.compactCache != cachePtr {
		t.Fatal("expected compactCache to be updated incrementally while collapseNew=true")
	}
	if a.find.expanded.Len() != 0 {
		t.Fatalf("expected no rows expanded while collapseNew=true, got %d", a.find.expanded.Len())
	}
	if roots := a.findRoots(); len(roots) != 2 {
		t.Fatalf("expected 2 roots in compact tree, got %d", len(roots))
	}

	// ExpandAll opens all files and dirs including those streamed while collapsed.
	a.find.expandAll()
	dir2Key := findKey{path: "dir2", match: -2, dir: true}
	fileBKey := findKey{path: filepath.Join(root, "dir2/b.go"), match: -1}
	if !a.find.expanded.Has(dir2Key) || !a.find.expanded.Has(fileBKey) {
		t.Fatalf("expected expandAll to expand %+v and %+v", dir2Key, fileBKey)
	}
}

func TestBenchAddFindResultsScaling(t *testing.T) {
	counts := []int{500, 2000, 5000, 10000}
	const batchSize = 50
	for _, compact := range []bool{false, true} {
		for _, n := range counts {
			root := filepath.Join("/workspace", fmt.Sprintf("bench_%d", n))
			files := makeSyntheticFindFiles(root, n, int64(n))
			a := newFindBenchApp(root, compact)

			var total time.Duration
			var maxBatch time.Duration
			for start := 0; start < len(files); start += batchSize {
				end := min(start+batchSize, len(files))
				t0 := time.Now()
				a.addFindResults(files[start:end])
				d := time.Since(t0)
				total += d
				if d > maxBatch {
					maxBatch = d
				}
			}
			if len(a.find.results) != n || a.find.stats.Files != n || a.find.stats.Matches != n*2 {
				t.Fatalf("compact=%v n=%d: got results=%d stats=%+v", compact, n, len(a.find.results), a.find.stats)
			}
			t.Logf("compact=%-5v files=%5d batches=%3d total=%10v maxBatch=%10v",
				compact, n, (n+batchSize-1)/batchSize, total, maxBatch)
		}
	}
}

func BenchmarkAddFindResults(b *testing.B) {
	counts := []int{500, 2000, 5000, 10000}
	const batchSize = 50
	for _, compact := range []bool{false, true} {
		for _, n := range counts {
			root := filepath.Join("/workspace", fmt.Sprintf("bench_%d", n))
			files := makeSyntheticFindFiles(root, n, int64(n))
			name := fmt.Sprintf("compact=%v/files=%d", compact, n)
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					a := newFindBenchApp(root, compact)
					for start := 0; start < len(files); start += batchSize {
						end := min(start+batchSize, len(files))
						a.addFindResults(files[start:end])
					}
				}
			})
		}
	}
}
