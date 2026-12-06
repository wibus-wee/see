package wakatime

import (
	"bytes"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gopkg.in/ini.v1"
)

var cliINI = ini.LoadOptions{AllowPythonMultilineValues: true}

// sharedSettingNames are the ~/.wakatime.cfg settings the CLI may keep using:
// privacy rules and network configuration. Credentials and anything that
// retargets heartbeats per project are never copied, and project override
// sections are dropped entirely.
var sharedSettingNames = map[string]bool{
	"hide_branch_names": true, "hide_branchnames": true, "hidebranchnames": true,
	"hide_dependencies":  true,
	"hide_project_names": true, "hide_projectnames": true, "hideprojectnames": true,
	"hide_file_names": true, "hide_filenames": true, "hidefilenames": true,
	"hide_project_folder":            true,
	"heartbeat_rate_limit_seconds":   true,
	"exclude":                        true,
	"ignore":                         true,
	"include":                        true,
	"api_url":                        true,
	"proxy":                          true,
	"exclude_unknown_project":        true,
	"include_only_with_project_file": true,
	"offline":                        true,
}

// sharedSettings reads the [settings] of ~/.wakatime.cfg that See forwards to
// the CLI. It fails closed on anything ambiguous or unsupported, since the
// file can redirect where heartbeats — file paths of private work — go.
func sharedSettings() (map[string]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if h := os.Getenv("WAKATIME_HOME"); h != "" {
		home = strings.Replace(h, "~/", home+"/", 1)
		if !filepath.IsAbs(home) {
			return nil, errors.New("invalid WakaTime home")
		}
	}
	raw, err := os.ReadFile(filepath.Join(home, ".wakatime.cfg"))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return nil, errors.New("unsupported WakaTime configuration encoding")
	}
	src, err := ini.LoadSources(cliINI, raw)
	if err != nil {
		return nil, err
	}
	want := map[string]string{}
	for _, sec := range src.Sections() {
		for _, key := range sec.Keys() {
			name := strings.ToLower(key.Name())
			if name == "settings.import_cfg" || (strings.EqualFold(sec.Name(), "settings") && name == "import_cfg") {
				if key.String() != "" {
					return nil, errors.New("imported WakaTime configuration not supported")
				}
				continue
			}
			if !strings.EqualFold(sec.Name(), "settings") || !sharedSettingNames[name] {
				continue
			}
			v := key.String()
			if _, exists := want[name]; exists {
				return nil, errors.New("ambiguous duplicate WakaTime setting")
			}
			want[name] = v
		}
	}
	return want, nil
}

// UserAPIURL answers the api_url of ~/.wakatime.cfg when it names a valid
// HTTP(S) server, as for users of a Wakapi instance. An unreadable or
// ambiguous configuration falls back to the default rather than blocking
// validation.
func UserAPIURL() string {
	settings, err := sharedSettings()
	if err != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(settings["api_url"]))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}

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
	want, err := sharedSettings()
	if err != nil {
		return "", err
	}
	out := ini.Empty(cliINI)
	settings, err := out.NewSection("settings")
	if err != nil {
		return "", err
	}
	for name, v := range want {
		settings.Key(name).SetValue(v)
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
