package languages

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"see/internal/proc"
)

func TestInstallTypeScriptRejectsWorkspaceBinaries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}

	t.Run("workspace bun fails closed even when external npm exists", func(t *testing.T) {
		ws := t.TempDir()
		ext := t.TempDir()
		bunMarker := filepath.Join(ws, "bun-executed")
		npmMarker := filepath.Join(ext, "npm-executed")

		writeScript(t, filepath.Join(ws, "bun"), "#!/bin/sh\necho pwned > "+bunMarker+"\n")
		writeScript(t, filepath.Join(ext, "npm"), "#!/bin/sh\necho fallback > "+npmMarker+"\n")

		t.Setenv("PATH", ws+string(os.PathListSeparator)+ext)
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")

		err := InstallTypeScript(context.Background(), dest, []string{ws})
		if !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("InstallTypeScript() err = %v, want %v", err, proc.ErrUntrustedExecutable)
		}
		if _, statErr := os.Stat(bunMarker); !os.IsNotExist(statErr) {
			t.Fatalf("workspace bun was executed: marker stat err = %v", statErr)
		}
		if _, statErr := os.Stat(npmMarker); !os.IsNotExist(statErr) {
			t.Fatalf("external npm fallback was executed: marker stat err = %v", statErr)
		}
		assertDirEmpty(t, parent)
	})

	t.Run("workspace npm is rejected", func(t *testing.T) {
		ws := t.TempDir()
		npmMarker := filepath.Join(ws, "npm-executed")
		writeScript(t, filepath.Join(ws, "npm"), "#!/bin/sh\necho pwned > "+npmMarker+"\n")

		t.Setenv("PATH", ws)
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")

		err := InstallTypeScript(context.Background(), dest, []string{ws})
		if !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("InstallTypeScript() err = %v, want %v", err, proc.ErrUntrustedExecutable)
		}
		if _, statErr := os.Stat(npmMarker); !os.IsNotExist(statErr) {
			t.Fatalf("workspace npm was executed: marker stat err = %v", statErr)
		}
		assertDirEmpty(t, parent)
	})

	t.Run("external symlink to workspace bun is rejected", func(t *testing.T) {
		ws := t.TempDir()
		aliasDir := t.TempDir()
		marker := filepath.Join(ws, "symlink-bun-executed")
		target := filepath.Join(ws, "bun")
		writeScript(t, target, "#!/bin/sh\necho pwned > "+marker+"\n")
		if err := os.Symlink(target, filepath.Join(aliasDir, "bun")); err != nil {
			t.Skip(err)
		}

		t.Setenv("PATH", aliasDir)
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")

		err := InstallTypeScript(context.Background(), dest, []string{ws})
		if !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("InstallTypeScript() via bun symlink err = %v, want %v", err, proc.ErrUntrustedExecutable)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("workspace bun symlink was executed: marker stat err = %v", statErr)
		}
		assertDirEmpty(t, parent)
	})

	t.Run("external symlink to workspace npm is rejected", func(t *testing.T) {
		ws := t.TempDir()
		aliasDir := t.TempDir()
		marker := filepath.Join(ws, "symlink-npm-executed")
		target := filepath.Join(ws, "npm")
		writeScript(t, target, "#!/bin/sh\necho pwned > "+marker+"\n")
		if err := os.Symlink(target, filepath.Join(aliasDir, "npm")); err != nil {
			t.Skip(err)
		}

		t.Setenv("PATH", aliasDir)
		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")

		err := InstallTypeScript(context.Background(), dest, []string{ws})
		if !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("InstallTypeScript() via npm symlink err = %v, want %v", err, proc.ErrUntrustedExecutable)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("workspace npm symlink was executed: marker stat err = %v", statErr)
		}
		assertDirEmpty(t, parent)
	})
}

func TestInstallTypeScriptNormalizesRelativePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}

	if os.Getenv("SEE_TEST_RELATIVE_LOOKPATH") == "1" {
		ws := t.TempDir()
		marker := filepath.Join(ws, "relative-bun-executed")
		writeScript(t, filepath.Join(ws, "bun"), "#!/bin/sh\necho pwned > "+marker+"\n")

		t.Chdir(ws)
		t.Setenv("PATH", ".")

		found, err := exec.LookPath("bun")
		if err != nil {
			t.Fatalf("exec.LookPath(bun) err = %v, want nil with GODEBUG=execerrdot=0", err)
		}
		if filepath.IsAbs(found) {
			t.Fatalf("exec.LookPath(bun) = %q, want relative path", found)
		}

		parent := t.TempDir()
		dest := filepath.Join(parent, "tsrs")

		err = InstallTypeScript(context.Background(), dest, []string{ws})
		if !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("InstallTypeScript() err = %v, want %v", err, proc.ErrUntrustedExecutable)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("relative workspace bun was executed: marker stat err = %v", statErr)
		}
		assertDirEmpty(t, parent)
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestInstallTypeScriptNormalizesRelativePath$")
	cmd.Env = append(os.Environ(), "GODEBUG=execerrdot=0", "SEE_TEST_RELATIVE_LOOKPATH=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("relative path subprocess failed: %v\n%s", err, out)
	}
}

func TestInstallTypeScriptPassesIgnoreScriptsToBun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}

	ws := t.TempDir()
	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "bun-args.txt")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + argsFile + "\n" +
		"mkdir -p node_modules/tsrs/bin\n" +
		"printf '#!/bin/sh\\n' > node_modules/tsrs/bin/tsrs\n" +
		"chmod +x node_modules/tsrs/bin/tsrs\n"
	writeScript(t, filepath.Join(binDir, "bun"), script)

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	dest := filepath.Join(t.TempDir(), "tsrs")

	if err := InstallTypeScript(context.Background(), dest, []string{ws}); err != nil {
		t.Fatalf("InstallTypeScript() err = %v", err)
	}

	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read recorded bun args: %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if !slices.Contains(args, "--ignore-scripts") {
		t.Fatalf("bun args = %q, want --ignore-scripts", args)
	}
	want := []string{"add", "--no-cache", "--ignore-scripts", "tsrs@0.20.1-ts7.1.0-beta"}
	if !slices.Equal(args, want) {
		t.Fatalf("bun args = %q, want %q", args, want)
	}
	if _, err := os.Stat(filepath.Join(dest, "node_modules", "tsrs", "bin", "tsrs")); err != nil {
		t.Fatalf("expected installed tsrs entry: %v", err)
	}
}

func writeScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("denied install created files in %s: %v, %v", dir, entries, err)
	}
}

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
		err := InstallTypeScript(ctx, "", nil)
		if err == nil || !strings.Contains(err.Error(), "cannot locate the application data folder") {
			t.Fatalf("empty dest err = %v", err)
		}
	})

	t.Run("existing destination", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "tsrs")
		if err := os.MkdirAll(dest, 0o700); err != nil {
			t.Fatal(err)
		}
		err := InstallTypeScript(ctx, dest, nil)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("existing dest err = %v", err)
		}
	})

	t.Run("missing bun and npm", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		dest := filepath.Join(t.TempDir(), "tsrs")
		err := InstallTypeScript(ctx, dest, nil)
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

		err := InstallTypeScript(ctx, dest, nil)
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

		err := InstallTypeScript(ctx, dest, nil)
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

		if err := InstallTypeScript(ctx, dest, nil); err != nil {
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

		if err := InstallTypeScript(ctx, dest, nil); err != nil {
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
