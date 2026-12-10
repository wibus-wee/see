package search

import (
	"context"
	"os"
	"path/filepath"
	"testing"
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
