package languages

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShortOutput(t *testing.T) {
	if got := shortOutput("  hello world \n"); got != "hello world" {
		t.Fatalf("shortOutput trim = %q", got)
	}
	exact := strings.Repeat("a", 80)
	if got := shortOutput(exact); got != exact {
		t.Fatalf("shortOutput 80 = %q (len %d)", got, len(got))
	}
	long := "   " + strings.Repeat("b", 95) + "\n"
	got := shortOutput(long)
	want := strings.Repeat("b", 77) + "…"
	if got != want {
		t.Fatalf("shortOutput long = %q, want %q", got, want)
	}
}

func TestInstallTypeScriptErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	t.Run("empty destination", func(t *testing.T) {
		err := InstallTypeScript(ctx, "")
		if err == nil || !strings.Contains(err.Error(), "cannot locate the application data folder") {
			t.Fatalf("empty dest err = %v", err)
		}
	})

	t.Run("existing destination", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "tsrs")
		if err := os.MkdirAll(dest, 0o700); err != nil {
			t.Fatal(err)
		}
		err := InstallTypeScript(ctx, dest)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("existing dest err = %v", err)
		}
	})

	t.Run("missing bun and npm", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		dest := filepath.Join(t.TempDir(), "tsrs")
		err := InstallTypeScript(ctx, dest)
		if err == nil || !strings.Contains(err.Error(), "install Bun or Node.js with npm first") {
			t.Fatalf("missing pkg manager err = %v", err)
		}
	})

	t.Run("command failure truncates long output and cleans staging", func(t *testing.T) {
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")
		binDir := t.TempDir()
		installFakeBinary(t, binDir, "bun")

		t.Setenv("PATH", binDir)
		t.Setenv(envHelperMode, "pkg")
		t.Setenv(envPkgBehavior, "long-fail")

		err := InstallTypeScript(ctx, dest)
		if err == nil {
			t.Fatal("expected install failure")
		}
		wantPrefix := "installation failed: " + strings.Repeat("x", 77) + "…"
		if err.Error() != wantPrefix {
			t.Fatalf("err = %q, want %q", err.Error(), wantPrefix)
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("staging directory was not cleaned up: %v", entries)
		}
	})

	t.Run("missing tsrs binary in staging", func(t *testing.T) {
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")
		binDir := t.TempDir()
		installFakeBinary(t, binDir, "bun")

		t.Setenv("PATH", binDir)
		t.Setenv(envHelperMode, "pkg")
		t.Setenv(envPkgBehavior, "missing-bin")

		err := InstallTypeScript(ctx, dest)
		if err == nil || !strings.Contains(err.Error(), "did not contain the language server") {
			t.Fatalf("missing binary err = %v", err)
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("staging directory was not cleaned up: %v", entries)
		}
	})
}

func TestInstallTypeScriptSuccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	t.Run("bun atomic rename", func(t *testing.T) {
		parent := t.TempDir()
		dest := filepath.Join(parent, "nested", "tsrs")
		binDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "bun-install.json")
		installFakeBinary(t, binDir, "bun")

		t.Setenv("PATH", binDir)
		t.Setenv(envHelperMode, "pkg")
		t.Setenv(envPkgBehavior, "ok")
		t.Setenv(envHelperRecord, recordPath)

		if err := InstallTypeScript(ctx, dest); err != nil {
			t.Fatalf("InstallTypeScript(bun) failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, "node_modules", "tsrs", "bin", "tsrs")); err != nil {
			t.Fatalf("installed tsrs binary missing: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, "package.json")); err != nil {
			t.Fatalf("package.json missing: %v", err)
		}
		entries, err := os.ReadDir(filepath.Dir(dest))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "tsrs" {
			t.Fatalf("unexpected entries in install parent: %v", entries)
		}
		rec := readHelperRecord(t, recordPath)
		if len(rec.Args) < 4 || rec.Args[1] != "add" || rec.Args[2] != "--no-cache" {
			t.Fatalf("unexpected bun args: %v", rec.Args)
		}
	})

	t.Run("npm fallback atomic rename", func(t *testing.T) {
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")
		binDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "npm-install.json")
		installFakeBinary(t, binDir, "npm")

		t.Setenv("PATH", binDir)
		t.Setenv(envHelperMode, "pkg")
		t.Setenv(envPkgBehavior, "ok")
		t.Setenv(envHelperRecord, recordPath)

		if err := InstallTypeScript(ctx, dest); err != nil {
			t.Fatalf("InstallTypeScript(npm) failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, "node_modules", "tsrs", "bin", "tsrs")); err != nil {
			t.Fatalf("installed tsrs binary missing: %v", err)
		}
		rec := readHelperRecord(t, recordPath)
		if len(rec.Args) < 6 || rec.Args[1] != "install" || rec.Args[4] != "--ignore-scripts" {
			t.Fatalf("unexpected npm args: %v", rec.Args)
		}
		if !strings.HasSuffix(rec.Env["npm_config_cache"], ".npm-cache") {
			t.Fatalf("npm_config_cache = %q", rec.Env["npm_config_cache"])
		}
	})
}
