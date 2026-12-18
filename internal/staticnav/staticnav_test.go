package staticnav

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractSymbolsCrossLineStateAndDenoising(t *testing.T) {
	goLines := []string{
		"package demo",
		"/* multiline comment",
		"func FakeInComment() {}",
		"*/",
		`var raw = ` + "`\nfunc FakeInRawString() {}\n`",
		"type Service struct {",
		"	Name string",
		"}",
		"func (s *Service) Handle(ctx int) {}",
		"func Helper() {}",
	}
	syms := ExtractSymbols("svc.go", goLines)
	var names []string
	for _, s := range syms {
		names = append(names, s.Name)
	}
	joined := strings.Join(names, "|")
	for _, want := range []string{"raw", "Service", "(*Service).Handle", "Helper"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing Go symbol %q in %v", want, names)
		}
	}
	for _, unwant := range []string{"FakeInComment", "FakeInRawString"} {
		if strings.Contains(joined, unwant) {
			t.Fatalf("bogus Go symbol %q extracted from comment/string: %v", unwant, names)
		}
	}

	mdLines := []string{
		"# Title",
		"```sh",
		"# comment inside fence",
		"```",
		"## RealSection",
	}
	mdSyms := ExtractSymbols("README.md", mdLines)
	if len(mdSyms) != 2 || mdSyms[0].Name != "Title" || mdSyms[1].Name != "RealSection" || mdSyms[1].Depth != 1 {
		t.Fatalf("unexpected Markdown outline symbols: %+v", mdSyms)
	}

	if SupportsLanguage("notes.txt") {
		t.Fatal("expected SupportsLanguage(notes.txt) to be false")
	}
}

func TestDefinitionToUsagesFlipLocalScopeDenoisingDirtyOverlayAndFamily(t *testing.T) {
	tmp := t.TempDir()
	goA := filepath.Join(tmp, "a.go")
	goB := filepath.Join(tmp, "b.go")
	note := filepath.Join(tmp, "notes.md")
	cppA := filepath.Join(tmp, "engine.cpp")
	hppB := filepath.Join(tmp, "engine.hpp")
	depDir := filepath.Join(tmp, "vendor", "dep")
	_ = os.MkdirAll(depDir, 0o755)
	depGo := filepath.Join(depDir, "lib.go")

	srcA := strings.Join([]string{
		"package demo",
		"// HandleRequest in comment must be ignored",
		`const msg = "HandleRequest in string must be ignored"`,
		"func HandleRequest(req int) {",
		"	err := 1",
		"	_ = err",
		"}",
		"func Other() {",
		"	err := 2",
		"	_ = err",
		"}",
	}, "\n")
	srcB := "package demo\nfunc caller() {\n\tHandleRequest(1)\n}\n"
	_ = os.WriteFile(goA, []byte(srcA), 0o600)
	_ = os.WriteFile(goB, []byte("package demo\n"), 0o600)
	_ = os.WriteFile(note, []byte("# HandleRequest\n"), 0o600)
	_ = os.WriteFile(cppA, []byte("int main() { EngineCore(); }\n"), 0o600)
	_ = os.WriteFile(hppB, []byte("void EngineCore() {}\n"), 0o600)
	_ = os.WriteFile(depGo, []byte("package dep\nfunc VendorOnly() {}\n"), 0o600)

	linesA := strings.Split(srcA, "\n")

	// 1. Definition-to-usages flip on declaration `HandleRequest` with dirty-buffer overlay in b.go
	res, err := Find(context.Background(), Request{
		Kind:       QueryDefinition,
		Root:       tmp,
		Path:       goA,
		Lines:      linesA,
		Line:       3, // func HandleRequest(...)
		Col:        6,
		DirtyFiles: map[string]string{goB: srcB},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.FlippedToUsages {
		t.Fatal("expected definition-to-usages flip when cursor is on func declaration")
	}
	if len(res.Locations) != 2 {
		t.Fatalf("expected exactly 2 real code locations (decl + dirty caller, comments/strings/md skipped), got %+v", res.Locations)
	}
	for _, loc := range res.Locations {
		if loc.Path == note || strings.Contains(loc.Preview, "ignored") {
			t.Fatalf("unexpected noise location returned: %+v", loc)
		}
	}

	// 2. Local scope isolation: querying `err` inside HandleRequest stays strictly in lines 3..6
	resLocal, err := Find(context.Background(), Request{
		Kind:  QueryReferences,
		Root:  tmp,
		Path:  goA,
		Lines: linesA,
		Line:  5, // _ = err
		Col:   6,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resLocal.LocalScoped || len(resLocal.Locations) != 2 {
		t.Fatalf("expected local scope isolated to 2 hits inside HandleRequest, got LocalScoped=%v locs=%+v", resLocal.LocalScoped, resLocal.Locations)
	}
	for _, loc := range resLocal.Locations {
		if loc.Pos.Line < 3 || loc.Pos.Line > 6 {
			t.Fatalf("local variable leaked outside HandleRequest scope: %+v", loc)
		}
	}

	// 3. Cross-extension family (.cpp -> .hpp)
	cppLines := []string{"int main() { EngineCore(); }"}
	resCpp, err := Find(context.Background(), Request{
		Kind:  QueryDefinition,
		Root:  tmp,
		Path:  cppA,
		Lines: cppLines,
		Line:  0,
		Col:   14,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resCpp.Locations) != 1 || filepath.Base(resCpp.Locations[0].Path) != "engine.hpp" {
		t.Fatalf("expected .cpp -> .hpp cross-extension definition, got %+v", resCpp.Locations)
	}

	// 4. Dependency fallback into vendor/ when project sources contain no declaration
	resDep, err := Find(context.Background(), Request{
		Kind:                QueryDefinition,
		Root:                tmp,
		Path:                goB,
		Lines:               []string{"package demo", "func x() { VendorOnly() }"},
		Line:                1,
		Col:                 12,
		IncludeDependencies: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resDep.UsedDependency || len(resDep.Locations) != 1 || filepath.Base(resDep.Locations[0].Path) != "lib.go" {
		t.Fatalf("expected dependency fallback hit in vendor/dep/lib.go, got %+v", resDep)
	}
}

func TestIdentAtLanguageSigilsAndRegexDenoising(t *testing.T) {
	lines := []string{
		`const pat = /SecretToken/;`,
		`const ok = RealToken();`,
	}
	toks := ScanTokens("js", lines)
	if _, ok := IdentAt("js", lines[0], 14, toks[0]); ok {
		t.Fatal("expected regex literal token to be suppressed")
	}
	id, ok := IdentAt("js", lines[1], 12, toks[1])
	if !ok || id.Bare != "RealToken" {
		t.Fatalf("expected RealToken, got ok=%v id=%+v", ok, id)
	}

	rbLines := []string{"  @valid = helper_ready?(item)"}
	rbToks := ScanTokens("rb", rbLines)
	idSig, ok := IdentAt("rb", rbLines[0], 4, rbToks[0])
	if !ok || idSig.Name != "@valid" {
		t.Fatalf("expected sigil '@valid', got ok=%v id=%+v", ok, idSig)
	}
	idSuf, ok := IdentAt("rb", rbLines[0], 14, rbToks[0])
	if !ok || idSuf.Name != "helper_ready?" {
		t.Fatalf("expected suffix 'helper_ready?', got ok=%v id=%+v", ok, idSuf)
	}
}
