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
