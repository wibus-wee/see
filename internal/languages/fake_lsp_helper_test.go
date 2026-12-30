package languages

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"see/internal/lsp"
)

const (
	envHelperMode   = "SEE_TEST_HELPER_MODE"
	envHelperRecord = "SEE_TEST_HELPER_RECORD"
	envPkgBehavior  = "SEE_TEST_PKG_BEHAVIOR"
	envLSPBehaviors = "SEE_TEST_LSP_BEHAVIORS"
	envLSPLaunchLog = "SEE_TEST_LSP_LAUNCH_LOG"
)

type helperRecord struct {
	Args                  []string          `json:"args"`
	Env                   map[string]string `json:"env,omitempty"`
	InitializationOptions any               `json:"initializationOptions,omitempty"`
}

func TestMain(m *testing.M) {
	switch os.Getenv(envHelperMode) {
	case "lsp":
		os.Exit(runFakeLSPHelper())
	case "pkg":
		os.Exit(runFakePkgHelper())
	default:
		os.Exit(m.Run())
	}
}

func runFakeLSPHelper() int {
	if logPath := os.Getenv(envLSPLaunchLog); logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintln(f, os.Args[0])
			_ = f.Close()
		}
	}
	behavior := lookupLSPBehavior(os.Args[0])
	switch behavior {
	case "exit-init":
		fmt.Fprintln(os.Stderr, "shim error: gopls is not active for toolchain")
		return 1
	case "exit-init-fallback":
		fmt.Fprintln(os.Stderr, "fallback error: secondary binary crashed")
		return 1
	case "hang":
		// Block until killed by the client; reading stdin blocks without burning CPU.
		_, _ = io.Copy(io.Discard, os.Stdin)
		return 0
	}

	rec := helperRecord{
		Args: append([]string(nil), os.Args...),
		Env:  map[string]string{},
	}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.HasPrefix(k, "SEE_TEST_CUSTOM_") {
			rec.Env[k] = v
		}
	}

	in := bufio.NewReader(os.Stdin)
	for {
		body, err := lsp.ReadMessage(in)
		if err != nil {
			return 0
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			if behavior == "rpc-error" {
				reply := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"invalid configuration"}}`, string(msg.ID))
				if err := lsp.WriteMessage(os.Stdout, []byte(reply)); err != nil {
					return 1
				}
				continue
			}
			var initParams struct {
				InitializationOptions any `json:"initializationOptions"`
			}
			_ = json.Unmarshal(msg.Params, &initParams)
			rec.InitializationOptions = initParams.InitializationOptions
			writeHelperRecord(rec)
			reply := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"capabilities":{"positionEncoding":"utf-8","textDocumentSync":1}}}`, string(msg.ID))
			if err := lsp.WriteMessage(os.Stdout, []byte(reply)); err != nil {
				return 1
			}
		case "initialized":
			if behavior == "crash-after-init" {
				fmt.Fprintln(os.Stderr, "post-init crash")
				return 1
			}
		case "shutdown":
			reply := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":null}`, string(msg.ID))
			if err := lsp.WriteMessage(os.Stdout, []byte(reply)); err != nil {
				return 1
			}
		case "exit":
			return 0
		}
	}
}

func runFakePkgHelper() int {
	rec := helperRecord{
		Args: append([]string(nil), os.Args...),
		Env:  map[string]string{},
	}
	if cache := os.Getenv("npm_config_cache"); cache != "" {
		rec.Env["npm_config_cache"] = cache
	}
	writeHelperRecord(rec)

	switch os.Getenv(envPkgBehavior) {
	case "fail":
		fmt.Fprintln(os.Stderr, "package install error")
		return 1
	case "long-fail":
		fmt.Fprintln(os.Stderr, "  "+strings.Repeat("x", 100)+"  ")
		return 1
	case "missing-bin":
		return 0
	default:
		binPath := filepath.Join("node_modules", "tsrs", "bin", "tsrs")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
}

func lookupLSPBehavior(arg0 string) string {
	raw := os.Getenv(envLSPBehaviors)
	if raw == "" {
		return ""
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return ""
	}
	if b, ok := m[arg0]; ok {
		return b
	}
	if resolved, err := filepath.EvalSymlinks(arg0); err == nil {
		if b, ok := m[resolved]; ok {
			return b
		}
	}
	return m[filepath.Base(filepath.Dir(arg0))]
}

func readLaunchLog(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read launch log %q: %v", path, err)
	}
	var lines []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func writeHelperRecord(rec helperRecord) {
	path := os.Getenv(envHelperRecord)
	if path == "" {
		return
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func readHelperRecord(t *testing.T, path string) helperRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read helper record %q: %v", path, err)
	}
	var rec helperRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("unmarshal helper record: %v", err)
	}
	return rec
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// installFakeBinary copies the running test binary into dir/name (outside any
// workspace root) so proc.ValidateExecutable accepts it as a trusted regular
// executable on every platform.
func installFakeBinary(t *testing.T, dir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dst := filepath.Join(dir, exeName(name))
	if err := os.Link(self, dst); err == nil {
		return dst
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatalf("open self executable: %v", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatalf("create fake binary %q: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy fake binary %q: %v", dst, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("close fake binary %q: %v", dst, err)
	}
	return dst
}
