package wakatime

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gopkg.in/ini.v1"
)

var cliINI = ini.LoadOptions{AllowPythonMultilineValues: true}

// Project config can override both the API key and its destination. The pinned
// CLI has no switch to disable that lookup, so don't report such entities.
func privacyConfig(dir, path string) (string, error) {
	for p := filepath.Dir(path); ; p = filepath.Dir(p) {
		st, err := os.Stat(filepath.Join(p, ".wakatime"))
		if err == nil && !st.IsDir() {
			return "", errors.New("project configuration present")
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if h := os.Getenv("WAKATIME_HOME"); h != "" {
		home = strings.Replace(h, "~/", home+"/", 1)
		if !filepath.IsAbs(home) {
			return "", errors.New("invalid WakaTime home")
		}
	}
	raw, err := os.ReadFile(filepath.Join(home, ".wakatime.cfg"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return "", errors.New("unsupported WakaTime configuration encoding")
	}
	src, err := ini.LoadSources(cliINI, raw)
	if err != nil {
		return "", err
	}
	out := ini.Empty(cliINI)
	settings, err := out.NewSection("settings")
	if err != nil {
		return "", err
	}
	want := map[string]string{}
	for _, sec := range src.Sections() {
		for _, key := range sec.Keys() {
			name := strings.ToLower(key.Name())
			if name == "settings.import_cfg" || (strings.EqualFold(sec.Name(), "settings") && name == "import_cfg") {
				if key.String() != "" {
					return "", errors.New("imported WakaTime configuration not supported")
				}
				continue
			}
			if !strings.EqualFold(sec.Name(), "settings") {
				continue
			}
			switch name {
			case "hide_branch_names", "hide_branchnames", "hidebranchnames", "hide_dependencies", "hide_project_names", "hide_projectnames", "hideprojectnames", "hide_file_names", "hide_filenames", "hidefilenames", "hide_project_folder", "heartbeat_rate_limit_seconds", "exclude", "ignore", "include", "api_url", "exclude_unknown_project", "include_only_with_project_file", "offline":
				v := key.String()
				if _, exists := want[name]; exists {
					return "", errors.New("ambiguous duplicate WakaTime setting")
				}
				want[name] = v
				settings.Key(name).SetValue(v)
			}
		}
	}
	var b bytes.Buffer
	if _, err := out.WriteTo(&b); err != nil {
		return "", err
	}
	// INI quoting must round-trip even for multiline regexes; never emit a
	// changed privacy rule or a value that decodes as an additional setting.
	check, err := ini.LoadSources(cliINI, b.Bytes())
	if err != nil || len(check.Sections()) != 2 || len(check.Section(ini.DefaultSection).Keys()) != 0 || !maps.Equal(check.Section("settings").KeysHash(), want) {
		return "", errors.New("cannot preserve WakaTime privacy settings")
	}
	f, err := os.CreateTemp(dir, "privacy-*.cfg")
	if err != nil {
		return "", err
	}
	_, err = f.Write(b.Bytes())
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return f.Name(), err
}
