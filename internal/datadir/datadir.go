// Package datadir resolves See's configuration, state, and cache directories,
// confining all writes inside an adjacent portable data directory when present.
package datadir

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"see/internal/atomicfile"
	"see/internal/workspace"
)

// Root describes the resolved configuration and cache directories.
type Root struct {
	Portable bool
	Base     string // empty unless Portable
	Config   string
	Cache    string
}

var (
	testMu       sync.RWMutex
	testOverride *Root
)

// SetForTest overrides Resolve for the duration of a test and returns a restore function.
func SetForTest(r *Root) func() {
	testMu.Lock()
	prev := testOverride
	if r != nil {
		cp := *r
		testOverride = &cp
	} else {
		testOverride = nil
	}
	testMu.Unlock()
	return func() {
		testMu.Lock()
		testOverride = prev
		testMu.Unlock()
	}
}

// Resolve returns the active directory layout, checking for a portable data
// directory beside the executable before reading OS user directories.
func Resolve() (Root, error) {
	testMu.RLock()
	ov := testOverride
	testMu.RUnlock()
	if ov != nil {
		return *ov, nil
	}
	exe, _ := os.Executable()
	cfgDir, cfgErr := os.UserConfigDir()
	cacheDir, cacheErr := os.UserCacheDir()
	return ResolveFrom(exe, cfgDir, cfgErr, cacheDir, cacheErr)
}

// ResolveFrom resolves directories using explicit executable and OS fallback locations.
func ResolveFrom(exePath, userConfigDir string, cfgErr error, userCacheDir string, cacheErr error) (Root, error) {
	exePath = workspace.StripWindowsExtendedPrefix(exePath)
	userConfigDir = workspace.StripWindowsExtendedPrefix(userConfigDir)
	userCacheDir = workspace.StripWindowsExtendedPrefix(userCacheDir)
	if base := findPortableBase(exePath); base != "" {
		base = workspace.StripWindowsExtendedPrefix(base)
		return Root{
			Portable: true,
			Base:     base,
			Config:   filepath.Join(base, "config"),
			Cache:    filepath.Join(base, "cache"),
		}, nil
	}
	if cfgErr != nil && cacheErr != nil {
		return Root{}, cfgErr
	}
	var cfgRoot, cacheRoot string
	if cfgErr == nil && userConfigDir != "" {
		cfgRoot = filepath.Join(userConfigDir, "See")
	}
	if cacheErr == nil && userCacheDir != "" {
		cacheRoot = filepath.Join(userCacheDir, "See")
	}
	return Root{
		Portable: false,
		Config:   cfgRoot,
		Cache:    cacheRoot,
	}, nil
}

func findPortableBase(exePath string) string {
	exePath = workspace.StripWindowsExtendedPrefix(exePath)
	if exePath == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = workspace.StripWindowsExtendedPrefix(resolved)
	}
	exeDir := filepath.Dir(exePath)
	candidates := []string{filepath.Join(exeDir, "data")}
	if runtime.GOOS == "darwin" {
		// Allow <bundle-parent>/data beside See.app as well as beside the inner binary.
		bundleDir := filepath.Clean(filepath.Join(exeDir, "..", ".."))
		if strings.EqualFold(filepath.Ext(bundleDir), ".app") {
			candidates = append(candidates, filepath.Join(filepath.Dir(bundleDir), "data"))
		}
	}
	for _, cand := range candidates {
		fi, err := os.Stat(cand)
		if err == nil && fi.IsDir() {
			return cand
		}
	}
	return ""
}

func (r Root) ConfigFile() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "config.json")
}

func (r Root) StateFile() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "state.json")
}

func (r Root) ThemesDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "themes")
}

func (r Root) ExtensionsDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "extensions")
}

func (r Root) SecretsDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "secrets")
}

func (r Root) ToolsDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "tools")
}

func (r Root) LanguageServersDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "language-servers")
}

func (r Root) ReviewsDir() string {
	if r.Config == "" {
		return ""
	}
	return filepath.Join(r.Config, "reviews")
}

func (r Root) DraftsDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "drafts")
}

func (r Root) LocalHistoryDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "localhistory")
}

func (r Root) StdinDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "stdin")
}

func (r Root) AvatarsDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "avatars")
}

func (r Root) LocksDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "locks")
}

func (r Root) LogsDir() string {
	if r.Cache == "" {
		return ""
	}
	return filepath.Join(r.Cache, "logs")
}

func (r Root) WakaTimeDir() string {
	if r.Cache == "" {
		return ""
	}
	if r.Portable {
		return filepath.Join(r.Cache, "wakatime")
	}
	return filepath.Join(filepath.Dir(r.Cache), "see", "wakatime")
}

// ConfigDir returns the active configuration directory or "".
func ConfigDir() string {
	r, err := Resolve()
	if err != nil {
		return ""
	}
	return r.Config
}

// CacheDir returns the active cache directory or "".
func CacheDir() (string, error) {
	r, err := Resolve()
	if err != nil {
		return "", err
	}
	if r.Cache == "" {
		return "", errors.New("cannot locate cache directory")
	}
	return r.Cache, nil
}

// HostUserConfigDir returns the host OS user configuration directory.
func HostUserConfigDir() (string, error) {
	return os.UserConfigDir()
}

// HasHostConfigToImport reports whether portable mode is active with an empty
// portable configuration while a host configuration exists to copy from.
func HasHostConfigToImport(r Root, userConfigDir string) bool {
	if !r.Portable || r.Config == "" || userConfigDir == "" {
		return false
	}
	if _, err := os.Stat(r.ConfigFile()); err == nil {
		return false
	}
	hostCfg := filepath.Join(userConfigDir, "See", "config.json")
	fi, err := os.Stat(hostCfg)
	return err == nil && fi.Mode().IsRegular()
}

// machineStateJSONKeys are stripped during host-to-portable config import so
// machine-specific trust, approvals, and sessions never migrate silently.
var machineStateJSONKeys = map[string]bool{
	"lastWorkspace":     true,
	"recentWorkspaces":  true,
	"trustedWorkspaces": true,
	"workspaceSessions": true,
	"pinnedEntries":     true,
	"approvedRuns":      true,
	"approvedLSP":       true,
	"extensionGrants":   true,
	"modalState":        true,
	"termEnvConsent":    true,
	"lastVersion":       true,
	"onboardingDone":    true,
}

// ImportFromHost performs a safe one-way copy of human configuration and custom
// themes from the host configuration directory into the portable directory.
// Host files are never modified or deleted.
func ImportFromHost(r Root, userConfigDir string) error {
	if !r.Portable || r.Config == "" {
		return errors.New("portable mode is not active")
	}
	if userConfigDir == "" {
		return errors.New("host configuration directory is empty")
	}
	hostDir := filepath.Join(userConfigDir, "See")
	hostCfg := filepath.Join(hostDir, "config.json")
	data, err := os.ReadFile(hostCfg)
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return errors.New("host config.json is not a valid JSON object")
	}
	for k := range machineStateJSONKeys {
		delete(raw, k)
	}
	clean, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Config, 0o700); err != nil {
		return err
	}
	if err := atomicfile.WriteFilePerm(r.ConfigFile(), 0o600, func(w io.Writer) error {
		_, err := w.Write(clean)
		return err
	}); err != nil {
		return err
	}

	// Copy non-symlink .json themes up to a 16 MiB safety cap.
	hostThemes := filepath.Join(hostDir, "themes")
	entries, err := os.ReadDir(hostThemes)
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(r.ThemesDir(), 0o700); err != nil {
		return err
	}
	var copied int64
	const maxImportThemeBytes = 16 << 20
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		src := filepath.Join(hostThemes, entry.Name())
		fi, err := os.Lstat(src)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxImportThemeBytes || copied+fi.Size() > maxImportThemeBytes {
			continue
		}
		themeData, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		copied += int64(len(themeData))
		dst := filepath.Join(r.ThemesDir(), filepath.Base(entry.Name()))
		if err := atomicfile.WriteFilePerm(dst, 0o600, func(w io.Writer) error {
			_, err := w.Write(themeData)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}
