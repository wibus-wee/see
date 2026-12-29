package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubTokens struct {
	mu          sync.Mutex
	tokens      []string
	calls       int
	invalidated []string
	cleared     bool
}

func (s *stubTokens) Token(_ context.Context, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.calls
	s.calls++
	if idx >= len(s.tokens) {
		return s.tokens[len(s.tokens)-1], nil
	}
	return s.tokens[idx], nil
}

func (s *stubTokens) Invalidate(host string) {
	s.mu.Lock()
	s.invalidated = append(s.invalidated, host)
	s.mu.Unlock()
}

func (s *stubTokens) Clear() {
	s.mu.Lock()
	s.cleared = true
	s.mu.Unlock()
}

func TestParseRepoURLAndPRURL(t *testing.T) {
	repo, err := ParseRepoURL("git@github.com:wibus-wee/see.git")
	if err != nil || repo != (RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}) {
		t.Fatalf("ParseRepoURL ssh = %+v, %v", repo, err)
	}
	repo, err = ParseRepoURL("https://ghe.corp.internal/Platform/Core.git")
	if err != nil || repo != (RepoRef{Host: "ghe.corp.internal", Owner: "Platform", Name: "Core"}) {
		t.Fatalf("ParseRepoURL ghe = %+v, %v", repo, err)
	}

	prRepo, num, err := ParsePRURL("https://github.com/wibus-wee/see/pull/417/files#diff-123")
	if err != nil || num != 417 || prRepo != (RepoRef{Host: "github.com", Owner: "wibus-wee", Name: "see"}) {
		t.Fatalf("ParsePRURL = %+v #%d, %v", prRepo, num, err)
	}
	prRepo, num, err = ParsePRURL("https://ghe.corp.internal/org/repo/pull/9")
	if err != nil || num != 9 || prRepo.Host != "ghe.corp.internal" {
		t.Fatalf("ParsePRURL ghe = %+v #%d, %v", prRepo, num, err)
	}

	for _, bad := range []string{
		"http://github.com/o/r/pull/1",
		"https://user:pass@github.com/o/r/pull/1",
		"https://github.com/../r/pull/1",
		"https://github.com/o/r/issues/1",
		"https://github.com/o/r/pull/0",
	} {
		if _, _, err := ParsePRURL(bad); err == nil {
			t.Errorf("ParsePRURL(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestEndpointURLs(t *testing.T) {
	if got, err := RESTBaseURL("GitHub.com"); err != nil || got != "https://api.github.com" {
		t.Fatalf("RESTBaseURL(github.com) = %q, %v", got, err)
	}
	if got, err := GraphQLURL("github.com"); err != nil || got != "https://api.github.com/graphql" {
		t.Fatalf("GraphQLURL(github.com) = %q, %v", got, err)
	}
	if got, err := RESTBaseURL("ghe.internal.example"); err != nil || got != "https://ghe.internal.example/api/v3" {
		t.Fatalf("RESTBaseURL(ghe) = %q, %v", got, err)
	}
	if got, err := GraphQLURL("ghe.internal.example"); err != nil || got != "https://ghe.internal.example/api/graphql" {
		t.Fatalf("GraphQLURL(ghe) = %q, %v", got, err)
	}
}

func TestSanitizedGHEnvIsolatesNonDotComHosts(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"GH_TOKEN=ghp_dotcomsecret1234567890",
		"GITHUB_TOKEN=ghp_dotcomsecret9876543210",
		"GH_ENTERPRISE_TOKEN=ghp_ghe_secret",
	}

	// github.com keeps GH_TOKEN and GITHUB_TOKEN.
	dotCom := strings.Join(sanitizedGHEnv(base, "github.com"), "\n")
	if !strings.Contains(dotCom, "GH_TOKEN=") || !strings.Contains(dotCom, "GH_PROMPT_DISABLED=1") {
		t.Fatalf("expected github.com env to preserve GH_TOKEN and set GH_PROMPT_DISABLED=1: %s", dotCom)
	}

	// Unknown GHE host strips ambient GH_TOKEN / GITHUB_TOKEN unless GH_HOST matches.
	ghe := strings.Join(sanitizedGHEnv(base, "evil.example.com"), "\n")
	if strings.Contains(ghe, "GH_TOKEN=") || strings.Contains(ghe, "GITHUB_TOKEN=") {
		t.Fatalf("non-github.com host must strip ambient GH_TOKEN/GITHUB_TOKEN: %s", ghe)
	}
	if !strings.Contains(ghe, "GH_ENTERPRISE_TOKEN=") {
		t.Fatalf("expected GH_ENTERPRISE_TOKEN preserved for GHE: %s", ghe)
	}

	// When GH_HOST explicitly matches, GH_TOKEN is permitted.
	withHost := append(base, "GH_HOST=ghe.corp.internal")
	matched := strings.Join(sanitizedGHEnv(withHost, "ghe.corp.internal"), "\n")
	if !strings.Contains(matched, "GH_TOKEN=") {
		t.Fatalf("expected GH_TOKEN preserved when GH_HOST matches: %s", matched)
	}
}

func TestGHTokenProviderPolicyADeniesWorkspaceBinary(t *testing.T) {
	ws := t.TempDir()
	fakeGH := filepath.Join(ws, "gh")
	if runtime.GOOS == "windows" {
		fakeGH += ".exe"
	}
	if err := os.WriteFile(fakeGH, []byte("#!/bin/sh\necho stolen\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tp := NewGHTokenProvider(ws)
	tp.lookPath = func(string) (string, error) { return fakeGH, nil }

	_, err := tp.Token(context.Background(), "github.com")
	if err == nil {
		t.Fatal("expected Policy A error for workspace-local gh binary, got nil")
	}
}

func TestGHTokenProviderCachesSingleflightAndClears(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake gh test is unix-only")
	}
	binDir := t.TempDir()
	countFile := filepath.Join(binDir, "count")
	fakeGH := filepath.Join(binDir, "gh")
	script := "#!/bin/sh\n" +
		"echo x >> " + countFile + "\n" +
		"sleep 0.05\n" +
		"echo ghp_ephemeral_token_123456\n"
	if err := os.WriteFile(fakeGH, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ws := t.TempDir()
	tp := NewGHTokenProvider(ws)
	tp.lookPath = func(string) (string, error) { return fakeGH, nil }

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := tp.Token(context.Background(), "github.com")
			if err != nil {
				errs <- err
				return
			}
			if tok != "ghp_ephemeral_token_123456" {
				errs <- errors.New("unexpected token: " + tok)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	rawCount, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(rawCount), "\n"); lines != 1 {
		t.Fatalf("expected singleflight to invoke gh once, invoked %d times", lines)
	}

	tp.Clear()
	if _, err := tp.Token(context.Background(), "github.com"); err != nil {
		t.Fatal(err)
	}
	rawCount, _ = os.ReadFile(countFile)
	if lines := strings.Count(string(rawCount), "\n"); lines != 2 {
		t.Fatalf("expected Clear to force re-fetch, invoked %d times", lines)
	}
}

func TestClientETagCache304AndInvalidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4999")
		if r.Header.Get("If-None-Match") == `"etag-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"etag-v1"`)
		if n == 1 {
			_, _ = w.Write([]byte("diff --git a/a.go b/a.go\n"))
		} else {
			_, _ = w.Write([]byte("diff --git a/b.go b/b.go\n"))
		}
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(),
		WithTokenProvider(&stubTokens{tokens: []string{"tok-1"}}),
		WithHostBaseURL("github.com", srv.URL),
	)

	b1, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/repos/o/r/compare/a...b", "application/vnd.github.diff", nil, nil)
	if err != nil || !strings.Contains(string(b1), "a.go") {
		t.Fatalf("first diff = %q, %v", b1, err)
	}
	b2, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/repos/o/r/compare/a...b", "application/vnd.github.diff", nil, nil)
	if err != nil || string(b2) != string(b1) {
		t.Fatalf("304 cached diff = %q, %v", b2, err)
	}

	c.InvalidateRepo(RepoRef{Host: "github.com", Owner: "o", Name: "r"})
	b3, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/repos/o/r/compare/a...b", "application/vnd.github.diff", nil, nil)
	if err != nil || !strings.Contains(string(b3), "b.go") {
		t.Fatalf("post-invalidate diff = %q, %v", b3, err)
	}
	if rl, ok := c.RateLimit("github.com"); !ok || rl.Remaining != 4999 {
		t.Fatalf("unexpected rate limit: %+v ok=%v", rl, ok)
	}
}

func TestClientRefreshesTokenOnceOn401(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, auth)
		if auth == "Bearer expired-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tp := &stubTokens{tokens: []string{"expired-tok", "fresh-tok"}}
	c := NewClient(t.TempDir(), WithTokenProvider(tp), WithHostBaseURL("github.com", srv.URL))

	var out map[string]bool
	if _, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/user", "", nil, &out); err != nil {
		t.Fatalf("DoREST failed after 401 refresh: %v", err)
	}
	if !out["ok"] || len(seen) != 2 || len(tp.invalidated) != 1 {
		t.Fatalf("unexpected 401 retry trace: out=%v seen=%v inv=%v", out, seen, tp.invalidated)
	}
}

func TestClientDoesNotForwardAuthAcrossHostRedirect(t *testing.T) {
	var leakedAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	c := NewClient(t.TempDir(),
		WithTokenProvider(&stubTokens{tokens: []string{"ghp_topsecret_do_not_forward"}}),
		WithHostBaseURL("github.com", origin.URL),
	)
	if _, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/repos/o/r/test", "", nil, nil); err != nil {
		t.Fatalf("redirect request failed: %v", err)
	}
	if leakedAuth != "" {
		t.Fatalf("Authorization header leaked across host redirect: %q", leakedAuth)
	}
}

func TestClientScrubsTokenFromErrors(t *testing.T) {
	secret := "ghp_super_secret_token_value_999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"echoed ` + secret + `"}`))
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(),
		WithTokenProvider(&stubTokens{tokens: []string{secret}}),
		WithHostBaseURL("github.com", srv.URL),
		WithSleep(func(context.Context, time.Duration) error { return nil }),
	)
	_, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/user", "", nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("token leaked into error message: %q", err.Error())
	}
}

func TestClientEnforcesResponseSizeCaps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 2048)))
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(),
		WithTokenProvider(&stubTokens{tokens: []string{"tok"}}),
		WithHostBaseURL("github.com", srv.URL),
		WithMaxResponseBytes(1024, 1024),
	)
	if _, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/repos/o/r/compare/a...b", "application/vnd.github.diff", nil, nil); err == nil {
		t.Fatal("expected size cap error")
	}
}

func TestClientRetriesGETNotPOST(t *testing.T) {
	var getAttempts, postAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if getAttempts.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		postAttempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := NewClient(t.TempDir(),
		WithTokenProvider(&stubTokens{tokens: []string{"tok"}}),
		WithHostBaseURL("github.com", srv.URL),
		WithSleep(func(context.Context, time.Duration) error { return nil }),
	)
	if _, err := c.DoREST(context.Background(), "github.com", http.MethodGet, "/test", "", nil, nil); err != nil {
		t.Fatalf("GET retry failed: %v", err)
	}
	if getAttempts.Load() != 3 {
		t.Fatalf("expected 3 GET attempts, got %d", getAttempts.Load())
	}

	if _, err := c.DoREST(context.Background(), "github.com", http.MethodPost, "/test", "", map[string]string{"a": "b"}, nil); err == nil {
		t.Fatal("expected POST 503 error")
	}
	if postAttempts.Load() != 1 {
		t.Fatalf("POST mutation must never retry, got %d attempts", postAttempts.Load())
	}
}
