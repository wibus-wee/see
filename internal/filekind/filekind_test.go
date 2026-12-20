package filekind

import "testing"

func TestNames(t *testing.T) {
	want := map[Kind]string{
		Code:      "Code",
		Test:      "Tests",
		Docs:      "Docs",
		Generated: "Generated",
	}
	for k, w := range want {
		if got := Names[k]; got != w {
			t.Errorf("Names[%d] = %q, want %q", k, got, w)
		}
	}
}

func TestIsGenerated(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		// Lockfiles (case-insensitive and nested)
		{"package-lock.json", true},
		{"frontend/npm-shrinkwrap.json", true},
		{"pnpm-lock.yaml", true},
		{"yarn.lock", true},
		{"bun.lock", true},
		{"bun.lockb", true},
		{"go.sum", true},
		{"Cargo.lock", true},
		{"Gemfile.lock", true},
		{"poetry.lock", true},
		{"uv.lock", true},
		{"Pipfile.lock", true},
		{"composer.lock", true},
		{"ios/Podfile.lock", true},
		{"Package.resolved", true},
		{"flake.lock", true},
		{"mix.lock", true},

		// Generated extensions and suffixes
		{"custom.lock", true},
		{"dist/app.js.map", true},
		{"__snapshots__/card.test.tsx.snap", true},
		{"static/bundle.min.js", true},
		{"static/styles.MIN.CSS", true},
		{"api/v1/user.pb.go", true},
		{"proto/user_pb2.py", true},
		{"lib/model.g.dart", true},
		{"lib/model.freezed.dart", true},
		{"src/schema.generated.ts", true},
		{"src/Client.Generated.cs", true},

		// Non-generated files
		{"go.mod", false},
		{"package.json", false},
		{"src/app.js", false},
		{"src/styles.css", false},
		{"internal/search/matcher.go", false},
		{"README.md", false},
	}

	for _, tc := range cases {
		if got := IsGenerated(tc.path); got != tc.want {
			t.Errorf("IsGenerated(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestWrittenAndOf(t *testing.T) {
	cases := []struct {
		path        string
		wantWritten Kind
		wantOf      Kind
	}{
		// Generated files take precedence in Of() over Written()
		{"go.sum", Code, Generated},
		{"tests/foo.snap", Test, Generated},
		{"docs/api.generated.md", Docs, Generated},
		{"proto/service.pb.go", Code, Generated},
		{"web/dist/app.min.js", Code, Generated},

		// Test directories
		{"test/helper.go", Test, Test},
		{"pkg/tests/integration.py", Test, Test},
		{"web/__tests__/button.tsx", Test, Test},
		{"web/__mocks__/fs.js", Test, Test},
		{"internal/search/testdata/sample.txt", Test, Test},
		{"spec/models/user.rb", Test, Test},
		{"e2e/login.ts", Test, Test},

		// Test filename conventions
		{"src/button.test.tsx", Test, Test},
		{"src/button.spec.ts", Test, Test},
		{"src/button.stories.tsx", Test, Test},
		{"src/button.story.jsx", Test, Test},
		{"internal/operr/error_test.go", Test, Test},
		{"pkg/test_parser.py", Test, Test},
		{"src/UserServiceTest.java", Test, Test},
		{"src/UserServiceTests.cs", Test, Test},

		// Edge cases that should NOT be classified as Test
		{"src/Test.java", Code, Code},
		{"src/Tests.cs", Code, Code},
		{"pkg/test_helper.go", Code, Code},

		// Docs directories
		{"doc/architecture.go", Docs, Docs},
		{"docs/design/diagram.svg", Docs, Docs},

		// Docs extensions
		{"notes.md", Docs, Docs},
		{"guide.mdx", Docs, Docs},
		{"manual.markdown", Docs, Docs},
		{"api.rst", Docs, Docs},
		{"spec.adoc", Docs, Docs},
		{"todo.org", Docs, Docs},
		{"info.TXT", Docs, Docs},

		// Docs stems (exact and hyphenated)
		{"README", Docs, Docs},
		{"README.md", Docs, Docs},
		{"README-zh.md", Docs, Docs},
		{"LICENSE", Docs, Docs},
		{"LICENSE-MIT", Docs, Docs},
		{"LICENCE", Docs, Docs},
		{"CHANGELOG", Docs, Docs},
		{"CHANGES", Docs, Docs},
		{"NOTICE", Docs, Docs},
		{"AUTHORS", Docs, Docs},
		{"CONTRIBUTING", Docs, Docs},
		{"COPYING", Docs, Docs},

		// Test precedence over Docs when both apply
		{"tests/README.md", Test, Test},

		// Regular code files
		{"app.go", Code, Code},
		{"internal/encoding/encoding.go", Code, Code},
		{"src/index.ts", Code, Code},
		{"cmd/main.rs", Code, Code},
		{"Makefile", Code, Code},
		{"scripts/verify.sh", Code, Code},
	}

	for _, tc := range cases {
		if got := Written(tc.path); got != tc.wantWritten {
			t.Errorf("Written(%q) = %v (%s), want %v (%s)", tc.path, got, Names[got], tc.wantWritten, Names[tc.wantWritten])
		}
		if got := Of(tc.path); got != tc.wantOf {
			t.Errorf("Of(%q) = %v (%s), want %v (%s)", tc.path, got, Names[got], tc.wantOf, Names[tc.wantOf])
		}
	}
}
