package extensions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"see/internal/config"
	"see/internal/secrets"
)

func TestExtensionCapabilityGrantVersionEscalationAndRevocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	dir := t.TempDir()
	extDir := filepath.Join(dir, "extensions", "demo")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// V1: read-only command (exec only).
	v1 := `{
  "id": "ext.demo",
  "version": "1.0.0",
  "name": "Demo",
  "capabilities": ["exec"],
  "commands": [
    {"id": "greet", "title": "Greet", "command": ["echo", "hello-${input:who}"]}
  ]
}`
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}

	exts, errs := LoadDir(filepath.Join(dir, "extensions"))
	if len(errs) != 0 || len(exts) != 1 {
		t.Fatalf("LoadDir: exts=%v errs=%v", exts, errs)
	}
	ext := exts[0]

	cfg := config.Load(filepath.Join(dir, "config.json"))
	st := cfg.State()
	sec := secrets.NewStore(filepath.Join(dir, "secrets"))

	// Unapproved execution MUST be blocked.
	if _, err := RunCommand(context.Background(), st, ext, "greet", map[string]string{"who": "world"}, "", nil, sec); !errors.Is(err, ErrCapabilityNotGranted) {
		t.Fatalf("expected ErrCapabilityNotGranted before approval, got %v", err)
	}

	// Grant exec for V1.
	if err := Approve(st, ext, []Capability{CapExec}); err != nil {
		t.Fatal(err)
	}
	out, err := RunCommand(context.Background(), st, ext, "greet", map[string]string{"who": "world"}, "", nil, sec)
	if err != nil || strings.TrimSpace(out) != "hello-world" {
		t.Fatalf("RunCommand v1: out=%q err=%v", out, err)
	}

	// Upgrade to V2 adding an on_save capability -> new/upgraded capability MUST be suspended.
	v2 := `{
  "id": "ext.demo",
  "version": "2.0.0",
  "name": "Demo",
  "capabilities": ["exec", "on_save"],
  "commands": [
    {"id": "greet", "title": "Greet", "command": ["echo", "v2-${input:who}"], "onSave": true}
  ]
}`
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	ext2, err := LoadExtension(extDir)
	if err != nil {
		t.Fatal(err)
	}
	if status := Check(st, ext2, CapOnSave); status != GrantPartiallySuspended {
		t.Fatalf("expected GrantPartiallySuspended for new on_save on upgrade, got %v", status)
	}
	if _, err := RunCommand(context.Background(), st, ext2, "greet", map[string]string{"who": "world"}, "", nil, sec); !errors.Is(err, ErrGrantSuspended) {
		t.Fatalf("expected ErrGrantSuspended before re-approval, got %v", err)
	}

	// Re-approve V2 with secret key, store secret privately, then verify execution & revocation.
	v2Secrets := `{
  "id": "ext.demo",
  "version": "2.0.0",
  "name": "Demo",
  "capabilities": ["exec", "on_save", "secrets"],
  "secretKeys": ["DEMO_API_KEY"],
  "commands": [
    {"id": "check-secret", "title": "Secret", "command": ["sh", "-c", "printf '%s' \"$DEMO_API_KEY\""], "onSave": true}
  ]
}`
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(v2Secrets), 0o600); err != nil {
		t.Fatal(err)
	}
	ext3, err := LoadExtension(extDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := sec.Set("ext.demo", "DEMO_API_KEY", "secret-999"); err != nil {
		t.Fatal(err)
	}
	if err := Approve(st, ext3, []Capability{CapExec, CapOnSave, CapSecrets}); err != nil {
		t.Fatal(err)
	}
	out, err = RunCommand(context.Background(), st, ext3, "check-secret", nil, "", nil, sec)
	if err != nil || out != "secret-999" {
		t.Fatalf("expected secret passed cleanly via secrets store, got out=%q err=%v", out, err)
	}

	// Revoke single capability -> immediately blocks execution.
	if err := RevokeCapability(st, "ext.demo", CapOnSave); err != nil {
		t.Fatal(err)
	}
	if _, err := RunCommand(context.Background(), st, ext3, "check-secret", nil, "", nil, sec); !errors.Is(err, ErrGrantSuspended) {
		t.Fatalf("expected ErrGrantSuspended after revoking on_save, got %v", err)
	}
}
