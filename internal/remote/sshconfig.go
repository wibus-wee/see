package remote

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SSHConfigHost describes a concrete Host alias declared in ~/.ssh/config (or
// an Included SSH config file) that can be passed directly to ssh.
type SSHConfigHost struct {
	Alias    string
	HostName string
	User     string
	Port     int
}

// Detail formats optional connection metadata (user@hostname:port) for display
// next to Alias. It returns "" when no extra detail distinguishes the host from
// its alias.
func (h SSHConfigHost) Detail() string {
	host := h.HostName
	if host == "" && h.User == "" && (h.Port == 0 || h.Port == 22) {
		return ""
	}
	if host == h.Alias && h.User == "" && (h.Port == 0 || h.Port == 22) {
		return ""
	}
	var b strings.Builder
	if h.User != "" {
		b.WriteString(h.User)
		if host != "" {
			b.WriteByte('@')
		}
	}
	if host != "" {
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			b.WriteByte('[')
			b.WriteString(host)
			b.WriteByte(']')
		} else {
			b.WriteString(host)
		}
	}
	if h.Port > 0 && h.Port != 22 {
		if b.Len() > 0 {
			b.WriteByte(':')
		} else {
			b.WriteString("port ")
		}
		b.WriteString(strconv.Itoa(h.Port))
	}
	return b.String()
}

const (
	maxSSHConfigBytes = 1 << 20 // 1 MiB per file
	maxSSHConfigDepth = 16
)

// DiscoverSSHConfigHosts reads the current user's ~/.ssh/config (following
// Include directives) and returns all concrete, valid Host aliases in order of
// first appearance. Missing or unreadable config files return an empty list.
func DiscoverSSHConfigHosts() []SSHConfigHost {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return LoadSSHConfigHosts(filepath.Join(home, ".ssh", "config"))
}

// LoadSSHConfigHosts parses the SSH config file at configPath (following
// Include directives relative to configPath's directory) and returns concrete,
// valid Host aliases in order of first appearance.
func LoadSSHConfigHosts(configPath string) []SSHConfigHost {
	home, _ := os.UserHomeDir()
	return loadSSHConfigHosts(configPath, filepath.Dir(configPath), home)
}

func loadSSHConfigHosts(configPath, baseDir, homeDir string) []SSHConfigHost {
	p := &sshConfigParser{
		baseDir: baseDir,
		homeDir: homeDir,
		visited: map[string]bool{},
		index:   map[string]int{},
	}
	p.parseFile(configPath, 0)
	return p.hosts
}

type sshConfigParser struct {
	baseDir string
	homeDir string
	visited map[string]bool
	index   map[string]int
	hosts   []SSHConfigHost
}

func (p *sshConfigParser) parseFile(filePath string, depth int) {
	if depth > maxSSHConfigDepth || filePath == "" {
		return
	}
	clean := filepath.Clean(filePath)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}
	if p.visited[clean] {
		return
	}
	p.visited[clean] = true

	f, err := os.Open(clean)
	if err != nil {
		return
	}
	defer f.Close()

	// Track active concrete host indices for the current Host block.
	var active []int
	scanner := bufio.NewScanner(io.LimitReader(f, maxSSHConfigBytes))
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(stripSSHConfigComment(scanner.Text()))
		if line == "" {
			continue
		}
		key, val, ok := splitSSHConfigDirective(line)
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "include":
			// Parse each included pattern with a clean block state so options in
			// included files do not bleed into the parent's current Host block.
			for _, pat := range splitSSHConfigTokens(val) {
				for _, match := range p.expandInclude(pat) {
					p.parseFile(match, depth+1)
				}
			}
		case "match":
			// Match opens a conditional block whose directives should not apply
			// to the preceding Host aliases.
			active = nil
		case "host":
			active = active[:0]
			for _, tok := range splitSSHConfigTokens(val) {
				if !isConcreteSSHHostAlias(tok) {
					continue
				}
				idx := p.ensureHost(tok)
				active = append(active, idx)
			}
		case "hostname":
			if v := firstSSHConfigToken(val); v != "" {
				for _, idx := range active {
					if p.hosts[idx].HostName == "" {
						p.hosts[idx].HostName = v
					}
				}
			}
		case "user":
			if v := firstSSHConfigToken(val); v != "" {
				for _, idx := range active {
					if p.hosts[idx].User == "" {
						p.hosts[idx].User = v
					}
				}
			}
		case "port":
			if v := firstSSHConfigToken(val); v != "" {
				if port, err := strconv.Atoi(v); err == nil && port >= 1 && port <= 65535 {
					for _, idx := range active {
						if p.hosts[idx].Port == 0 {
							p.hosts[idx].Port = port
						}
					}
				}
			}
		}
	}
}

func (p *sshConfigParser) ensureHost(alias string) int {
	if idx, ok := p.index[alias]; ok {
		return idx
	}
	idx := len(p.hosts)
	p.index[alias] = idx
	p.hosts = append(p.hosts, SSHConfigHost{Alias: alias})
	return idx
}

func (p *sshConfigParser) expandInclude(pattern string) []string {
	if pattern == "" {
		return nil
	}
	if pattern == "~" || strings.HasPrefix(pattern, "~/") || strings.HasPrefix(pattern, `~\`) {
		if p.homeDir == "" {
			return nil
		}
		if pattern == "~" {
			pattern = p.homeDir
		} else {
			pattern = filepath.Join(p.homeDir, pattern[2:])
		}
	} else if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(p.baseDir, pattern)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Strings(matches)
	return matches
}

// isConcreteSSHHostAlias reports whether pattern is a concrete, safe SSH Host
// alias (not a wildcard, negation, or unsafe option-like token).
func isConcreteSSHHostAlias(pattern string) bool {
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return false
	}
	if strings.ContainsAny(pattern, "*?") {
		return false
	}
	return safeSSHToken(pattern)
}

func stripSSHConfigComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#':
			if !inQuote {
				return line[:i]
			}
		}
	}
	return line
}

func splitSSHConfigDirective(line string) (key, val string, ok bool) {
	i := 0
	for i < len(line) && line[i] != ' ' && line[i] != '\t' && line[i] != '=' {
		i++
	}
	if i == 0 || i >= len(line) {
		return "", "", false
	}
	key = line[:i]
	rest := strings.TrimSpace(line[i:])
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimSpace(rest[1:])
	}
	if rest == "" {
		return "", "", false
	}
	return key, rest, true
}

func splitSSHConfigTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	hasToken := false
	flush := func() {
		if hasToken {
			out = append(out, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			inQuote = !inQuote
			hasToken = true
		case !inQuote && (c == ' ' || c == '\t'):
			flush()
		default:
			cur.WriteByte(c)
			hasToken = true
		}
	}
	flush()
	return out
}

func firstSSHConfigToken(s string) string {
	toks := splitSSHConfigTokens(s)
	if len(toks) == 0 {
		return ""
	}
	return toks[0]
}
