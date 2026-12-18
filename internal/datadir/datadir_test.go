package datadir

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePortableTakesPrecedenceOverHost(t *testing.T) {
	tmp := t.TempDir()
	exeDir := filepath.Join(tmp, "portable-app")
	dataDir := filepath.Join(exeDir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(exeDir, "see")
	if err := os.WriteFile(exePath, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	hostCfg := filepath.Join(tmp, "host-cfg")
	hostCache := filepath.Join(tmp, "host-cache")

	r, err := ResolveFrom(exePath, hostCfg, nil, hostCache, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantBase := dataDir
	if resolved, err := filepath.EvalSymlinks(dataDir); err == nil {
		wantBase = resolved
	}
	if !r.Portable || r.Base != wantBase {
		t.Fatalf("expected portable root %q, got %+v", wantBase, r)
	}
	if r.Config != filepath.Join(wantBase, "config") || r.Cache != filepath.Join(wantBase, "cache") {
		t.Fatalf("unexpected portable config/cache paths: %+v", r)
	}
	if r.DraftsDir() != filepath.Join(wantBase, "cache", "drafts") ||
		r.LocalHistoryDir() != filepath.Join(wantBase, "cache", "localhistory") ||
		r.LocksDir() != filepath.Join(wantBase, "cache", "locks") ||
		r.LogsDir() != filepath.Join(wantBase, "cache", "logs") ||
		r.WakaTimeDir() != filepath.Join(wantBase, "cache", "wakatime") {
		t.Fatalf("portable subdir escaped portable base: %+v", r)
	}
}

func TestResolveFallsBackToHostWhenNoPortableDir(t *testing.T) {
	tmp := t.TempDir()
	exePath := filepath.Join(tmp, "bin", "see")
	hostCfg := filepath.Join(tmp, "host-cfg")
	hostCache := filepath.Join(tmp, "host-cache")

	r, err := ResolveFrom(exePath, hostCfg, nil, hostCache, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Portable {
		t.Fatalf("expected non-portable mode: %+v", r)
	}
	if r.Config != filepath.Join(hostCfg, "See") || r.Cache != filepath.Join(hostCache, "See") {
		t.Fatalf("unexpected host roots: %+v", r)
	}
	if r.WakaTimeDir() != filepath.Join(hostCache, "see", "wakatime") {
		t.Fatalf("unexpected wakatime dir: %q", r.WakaTimeDir())
	}
}

func TestImportFromHostCopiesHumanConfigOnlyWithoutTouchingHost(t *testing.T) {
	tmp := t.TempDir()
	portableBase := filepath.Join(tmp, "usb", "data")
	if err := os.MkdirAll(portableBase, 0o700); err != nil {
		t.Fatal(err)
	}
	hostCfgRoot := filepath.Join(tmp, "host-cfg")
	hostSee := filepath.Join(hostCfgRoot, "See")
	if err := os.MkdirAll(filepath.Join(hostSee, "themes"), 0o700); err != nil {
		t.Fatal(err)
	}
	hostConfigJSON := `{
  "appearance": "dark",
  "editorFontSize": 15,
  "trustedWorkspaces": ["/evil/repo"],
  "approvedRuns": {"k": "sha256"},
  "recentWorkspaces": ["/work/a"]
}`
	hostConfigPath := filepath.Join(hostSee, "config.json")
	if err := os.WriteFile(hostConfigPath, []byte(hostConfigJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	hostTheme := filepath.Join(hostSee, "themes", "custom.json")
	if err := os.WriteFile(hostTheme, []byte(`{"name":"Custom","base":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	r := Root{
		Portable: true,
		Base:     portableBase,
		Config:   filepath.Join(portableBase, "config"),
		Cache:    filepath.Join(portableBase, "cache"),
	}
	if !HasHostConfigToImport(r, hostCfgRoot) {
		t.Fatal("expected HasHostConfigToImport to be true")
	}
	if err := ImportFromHost(r, hostCfgRoot); err != nil {
		t.Fatal(err)
	}
	if HasHostConfigToImport(r, hostCfgRoot) {
		t.Fatal("expected HasHostConfigToImport to become false after import")
	}

	// Host file must remain byte-for-byte untouched.
	hostAfter, err := os.ReadFile(hostConfigPath)
	if err != nil || string(hostAfter) != hostConfigJSON {
		t.Fatalf("host config was modified: err=%v", err)
	}

	// Imported config must preserve human prefs and strip state/trust/approvals.
	importedData, err := os.ReadFile(r.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	var imported map[string]any
	if err := json.Unmarshal(importedData, &imported); err != nil {
		t.Fatal(err)
	}
	if imported["appearance"] != "dark" {
		t.Fatalf("expected appearance=dark, got %v", imported["appearance"])
	}
	for _, forbidden := range []string{"trustedWorkspaces", "approvedRuns", "recentWorkspaces"} {
		if _, ok := imported[forbidden]; ok {
			t.Fatalf("forbidden state/trust field %q leaked into portable import", forbidden)
		}
	}
	themeCopied, err := os.ReadFile(filepath.Join(r.ThemesDir(), "custom.json"))
	if err != nil || string(themeCopied) != `{"name":"Custom","base":"dark"}` {
		t.Fatalf("expected theme copied cleanly, err=%v data=%q", err, themeCopied)
	}
}

func TestResolveFromStripsWindowsExtendedPrefix(t *testing.T) {
	r, err := ResolveFrom(`\\?\C:\Apps\see.exe`, `\\?\C:\Users\alice\AppData\Roaming`, nil, `\\?\UNC\nas\share\cache`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Config != filepath.Join(`C:\Users\alice\AppData\Roaming`, "See") {
		t.Fatalf("unexpected stripped Config path: %q", r.Config)
	}
	if r.Cache != filepath.Join(`\\nas\share\cache`, "See") {
		t.Fatalf("unexpected stripped UNC Cache path: %q", r.Cache)
	}
}
