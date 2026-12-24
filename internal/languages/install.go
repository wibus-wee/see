package languages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"see/internal/datadir"
	"see/internal/proc"
	"see/internal/shellpath"
)

// ManagedTypeScriptDir contains only See's TypeScript server installation.
func ManagedTypeScriptDir() string {
	r, err := datadir.Resolve()
	if err != nil {
		return ""
	}
	base := r.LanguageServersDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "tsrs")
}

func ManagedTypeScriptEntry() string {
	dir := ManagedTypeScriptDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "node_modules", "tsrs", "bin", "tsrs")
}

func ManagedTypeScriptExists() bool {
	dir := ManagedTypeScriptDir()
	if dir == "" {
		return false
	}
	_, err := os.Lstat(dir)
	return err == nil
}

func ManagedTypeScriptInstalled() bool {
	p := ManagedTypeScriptEntry()
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// InstallTypeScript stages the packages before exposing an installation.
func InstallTypeScript(ctx context.Context, dest string, roots []string) error {
	if err := shellpath.Wait(ctx); err != nil {
		return err
	}
	if dest == "" {
		return errors.New("cannot locate the application data folder")
	}
	if _, err := os.Lstat(dest); err == nil {
		return errors.New("a server installation already exists; remove it first")
	} else if !os.IsNotExist(err) {
		return err
	}
	bun, bunErr := exec.LookPath("bun")
	npm, npmErr := exec.LookPath("npm")
	if bunErr != nil && npmErr != nil {
		return errors.New("install Bun or Node.js with npm first")
	}
	exe := npm
	if bunErr == nil {
		exe = bun
	}
	if !filepath.IsAbs(exe) {
		if abs, absErr := filepath.Abs(exe); absErr == nil {
			exe = abs
		}
	}
	if err := proc.ValidateExecutableRoots(roots, exe); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".tsrs-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.WriteFile(filepath.Join(stage, "package.json"), []byte("{\"private\":true}\n"), 0600); err != nil {
		return err
	}
	var cmd *exec.Cmd
	if bunErr == nil {
		cmd = proc.CommandContext(ctx, exe, "add", "--no-cache", "--ignore-scripts", "tsrs@0.20.1-ts7.1.0-beta")
	} else {
		cmd = proc.CommandContext(ctx, exe, "install", "--no-audit", "--no-fund", "--ignore-scripts", "tsrs@0.20.1-ts7.1.0-beta")
		cmd.Env = append(os.Environ(), "npm_config_cache="+filepath.Join(stage, ".npm-cache"))
	}
	cmd.Dir = stage
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("installation failed: %s", shortOutput(string(output)))
	}
	if _, err := os.Stat(filepath.Join(stage, "node_modules", "tsrs", "bin", "tsrs")); err != nil {
		return errors.New("installation did not contain the language server")
	}

	return os.Rename(stage, dest)
}

// shortOutput is the last of a command's output, as an error says it.
func shortOutput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		s = s[:77] + "…"
	}
	return s
}
