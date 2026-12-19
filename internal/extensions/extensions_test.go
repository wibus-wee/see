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
    {"id": "check-secret", "title": "Secret", "command": ["sh", "-c", "test \"$DEMO_API_KEY\" = \"secret-999\" && printf 'len=%d' \"${#DEMO_API_KEY}\""], "onSave": true}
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
	if err != nil || out != "len=10" {
		t.Fatalf("expected secret passed cleanly via secrets store without raw echo, got out=%q err=%v", out, err)
	}

	// Revoke single capability -> immediately blocks execution.
	if err := RevokeCapability(st, "ext.demo", CapOnSave); err != nil {
		t.Fatal(err)
	}
	if _, err := RunCommand(context.Background(), st, ext3, "check-secret", nil, "", nil, sec); !errors.Is(err, ErrGrantSuspended) {
		t.Fatalf("expected ErrGrantSuspended after revoking on_save, got %v", err)
	}
}

func TestRunCommandRedactsSecretsFromOutputAndErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	dir := t.TempDir()
	extDir := filepath.Join(dir, "extensions", "demo")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}

	const (
		marker      = "MARKER_SECRET_TOKEN_1234567890"
		nonStdVal   = "nonstd-val-123"
		specEnvTok  = "ghp_0123456789abcdef"
		shortHolder = "/"
	)

	manifest := `{
  "id": "ext.demo",
  "version": "1.0.0",
  "name": "Demo",
  "capabilities": ["exec", "secrets"],
  "secretKeys": ["DEMO_API_TOKEN", "CUSTOM_FIELD", "SHORT_HOLDER"],
  "commands": [
    {
      "id": "echo-stdout",
      "title": "Echo Stdout",
      "command": ["sh", "-c", "printf 'tok=%s custom=%s env=%s path=/usr/local/bin\\n' \"$DEMO_API_TOKEN\" \"$CUSTOM_FIELD\" \"$GITHUB_TOKEN\""],
      "env": {"GITHUB_TOKEN": "` + specEnvTok + `"}
    },
    {
      "id": "fail-secret",
      "title": "Fail Secret",
      "command": ["sh", "-c", "printf 'stderr-diag=%s custom=%s\\n' \"$DEMO_API_TOKEN\" \"$CUSTOM_FIELD\" >&2; exit 1"]
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	ext, err := LoadExtension(extDir)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Load(filepath.Join(dir, "config.json"))
	st := cfg.State()
	sec := secrets.NewStore(filepath.Join(dir, "secrets"))
	if err := sec.Set("ext.demo", "DEMO_API_TOKEN", marker); err != nil {
		t.Fatal(err)
	}
	if err := sec.Set("ext.demo", "CUSTOM_FIELD", nonStdVal); err != nil {
		t.Fatal(err)
	}
	if err := sec.Set("ext.demo", "SHORT_HOLDER", shortHolder); err != nil {
		t.Fatal(err)
	}
	if err := Approve(st, ext, []Capability{CapExec, CapSecrets}); err != nil {
		t.Fatal(err)
	}

	out, err := RunCommand(context.Background(), st, ext, "echo-stdout", nil, "", nil, sec)
	if err != nil {
		t.Fatalf("echo-stdout failed unexpectedly: %v", err)
	}
	for _, secret := range []string{marker, nonStdVal, specEnvTok} {
		if strings.Contains(out, secret) {
			t.Fatalf("stdout leaked secret %q: %q", secret, out)
		}
	}
	wantStdout := "tok=<redacted> custom=<redacted> env=<redacted> path=/usr/local/bin"
	if out != wantStdout {
		t.Fatalf("unexpected redacted stdout: got %q, want %q", out, wantStdout)
	}

	failOut, runErr := RunCommand(context.Background(), st, ext, "fail-secret", nil, "", nil, sec)
	if runErr == nil {
		t.Fatal("expected fail-secret to return an error")
	}
	for _, secret := range []string{marker, nonStdVal} {
		if strings.Contains(failOut, secret) {
			t.Fatalf("failed command output leaked secret %q: %q", secret, failOut)
		}
		if strings.Contains(runErr.Error(), secret) {
			t.Fatalf("failed command error leaked secret %q: %q", secret, runErr.Error())
		}
	}
	if !strings.Contains(failOut, "stderr-diag=<redacted> custom=<redacted>") {
		t.Fatalf("redaction marker missing from failed output: %q", failOut)
	}
	if !strings.Contains(runErr.Error(), "stderr-diag=<redacted> custom=<redacted>") {
		t.Fatalf("redaction marker missing from error text: %q", runErr.Error())
	}
}
