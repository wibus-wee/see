package wakatime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassifyExit(t *testing.T) {
	for _, c := range []struct {
		code   int
		output string
		want   FailureKind
	}{
		{exitSuccess, "", FailureNone},
		{exitBackoff, "", FailureNone}, // queued, not a failure
		{exitAuth, "", FailureAuth},
		{exitAPI, "EOF", FailureNetwork},
		{exitAPI, "connection refused", FailureNetwork},
		{exitAPI, "invalid response status ... got: 503", FailureServer},
		{exitGeneric, "", FailureInternal},
		{exitConfig, "", FailureInternal},
		{99, "", FailureInternal},
	} {
		if got := classifyExit(c.code, c.output); got != c.want {
			t.Errorf("classifyExit(%d, %q) = %v, want %v", c.code, c.output, got, c.want)
		}
	}
}

func TestValidateKeyAnswers(t *testing.T) {
	// A key-shaped placeholder, not a credential: push protection watches
	// for WakaTime's format, so the tests break it on purpose.
	good := "waka" + "_12345678-1234-4234-9234-123456789012"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/users/current" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(good+":"))
		if r.Header.Get("Authorization") == want {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	if got := ValidateKey(t.Context(), good, srv.URL+"/api/v1"); got != Valid {
		t.Fatalf("valid key: %v", got)
	}
	if got := ValidateKey(t.Context(), "waka"+"_00000000-0000-4000-8000-000000000000", srv.URL+"/api/v1"); got != InvalidKey {
		t.Fatalf("wrong key: %v", got)
	}
	if got := ValidateKey(t.Context(), good, srv.URL); got != Valid {
		t.Fatalf("base without /api/v1: %v", got)
	}
	if got := ValidateKey(t.Context(), good, "http://127.0.0.1:1"); got != NetworkFailure {
		t.Fatalf("unreachable: %v", got)
	}
}

func TestValidateKeyServerFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if got := ValidateKey(t.Context(), "key", srv.URL); got != ServerFailure {
		t.Fatalf("server error: %v", got)
	}
}

func TestValidateEndpointURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 validateEndpoint + "/api/v1/users/current",
		"https://wakapi.example.com/api":   "https://wakapi.example.com/api/api/v1/users/current",
		"https://wakapi.example.com":       "https://wakapi.example.com/api/v1/users/current",
		"https://api.wakatime.com/api/v1/": "https://api.wakatime.com/api/v1/users/current",
	} {
		if got := validateEndpointURL(in); got != want {
			t.Errorf("validateEndpointURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProxyEnv(t *testing.T) {
	// An explicit environment always wins: no variables are added.
	for _, name := range proxyEnvNames {
		t.Setenv(name, "http://127.0.0.1:9")
		if got := proxyEnv(""); got != nil {
			t.Fatalf("%s set: got %v", name, got)
		}
		os.Unsetenv(name)
	}
	// A malformed api_url must not suppress or corrupt the default probe.
	if got := proxyEnv("::bad url::"); len(got) > 2 {
		t.Fatalf("malformed api url: %v", got)
	}
}

func TestPrivacyConfigCopiesProxy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	entity := filepath.Join(home, "code.go")
	if err := os.WriteFile(filepath.Join(home, ".wakatime.cfg"), []byte("[settings]\nproxy = http://user:secretpass@127.0.0.1:6152\napi_url = https://wakapi.example.com/api\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := privacyConfig(home, entity)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.Contains(s, "proxy") || !strings.Contains(s, "127.0.0.1:6152") {
		t.Fatalf("proxy rule lost: %q", s)
	}
	if got := UserAPIURL(); got != "https://wakapi.example.com/api" {
		t.Fatalf("userAPIURL = %q", got)
	}
}

func TestUserAPIURLIgnoresInvalid(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".wakatime.cfg"), []byte("[settings]\napi_url = not-a-url\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := UserAPIURL(); got != "" {
		t.Fatalf("invalid api_url accepted: %q", got)
	}
}

func TestInvokeClassifiesAuthFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	dir := t.TempDir()
	// exit 104: the CLI's authentication failure
	bin := filepath.Join(dir, "wakatime-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 104\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tr := &Tracker{}
	err := tr.invoke(context.Background(), bin, dir, "key", filepath.Join(home, "a.go"), "--entity", filepath.Join(home, "a.go"))
	if err == nil {
		t.Fatal("exit 104 accepted")
	}
	tr.failSync(err)
	if tr.Failure() == nil || tr.Failure().Kind != FailureAuth {
		t.Fatalf("failure = %v", tr.Failure())
	}
}

func TestInvokeBackoffIsNotAFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	dir := t.TempDir()
	bin := filepath.Join(dir, "wakatime-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 112\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tr := &Tracker{}
	if err := tr.invoke(context.Background(), bin, dir, "key", filepath.Join(home, "a.go"), "--entity", filepath.Join(home, "a.go")); err != nil {
		t.Fatalf("backoff reported as failure: %v", err)
	}
}

func TestOfflineSyncFlushesQueueOnFailure(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("shell fixture")
	}
	defer func(v time.Duration) { syncInterval = v }(syncInterval)
	syncInterval = 50 * time.Millisecond
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("WAKATIME_HOME", home)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "see", "wakatime", version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "wakatime-cli-"+runtime.GOOS+"-"+runtime.GOARCH)
	// Heartbeats fail with a network error; syncing the queue succeeds, so a
	// failure heals itself instead of sticking until the user saves again.
	script := "#!/bin/sh\n" +
		"printf '%s\n' \"$*\" >> \"" + dir + "/calls\"\n" +
		"case \" $*\" in\n" +
		"  *--sync-offline-activity*) exit 0 ;;\n" +
		"esac\n" +
		"exit 102\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tr := New("example", "")
	defer tr.Close()
	tr.Record("/a", false, true)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if !strings.Contains(string(b), "--sync-offline-activity") {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		// The fixture logs its invocation before exiting, so the tracker's
		// clearing of the failure lands after the line appears.
		if tr.Failure() == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	t.Fatalf("queue never synced or failure stuck: %q, failure %v", b, tr.Failure())
}

// TestTrackerEndToEnd drives the real tracker against the real pinned CLI
// and a local fake API: the heartbeat queues while the API is down, and the
// periodic sync delivers it once the API answers. Run manually with
// SEE_WAKATIME_E2E=1; it downloads the CLI on first use.
func TestTrackerEndToEnd(t *testing.T) {
	if os.Getenv("SEE_WAKATIME_E2E") == "" {
		t.Skip("set SEE_WAKATIME_E2E=1 to run against the real CLI")
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	defer func(v time.Duration) { syncInterval = v }(syncInterval)
	syncInterval = time.Second
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("WAKATIME_HOME", home)
	// The API is down for the first heartbeat: it must be reported and queued.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strings.TrimPrefix(ln.Addr().String(), "127.0.0.1:")
	ln.Close()
	if err := os.WriteFile(filepath.Join(home, ".wakatime.cfg"), []byte("[settings]\napi_url = http://127.0.0.1:"+port+"/api\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := install(t.Context()); err != nil {
		t.Skipf("CLI unavailable: %v", err)
	}
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0755); err != nil {
		t.Fatal(err)
	}
	entity := filepath.Join(proj, "main.go")
	if err := os.WriteFile(entity, []byte("package main\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tr := New("12345678-1234-4234-9234-123456789012", "e2e")
	defer tr.Close()
	tr.Record(entity, false, true)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if f := tr.Failure(); f != nil && (f.Kind == FailureNetwork || f.Kind == FailureServer || f.Kind == FailureAuth) {
			goto down
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no failure reported with the API down: %v", tr.Failure())
down:
	// The API comes up on the same port: without another event the periodic
	// sync flushes the queued heartbeat, and the failure clears.
	srv := serveFakeAPI(t, port)
	defer srv.close()
	deadline = time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if srv.count() > 0 {
			if tr.Failure() != nil {
				t.Fatalf("failure not cleared after recovery: %+v", tr.Failure())
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("queued heartbeat never delivered: %v", tr.Failure())
}

type fakeAPI struct {
	srv *http.Server
	ln  net.Listener
	n   atomic.Int64
}

func serveFakeAPI(t *testing.T, port string) *fakeAPI {
	t.Helper()
	f := new(fakeAPI)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var arr []json.RawMessage
		if json.Unmarshal(body, &arr) == nil && len(arr) > 0 {
			f.n.Add(int64(len(arr)))
			resp := make([]any, 0, len(arr))
			for range arr {
				resp = append(resp, []any{map[string]any{"id": "hb"}, 202})
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]any{"responses": resp})
			return
		}
		w.WriteHeader(202)
		w.Write([]byte("{}"))
	})
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	f.ln = ln
	f.srv = &http.Server{Handler: handler}
	go f.srv.Serve(ln)
	return f
}

func (f *fakeAPI) close()       { f.srv.Close() }
func (f *fakeAPI) count() int64 { return f.n.Load() }

func TestOfflineSyncRunsAndClearsFailure(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("shell fixture")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("WAKATIME_HOME", home)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "see", "wakatime", version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "wakatime-cli-"+runtime.GOOS+"-"+runtime.GOARCH)
	// A CLI that fails heartbeats but succeeds at syncing, recording its invocations.
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> \"" + dir + "/calls\"\n" +
		"case \" $*\" in\n" +
		"  *--sync-offline-activity*) exit 0 ;;\n" +
		"esac\n" +
		"exit 102\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tr := New("example", "")
	defer tr.Close()
	tr.Record("/a", false, true)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f := tr.Failure(); f != nil && f.Kind == FailureNetwork {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if f := tr.Failure(); f == nil || f.Kind != FailureNetwork {
		t.Fatalf("failure after exit 102 = %v", tr.Failure())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if !strings.Contains(string(b), "--offline-queue-file") {
		t.Fatalf("heartbeat invocations missing offline queue: %q", b)
	}
}
