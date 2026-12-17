package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSecretStoreRoundTripPermissionsAndDelete(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	st := NewStore(dir)

	if _, err := st.Get("ext.test", "API_TOKEN"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := st.Set("ext.test", "API_TOKEN", "sk-secret-value-123"); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get("ext.test", "API_TOKEN")
	if err != nil || got != "sk-secret-value-123" {
		t.Fatalf("got = %q err=%v", got, err)
	}

	keys, err := st.ListKeys("ext.test")
	if err != nil || len(keys) != 1 || keys[0] != "API_TOKEN" {
		t.Fatalf("ListKeys = %v, err=%v", keys, err)
	}

	if runtime.GOOS != "windows" {
		di, err := os.Stat(dir)
		if err != nil || di.Mode().Perm() != 0o700 {
			t.Fatalf("dir perm = %v err=%v, want 0700", di.Mode().Perm(), err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("file %s has non-private mode %v", e.Name(), info.Mode().Perm())
			}
		}
	}

	if err := st.Delete("ext.test", "API_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get("ext.test", "API_TOKEN"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	keys, err = st.ListKeys("ext.test")
	if err != nil || len(keys) != 0 {
		t.Fatalf("expected empty keys after delete, got %v", keys)
	}
}
