package search

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdaptiveMatcherTiersLookaroundsBackrefReDoSCapAndMultiline(t *testing.T) {
	// Tier 1: Literal fast path.
	lit, err := CompileMatcher(Options{Query: "needle", CaseSensitive: true})
	if err != nil || lit.Mode() != ModeLiteral {
		t.Fatalf("literal tier = (%v, %v)", lit, err)
	}
	matches, capped := lit.SearchText("abc needle def needle", 0)
	if len(matches) != 2 || capped {
		t.Fatalf("literal matches = %d capped=%v", len(matches), capped)
	}

	// Tier 2: Linear regex & strict CRLF/CR/LF line ends (ignoring FF 0x0C).
	lin, err := CompileMatcher(Options{Query: `foo\d+`, Regexp: true})
	if err != nil || lin.Mode() != ModeLinearRegex {
		t.Fatalf("linear tier = (%v, %v)", lin, err)
	}
	matchesFF, _ := lin.SearchText("line0\x0cstill0\nfoo1\rfoo2\r\nfoo3", 0)
	if len(matchesFF) != 3 || matchesFF[0].Line != 1 || matchesFF[1].Line != 2 || matchesFF[2].Line != 3 {
		t.Fatalf("unexpected strict line numbers with FF 0x0C: %+v", matchesFF)
	}

	// Tier 3: AST relaxation + lookaround & backreference matching.
	backrefPat := `(\w+)=\1`
	if relaxed := RelaxPatternForPrefilter(backrefPat); !strings.Contains(relaxed, `[^\r\n]*`) {
		t.Fatalf("relaxed prefilter = %q", relaxed)
	}
	bm, err := CompileMatcher(Options{Query: backrefPat, Regexp: true, CaseSensitive: true})
	if err != nil || bm.Mode() != ModeBacktrackingPrefiltered {
		t.Fatalf("backtracking tier = (%v, %v)", bm, err)
	}
	mBack, _ := bm.SearchText("foo=bar\nkey=key\nx=y\n", 0)
	if len(mBack) != 1 || mBack[0].Line != 1 {
		t.Fatalf("backreference match unexpected: %+v", mBack)
	}

	// Positive + negative lookahead.
	la, err := CompileMatcher(Options{Query: `val(?=ue)`, Regexp: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	mla, _ := la.SearchText("valid value", 0)
	if len(mla) != 1 || mla[0].Col != 6 || mla[0].End != 9 {
		t.Fatalf("lookahead match unexpected: %+v", mla)
	}

	// ReDoS protection: pattern passes AST-relaxed linear prefilter (contains "c"),
	// then fails lookbehind (?<=z) and would take 2^28 backtracking steps -> MUST cap cleanly.
	redos, err := CompileMatcher(Options{Query: `(\w+)+c(?<=z)`, Regexp: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	evil := strings.Repeat("a", 28) + "c"
	_, hitCap := redos.SearchText(evil, 0)
	if !hitCap {
		t.Fatal("expected ReDoS step budget cap to trigger and flag capped=true")
	}

	// Multiline search.
	ml, err := CompileMatcher(Options{Query: "func foo\\(\\)\\s*\\{\n\\s*return", Regexp: true, CaseSensitive: true})
	if err != nil || !ml.Multiline() {
		t.Fatalf("multiline compile = (%v, %v)", ml, err)
	}
	mlMatches, _ := ml.SearchText("package x\nfunc foo() {\n  return 1\n}\n", 0)
	if len(mlMatches) != 1 || mlMatches[0].Line != 1 || !mlMatches[0].Multiline {
		t.Fatalf("multiline matches = %+v", mlMatches)
	}
}

func TestRegexCaptureGroupReplaceAndConfinedStaleGuard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "code.txt")
	if err := os.WriteFile(path, []byte("foo(alpha, beta)\nkeep\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var files []File
	st, err := RunWalk(context.Background(), dir, Options{
		Query:         `foo\((\w+),\s*(\w+)\)`,
		Regexp:        true,
		CaseSensitive: true,
	}, nil, func(f File) {
		files = append(files, f)
	})
	if err != nil || st.Matches != 1 || len(files) != 1 {
		t.Fatalf("RunWalk regex = (st=%+v, err=%v, files=%+v)", st, err, files)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	// Replace in regex mode expands $2, $1, and \n.
	n, err := ReplaceFileWithMode(context.Background(), root, "code.txt", files[0].Matches, `bar($2, $1)\n// swapped`, true)
	if err != nil || n != 1 {
		t.Fatalf("ReplaceFileWithMode = (%d, %v)", n, err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "bar(beta, alpha)\n// swapped\nkeep\n" {
		t.Fatalf("replaced content = %q", string(got))
	}

	// Second replace with stale lineHash refuses cleanly.
	if _, err := ReplaceFileWithMode(context.Background(), root, "code.txt", files[0].Matches, "oops", true); err != ErrStaleMatches {
		t.Fatalf("expected ErrStaleMatches on second replace, got %v", err)
	}
}
