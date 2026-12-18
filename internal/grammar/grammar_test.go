package grammar

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompileGuardsRejectEmptyMatchAndBudgets(t *testing.T) {
	// Empty match rejected
	_, err := Compile([]byte(`{"name":"Evil","extensions":[".ev"],"rules":[{"name":"e","match":"(a*)","token":"keyword"}]}`))
	if !errors.Is(err, ErrEmptyMatchPattern) {
		t.Fatalf("expected ErrEmptyMatchPattern, got %v", err)
	}

	// Nesting depth exceeded
	deep := `{"name":"D","match":"x","token":"plain"}`
	for i := 0; i <= MaxNestingDepth+1; i++ {
		deep = fmt.Sprintf(`{"name":"n%d","match":"x","token":"plain","nested":[%s]}`, i, deep)
	}
	_, err = Compile([]byte(`{"name":"Deep","extensions":[".dp"],"rules":[` + deep + `]}`))
	if !errors.Is(err, ErrNestingTooDeep) {
		t.Fatalf("expected ErrNestingTooDeep, got %v", err)
	}

	// File size cap
	big := make([]byte, MaxGrammarFileBytes+16)
	_, err = Compile(big)
	if !errors.Is(err, ErrGrammarTooLarge) {
		t.Fatalf("expected ErrGrammarTooLarge, got %v", err)
	}
}

func TestHighlightLineFuelBudgetOnLongAdversarialLine(t *testing.T) {
	cg, err := Compile([]byte(`{
		"name": "DemoLang",
		"extensions": [".demo"],
		"rules": [
			{"name": "kw", "match": "\\b(?:fn|let|return)\\b", "token": "keyword"},
			{"name": "num", "match": "\\b[0-9]+\\b", "token": "number"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	hl := cg.HighlightLine("fn add(a) { return 42 }", 0)
	if hl.Degraded || len(hl.Spans) < 2 {
		t.Fatalf("expected normal highlight spans, got %+v", hl)
	}

	// 100 KB line triggering bounded fuel budget degrades cleanly to plain text
	huge := strings.Repeat("fn 123 ", 16000)
	start := time.Now()
	hlHuge := cg.HighlightLine(huge, 2000)
	elapsed := time.Since(start)
	if !hlHuge.Degraded || elapsed > 500*time.Millisecond {
		t.Fatalf("expected prompt fuel degradation on 100KB line, degraded=%v elapsed=%v", hlHuge.Degraded, elapsed)
	}
}

func TestRegistryAsyncGenerationSwapAndLanguageCap(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "tiny.json")
	_ = os.WriteFile(good, []byte(`{"name":"Tiny","extensions":[".tiny"],"rules":[{"name":"kw","match":"\\bfn\\b","token":"keyword"}]}`), 0o600)

	reg := NewRegistry()
	if err := <-reg.LoadAsync(context.Background(), []string{good}); err != nil {
		t.Fatalf("unexpected load err: %v", err)
	}
	if reg.Generation() != 1 || reg.MatchFile("a.tiny") == nil {
		t.Fatalf("expected generation 1 with .tiny registered, gen=%d match=%v", reg.Generation(), reg.MatchFile("a.tiny"))
	}

	tooMany := make([]string, MaxDynamicLanguages+1)
	for i := range tooMany {
		tooMany[i] = good
	}
	if err := <-reg.LoadAsync(context.Background(), tooMany); !errors.Is(err, ErrTooManyLanguages) {
		t.Fatalf("expected ErrTooManyLanguages, got %v", err)
	}
}
