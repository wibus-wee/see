package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

const (
	defaultMaxJSONBytes = 8 << 20  // 8 MiB JSON response cap
	defaultMaxDiffBytes = 32 << 20 // 32 MiB raw diff cap
	defaultHTTPTimeout  = 30 * time.Second
	maxGETRetries       = 2
	githubAPIVersion    = "2022-11-28"
	userAgent           = "see-desktop"
)

// RateLimitError reports that GitHub rejected a request due to primary or secondary rate limits.
type RateLimitError struct {
	ResetAt    time.Time
	RetryAfter time.Duration
	Message    string
}

func (e *RateLimitError) Error() string {
	if !e.ResetAt.IsZero() {
		return fmt.Sprintf("GitHub API rate limit exceeded (resets at %s): %s", e.ResetAt.Local().Format(time.TimeOnly), e.Message)
	}
	if e.RetryAfter > 0 {
		return fmt.Sprintf("GitHub API rate limit exceeded (retry after %s): %s", e.RetryAfter.Round(time.Second), e.Message)
	}
	return "GitHub API rate limit exceeded: " + e.Message
}

// APIError represents a non-2xx HTTP response from the GitHub API.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("GitHub API HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("GitHub API HTTP %d", e.StatusCode)
}

// RateLimitInfo holds the most recently observed GitHub rate-limit headers for a host.
type RateLimitInfo struct {
	Limit     int
	Remaining int
	ResetAt   time.Time
	UpdatedAt time.Time
}

// Client is a concurrency-safe, zero-persistence GitHub REST & GraphQL client.
type Client struct {
	tokens       TokenProvider
	httpClient   *http.Client
	cache        *etagCache
	getFlight    singleFlight[[]byte]
	maxJSONBytes int64
	maxDiffBytes int64
	// baseURLOverrides maps normalized host -> base URL (e.g. httptest server) in tests.
	baseURLOverrides map[string]string
	sleep            func(context.Context, time.Duration) error

	rlMu       sync.Mutex
	rateLimits map[string]RateLimitInfo
}

// ClientOption configures a Client.
type ClientOption func(*Client)

// WithTokenProvider overrides the default GHTokenProvider.
func WithTokenProvider(tp TokenProvider) ClientOption {
	return func(c *Client) {
		if tp != nil {
			c.tokens = tp
		}
	}
}

// WithWorkspaceRootsFunc configures a dynamic multi-root resolver for Policy A checks.
func WithWorkspaceRootsFunc(fn func() []string) ClientOption {
	return func(c *Client) {
		if ghp, ok := c.tokens.(*GHTokenProvider); ok && fn != nil {
			ghp.SetWorkspaceRootsFunc(fn)
		}
	}
}

// WithHTTPClient overrides the default HTTP client. The client is shallow-copied
// so redirect header protection is always enforced.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			cp := *hc
			cp.CheckRedirect = secureCheckRedirect(hc.CheckRedirect)
			c.httpClient = &cp
		}
	}
}

// WithHostBaseURL redirects API calls for host to baseURL (intended for tests).
func WithHostBaseURL(host, baseURL string) ClientOption {
	return func(c *Client) {
		if h, err := NormalizeHost(host); err == nil {
			if c.baseURLOverrides == nil {
				c.baseURLOverrides = make(map[string]string)
			}
			c.baseURLOverrides[h] = strings.TrimRight(baseURL, "/")
		}
	}
}

// WithCacheLimits configures the in-memory ETag LRU byte budget.
func WithCacheLimits(maxBytes, maxEntry int) ClientOption {
	return func(c *Client) {
		c.cache = newETagCache(maxBytes, maxEntry)
	}
}

// WithMaxResponseBytes configures the maximum JSON and Diff response sizes in bytes.
func WithMaxResponseBytes(maxJSON, maxDiff int64) ClientOption {
	return func(c *Client) {
		if maxJSON > 0 {
			c.maxJSONBytes = maxJSON
		}
		if maxDiff > 0 {
			c.maxDiffBytes = maxDiff
		}
	}
}

// WithSleep overrides retry sleep for deterministic tests.
func WithSleep(fn func(context.Context, time.Duration) error) ClientOption {
	return func(c *Client) {
		if fn != nil {
			c.sleep = fn
		}
	}
}

// NewClient constructs a GitHub API client bound to workspaceDir for Policy A checks.
func NewClient(workspaceDir string, opts ...ClientOption) *Client {
	c := &Client{
		tokens: NewGHTokenProvider(workspaceDir),
		httpClient: &http.Client{
			Transport:     netproxy.Transport(),
			Timeout:       defaultHTTPTimeout,
			CheckRedirect: secureCheckRedirect(nil),
		},
		cache:        newETagCache(defaultCacheMaxBytes, defaultCacheMaxEntry),
		maxJSONBytes: defaultMaxJSONBytes,
		maxDiffBytes: defaultMaxDiffBytes,
		sleep:        sleepContext,
		rateLimits:   make(map[string]RateLimitInfo),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// secureCheckRedirect prevents forwarding Authorization headers across host changes
// and refuses HTTPS -> HTTP scheme downgrades.
func secureCheckRedirect(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 {
			prev := via[len(via)-1]
			if strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("refusing HTTPS to HTTP redirect")
			}
			if !strings.EqualFold(prev.URL.Host, req.URL.Host) {
				req.Header.Del("Authorization")
			}
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

// TokenProvider returns the underlying TokenProvider.
func (c *Client) TokenProvider() TokenProvider { return c.tokens }

// ClearCaches drops all cached ETag responses (used on memory reclaim or workspace close).
func (c *Client) ClearCaches() {
	if c == nil {
		return
	}
	c.cache.Clear()
}

// ClearAll zeroes in-memory tokens and drops all cached responses.
func (c *Client) ClearAll() {
	if c == nil {
		return
	}
	c.cache.Clear()
	if c.tokens != nil {
		c.tokens.Clear()
	}
}

// InvalidateRepo evicts cached REST/Diff entries belonging to repo.
func (c *Client) InvalidateRepo(repo RepoRef) {
	if c == nil || !repo.Valid() {
		return
	}
	c.cache.InvalidateContains("/repos/" + repo.FullName() + "/")
}

// RateLimit returns the most recently recorded rate limit info for host.
func (c *Client) RateLimit(host string) (RateLimitInfo, bool) {
	h, err := NormalizeHost(host)
	if err != nil {
		return RateLimitInfo{}, false
	}
	c.rlMu.Lock()
	defer c.rlMu.Unlock()
	info, ok := c.rateLimits[h]
	return info, ok
}

func (c *Client) recordRateLimit(host string, hdr http.Header) {
	remStr := hdr.Get("X-RateLimit-Remaining")
	if remStr == "" {
		return
	}
	rem, err := strconv.Atoi(remStr)
	if err != nil {
		return
	}
	limit, _ := strconv.Atoi(hdr.Get("X-RateLimit-Limit"))
	var resetAt time.Time
	if resetUnix, err := strconv.ParseInt(hdr.Get("X-RateLimit-Reset"), 10, 64); err == nil && resetUnix > 0 {
		resetAt = time.Unix(resetUnix, 0)
	}
	c.rlMu.Lock()
	c.rateLimits[host] = RateLimitInfo{
		Limit:     limit,
		Remaining: rem,
		ResetAt:   resetAt,
		UpdatedAt: time.Now(),
	}
	c.rlMu.Unlock()
}

func (c *Client) restEndpoint(host, path string) (string, string, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if ov, ok := c.baseURLOverrides[h]; ok {
		return h, ov + path, nil
	}
	base, err := RESTBaseURL(h)
	if err != nil {
		return "", "", err
	}
	return h, base + path, nil
}

func (c *Client) graphqlEndpoint(host string) (string, string, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return "", "", err
	}
	if ov, ok := c.baseURLOverrides[h]; ok {
		return h, ov + "/graphql", nil
	}
	u, err := GraphQLURL(h)
	if err != nil {
		return "", "", err
	}
	return h, u, nil
}

// DoREST performs an authenticated REST request against host.
// GET requests automatically leverage in-memory ETag caching, singleflight deduplication,
// and bounded retries on transient 5xx/secondary rate-limit responses.
// Non-GET mutations never retry on network/5xx errors; 401 triggers at most one token refresh.
func (c *Client) DoREST(ctx context.Context, host, method, path, accept string, reqBody any, out any) ([]byte, error) {
	normHost, fullURL, err := c.restEndpoint(host, path)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	maxBytes := c.maxJSONBytes
	if strings.Contains(accept, "github.diff") || strings.Contains(accept, "github.patch") {
		maxBytes = c.maxDiffBytes
	}

	var payload []byte
	if reqBody != nil {
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return nil, fmt.Errorf("marshal GitHub request: %w", err)
		}
	}

	var raw []byte
	if method == http.MethodGet && reqBody == nil {
		flightKey := normHost + "\x00" + fullURL + "\x00" + accept
		raw, err = c.getFlight.Do(ctx, flightKey, func(flightCtx context.Context) ([]byte, error) {
			return c.doRESTWithRetry(flightCtx, normHost, method, fullURL, accept, payload, maxBytes)
		})
	} else {
		raw, err = c.doRESTWithRetry(ctx, normHost, method, fullURL, accept, payload, maxBytes)
	}
	if err != nil {
		return nil, err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("decode GitHub response: %w", err)
		}
	}
	return raw, nil
}

func (c *Client) doRESTWithRetry(ctx context.Context, normHost, method, fullURL, accept string, payload []byte, maxBytes int64) ([]byte, error) {
	cacheKey := normHost + "\x00" + fullURL + "\x00" + accept
	canCache := method == http.MethodGet && len(payload) == 0
	retriesAllowed := 0
	if method == http.MethodGet {
		retriesAllowed = maxGETRetries
	}

	refreshedAuth := false
	for attempt := 0; ; attempt++ {
		token, err := c.tokens.Token(ctx, normHost)
		if err != nil {
			return nil, err
		}

		var bodyReader io.Reader
		if len(payload) > 0 {
			bodyReader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("build GitHub request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
		req.Header.Set("User-Agent", userAgent)
		if len(payload) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}

		var cachedBody []byte
		if canCache {
			if etag, body, ok := c.cache.Get(cacheKey); ok {
				req.Header.Set("If-None-Match", etag)
				cachedBody = body
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			scrubbed := scrubToken(err.Error(), token)
			if attempt < retriesAllowed {
				if sleepErr := c.sleep(ctx, retryBackoff(attempt, 0)); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, fmt.Errorf("GitHub request failed: %s", scrubbed)
		}

		c.recordRateLimit(normHost, resp.Header)

		if resp.StatusCode == http.StatusNotModified && canCache && cachedBody != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return cachedBody, nil
		}

		raw, overflow, readErr := readBounded(resp.Body, maxBytes)
		resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("read GitHub response: %s", scrubToken(readErr.Error(), token))
		}
		if overflow {
			return nil, fmt.Errorf("GitHub response exceeds %d MiB limit", maxBytes>>20)
		}

		if resp.StatusCode == http.StatusUnauthorized && !refreshedAuth {
			refreshedAuth = true
			c.tokens.Invalidate(normHost)
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if canCache {
				if etag := resp.Header.Get("ETag"); etag != "" {
					c.cache.Put(cacheKey, etag, raw)
				}
			}
			return raw, nil
		}

		apiErr := classifyHTTPError(resp.StatusCode, resp.Header, raw, token)
		if attempt < retriesAllowed && isRetryableStatus(resp.StatusCode, resp.Header) {
			wait := retryBackoff(attempt, parseRetryAfter(resp.Header))
			if sleepErr := c.sleep(ctx, wait); sleepErr != nil {
				return nil, sleepErr
			}
			continue
		}
		return nil, apiErr
	}
}

// DoGraphQL executes a GitHub GraphQL query or mutation against host.
func (c *Client) DoGraphQL(ctx context.Context, host, query string, variables map[string]any, out any) error {
	normHost, fullURL, err := c.graphqlEndpoint(host)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"query":     query,
		"variables": variables,
	})
	if err != nil {
		return fmt.Errorf("marshal GraphQL request: %w", err)
	}

	isQuery := !strings.HasPrefix(strings.TrimSpace(query), "mutation")
	retriesAllowed := 0
	if isQuery {
		retriesAllowed = maxGETRetries
	}

	refreshedAuth := false
	for attempt := 0; ; attempt++ {
		token, err := c.tokens.Token(ctx, normHost)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("build GraphQL request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
		req.Header.Set("User-Agent", userAgent)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if attempt < retriesAllowed {
				if sleepErr := c.sleep(ctx, retryBackoff(attempt, 0)); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return fmt.Errorf("GitHub GraphQL request failed: %s", scrubToken(err.Error(), token))
		}

		c.recordRateLimit(normHost, resp.Header)
		raw, overflow, readErr := readBounded(resp.Body, c.maxJSONBytes)
		resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("read GraphQL response: %s", scrubToken(readErr.Error(), token))
		}
		if overflow {
			return fmt.Errorf("GitHub GraphQL response exceeds %d MiB limit", c.maxJSONBytes>>20)
		}

		if resp.StatusCode == http.StatusUnauthorized && !refreshedAuth {
			refreshedAuth = true
			c.tokens.Invalidate(normHost)
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			apiErr := classifyHTTPError(resp.StatusCode, resp.Header, raw, token)
			if attempt < retriesAllowed && isRetryableStatus(resp.StatusCode, resp.Header) {
				wait := retryBackoff(attempt, parseRetryAfter(resp.Header))
				if sleepErr := c.sleep(ctx, wait); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return apiErr
		}

		var envelope struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return fmt.Errorf("decode GraphQL envelope: %w", err)
		}
		if len(envelope.Errors) > 0 {
			msg := scrubToken(envelope.Errors[0].Message, token)
			if strings.EqualFold(envelope.Errors[0].Type, "RATE_LIMITED") {
				return &RateLimitError{Message: msg}
			}
			return fmt.Errorf("GitHub GraphQL error: %s", msg)
		}
		if out != nil && len(envelope.Data) > 0 {
			if err := json.Unmarshal(envelope.Data, out); err != nil {
				return fmt.Errorf("decode GraphQL data: %w", err)
			}
		}
		return nil
	}
}

func readBounded(r io.Reader, limit int64) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, nil
}

func classifyHTTPError(status int, hdr http.Header, body []byte, token string) error {
	var parsed struct {
		Message string `json:"message"`
	}
	msg := ""
	if json.Unmarshal(body, &parsed) == nil && parsed.Message != "" {
		msg = parsed.Message
	} else if len(body) > 0 {
		msg = strings.TrimSpace(string(body))
	}
	// Always scrub tokens before truncating so a token straddling the cut boundary
	// cannot lose its tail and leak an unscrubbed prefix.
	msg = scrubToken(msg, token)
	if runes := []rune(msg); len(runes) > 256 {
		msg = string(runes[:256]) + "…"
	}

	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		retryAfter := parseRetryAfter(hdr)
		if hdr.Get("X-RateLimit-Remaining") == "0" || retryAfter > 0 || strings.Contains(strings.ToLower(msg), "rate limit") {
			var resetAt time.Time
			if resetUnix, err := strconv.ParseInt(hdr.Get("X-RateLimit-Reset"), 10, 64); err == nil && resetUnix > 0 {
				resetAt = time.Unix(resetUnix, 0)
			}
			return &RateLimitError{ResetAt: resetAt, RetryAfter: retryAfter, Message: msg}
		}
	}
	return &APIError{StatusCode: status, Message: msg}
}

func isRetryableStatus(status int, hdr http.Header) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusTooManyRequests, http.StatusForbidden:
		return parseRetryAfter(hdr) > 0
	default:
		return false
	}
}

func parseRetryAfter(hdr http.Header) time.Duration {
	raw := strings.TrimSpace(hdr.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return min(time.Duration(secs)*time.Second, 15*time.Second)
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return min(d, 15*time.Second)
		}
	}
	return 0
}

func retryBackoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return retryAfter
	}
	base := 250 * time.Millisecond
	return base << attempt
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Ensure url package import is used cleanly when needed.
var _ = url.PathEscape
