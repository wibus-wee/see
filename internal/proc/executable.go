package proc

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"see/internal/operr"
	"see/internal/workspace"
)

var ErrUntrustedExecutable = errors.New("workspace executable denied")

// ValidateExecutable checks a resolved launch candidate, including
// symlink targets. Comparison is by the disk's own spelling of what
// exists: EvalSymlinks resolves links but not the volume's case or
// Unicode normalization, so on a case-insensitive file system a wrongly
// cased path into the workspace names the workspace's bytes while
// differing lexically — denying only the exact spelling would execute
// the same executable through its variant.
// ValidateExecutable checks a launch candidate against a single workspace root.
func ValidateExecutable(root, executable string) error {
	if root == "" {
		return ValidateExecutableRoots(nil, executable)
	}
	return ValidateExecutableRoots([]string{root}, executable)
}

// ValidateExecutableRoots checks a resolved launch candidate (including symlinks
// and filesystem case/Unicode spellings) against every root under Policy A: any
// executable resolving inside any workspace root is permanently denied.
func ValidateExecutableRoots(roots []string, executable string) error {
	if !filepath.IsAbs(executable) {
		return operr.New(operr.InvalidInput, operr.Permanent, errors.New("expected absolute executable path"))
	}
	real, err := filepath.EvalSymlinks(executable)
	if err != nil {
		if runtime.GOOS == "windows" {
			if fi, statErr := os.Stat(executable); statErr == nil && fi.Mode().IsRegular() {
				real = filepath.Clean(executable)
				err = nil
			}
		}
		if err != nil {
			return operr.Classify(err)
		}
	}
	real = workspace.DiskSpelling(real)
	spelled := workspace.DiskSpelling(executable)
	for _, root := range roots {
		if root == "" {
			continue
		}
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		resolved, err := filepath.EvalSymlinks(absRoot)
		if err != nil {
			if runtime.GOOS == "windows" {
				if fi, statErr := os.Stat(absRoot); statErr == nil && fi.IsDir() {
					resolved = filepath.Clean(absRoot)
					err = nil
				}
			}
			if err != nil {
				return err
			}
		}
		absRoot = workspace.DiskSpelling(absRoot)
		resolved = workspace.DiskSpelling(resolved)
		if workspace.Within(absRoot, spelled) || workspace.Within(resolved, real) || workspace.Within(absRoot, real) || workspace.Within(resolved, spelled) {
			return operr.New(operr.PermissionDenied, operr.Permanent, ErrUntrustedExecutable)
		}
	}
	return nil
}
