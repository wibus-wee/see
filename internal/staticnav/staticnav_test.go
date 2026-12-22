package staticnav

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"see/internal/workspace"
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

func TestExtractSymbolsAllSupportedLanguages(t *testing.T) {
	type symExpect struct {
		name  string
		kind  int
		depth int
	}

	cases := []struct {
		name     string
		path     string
		lines    []string
		want     []symExpect
		unwanted []string
	}{
		{
			name: "Python",
			path: "app.py",
			lines: []string{
				`"""`,
				`class FakeInDocstring:`,
				`    def nope(self): pass`,
				`"""`,
				`class Service:`,
				`    def start(self):`,
				`        pass`,
				`    async def fetch(self):`,
				`        return 1`,
				`def top_helper():`,
				`    # def FakeInComment():`,
				`    return 2`,
			},
			want: []symExpect{
				{"Service", KindClass, 0},
				{"start", KindMethod, 1},
				{"fetch", KindMethod, 1},
				{"top_helper", KindFunction, 0},
			},
			unwanted: []string{"FakeInDocstring", "nope", "FakeInComment"},
		},
		{
			name: "Ruby",
			path: "service.rb",
			lines: []string{
				`module Auth`,
				`  class Session`,
				`    def self.create`,
				`      true`,
				`    end`,
				`    def valid?`,
				`      true`,
				`    end`,
				`  end`,
				`end`,
				`def top_level!`,
				`  # def fake_comment`,
				`end`,
			},
			want: []symExpect{
				{"Auth", KindModule, 0},
				{"Session", KindClass, 1},
				{"create", KindMethod, 2},
				{"valid?", KindMethod, 2},
				{"top_level!", KindFunction, 0},
			},
			unwanted: []string{"fake_comment"},
		},
		{
			name: "TypeScript",
			path: "api.ts",
			lines: []string{
				`export interface Config {`,
				`  url: string;`,
				`}`,
				`export enum Status {`,
				`  OK,`,
				`}`,
				`export type ID = string;`,
				`export abstract class Client {`,
				`  public async fetch(id: string): Promise<void> {`,
				`    if (id) {`,
				`      return;`,
				`    }`,
				`  }`,
				`}`,
				`export async function bootstrap() {`,
				`}`,
				`export const handler = (req: any) => {`,
				`};`,
			},
			want: []symExpect{
				{"Config", KindInterface, 0},
				{"Status", KindEnum, 0},
				{"ID", KindClass, 0},
				{"Client", KindClass, 0},
				{"fetch", KindMethod, 1},
				{"bootstrap", KindFunction, 0},
				{"handler", KindFunction, 0},
			},
			unwanted: []string{"if"},
		},
		{
			name: "JavaScript",
			path: "index.js",
			lines: []string{
				`class Store {`,
				`  save(v) {`,
				`    while (v) {`,
				`      break;`,
				`    }`,
				`  }`,
				`}`,
				`function* gen() {`,
				`  yield 1;`,
				`}`,
				`const run = x => x + 1;`,
			},
			want: []symExpect{
				{"Store", KindClass, 0},
				{"save", KindMethod, 1},
				{"gen", KindFunction, 0},
				{"run", KindFunction, 0},
			},
			unwanted: []string{"while"},
		},
		{
			name: "Rust",
			path: "lib.rs",
			lines: []string{
				`pub mod net;`,
				`pub struct Server {`,
				`    port: u16,`,
				`}`,
				`pub enum Mode {`,
				`    Fast,`,
				`}`,
				`pub trait Runner {`,
				`    fn run(&self);`,
				`}`,
				`const MAX_CONN: usize = 10;`,
				`static GLOBAL: i32 = 1;`,
				`impl Server {`,
				`    pub async fn serve<'a>(&'a self) {`,
				`        let s = r#"fn fake_raw() {}"#;`,
				`    }`,
				`}`,
				`pub fn helper() {}`,
			},
			want: []symExpect{
				{"net", KindModule, 0},
				{"Server", KindStruct, 0},
				{"Mode", KindEnum, 0},
				{"Runner", KindInterface, 0},
				{"run", KindMethod, 1},
				{"MAX_CONN", KindConstant, 0},
				{"GLOBAL", KindConstant, 0},
				{"impl Server", KindClass, 0},
				{"serve", KindMethod, 1},
				{"helper", KindFunction, 0},
			},
			unwanted: []string{"fake_raw"},
		},
		{
			name: "C",
			path: "core.c",
			lines: []string{
				`struct Packet {`,
				`    int len;`,
				`};`,
				`enum State {`,
				`    READY,`,
				`};`,
				`union Data {`,
				`    int i;`,
				`};`,
				`static int compute(int x) {`,
				`    if (x) {`,
				`        return x;`,
				`    }`,
				`    return 0;`,
				`}`,
			},
			want: []symExpect{
				{"Packet", KindStruct, 0},
				{"State", KindEnum, 0},
				{"Data", KindClass, 0},
				{"compute", KindFunction, 0},
			},
			unwanted: []string{"if"},
		},
		{
			name: "C++",
			path: "engine.cpp",
			lines: []string{
				`namespace audio {`,
				`template <typename T> class Mixer {`,
				`    void process(int n) const noexcept {`,
				`        for (int i = 0; i < n; i++) {`,
				`        }`,
				`    }`,
				`};`,
				`}`,
			},
			want: []symExpect{
				{"audio", KindNamespace, 0},
				{"Mixer", KindClass, 1},
				{"process", KindMethod, 2},
			},
			unwanted: []string{"for"},
		},
		{
			name: "Java",
			path: "App.java",
			lines: []string{
				`interface Greeter {`,
				`    void greet();`,
				`}`,
				`class App {`,
				`    public static void main(String[] args) {`,
				`        switch (args.length) {`,
				`        }`,
				`    }`,
				`}`,
			},
			want: []symExpect{
				{"Greeter", KindInterface, 0},
				{"App", KindClass, 0},
				{"main", KindMethod, 1},
			},
			unwanted: []string{"switch"},
		},
		{
			name: "C#",
			path: "Program.cs",
			lines: []string{
				`namespace Demo {`,
				`    class Worker {`,
				`        public void Execute() {`,
				`        }`,
				`    }`,
				`}`,
			},
			want: []symExpect{
				{"Demo", KindNamespace, 0},
				{"Worker", KindClass, 1},
				{"Execute", KindMethod, 2},
			},
		},
		{
			name: "Swift",
			path: "Model.swift",
			lines: []string{
				`public protocol Drawable {`,
				`    func draw()`,
				`}`,
				`struct Point {`,
				`    func distance() -> Double {`,
				`        return 0`,
				`    }`,
				`}`,
				`enum Direction {`,
				`    case north`,
				`}`,
				`public class Canvas {`,
				`}`,
				`extension Canvas {`,
				`    func clear() {}`,
				`}`,
				`func standalone() {}`,
			},
			want: []symExpect{
				{"Drawable", KindInterface, 0},
				{"draw", KindMethod, 1},
				{"Point", KindStruct, 0},
				{"distance", KindMethod, 1},
				{"Direction", KindEnum, 0},
				{"Canvas", KindClass, 0},
				{"Canvas", KindClass, 0},
				{"clear", KindMethod, 1},
				{"standalone", KindFunction, 0},
			},
		},
		{
			name: "Shell",
			path: "build.sh",
			lines: []string{
				`setup() {`,
				`    echo "hi"`,
				`}`,
				`function deploy() {`,
				`    setup`,
				`}`,
			},
			want: []symExpect{
				{"setup", KindFunction, 0},
				{"deploy", KindFunction, 0},
			},
		},
		{
			name: "CSS",
			path: "theme.css",
			lines: []string{
				`/* .commented-out { */`,
				`.btn-primary {`,
				`    color: red;`,
				`}`,
				`#header {`,
				`    display: flex;`,
				`}`,
				`@media (min-width: 600px) {`,
				`    .card {`,
				`        padding: 8px;`,
				`    }`,
				`}`,
			},
			want: []symExpect{
				{".btn-primary", KindProperty, 0},
				{"#header", KindProperty, 0},
				{"@media (min-width: 600px)", KindProperty, 0},
				{".card", KindProperty, 1},
			},
			unwanted: []string{".commented-out"},
		},
		{
			name: "Go interface const and unclosed brace",
			path: "iface.go",
			lines: []string{
				`package p`,
				`const Max = 10`,
				`type Reader interface {`,
				`    Read() error`,
			},
			want: []symExpect{
				{"Max", KindConstant, 0},
				{"Reader", KindInterface, 0},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			syms := ExtractSymbols(tc.path, tc.lines)
			if len(syms) != len(tc.want) {
				t.Fatalf("ExtractSymbols(%s) got %d symbols (%+v), want %d (%+v)", tc.path, len(syms), syms, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				got := syms[i]
				if got.Name != w.name || got.Kind != w.kind || got.Depth != w.depth {
					t.Errorf("sym[%d] = {Name:%q Kind:%d Depth:%d}, want {Name:%q Kind:%d Depth:%d}",
						i, got.Name, got.Kind, got.Depth, w.name, w.kind, w.depth)
				}
			}
			for _, bad := range tc.unwanted {
				for _, s := range syms {
					if s.Name == bad {
						t.Errorf("unexpected symbol %q extracted in %s", bad, tc.path)
					}
				}
			}
		})
	}

	if got := ExtractSymbols("notes.txt", []string{"func foo() {}"}); got != nil {
		t.Fatalf("ExtractSymbols(unsupported) = %+v, want nil", got)
	}
	if DetectLanguage("CMakeLists.txt") != "cmake" || DetectLanguage("Makefile") != "sh" || DetectLanguage("GNUmakefile") != "sh" {
		t.Fatal("special filename language detection failed")
	}
}

func TestCountIndentAndIsControlKeyword(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"", 0},
		{"abc", 0},
		{"  abc", 2},
		{"\tabc", 4},
		{"\t  \tabc", 10},
		{"    ", 4},
	} {
		if got := countIndent(tc.in); got != tc.want {
			t.Errorf("countIndent(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	for _, kw := range []string{"if", "else", "for", "while", "switch", "case", "return", "catch", "try", "do", "sizeof", "typeof"} {
		if !isControlKeyword(kw) {
			t.Errorf("isControlKeyword(%q) = false, want true", kw)
		}
	}
	for _, id := range []string{"fetch", "render", "main", "IF", ""} {
		if isControlKeyword(id) {
			t.Errorf("isControlKeyword(%q) = true, want false", id)
		}
	}
}

func TestInferReceiverTypes(t *testing.T) {
	lines := []string{
		"func demo(req: Request) {",
		"    svc := NewAuthService()",
		"    // svc := NewFakeService()",
		"    client = new HttpClient()",
		"    cfg := &Config{}",
		"    Engine* eng",
		"    svc := NewAuthService()", // duplicate should be deduplicated
		"    svc.Login()",
		"}",
	}
	tokens := ScanTokens("go", lines)

	gotSvc := InferReceiverTypes(lines, tokens, 0, 7, "svc")
	if len(gotSvc) != 1 || gotSvc[0] != "AuthService" {
		t.Fatalf("InferReceiverTypes(svc) = %v, want [AuthService]", gotSvc)
	}

	gotReq := InferReceiverTypes(lines, tokens, 0, 7, "req")
	if len(gotReq) != 1 || gotReq[0] != "Request" {
		t.Fatalf("InferReceiverTypes(req) = %v, want [Request]", gotReq)
	}

	gotClient := InferReceiverTypes(lines, tokens, 0, 7, "client")
	if len(gotClient) != 1 || gotClient[0] != "HttpClient" {
		t.Fatalf("InferReceiverTypes(client) = %v, want [HttpClient]", gotClient)
	}

	gotCfg := InferReceiverTypes(lines, tokens, 0, 7, "cfg")
	if len(gotCfg) != 1 || gotCfg[0] != "Config" {
		t.Fatalf("InferReceiverTypes(cfg) = %v, want [Config]", gotCfg)
	}

	gotEng := InferReceiverTypes(lines, tokens, 0, 7, "eng")
	if len(gotEng) != 1 || gotEng[0] != "Engine" {
		t.Fatalf("InferReceiverTypes(eng) = %v, want [Engine]", gotEng)
	}

	// Edge cases: empty receiver, empty lines, out-of-range bounds clamped safely.
	if got := InferReceiverTypes(lines, tokens, 0, 5, ""); got != nil {
		t.Fatalf("InferReceiverTypes(empty receiver) = %v, want nil", got)
	}
	if got := InferReceiverTypes(nil, nil, 0, 5, "svc"); got != nil {
		t.Fatalf("InferReceiverTypes(empty lines) = %v, want nil", got)
	}
	if got := InferReceiverTypes(lines, tokens, -10, 999, "svc"); len(got) != 1 || got[0] != "AuthService" {
		t.Fatalf("InferReceiverTypes(clamped bounds) = %v, want [AuthService]", got)
	}
}

func TestIsFuncHeaderLineAndCommaChainHasShortDecl(t *testing.T) {
	funcCases := []struct {
		lang string
		line string
		want bool
	}{
		{"go", "func Run() {", true},
		{"go", "func(x int) {", true},
		{"go", "var x = 1", false},
		{"ts", "export async function load() {", true},
		{"ts", "const f = (x) => {", true},
		{"ts", "items.map(x => {", true},
		{"js", "function run() {", true},
		{"rs", "pub async fn serve() {", true},
		{"rs", "pub struct Foo {", false},
		{"c", "int main(int argc) {", true},
		{"cpp", "void Engine::run() const {", false},
		{"java", "public void run() {", true},
		{"cs", "public int Compute(int x) {", true},
		{"swift", "public func draw() {", true},
		{"sh", "deploy() {", true},
		{"unknown", "func x() {", false},
	}
	for _, tc := range funcCases {
		if got := isFuncHeaderLine(tc.lang, tc.line); got != tc.want {
			t.Errorf("isFuncHeaderLine(%q, %q) = %v, want %v", tc.lang, tc.line, got, tc.want)
		}
	}

	shortDeclCases := []struct {
		after string
		want  bool
	}{
		{", err := doWork()", true},
		{", b, c := f()", true},
		{" := 1", false},
		{", err = doWork()", false},
		{", b); x := 1", false},
		{", b; x := 1", false},
		{", b{x := 1}", false},
	}
	for _, tc := range shortDeclCases {
		if got := commaChainHasShortDecl(tc.after); got != tc.want {
			t.Errorf("commaChainHasShortDecl(%q) = %v, want %v", tc.after, got, tc.want)
		}
	}
}

func TestIsDeclarationAtAcrossLanguages(t *testing.T) {
	cases := []struct {
		name     string
		lang     string
		lines    []string
		lineIdx  int
		col      int
		ident    string
		wantDecl bool
		wantKind DeclKind
	}{
		{"out of bounds line", "go", []string{"x := 1"}, -1, 0, "x", false, DeclNone},
		{"out of bounds col", "go", []string{"x := 1"}, 0, 50, "x", false, DeclNone},
		{"empty ident", "go", []string{"x := 1"}, 0, 0, "", false, DeclNone},
		{"Go selector usage", "go", []string{"obj.field = 1"}, 0, 4, "field", false, DeclNone},
		{"Go short decl", "go", []string{"val := 42"}, 0, 0, "val", true, DeclLocalBinding},
		{"Go comma short decl", "go", []string{"a, err := run()"}, 0, 0, "a", true, DeclLocalBinding},
		{"Go func param", "go", []string{"func f(ctx int, name string) {}"}, 0, 16, "name", true, DeclParam},
		{"Go interface method member", "go", []string{"type S interface {", "  Read()", "}"}, 1, 2, "Read", true, DeclMember},
		{"Rust struct field member", "rs", []string{"struct S {", "  title: String,", "}"}, 1, 2, "title", true, DeclMember},
		{"TS local const", "ts", []string{"function f() {", "  const localVar = 1", "}"}, 1, 8, "localVar", true, DeclLocalBinding},
		{"TS export const", "ts", []string{"export const Top = 1"}, 0, 13, "Top", true, DeclTopLevel},
		{"TS param", "ts", []string{"function f(arg: string) {}"}, 0, 11, "arg", true, DeclParam},
		{"Rust let mut", "rs", []string{"fn f() {", "  let mut count = 0;", "}"}, 1, 10, "count", true, DeclLocalBinding},
		{"Rust param", "rs", []string{"fn f(mut item: i32) {}"}, 0, 9, "item", true, DeclParam},
		{"Python def", "py", []string{"def compute(x):"}, 0, 4, "compute", true, DeclTopLevel},
		{"Python typed local", "py", []string{"count: int = 0"}, 0, 0, "count", true, DeclLocalBinding},
		{"Python param", "py", []string{"def compute(val=1):"}, 0, 12, "val", true, DeclParam},
		{"Ruby class", "rb", []string{"class Worker"}, 0, 6, "Worker", true, DeclTopLevel},
		{"Ruby def", "rb", []string{"  def run"}, 0, 6, "run", true, DeclTopLevel},
		{"C++ func decl", "cpp", []string{"int compute(int v) {"}, 0, 4, "compute", true, DeclTopLevel},
		{"Java struct/interface member", "java", []string{"interface Repo {", "  String name;", "}"}, 1, 9, "name", true, DeclMember},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDecl, gotKind := IsDeclarationAt(tc.lang, tc.lines, nil, tc.lineIdx, tc.col, tc.ident)
			if gotDecl != tc.wantDecl || gotKind != tc.wantKind {
				t.Errorf("IsDeclarationAt() = (%v, %v), want (%v, %v)", gotDecl, gotKind, tc.wantDecl, tc.wantKind)
			}
		})
	}
}

func TestEnclosingLocalScopePythonAndTS(t *testing.T) {
	pyLines := []string{
		"def outer(arg):",
		"    total = arg + 1",
		"    return total",
		"other = 99",
	}
	bounds, ok := EnclosingLocalScope("py", pyLines, nil, 2, "total")
	if !ok || bounds.StartLine != 0 || bounds.EndLine != 2 {
		t.Fatalf("EnclosingLocalScope(py total) = (%+v, %v), want ({0 2}, true)", bounds, ok)
	}
	if _, ok := EnclosingLocalScope("py", pyLines, nil, 3, "other"); ok {
		t.Fatalf("EnclosingLocalScope(py module-level) = true, want false")
	}

	tsLines := []string{
		"function work(input: string) {",
		"  const trimmed = input.trim();",
		"  return trimmed;",
		"}",
	}
	tsBounds, ok := EnclosingLocalScope("ts", tsLines, nil, 2, "trimmed")
	if !ok || tsBounds.StartLine != 0 || tsBounds.EndLine != 3 {
		t.Fatalf("EnclosingLocalScope(ts trimmed) = (%+v, %v), want ({0 3}, true)", tsBounds, ok)
	}
}

func TestIsWhitelistedStringAtAndIsRegexStart(t *testing.T) {
	wlCases := []struct {
		lang     string
		line     string
		startCol int
		want     bool
	}{
		{"html", `<div class="btn primary">`, 12, true},
		{"html", `<div className="card">`, 16, true},
		{"html", `<label for="email">`, 12, true},
		{"html", `<section id="hero">`, 13, true},
		{"css", `[class='active']`, 8, true},
		{"html", `<a href="https://example.com">`, 9, false},
		{"js", `const s = "class=foo";`, 11, false},
		{"html", `"btn"`, 0, false},
		{"html", `<div>plain</div>`, 5, false},
	}
	for _, tc := range wlCases {
		if got := IsWhitelistedStringAt(tc.lang, tc.line, tc.startCol, tc.startCol+1); got != tc.want {
			t.Errorf("IsWhitelistedStringAt(%q, %q, %d) = %v, want %v", tc.lang, tc.line, tc.startCol, got, tc.want)
		}
	}

	// Verify HTML IdentAt allows whitelisted class string.
	htmlLine := `<div class="hero-box">`
	htmlToks := ScanTokens("html", []string{htmlLine})
	id, ok := IdentAt("html", htmlLine, 13, htmlToks[0])
	if !ok || !id.Whitelisted || id.Name != "hero-box" {
		t.Fatalf("HTML whitelisted IdentAt = (%+v, %v), want whitelisted hero-box", id, ok)
	}

	regexCases := []struct {
		line     string
		slashPos int
		want     bool
	}{
		{"/abc/", 0, true},
		{"  /abc/", 2, true},
		{"const r = /abc/", 10, true},
		{"fn(/abc/)", 3, true},
		{"return /abc/", 7, true},
		{"throw /abc/", 6, true},
		{"case /abc/:", 5, true},
		{"else /abc/", 5, true},
		{"typeof /abc/", 7, true},
		{"await /abc/", 6, true},
		{"yield /abc/", 6, true},
		{"delete /abc/", 7, true},
		{"void /abc/", 5, true},
		{"x in /abc/", 5, true},
		{"x of /abc/", 5, true},
		{"a / b", 2, false},
		{"(a + b) / 2", 8, false},
		{"100 / 5", 4, false},
	}
	for _, tc := range regexCases {
		if got := isRegexStart(tc.line, tc.slashPos); got != tc.want {
			t.Errorf("isRegexStart(%q, %d) = %v, want %v", tc.line, tc.slashPos, got, tc.want)
		}
	}
}

func TestSymlinkedRootDirtyDedupAndActiveFileTieBreaking(t *testing.T) {
	base := t.TempDir()
	// Resolve the temp dir itself first: on macOS /var is a symlink to
	// /private/var, so an unresolved base gives walked files and dirty
	// files different prefixes and makes their path ordering platform-specific.
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(base, "link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	srcA := "package demo\nfunc callerA() {\n\tSharedSym()\n}\n"
	srcM := "package demo\nfunc callerM() {\n\tSharedSym()\n\tSharedSym()\n}\n"
	srcZDisk := "package demo\nfunc callerZ() {\n\tSharedSym()\n}\n"
	srcZDirty := "package demo\nfunc callerZ() {\n\tSharedSym()\n\tSharedSym()\n}\n"

	for name, body := range map[string]string{
		"a.go": srcA,
		"m.go": srcM,
		"z.go": srcZDisk,
	} {
		if err := os.WriteFile(filepath.Join(realRoot, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	linesM := strings.Split(srcM, "\n")

	cases := []struct {
		name      string
		root      string
		active    string
		dirtyPath string
	}{
		{
			name:      "symlinked root and active with real dirty path",
			root:      linkRoot,
			active:    filepath.Join(linkRoot, "m.go"),
			dirtyPath: filepath.Join(realRoot, "z.go"),
		},
		{
			name:      "real root with symlinked active and dirty path",
			root:      realRoot,
			active:    filepath.Join(linkRoot, "m.go"),
			dirtyPath: filepath.Join(linkRoot, "z.go"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Find(context.Background(), Request{
				Kind:       QueryReferences,
				Root:       tc.root,
				Path:       tc.active,
				Lines:      linesM,
				Line:       2,
				Col:        2,
				DirtyFiles: map[string]string{tc.dirtyPath: srcZDirty},
			})
			if err != nil {
				t.Fatal(err)
			}
			// Expected: 2 hits in active m.go (first due to active-file tie-breaker even though "m.go" > "a.go"),
			// 1 hit in a.go, 2 hits in dirty z.go (deduplicated against on-disk z.go).
			if len(res.Locations) != 5 {
				t.Fatalf("expected 5 deduplicated locations, got %d: %+v", len(res.Locations), res.Locations)
			}
			wantBases := []string{"m.go", "m.go", "a.go", "z.go", "z.go"}
			wantLines := []int{2, 3, 2, 2, 3}
			for i, loc := range res.Locations {
				if gotBase := filepath.Base(loc.Path); gotBase != wantBases[i] || loc.Pos.Line != wantLines[i] {
					t.Errorf("loc[%d] = (%s, line %d), want (%s, line %d)",
						i, gotBase, loc.Pos.Line, wantBases[i], wantLines[i])
				}
			}
		})
	}
}

func BenchmarkFindAndDiskSpelling(b *testing.B) {
	for _, numFiles := range []int{500, 2000, 5000} {
		b.Run(fmt.Sprintf("files=%d", numFiles), func(b *testing.B) {
			root := b.TempDir()
			const filesPerDir = 50
			var activePath string
			var activeLines []string

			for i := 0; i < numFiles; i++ {
				dir := filepath.Join(root, fmt.Sprintf("pkg%03d", i/filesPerDir))
				if i%filesPerDir == 0 {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						b.Fatal(err)
					}
				}
				p := filepath.Join(dir, fmt.Sprintf("file_%04d.go", i))
				content := fmt.Sprintf("package pkg%03d\nfunc use_%04d() {\n\tTargetSymbol()\n\tTargetSymbol()\n\tTargetSymbol()\n}\n", i/filesPerDir, i)
				if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
					b.Fatal(err)
				}
				if i == numFiles/2 {
					activePath = p
					activeLines = strings.Split(content, "\n")
				}
			}

			req := Request{
				Kind:  QueryReferences,
				Root:  root,
				Path:  activePath,
				Lines: activeLines,
				Line:  2,
				Col:   2,
			}

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := Find(context.Background(), req)
				if err != nil {
					b.Fatal(err)
				}
				if len(res.Locations) != numFiles*3 {
					b.Fatalf("got %d locations, want %d", len(res.Locations), numFiles*3)
				}
				var cache workspace.DiskSpellingCache
				for _, loc := range res.Locations {
					_ = cache.Resolve(loc.Path)
				}
			}
		})
	}
}
