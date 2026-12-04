package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWakaTimeCredentialLifecycle(t *testing.T) {
	p := filepath.Join(t.TempDir(), "See", "config.json")
	c := Load(p)
	t.Setenv("WAKATIME_API_KEY", "shared")
	if c.WakaTimeKey() != "" {
		t.Fatal("unexpected fallback")
	}
	if err := c.SetWakaTimeKey("  example-secret  "); err != nil {
		t.Fatal(err)
	}
	if Load(p).WakaTimeKey() != "example-secret" {
		t.Fatal("key did not survive reload")
	}
	f, err := os.Stat(filepath.Join(filepath.Dir(p), "wakatime.key"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0 {
		t.Fatal("credential is not private")
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("example-secret")) {
		t.Fatal("credential leaked to config")
	}
	for range 2 {
		if err := c.SetWakaTimeKey(" \t"); err != nil {
			t.Fatal(err)
		}
	}
	if Load(p).WakaTimeKey() != "" {
		t.Fatal("blank did not disable")
	}
}
