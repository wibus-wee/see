package datadir

import (
	"encoding/json"
	"errors"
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

func TestResolveFromBothErrorsReturnsConfigError(t *testing.T) {
	cfgErr := errors.New("no config dir")
	cacheErr := errors.New("no cache dir")
	_, err := ResolveFrom(filepath.Join(t.TempDir(), "see"), "", cfgErr, "", cacheErr)
	if !errors.Is(err, cfgErr) {
		t.Fatalf("ResolveFrom err = %v, want %v", err, cfgErr)
	}
}

func TestSetForTestAndResolve(t *testing.T) {
	tmp := t.TempDir()
	first := Root{
		Portable: true,
		Base:     filepath.Join(tmp, "first"),
		Config:   filepath.Join(tmp, "first", "config"),
		Cache:    filepath.Join(tmp, "first", "cache"),
	}
	restoreFirst := SetForTest(&first)
	t.Cleanup(restoreFirst)

	// Mutating caller's struct after SetForTest must not affect Resolve.
	first.Config = filepath.Join(tmp, "mutated")
	got, err := Resolve()
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if got.Config != filepath.Join(tmp, "first", "config") || !got.Portable {
		t.Fatalf("Resolve() = %+v, want isolated first override", got)
	}

	// Nested override replaces and restores cleanly.
	second := Root{
		Portable: false,
		Config:   filepath.Join(tmp, "second", "config"),
		Cache:    filepath.Join(tmp, "second", "cache"),
	}
	restoreSecond := SetForTest(&second)
	got, err = Resolve()
	if err != nil || got != second {
		t.Fatalf("nested Resolve() = (%+v, %v), want %+v", got, err, second)
	}
	restoreSecond()

	got, err = Resolve()
	if err != nil || got.Config != filepath.Join(tmp, "first", "config") {
		t.Fatalf("after restoreSecond Resolve() = (%+v, %v), want first override", got, err)
	}

	// SetForTest(nil) falls back to live OS resolution (isolated via t.Setenv).
	fakeHome := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, fakeHome)
	}
	restoreNil := SetForTest(nil)
	live, err := Resolve()
	restoreNil()
	if err != nil {
		t.Fatalf("live Resolve() error: %v", err)
	}
	if live.Config == "" && live.Cache == "" {
		t.Fatalf("expected live Resolve() to populate Config or Cache, got %+v", live)
	}
}

func TestConfigDirCacheDirAndHostUserConfigDir(t *testing.T) {
	tmp := t.TempDir()
	populated := Root{
		Portable: true,
		Base:     tmp,
		Config:   filepath.Join(tmp, "config"),
		Cache:    filepath.Join(tmp, "cache"),
	}
	t.Cleanup(SetForTest(&populated))

	if got := ConfigDir(); got != populated.Config {
		t.Fatalf("ConfigDir() = %q, want %q", got, populated.Config)
	}
	gotCache, err := CacheDir()
	if err != nil || gotCache != populated.Cache {
		t.Fatalf("CacheDir() = (%q, %v), want (%q, nil)", gotCache, err, populated.Cache)
	}

	// Empty root returns "" for ConfigDir and error for CacheDir.
	empty := Root{}
	restoreEmpty := SetForTest(&empty)
	if got := ConfigDir(); got != "" {
		restoreEmpty()
		t.Fatalf("ConfigDir(empty) = %q, want empty", got)
	}
	if got, err := CacheDir(); err == nil || got != "" {
		restoreEmpty()
		t.Fatalf("CacheDir(empty) = (%q, %v), want empty + error", got, err)
	}
	restoreEmpty()

	// HostUserConfigDir delegates to os.UserConfigDir under isolated env.
	fakeCfg := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, fakeCfg)
	}
	wantHost, wantErr := os.UserConfigDir()
	gotHost, gotErr := HostUserConfigDir()
	if (gotErr == nil) != (wantErr == nil) || gotHost != wantHost {
		t.Fatalf("HostUserConfigDir() = (%q, %v), want (%q, %v)", gotHost, gotErr, wantHost, wantErr)
	}
}

func TestRootPathAccessors(t *testing.T) {
	tmp := t.TempDir()
	portable := Root{
		Portable: true,
		Base:     filepath.Join(tmp, "data"),
		Config:   filepath.Join(tmp, "data", "config"),
		Cache:    filepath.Join(tmp, "data", "cache"),
	}
	host := Root{
		Portable: false,
		Config:   filepath.Join(tmp, "host-cfg", "See"),
		Cache:    filepath.Join(tmp, "host-cache", "See"),
	}
	empty := Root{}

	type accessor struct {
		name         string
		fn           func(Root) string
		wantPortable string
		wantHost     string
	}
	cases := []accessor{
		{"ConfigFile", Root.ConfigFile, filepath.Join(portable.Config, "config.json"), filepath.Join(host.Config, "config.json")},
		{"StateFile", Root.StateFile, filepath.Join(portable.Config, "state.json"), filepath.Join(host.Config, "state.json")},
		{"ThemesDir", Root.ThemesDir, filepath.Join(portable.Config, "themes"), filepath.Join(host.Config, "themes")},
		{"ExtensionsDir", Root.ExtensionsDir, filepath.Join(portable.Config, "extensions"), filepath.Join(host.Config, "extensions")},
		{"SecretsDir", Root.SecretsDir, filepath.Join(portable.Config, "secrets"), filepath.Join(host.Config, "secrets")},
		{"ToolsDir", Root.ToolsDir, filepath.Join(portable.Config, "tools"), filepath.Join(host.Config, "tools")},
		{"LanguageServersDir", Root.LanguageServersDir, filepath.Join(portable.Config, "language-servers"), filepath.Join(host.Config, "language-servers")},
		{"ReviewsDir", Root.ReviewsDir, filepath.Join(portable.Config, "reviews"), filepath.Join(host.Config, "reviews")},
		{"DraftsDir", Root.DraftsDir, filepath.Join(portable.Cache, "drafts"), filepath.Join(host.Cache, "drafts")},
		{"LocalHistoryDir", Root.LocalHistoryDir, filepath.Join(portable.Cache, "localhistory"), filepath.Join(host.Cache, "localhistory")},
		{"StdinDir", Root.StdinDir, filepath.Join(portable.Cache, "stdin"), filepath.Join(host.Cache, "stdin")},
		{"AvatarsDir", Root.AvatarsDir, filepath.Join(portable.Cache, "avatars"), filepath.Join(host.Cache, "avatars")},
		{"LocksDir", Root.LocksDir, filepath.Join(portable.Cache, "locks"), filepath.Join(host.Cache, "locks")},
		{"LogsDir", Root.LogsDir, filepath.Join(portable.Cache, "logs"), filepath.Join(host.Cache, "logs")},
		{"WakaTimeDir", Root.WakaTimeDir, filepath.Join(portable.Cache, "wakatime"), filepath.Join(filepath.Dir(host.Cache), "see", "wakatime")},
	}

	for _, tc := range cases {
		if got := tc.fn(portable); got != tc.wantPortable {
			t.Errorf("%s(portable) = %q, want %q", tc.name, got, tc.wantPortable)
		}
		if got := tc.fn(host); got != tc.wantHost {
			t.Errorf("%s(host) = %q, want %q", tc.name, got, tc.wantHost)
		}
		if got := tc.fn(empty); got != "" {
			t.Errorf("%s(empty) = %q, want empty", tc.name, got)
		}
	}
}
