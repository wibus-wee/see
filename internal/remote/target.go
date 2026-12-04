// Package remote implements See's SSH remote mode, where the same See binary
// runs headless on a remote host (--remote-server) and serves filesystem,
// watching, search, Git, language-server, and task operations over a single
// multiplexed SSH stdio stream.
package remote

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Target identifies a remote project opened over SSH.
type Target struct {
	User   string // optional SSH username
	Host   string // hostname, IPv4, IPv6, or ~/.ssh/config alias
	Port   int    // optional SSH port (0 means SSH default)
	Path   string // remote POSIX path (absolute, or "~" / "~/...")
	Binary string // optional remote `see` binary override ("" uses default lookup)
}

var (
	// ErrInvalidTarget reports a malformed or unsafe remote address.
	ErrInvalidTarget = errors.New("invalid remote SSH target")
)

// IsRemoteURI reports whether s uses See's ssh:// remote workspace scheme.
func IsRemoteURI(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "ssh://")
}

// ParseTarget parses either an ssh:// URI (ssh://[user@]host[:port]/path[?bin=...])
// or SCP-style shorthand ([user@]host:/path).
func ParseTarget(raw string) (Target, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Target{}, fmt.Errorf("%w: empty target", ErrInvalidTarget)
	}
	if IsRemoteURI(s) {
		return parseSSHURI(s)
	}
	return parseShorthand(s)
}

func parseSSHURI(raw string) (Target, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, fmt.Errorf("%w: %v", ErrInvalidTarget, err)
	}
	if !strings.EqualFold(u.Scheme, "ssh") {
		return Target{}, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidTarget, u.Scheme)
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return Target{}, fmt.Errorf("%w: passwords in ssh:// URIs are not allowed; use SSH keys or ssh-agent", ErrInvalidTarget)
		}
	}
	var t Target
	if u.User != nil {
		t.User = u.User.Username()
	}
	t.Host = u.Hostname()
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return Target{}, fmt.Errorf("%w: invalid port %q", ErrInvalidTarget, portStr)
		}
		t.Port = p
	}
	t.Path = normalizeRemotePath(u.Path)
	if bin := strings.TrimSpace(u.Query().Get("bin")); bin != "" {
		t.Binary = bin
	}
	if err := t.Validate(); err != nil {
		return Target{}, err
	}
	return t, nil
}

func parseShorthand(s string) (Target, error) {
	// Support optional [ipv6]:/path or user@host:/path or user@host:port:/path.
	var user, rest string
	if at := strings.IndexByte(s, '@'); at >= 0 {
		user = s[:at]
		rest = s[at+1:]
	} else {
		rest = s
	}
	var host, remotePath string
	var port int
	if strings.HasPrefix(rest, "[") {
		end := strings.IndexByte(rest, ']')
		if end < 0 || end+1 >= len(rest) || rest[end+1] != ':' {
			return Target{}, fmt.Errorf("%w: expected [host]:/path", ErrInvalidTarget)
		}
		host = rest[1:end]
		tail := rest[end+2:]
		if p, rp, ok := splitPortAndPath(tail); ok {
			port, remotePath = p, rp
		} else {
			remotePath = tail
		}
	} else {
		colon := strings.IndexByte(rest, ':')
		if colon <= 0 {
			return Target{}, fmt.Errorf("%w: expected [user@]host:/path or ssh://[user@]host[:port]/path", ErrInvalidTarget)
		}
		host = rest[:colon]
		tail := rest[colon+1:]
		if p, rp, ok := splitPortAndPath(tail); ok {
			port, remotePath = p, rp
		} else {
			remotePath = tail
		}
	}
	t := Target{
		User: user,
		Host: host,
		Port: port,
		Path: normalizeRemotePath(remotePath),
	}
	if err := t.Validate(); err != nil {
		return Target{}, err
	}
	return t, nil
}

func splitPortAndPath(tail string) (int, string, bool) {
	colon := strings.IndexByte(tail, ':')
	if colon <= 0 {
		return 0, "", false
	}
	p, err := strconv.Atoi(tail[:colon])
	if err != nil || p < 1 || p > 65535 {
		return 0, "", false
	}
	return p, tail[colon+1:], true
}

// ParseHostAndPath constructs a Target from separate UI fields (host may be
// "user@host", "user@host:2222", "ssh://user@host[:port][/path]", etc.).
func ParseHostAndPath(hostInput, pathInput, binaryInput string) (Target, error) {
	hostInput = strings.TrimSpace(hostInput)
	pathInput = strings.TrimSpace(pathInput)
	binaryInput = strings.TrimSpace(binaryInput)
	if hostInput == "" {
		return Target{}, fmt.Errorf("%w: host is required", ErrInvalidTarget)
	}
	if IsRemoteURI(hostInput) {
		t, err := parseSSHURI(hostInput)
		if err != nil {
			return Target{}, err
		}
		if pathInput != "" {
			t.Path = normalizeRemotePath(pathInput)
		}
		if binaryInput != "" {
			t.Binary = binaryInput
		}
		if err := t.Validate(); err != nil {
			return Target{}, err
		}
		return t, nil
	}
	// If the user pasted user@host:/path into the host field and left path empty.
	if pathInput == "" && strings.Contains(hostInput, ":") {
		if t, err := parseShorthand(hostInput); err == nil {
			t.Binary = binaryInput
			if err := t.Validate(); err != nil {
				return Target{}, err
			}
			return t, nil
		}
	}
	var t Target
	t.Binary = binaryInput
	if at := strings.IndexByte(hostInput, '@'); at >= 0 {
		t.User = hostInput[:at]
		hostInput = hostInput[at+1:]
	}
	if strings.HasPrefix(hostInput, "[") {
		if end := strings.IndexByte(hostInput, ']'); end > 0 {
			t.Host = hostInput[1:end]
			rest := hostInput[end+1:]
			if strings.HasPrefix(rest, ":") {
				p, err := strconv.Atoi(rest[1:])
				if err != nil || p < 1 || p > 65535 {
					return Target{}, fmt.Errorf("%w: invalid port %q", ErrInvalidTarget, rest[1:])
				}
				t.Port = p
			} else if rest != "" {
				return Target{}, fmt.Errorf("%w: invalid host %q", ErrInvalidTarget, hostInput)
			}
		} else {
			return Target{}, fmt.Errorf("%w: unclosed IPv6 host", ErrInvalidTarget)
		}
	} else if colon := strings.LastIndexByte(hostInput, ':'); colon > 0 && strings.IndexByte(hostInput, ':') == colon {
		p, err := strconv.Atoi(hostInput[colon+1:])
		if err != nil || p < 1 || p > 65535 {
			return Target{}, fmt.Errorf("%w: invalid port %q", ErrInvalidTarget, hostInput[colon+1:])
		}
		t.Host = hostInput[:colon]
		t.Port = p
	} else {
		t.Host = hostInput
	}
	if pathInput == "" {
		pathInput = "~"
	}
	t.Path = normalizeRemotePath(pathInput)
	if err := t.Validate(); err != nil {
		return Target{}, err
	}
	return t, nil
}

func normalizeRemotePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// Preserve ~/... so the remote server can expand against its home directory.
	if p == "/~" || strings.HasPrefix(p, "/~/") {
		p = strings.TrimPrefix(p, "/")
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if p == "~" {
			return "~"
		}
		cleaned := path.Clean(strings.TrimPrefix(p, "~/"))
		if cleaned == "." {
			return "~"
		}
		return "~/" + cleaned
	}
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return p
}

// Validate checks t against malformed values and SSH option injection.
func (t Target) Validate() error {
	if t.Host == "" {
		return fmt.Errorf("%w: host is required", ErrInvalidTarget)
	}
	if !safeSSHToken(t.Host) {
		return fmt.Errorf("%w: unsafe host %q", ErrInvalidTarget, t.Host)
	}
	if t.User != "" && !safeSSHToken(t.User) {
		return fmt.Errorf("%w: unsafe user %q", ErrInvalidTarget, t.User)
	}
	if t.Port < 0 || t.Port > 65535 {
		return fmt.Errorf("%w: invalid port %d", ErrInvalidTarget, t.Port)
	}
	if t.Path == "" {
		return fmt.Errorf("%w: remote path is required", ErrInvalidTarget)
	}
	if strings.ContainsRune(t.Path, '\x00') || strings.ContainsAny(t.Path, "\r\n") {
		return fmt.Errorf("%w: invalid characters in remote path", ErrInvalidTarget)
	}
	if t.Path != "~" && !strings.HasPrefix(t.Path, "~/") && !strings.HasPrefix(t.Path, "/") {
		return fmt.Errorf("%w: remote path must be absolute or start with ~/", ErrInvalidTarget)
	}
	if t.Binary != "" && (strings.ContainsRune(t.Binary, '\x00') || strings.ContainsAny(t.Binary, "\r\n")) {
		return fmt.Errorf("%w: invalid characters in remote binary path", ErrInvalidTarget)
	}
	return nil
}

// safeSSHToken rejects leading '-' (SSH option injection), whitespace, quotes,
// NUL, control chars, and shell metacharacters.
func safeSSHToken(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '/', '\\', '\'', '"', '`', '$', ';', '&', '|', '(', ')', '<', '>', '*', '?', '!', '#':
			return false
		}
	}
	return true
}

// Destination returns the SSH destination string ([user@]host).
func (t Target) Destination() string {
	if t.User != "" {
		return t.User + "@" + t.Host
	}
	return t.Host
}

// Authority returns [user@]host[:port] for compact display.
func (t Target) Authority() string {
	host := t.Host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	if t.Port > 0 {
		host += ":" + strconv.Itoa(t.Port)
	}
	if t.User != "" {
		return t.User + "@" + host
	}
	return host
}

// URI returns the canonical ssh:// workspace URI, including any custom remote
// binary override (?bin=...) so reopening preserves how the server is launched.
func (t Target) URI() string {
	u := t.baseURL()
	if t.Binary != "" {
		q := u.Query()
		q.Set("bin", t.Binary)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// IdentityURI returns the canonical ssh://[user@]host[:port]/path identifier
// without transport-only query parameters such as ?bin=. Use this for
// workspace identity, trust scoping, session storage, and deduplication.
func (t Target) IdentityURI() string {
	return t.baseURL().String()
}

func (t Target) baseURL() *url.URL {
	u := &url.URL{
		Scheme: "ssh",
		Host:   t.Host,
	}
	if strings.Contains(t.Host, ":") {
		u.Host = "[" + t.Host + "]"
	}
	if t.Port > 0 {
		u.Host += ":" + strconv.Itoa(t.Port)
	}
	if t.User != "" {
		u.User = url.User(t.User)
	}
	if strings.HasPrefix(t.Path, "/") {
		u.Path = t.Path
	} else {
		u.Path = "/" + t.Path
	}
	return u
}

// WithPath returns a copy of t pointing at a resolved remote path.
func (t Target) WithPath(remotePath string) Target {
	t.Path = normalizeRemotePath(remotePath)
	return t
}

// DisplayName returns the remote folder's base name.
func (t Target) DisplayName() string {
	if t.Path == "" || t.Path == "/" {
		return t.Authority()
	}
	return path.Base(t.Path)
}

// ShellQuote safely single-quotes s for a POSIX remote shell command.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var (
	defaultRemotePathDirs = []string{
		"$HOME/.local/bin",
		"$HOME/bin",
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
	defaultRemoteBinaryCandidates = []string{
		"/Applications/See.app/Contents/MacOS/See",
		"/Applications/See.app/Contents/MacOS/see",
		"$HOME/Applications/See.app/Contents/MacOS/See",
		"$HOME/Applications/See.app/Contents/MacOS/see",
		"$HOME/.local/see.app/see",
	}
)

// RemoteServerCommand builds the POSIX shell command executed over SSH to start
// the remote See binary in server mode.
func RemoteServerCommand(binary string) string {
	return remoteServerCommandFor(binary, defaultRemotePathDirs, defaultRemoteBinaryCandidates)
}

func remoteServerCommandFor(binary string, pathDirs, candidatePaths []string) string {
	if binary != "" {
		clean := strings.TrimRight(binary, "/")
		if strings.HasSuffix(clean, ".app") {
			binary = clean + "/Contents/MacOS/See"
		}
		return "exec " + ShellQuote(binary) + " --remote-server"
	}
	// Non-interactive SSH shells often omit user/Homebrew bin directories and
	// macOS/Linux app bundle locations from PATH. Wrap in `exec sh -c '...'` so
	// the lookup works regardless of the remote user's login shell (sh, bash,
	// zsh, fish, tcsh).
	var b strings.Builder
	b.WriteString(`exec sh -c '`)
	if len(pathDirs) > 0 {
		b.WriteString(`PATH="`)
		b.WriteString(strings.Join(pathDirs, ":"))
		b.WriteString(`:$PATH"; `)
	}
	b.WriteString(`if command -v see >/dev/null 2>&1; then exec see --remote-server; fi; `)
	if len(candidatePaths) > 0 {
		b.WriteString(`for p in`)
		for _, p := range candidatePaths {
			b.WriteString(` "`)
			b.WriteString(p)
			b.WriteByte('"')
		}
		b.WriteString(`; do [ -x "$p" ] && exec "$p" --remote-server; done; `)
	}
	b.WriteString(`echo "see: command not found" >&2; exit 127'`)
	return b.String()
}

// SSHServerArgs returns the ssh argument list (excluding "ssh") to launch the
// headless remote server over stdio.
func (t Target) SSHServerArgs() []string {
	args := []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "ConnectTimeout=15",
	}
	if t.Port > 0 {
		args = append(args, "-p", strconv.Itoa(t.Port))
	}
	args = append(args, "--", t.Destination(), RemoteServerCommand(t.Binary))
	return args
}

// SSHInteractiveCommand returns the full argv (starting with "ssh") to open an
// interactive login shell in remoteDir inside See's embedded terminal.
func (t Target) SSHInteractiveCommand(remoteDir string) []string {
	args := []string{"ssh", "-t"}
	if t.Port > 0 {
		args = append(args, "-p", strconv.Itoa(t.Port))
	}
	args = append(args, "--", t.Destination())
	if remoteDir != "" {
		args = append(args, fmt.Sprintf(`cd %s && exec "${SHELL:-/bin/sh}" -l`, ShellQuote(remoteDir)))
	}
	return args
}
