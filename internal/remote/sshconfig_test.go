package remote

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadSSHConfigHosts(t *testing.T) {
	dir := t.TempDir()
	confD := filepath.Join(dir, "config.d")
	if err := os.MkdirAll(confD, 0o755); err != nil {
		t.Fatal(err)
	}

	// Included config with multiple hosts and Port / User / HostName.
	incContent := `
# Included hosts
Host orb-dev
    HostName 127.0.0.1
    User ubuntu
    Port 2222

Host *.ignored.internal !negated -badflag good-box
    HostName 10.0.0.5
    User ops
`
	if err := os.WriteFile(filepath.Join(confD, "01-dev.conf"), []byte(incContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Self-referencing include to verify cycle protection.
	mainPath := filepath.Join(dir, "config")
	mainContent := `
Include config.d/*.conf
Include config

Host prod-api prod-worker # inline comment
    HostName=api.example.com
    User "deploy"
    Port = 2200

# Duplicate Host entry: first-match-wins for metadata, no duplicate list entry.
Host prod-api
    HostName override.example.com
    User root
    Port 9999

Match host prod-api
    User match-user
    Port 8888

Host *
    User fallback
    ServerAliveInterval 60

Host bare-alias
`
	if err := os.WriteFile(mainPath, []byte(mainContent), 0o600); err != nil {
		t.Fatal(err)
	}

	got := LoadSSHConfigHosts(mainPath)
	want := []SSHConfigHost{
		{Alias: "orb-dev", HostName: "127.0.0.1", User: "ubuntu", Port: 2222},
		{Alias: "good-box", HostName: "10.0.0.5", User: "ops", Port: 0},
		{Alias: "prod-api", HostName: "api.example.com", User: "deploy", Port: 2200},
		{Alias: "prod-worker", HostName: "api.example.com", User: "deploy", Port: 2200},
		{Alias: "bare-alias"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadSSHConfigHosts mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	// Verify Detail() formatting.
	if d := got[0].Detail(); d != "ubuntu@127.0.0.1:2222" {
		t.Errorf("got[0].Detail() = %q, want ubuntu@127.0.0.1:2222", d)
	}
	if d := got[1].Detail(); d != "ops@10.0.0.5" {
		t.Errorf("got[1].Detail() = %q, want ops@10.0.0.5", d)
	}
	if d := got[4].Detail(); d != "" {
		t.Errorf("got[4].Detail() = %q, want empty", d)
	}
	if d := (SSHConfigHost{Alias: "dev", HostName: "dev", Port: 22}).Detail(); d != "" {
		t.Errorf("same-as-alias default port Detail() = %q, want empty", d)
	}
	if d := (SSHConfigHost{Alias: "v6", HostName: "::1", User: "root", Port: 2222}).Detail(); d != "root@[::1]:2222" {
		t.Errorf("ipv6 Detail() = %q, want root@[::1]:2222", d)
	}
}

func TestLoadSSHConfigHostsMissingFileReturnsNil(t *testing.T) {
	if got := LoadSSHConfigHosts(filepath.Join(t.TempDir(), "does-not-exist")); len(got) != 0 {
		t.Fatalf("expected empty list for missing config, got %+v", got)
	}
}

func TestLoadSSHConfigHostsTildeAndBackslashInclude(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	confD := filepath.Join(home, "conf.d")
	if err := os.MkdirAll(sshDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(confD, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confD, "unix.conf"), []byte("Host from-tilde-slash\n  HostName 10.1.0.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "win.conf"), []byte("Host from-tilde-backslash\n  HostName 10.1.0.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(sshDir, "config")
	cfg := "Include ~/conf.d/*.conf\nInclude ~\\win.conf\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadSSHConfigHosts(cfgPath, sshDir, home)
	want := []SSHConfigHost{
		{Alias: "from-tilde-slash", HostName: "10.1.0.1"},
		{Alias: "from-tilde-backslash", HostName: "10.1.0.2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadSSHConfigHosts tilde/backslash mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}
