package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func environmentValue(env []string, key string) string {
	prefix := key + "="
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			return strings.TrimPrefix(item, prefix)
		}
	}
	return ""
}

func TestIsolatedEnvironmentKeepsXAuthorityByReference(t *testing.T) {
	hostHome := t.TempDir()
	xauthority := filepath.Join(hostHome, ".Xauthority")
	if err := os.WriteFile(xauthority, []byte("cookie"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", hostHome)
	t.Setenv("XAUTHORITY", "")

	isolatedHome := filepath.Join(t.TempDir(), "home")
	env := environment(ProcessSpec{Socket: "tcp:127.0.0.1:1"}, isolatedHome)
	if got := environmentValue(env, "HOME"); got != isolatedHome {
		t.Fatalf("HOME = %q, want %q", got, isolatedHome)
	}
	if got := environmentValue(env, "XAUTHORITY"); got != xauthority {
		t.Fatalf("XAUTHORITY = %q, want %q", got, xauthority)
	}
	if got := environmentValue(env, "MYGO_AUTOMATION"); got != "tcp:127.0.0.1:1" {
		t.Fatalf("MYGO_AUTOMATION = %q", got)
	}
}
