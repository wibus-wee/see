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

func TestSearchLineAllModesAndLimits(t *testing.T) {
	// ModeLiteral: case-sensitive, case-insensitive, limit cap, empty line, and unicode fold fallback.
	litCS, err := CompileMatcher(Options{Query: "ab", CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if ms, capped := litCS.SearchLine(0, "", 0); len(ms) != 0 || capped {
		t.Fatalf("empty line SearchLine = (%+v, %v)", ms, capped)
	}
	if ms, capped := litCS.SearchLine(5, "ab ab ab", 2); len(ms) != 2 || capped || ms[0].Line != 5 {
		t.Fatalf("limited literal SearchLine = (%+v, %v)", ms, capped)
	}

	// Case-insensitive literal where strings.ToLower changes byte length:
	// U+0130 ('İ', 2 bytes) lowercases to 'i' + U+0307 (3 bytes), exercising regex fallback.
	litCI, err := CompileMatcher(Options{Query: "abc", CaseSensitive: false})
	if err != nil {
		t.Fatal(err)
	}
	if ms, _ := litCI.SearchLine(1, "\u0130 AbC \u0130 ABC", 1); len(ms) != 1 || ms[0].Col != 3 || ms[0].End != 6 {
		t.Fatalf("unicode byte-length fold fallback SearchLine = %+v", ms)
	}

	// ModeLinearRegex: capture groups and limit.
	lin, err := CompileMatcher(Options{Query: `([a-z]+)=(\d+)`, Regexp: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	msLin, capped := lin.SearchLine(2, "a=1 b=22 c=333", 2)
	if len(msLin) != 2 || capped || len(msLin[0].GroupTexts) != 3 || msLin[0].GroupTexts[1] != "a" || msLin[0].GroupTexts[2] != "1" {
		t.Fatalf("linear regex SearchLine = (%+v, %v)", msLin, capped)
	}

	// ModeBacktrackingPrefiltered: prefilter skip + match + limit.
	adv, err := CompileMatcher(Options{Query: `(\w+):\1`, Regexp: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if ms, capped := adv.SearchLine(0, "no colon here", 0); len(ms) != 0 || capped {
		t.Fatalf("prefilter skip SearchLine = (%+v, %v)", ms, capped)
	}
	msAdv, capped := adv.SearchLine(3, "x:x y:y z:z", 2)
	if len(msAdv) != 2 || capped || msAdv[1].GroupTexts[0] != "y:y" {
		t.Fatalf("backtracking SearchLine = (%+v, %v)", msAdv, capped)
	}
}

func TestExpandReplacementAndLookup(t *testing.T) {
	src := "hello(alpha, beta)"
	// Full match: "hello(alpha, beta)" [0,18], $1="alpha" [6,11], $2="beta" [13,17], $3=unmatched [-1,-1]
	sub := []int{0, 18, 6, 11, 13, 17, -1, -1}

	cases := []struct {
		name       string
		tmpl       string
		regexpMode bool
		want       string
	}{
		{"literal mode returns template verbatim", `$1 \n $$ $&`, false, `$1 \n $$ $&`},
		{"dollar escapes and groups", `$$ $& $0 $1 ${2} $3 $9`, true, `$ hello(alpha, beta) hello(alpha, beta) alpha beta  `},
		{"backslash escapes and backrefs", `\1-\2\n\t\r\\\x\9`, true, "alpha-beta\n\t\r\\\\x"},
		{"invalid braced group kept literally", `${} ${abc} ${-1} ${1`, true, `${} ${abc} ${-1} ${1`},
		{"trailing dollar and backslash", `end$`, true, `end$`},
		{"trailing backslash", `end\`, true, `end\`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExpandReplacement(tc.tmpl, src, sub, tc.regexpMode); got != tc.want {
				t.Errorf("ExpandReplacement(%q, %v) = %q, want %q", tc.tmpl, tc.regexpMode, got, tc.want)
			}
		})
	}

	// Out-of-bounds / inverted submatch offsets safely return empty string.
	if got := ExpandReplacement("$0|$1", "hi", []int{5, 2, 0, 99}, true); got != "|" {
		t.Errorf("ExpandReplacement with invalid offsets = %q, want %q", got, "|")
	}

	// ExpandReplacementWithGroups
	groups := []string{"full", "one", "two"}
	if got := ExpandReplacementWithGroups("${2}-$1-$&-$5", groups, true); got != "two-one-full-" {
		t.Errorf("ExpandReplacementWithGroups = %q, want %q", got, "two-one-full-")
	}
	if got := ExpandReplacementWithGroups("$1", groups, false); got != "$1" {
		t.Errorf("ExpandReplacementWithGroups(literal) = %q, want %q", got, "$1")
	}
}

func TestParseBraceQuant(t *testing.T) {
	cases := []struct {
		s      string
		pos    int
		wantLo int
		wantHi int
		wantEd int
		wantOK bool
	}{
		{"a{3}b", 1, 3, 3, 4, true},
		{"a{2,5}b", 1, 2, 5, 6, true},
		{"a{2,}b", 1, 2, -1, 5, true},
		{"a{ 1 , 4 }b", 1, 1, 4, 10, true},
		{"a{}b", 1, 0, 0, 1, false},
		{"a{2", 1, 0, 0, 1, false},
		{"a{abc}", 1, 0, 0, 1, false},
		{"a{-1}", 1, 0, 0, 1, false},
		{"a{5,2}", 1, 0, 0, 1, false},
		{"a{1,2,3}", 1, 0, 0, 1, false},
		{"a{1,x}", 1, 0, 0, 1, false},
	}

	for _, tc := range cases {
		lo, hi, end, ok := parseBraceQuant(tc.s, tc.pos)
		if lo != tc.wantLo || hi != tc.wantHi || end != tc.wantEd || ok != tc.wantOK {
			t.Errorf("parseBraceQuant(%q, %d) = (%d, %d, %d, %v), want (%d, %d, %d, %v)",
				tc.s, tc.pos, lo, hi, end, ok, tc.wantLo, tc.wantHi, tc.wantEd, tc.wantOK)
		}
	}
}

func TestAdvParserAtomsAlternationLookaroundsAndErrors(t *testing.T) {
	// Valid advanced patterns exercising parseAlt, parseAtom, quantifiers, lazy, classes, anchors, lookarounds, atomic, backrefs, wholeWord, case-insensitive.
	validCases := []struct {
		name          string
		pattern       string
		caseSensitive bool
		wholeWord     bool
		input         string
		wantMatches   []string
	}{
		{"alternation + non-capturing", `(?:cat|dog)(?=!)`, true, false, "cat! dog? dog!", []string{"cat", "dog"}},
		{"atomic group", `(?>a+)b`, true, false, "aaab aab", []string{"aaab", "aab"}},
		{"negative lookahead", `foo(?!bar)`, true, false, "foobar foobaz foo", []string{"foo", "foo"}},
		{"positive lookbehind", `(?<=@)\w+`, true, false, "ping @alice and @bob", []string{"alice", "bob"}},
		{"negative lookbehind", `(?<!un)known`, true, false, "unknown known", []string{"known"}},
		{"brace quantifier exact and range", `a{2,3}(?=b)`, true, false, "ab aab aaab aaaab", []string{"aa", "aaa", "aaa"}},
		{"brace quantifier open-ended", `a{2,}(?=!)`, true, false, "a! aa! aaaa!", []string{"aa", "aaaa"}},
		{"lazy quantifiers", `a+?b(?=;)`, true, false, "aaab; ab;", []string{"aaab", "ab"}},
		{"optional quantifier", `colou?r(?=!)`, true, false, "color! colour!", []string{"color", "colour"}},
		{"anchors and dot and escapes", `^\d+\t[a-z]+\s+\.$`, true, false, "12\tabc  .", []string{"12\tabc  ."}},
		{"character class escaped bracket and leading bracket", `[\]a-c]+(?=!)`, true, false, "a]b! z!", []string{"a]b"}},
		{"character class leading closing bracket", `[]a-c]+(?=!)`, true, false, "ab! z!", []string{"ab"}},
		{"negated class excludes newline", `[^0-9]+(?=!)`, true, false, "abc!\n9!", []string{"abc"}},
		{"word boundary escape", `\bfoo\b(?=!)`, true, false, "afoo! foo!", []string{"foo"}},
		{"wholeWord option on adv pattern", `(\w+)=\1`, true, true, "x=x ax=xa", []string{"x=x"}},
		{"case-insensitive backref", `(\w+)=\1`, false, false, "Foo=fOO bar=baz", []string{"Foo=fOO"}},
		{"newline and cr escape", `a\nb\rc(?=!)`, true, false, "a\nb\rc!", []string{"a\nb\rc"}},
		{"literal invalid brace quant", `a{bad}(?=!)`, true, false, "a{bad}!", []string{"a{bad}"}},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := CompileMatcher(Options{
				Query:         tc.pattern,
				Regexp:        true,
				CaseSensitive: tc.caseSensitive,
				WholeWord:     tc.wholeWord,
			})
			if err != nil {
				t.Fatalf("CompileMatcher(%q) error: %v", tc.pattern, err)
			}
			matches, capped := m.SearchText(tc.input, 0)
			if capped {
				t.Fatalf("unexpected backtrack cap on %q", tc.pattern)
			}
			var got []string
			for _, mm := range matches {
				got = append(got, mm.GroupTexts[0])
			}
			if strings.Join(got, "|") != strings.Join(tc.wantMatches, "|") {
				t.Errorf("pattern %q on %q got %v, want %v", tc.pattern, tc.input, got, tc.wantMatches)
			}
		})
	}

	// Error paths in CompileMatcher / compileAdvPattern / parseAtom.
	errorPatterns := []string{
		`(?:unclosed(?=a)`,
		`(?>unclosed`,
		`(?=unclosed`,
		`(?!unclosed`,
		`(?<=unclosed`,
		`(?<!unclosed`,
		`(unclosed\1`,
		`[unclosed(?=a)`,
		`(?=a)\`,
		`(?=a))`,
	}
	for _, pat := range errorPatterns {
		if _, err := CompileMatcher(Options{Query: pat, Regexp: true}); err == nil {
			t.Errorf("CompileMatcher(%q) succeeded, want error", pat)
		}
	}
	if _, err := CompileMatcher(Options{Query: ""}); err == nil {
		t.Error("CompileMatcher(empty) succeeded, want error")
	}
	if _, err := CompileMatcher(Options{Query: `[unclosed`, Regexp: true}); err == nil {
		t.Error("CompileMatcher(invalid linear regex) succeeded, want error")
	}
}

func TestMatchAdvClassIsWordRuneAndIsWordBoundary(t *testing.T) {
	classCases := []struct {
		r    rune
		spec string
		neg  bool
		fold bool
		want bool
	}{
		{'5', `\d`, false, false, true},
		{'a', `\d`, false, false, false},
		{'_', `\w`, false, false, true},
		{'-', `\w`, false, false, false},
		{'\t', `\s`, false, false, true},
		{'\n', `\n`, false, false, true},
		{'\t', `\t`, false, false, true},
		{'+', `\+`, false, false, true},
		{'C', `a-f`, false, true, true},
		{'C', `a-f`, false, false, false},
		{'z', `a-f`, true, false, true},
		{'\n', `a-f`, true, false, false},
		{'\r', `a-f`, true, false, false},
	}
	for _, tc := range classCases {
		if got := matchAdvClass(tc.r, tc.spec, tc.neg, tc.fold); got != tc.want {
			t.Errorf("matchAdvClass(%q, %q, neg=%v, fold=%v) = %v, want %v", tc.r, tc.spec, tc.neg, tc.fold, got, tc.want)
		}
	}

	for _, r := range []rune{'a', 'z', 'A', 'Z', '0', '9', '_'} {
		if !isWordRune(r) {
			t.Errorf("isWordRune(%q) = false, want true", r)
		}
	}
	for _, r := range []rune{' ', '-', '.', '/', '中', '\n'} {
		if isWordRune(r) {
			t.Errorf("isWordRune(%q) = true, want false", r)
		}
	}

	wbCases := []struct {
		s    string
		pos  int
		want bool
	}{
		{"", 0, false},
		{"foo", 0, true},
		{"foo", 1, false},
		{"foo", 3, true},
		{"foo bar", 3, true},
		{"foo bar", 4, true},
		{"---", 1, false},
		{"a-b", 1, true},
		{"a-b", 2, true},
	}
	for _, tc := range wbCases {
		if got := isWordBoundary(tc.s, tc.pos); got != tc.want {
			t.Errorf("isWordBoundary(%q, %d) = %v, want %v", tc.s, tc.pos, got, tc.want)
		}
	}
}
