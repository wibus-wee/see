package wakatime

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var settingName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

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
	var b strings.Builder
	b.WriteString("[settings]\n")
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	settings, keep, section := false, false, false
	for _, line := range strings.Split(string(raw), "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";") {
			continue
		}
		if strings.HasPrefix(l, "[") && !strings.HasSuffix(l, "]") {
			return "", errors.New("unsupported section header")
		}
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			name := l[1 : len(l)-1]
			if !settingName.MatchString(name) {
				return "", errors.New("unsupported WakaTime section name")
			}
			section = true
			settings = strings.EqualFold(name, "settings")
			keep = false
			continue
		}
		if !section {
			return "", errors.New("expected WakaTime section")
		}
		if !settings {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if strings.ContainsAny(l, "=:") {
				return "", errors.New("ambiguous indented INI setting")
			}
			if keep {
				b.WriteString(line + "\n")
			}
			continue
		}
		k, value, ok := strings.Cut(l, "=")
		if !ok {
			return "", errors.New("unsupported INI syntax")
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if !settingName.MatchString(k) || strings.Contains(value, `"""`) || strings.Contains(value, "```") || strings.HasSuffix(strings.TrimSpace(value), `\`) {
			return "", errors.New("ambiguous WakaTime configuration")
		}
		if k == "import_cfg" {
			return "", errors.New("imported WakaTime configuration not supported")
		}
		keep = strings.HasPrefix(k, "hide_") || k == "hidebranchnames" || k == "hideprojectnames" || k == "hidefilenames" || k == "heartbeat_rate_limit_seconds" || k == "exclude" || k == "ignore" || k == "include" || k == "api_url" || k == "exclude_unknown_project" || k == "include_only_with_project_file" || k == "offline"
		if keep {
			b.WriteString(line + "\n")
		}
	}
	f, err := os.CreateTemp(dir, "privacy-*.cfg")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(b.String())
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return f.Name(), err
}
