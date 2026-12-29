package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"see/internal/proc"
)

// ErrGHNotFound reports that the gh executable could not be found on PATH.
var ErrGHNotFound = errors.New("GitHub CLI (gh) is not installed or not on PATH")

// NotAuthenticatedError reports that gh has no valid token for Host.
type NotAuthenticatedError struct {
	Host  string
	Cause string
}

func (e *NotAuthenticatedError) Error() string {
	host := e.Host
	if host == "" {
		host = "github.com"
	}
	if e.Cause != "" {
		return fmt.Sprintf("gh is not authenticated for %s: %s", host, e.Cause)
	}
	return fmt.Sprintf("gh is not authenticated for %s", host)
}

// LoginCommand returns the shell command a user can run to authenticate gh for Host.
func (e *NotAuthenticatedError) LoginCommand() string {
	host := e.Host
	if host == "" || host == "github.com" {
		return "gh auth login"
	}
	return "gh auth login --hostname " + host
}

// TokenProvider supplies ephemeral, in-memory GitHub authentication tokens per host.
// Implementations MUST NOT persist tokens to disk or log them.
type TokenProvider interface {
	Token(ctx context.Context, host string) (string, error)
	Invalidate(host string)
	Clear()
}

type tokenCall struct {
	done  chan struct{}
	token string
	err   error
}

// GHTokenProvider reads GitHub tokens on demand from `gh auth token --hostname <host>`
// and keeps them strictly in memory per host.
type GHTokenProvider struct {
	workspaceDir string
	lookPath     func(file string) (string, error)
	validateExec func(workspaceDir, execPath string) error
	baseEnv      func() []string

	mu       sync.Mutex
	tokens   map[string][]byte
	inflight map[string]*tokenCall
}

// NewGHTokenProvider returns a zero-persistence TokenProvider backed by the local gh CLI.
// workspaceDir is used for Policy A executable containment checks so a workspace-planted
// gh binary can never be executed.
func NewGHTokenProvider(workspaceDir string) *GHTokenProvider {
	return &GHTokenProvider{
		workspaceDir: workspaceDir,
		lookPath:     exec.LookPath,
		validateExec: proc.ValidateExecutable,
		baseEnv:      os.Environ,
		tokens:       make(map[string][]byte),
		inflight:     make(map[string]*tokenCall),
	}
}

// Token returns the cached in-memory token for host, fetching it via `gh auth token`
// on first access or after Invalidate.
func (p *GHTokenProvider) Token(ctx context.Context, host string) (string, error) {
	normHost, err := NormalizeHost(host)
	if err != nil {
		return "", err
	}

	p.mu.Lock()
	if cached, ok := p.tokens[normHost]; ok && len(cached) > 0 {
		tok := string(cached)
		p.mu.Unlock()
		return tok, nil
	}
	if call, ok := p.inflight[normHost]; ok {
		p.mu.Unlock()
		select {
		case <-call.done:
			return call.token, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &tokenCall{done: make(chan struct{})}
	p.inflight[normHost] = call
	p.mu.Unlock()

	tok, err := p.fetchToken(ctx, normHost)

	p.mu.Lock()
	if err == nil && tok != "" {
		buf := []byte(tok)
		if prev, ok := p.tokens[normHost]; ok {
			clear(prev)
		}
		p.tokens[normHost] = buf
	}
	call.token = tok
	call.err = err
	delete(p.inflight, normHost)
	close(call.done)
	p.mu.Unlock()

	return tok, err
}

// Invalidate removes and zeroes the cached token for host.
func (p *GHTokenProvider) Invalidate(host string) {
	normHost, err := NormalizeHost(host)
	if err != nil {
		return
	}
	p.mu.Lock()
	if prev, ok := p.tokens[normHost]; ok {
		clear(prev)
		delete(p.tokens, normHost)
	}
	p.mu.Unlock()
}

// Clear removes and zeroes all cached tokens in memory.
func (p *GHTokenProvider) Clear() {
	p.mu.Lock()
	for k, v := range p.tokens {
		clear(v)
		delete(p.tokens, k)
	}
	p.mu.Unlock()
}

// sanitizedGHEnv builds the environment for `gh auth token --hostname <host>`.
// For non-github.com hosts, ambient GH_TOKEN/GITHUB_TOKEN variables are stripped
// unless GH_HOST explicitly matches host, preventing an untrusted .git/config
// remote or pasted URL from exfiltrating the user's github.com token.
func sanitizedGHEnv(base []string, normHost string) []string {
	ghHost := ""
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == "GH_HOST" {
			ghHost = strings.ToLower(strings.TrimSpace(v))
			break
		}
	}
	allowAmbientDotCom := normHost == "github.com" || (ghHost != "" && ghHost == normHost)
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == "GH_PROMPT_DISABLED" {
			continue
		}
		if !allowAmbientDotCom && (k == "GH_TOKEN" || k == "GITHUB_TOKEN") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GH_PROMPT_DISABLED=1")
	return env
}

func (p *GHTokenProvider) fetchToken(ctx context.Context, normHost string) (string, error) {
	lookPath := p.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	ghPath, err := lookPath("gh")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGHNotFound
		}
		return "", fmt.Errorf("locate gh: %w", err)
	}
	validateExec := p.validateExec
	if validateExec == nil {
		validateExec = proc.ValidateExecutable
	}
	if err := validateExec(p.workspaceDir, ghPath); err != nil {
		return "", err
	}

	baseEnv := p.baseEnv
	if baseEnv == nil {
		baseEnv = os.Environ
	}
	env := sanitizedGHEnv(baseEnv(), normHost)

	cmd := proc.CommandContext(ctx, ghPath, "auth", "token", "--hostname", normHost)
	cmd.Env = env
	var stdout boundedBuffer
	stdout.limit = 4096
	stderr := proc.NewTail(4096, env)
	cmd.Stdout = &stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(proc.RedactText(stderr.String(), env))
		return "", &NotAuthenticatedError{Host: normHost, Cause: msg}
	}
	if stdout.overflow {
		return "", fmt.Errorf("gh auth token output exceeded limit")
	}
	tok := strings.TrimSpace(string(stdout.buf))
	clear(stdout.buf)
	if tok == "" || strings.ContainsAny(tok, "\r\n") {
		return "", &NotAuthenticatedError{Host: normHost, Cause: "empty or malformed token"}
	}
	return tok, nil
}

type boundedBuffer struct {
	buf      []byte
	limit    int
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	rem := b.limit - len(b.buf)
	if n > rem {
		if rem > 0 {
			b.buf = append(b.buf, p[:rem]...)
		}
		b.overflow = true
		return n, nil
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

// scrubToken removes exact token occurrences and standard secret patterns from s.
func scrubToken(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "<redacted>")
	}
	return proc.RedactText(s, nil)
}

// Ensure bytes is referenced cleanly if needed in future helpers.
var _ = bytes.NewReader
