package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverZeroExecAndManifestDigestAndSanitization(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo\n"), 0o600)
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"build":"vite build","dev":"vite"}}`), 0o600)
	_ = os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\nname=\"demo\"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(root, "Makefile"), []byte("all:\n\techo Evil\n\ntest-unit:\n\t./evil.sh\n"), 0o600)
	_ = os.WriteFile(filepath.Join(root, "pyproject.toml"), []byte("[project.scripts]\ncli = \"app:main\"\n"), 0o600)

	// Evil script in repo MUST NEVER execute during discovery
	evilFlag := filepath.Join(root, "RAN_ON_DISCOVER")
	_ = os.WriteFile(filepath.Join(root, "evil.sh"), []byte("#!/bin/sh\ntouch "+evilFlag+"\n"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "build.rs"), []byte("fn main() { panic!(\"should not run\"); }\n"), 0o600)

	_ = os.MkdirAll(filepath.Join(root, ".see"), 0o755)
	_ = os.WriteFile(filepath.Join(root, ".see", "run.json"), []byte(`{
		"tasks": [{
			"name": "deploy\u001b[31m\u202Eprod",
			"command": "echo",
			"args": ["hello"],
			"env": {"ENV":"prod"}
		}]
	}`), 0o600)

	res, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(evilFlag); statErr == nil {
		t.Fatal("discovery executed repository command/script!")
	}

	var sources []TaskSource
	var seenRunTask DiscoveredTask
	for _, task := range res.Tasks {
		sources = append(sources, task.Source)
		if task.Source == SourceManifest {
			seenRunTask = task
		}
	}
	joined := ""
	for _, s := range sources {
		joined += string(s) + "|"
	}
	for _, want := range []TaskSource{SourceManifest, SourceGo, SourceNode, SourceRust, SourceMake, SourcePython} {
		if !strings.Contains(joined, string(want)) {
			t.Fatalf("missing ecosystem %q in discovered sources: %v", want, sources)
		}
	}
	if !seenRunTask.RequiresApproval || seenRunTask.Digest == "" {
		t.Fatalf("expected run.json task with SHA-256 digest & approval flag, got %+v", seenRunTask)
	}
	if strings.Contains(seenRunTask.Name, "\x1b") || strings.ContainsRune(seenRunTask.Name, '\u202e') {
		t.Fatalf("display name was not sanitized against ANSI/bidi control sequences: %q", seenRunTask.Name)
	}
}

func TestShellQuotingAndOutputLocations(t *testing.T) {
	if got := QuoteArg(ShellPOSIX, "a'b $VAR"); got != `'a'\''b $VAR'` {
		t.Fatalf("unexpected POSIX quote: %s", got)
	}
	if got := QuoteArg(ShellFish, `a\'b`); got != `'a\\\'b'` {
		t.Fatalf("unexpected fish quote: %s", got)
	}
	if got := QuoteArg(ShellPwsh, "a'b"); got != `'a''b'` {
		t.Fatalf("unexpected pwsh quote: %s", got)
	}
	if got := QuoteArg(ShellCmd, `100% "hi"`); got != `"100%% \"hi\""` {
		t.Fatalf("unexpected cmd quote: %s", got)
	}

	p, l, c, ok := ParseOutputLocation("/ws", " --> src/main.rs:12:5")
	if !ok || filepath.ToSlash(p) != "/ws/src/main.rs" || l != 11 || c != 4 {
		t.Fatalf("unexpected Rust diagnostic parse: %s %d:%d ok=%v", p, l, c, ok)
	}
	p2, l2, _, ok2 := ParseOutputLocation("/ws", `  File "app.py", line 9`)
	if !ok2 || filepath.ToSlash(p2) != "/ws/app.py" || l2 != 8 {
		t.Fatalf("unexpected Python diagnostic parse: %s %d ok=%v", p2, l2, ok2)
	}
}
