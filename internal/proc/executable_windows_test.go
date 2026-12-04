package proc

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestValidateExecutableWindows(t *testing.T) {
	root := t.TempDir()

	// An executable inside the workspace must still be denied on Windows.
	inside := filepath.Join(root, "tool.exe")
	if err := os.WriteFile(inside, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateExecutable(root, inside); !errors.Is(err, ErrUntrustedExecutable) {
		t.Fatalf("ValidateExecutable(inside) = %v, want ErrUntrustedExecutable", err)
	}

	// Missing executables must still fail with os.ErrNotExist.
	missing := filepath.Join(root, "missing.exe")
	if err := ValidateExecutable(root, missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ValidateExecutable(missing) = %v, want os.ErrNotExist", err)
	}

	// Real Go toolchain (which may live under a volume mount point like
	// C:\hostedtoolcache on CI runners) must resolve and pass validation.
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	if abs, aerr := filepath.Abs(goBin); aerr == nil {
		goBin = abs
	}
	finalPath, err := finalPathByHandle(goBin)
	if err != nil || finalPath == "" {
		t.Fatalf("finalPathByHandle(%q) = (%q, %v)", goBin, finalPath, err)
	}
	if err := ValidateExecutable(root, goBin); err != nil {
		t.Fatalf("ValidateExecutable(%q, %q) failed: %v", root, goBin, err)
	}
}
