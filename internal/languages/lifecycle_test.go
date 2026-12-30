package languages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/proc"
	"see/internal/uri"
)

func startWithFakeLSP(t *testing.T, starter langserver.Starter, root string) langserver.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, err := starter(ctx, root, nil, func(error) {})
	if err != nil {
		t.Fatalf("starter failed: %v", err)
	}
	t.Cleanup(func() { c.Shutdown(5 * time.Second) })
	if c.Encoding() != lsp.UTF8 {
		t.Fatalf("encoding = %q, want %q", c.Encoding(), lsp.UTF8)
	}
	return c
}

func TestStartGoplsLifecycle(t *testing.T) {
	root := t.TempDir()
	binDir := t.TempDir()
	fake := installFakeBinary(t, binDir, "gopls")

	t.Setenv(envHelperMode, "lsp")
	t.Setenv("SEE_GOPLS", fake)
	t.Setenv("PATH", t.TempDir())

	startWithFakeLSP(t, StartGopls(t.Logf), root)
}

func TestStartTypeScriptExplicitBinary(t *testing.T) {
	root := t.TempDir()
	binDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.json")
	fake := installFakeBinary(t, binDir, "tsrs")

	t.Setenv(envHelperMode, "lsp")
	t.Setenv(envHelperRecord, recordPath)
	t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", fake)
	t.Setenv("PATH", t.TempDir())

	startWithFakeLSP(t, StartTypeScript(t.Logf), root)

	rec := readHelperRecord(t, recordPath)
	wantArgs := []string{"--lsp", "-stdio"}
	if len(rec.Args) < 3 || !reflect.DeepEqual(rec.Args[1:], wantArgs) {
		t.Fatalf("tsrs args = %v, want suffix %v", rec.Args, wantArgs)
	}
}

func TestStartTypeScriptManagedRuntimeResolution(t *testing.T) {
	setupManaged := func(t *testing.T) (root, entry string) {
		t.Helper()
		root = t.TempDir()
		cfgDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", cfgDir)
		t.Setenv("HOME", cfgDir)
		t.Setenv("APPDATA", cfgDir)
		t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", "")
		entry = ManagedTypeScriptEntry()
		if entry == "" {
			t.Fatal("ManagedTypeScriptEntry returned empty path")
		}
		if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry, []byte("// managed tsrs script\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return root, entry
	}

	t.Run("node runtime", func(t *testing.T) {
		root, entry := setupManaged(t)
		binDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "node-record.json")
		installFakeBinary(t, binDir, "node")

		t.Setenv(envHelperMode, "lsp")
		t.Setenv(envHelperRecord, recordPath)
		t.Setenv("PATH", binDir)

		startWithFakeLSP(t, StartTypeScript(t.Logf), root)

		rec := readHelperRecord(t, recordPath)
		wantArgs := []string{entry, "--lsp", "-stdio"}
		if len(rec.Args) < 4 || !reflect.DeepEqual(rec.Args[1:], wantArgs) {
			t.Fatalf("node args = %v, want %v", rec.Args[1:], wantArgs)
		}
	})

	t.Run("bun fallback when node missing", func(t *testing.T) {
		root, entry := setupManaged(t)
		binDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "bun-record.json")
		installFakeBinary(t, binDir, "bun")

		t.Setenv(envHelperMode, "lsp")
		t.Setenv(envHelperRecord, recordPath)
		t.Setenv("PATH", binDir)

		startWithFakeLSP(t, StartTypeScript(t.Logf), root)

		rec := readHelperRecord(t, recordPath)
		wantArgs := []string{entry, "--lsp", "-stdio"}
		if len(rec.Args) < 4 || !reflect.DeepEqual(rec.Args[1:], wantArgs) {
			t.Fatalf("bun args = %v, want %v", rec.Args[1:], wantArgs)
		}
	})

	t.Run("missing node and bun", func(t *testing.T) {
		root, _ := setupManaged(t)
		t.Setenv("PATH", t.TempDir())

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := StartTypeScript(t.Logf)(ctx, root, nil, func(error) {})
		if err == nil || !strings.Contains(err.Error(), "install Node.js or Bun to run tsrs") {
			t.Fatalf("expected missing runtime error, got %v", err)
		}
	})
}

func TestStartClangdLifecycle(t *testing.T) {
	root := t.TempDir()
	binDir := t.TempDir()
	fake := installFakeBinary(t, binDir, "clangd")

	t.Setenv(envHelperMode, "lsp")
	t.Setenv("SEE_CLANGD", fake)
	t.Setenv("PATH", t.TempDir())

	startWithFakeLSP(t, StartClangd(t.Logf), root)
}

func TestStartConfiguredLifecycleAndEnvList(t *testing.T) {
	if got := envList(nil); got != nil {
		t.Fatalf("envList(nil) = %v, want nil", got)
	}
	if got := envList(map[string]string{}); got != nil {
		t.Fatalf("envList(empty) = %v, want nil", got)
	}
	gotEnv := envList(map[string]string{
		"SEE_TEST_CUSTOM_B": "two",
		"SEE_TEST_CUSTOM_A": "one",
	})
	wantEnv := []string{"SEE_TEST_CUSTOM_A=one", "SEE_TEST_CUSTOM_B=two"}
	if !reflect.DeepEqual(gotEnv, wantEnv) {
		t.Fatalf("envList = %v, want %v", gotEnv, wantEnv)
	}

	root := t.TempDir()
	binDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "configured-record.json")
	fake := installFakeBinary(t, binDir, "custom-lsp")

	t.Setenv(envHelperMode, "lsp")
	t.Setenv(envHelperRecord, recordPath)

	spec := config.LSPConfig{
		Name:                  "custom-lsp",
		Command:               []string{fake, "--stdio", "--flag=1"},
		Extensions:            []string{".xyz"},
		Languages:             []string{"xyz"},
		InitializationOptions: map[string]any{"mode": "strict"},
		Env: map[string]string{
			"SEE_TEST_CUSTOM_B": "two",
			"SEE_TEST_CUSTOM_A": "one",
		},
	}

	startWithFakeLSP(t, StartConfigured(spec, t.Logf), root)

	rec := readHelperRecord(t, recordPath)
	if !reflect.DeepEqual(rec.Args[1:], []string{"--stdio", "--flag=1"}) {
		t.Fatalf("configured args = %v", rec.Args[1:])
	}
	if rec.Env["SEE_TEST_CUSTOM_A"] != "one" || rec.Env["SEE_TEST_CUSTOM_B"] != "two" {
		t.Fatalf("configured env not forwarded: %v", rec.Env)
	}
	optsMap, ok := rec.InitializationOptions.(map[string]any)
	if !ok || optsMap["mode"] != "strict" {
		t.Fatalf("initializationOptions = %#v", rec.InitializationOptions)
	}
}

func TestStartSourceKitLSPLifecycle(t *testing.T) {
	root := t.TempDir()
	binDir := t.TempDir()
	fake := installFakeBinary(t, binDir, "sourcekit-lsp")

	t.Setenv(envHelperMode, "lsp")
	t.Setenv("SEE_SOURCEKIT_LSP", fake)
	t.Setenv("PATH", t.TempDir())

	startWithFakeLSP(t, startSourceKitLSP(t.Logf), root)
}

func TestServerRecoverHooks(t *testing.T) {
	t.Run("NewTypeScriptServer recovers when tsrs appears", func(t *testing.T) {
		root := t.TempDir()
		cfgDir := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", cfgDir)
		t.Setenv("HOME", cfgDir)
		t.Setenv("APPDATA", cfgDir)
		t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv(envHelperMode, "lsp")

		s := NewTypeScriptServer(root, nil, StartTypeScript(t.Logf), nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, ErrNoTypeScriptServer) {
			t.Fatalf("initial Get = %v, want ErrNoTypeScriptServer", err)
		}

		fake := installFakeBinary(t, binDir, "tsrs")
		t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", fake)

		c, err := s.Get(ctx)
		if err != nil || c == nil {
			t.Fatalf("recovered Get = %v, %v", c, err)
		}
	})

	t.Run("NewTypeScriptServer does not recover from trust denial", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		wsBin := installFakeBinary(t, root, "tsrs")
		t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", wsBin)
		t.Setenv("PATH", t.TempDir())

		s := NewTypeScriptServer(root, nil, StartTypeScript(t.Logf), nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("initial Get = %v, want ErrUntrustedExecutable", err)
		}
		t.Setenv("SEE_TYPESCRIPT_LANGUAGE_SERVER", installFakeBinary(t, binDir, "tsrs"))
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("second Get should stay failed with ErrUntrustedExecutable, got %v", err)
		}
	})

	t.Run("NewClangdServer recovers when clangd appears", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_CLANGD", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv(envHelperMode, "lsp")

		s := NewClangdServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, ErrNoClangd) {
			t.Fatalf("initial Get = %v, want ErrNoClangd", err)
		}

		t.Setenv("SEE_CLANGD", installFakeBinary(t, binDir, "clangd"))
		c, err := s.Get(ctx)
		if err != nil || c == nil {
			t.Fatalf("recovered Get = %v, %v", c, err)
		}
	})

	t.Run("NewClangdServer does not recover from trust denial", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_CLANGD", installFakeBinary(t, root, "clangd"))
		t.Setenv("PATH", t.TempDir())

		s := NewClangdServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("initial Get = %v, want ErrUntrustedExecutable", err)
		}
		t.Setenv("SEE_CLANGD", installFakeBinary(t, binDir, "clangd"))
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("second Get = %v, want ErrUntrustedExecutable", err)
		}
	})

	t.Run("NewCMakeServer recovers when cmake-language-server appears", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_CMAKE_LANGUAGE_SERVER", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv(envHelperMode, "lsp")

		s := NewCMakeServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, ErrNoCMakeServer) {
			t.Fatalf("initial Get = %v, want ErrNoCMakeServer", err)
		}

		t.Setenv("SEE_CMAKE_LANGUAGE_SERVER", installFakeBinary(t, binDir, "cmake-language-server"))
		c, err := s.Get(ctx)
		if err != nil || c == nil {
			t.Fatalf("recovered Get = %v, %v", c, err)
		}
	})

	t.Run("NewCMakeServer does not recover from trust denial", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_CMAKE_LANGUAGE_SERVER", installFakeBinary(t, root, "cmake-language-server"))
		t.Setenv("PATH", t.TempDir())

		s := NewCMakeServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("initial Get = %v, want ErrUntrustedExecutable", err)
		}
		t.Setenv("SEE_CMAKE_LANGUAGE_SERVER", installFakeBinary(t, binDir, "cmake-language-server"))
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("second Get = %v, want ErrUntrustedExecutable", err)
		}
	})

	t.Run("NewConfiguredServer recovers when binary appears on PATH", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("PATH", binDir)
		t.Setenv(envHelperMode, "lsp")

		spec := config.LSPConfig{
			Name:       "fake-configured-ls",
			Command:    []string{"fake-configured-ls"},
			Extensions: []string{".xyz"},
			Languages:  []string{"xyz"},
		}
		s := NewConfiguredServer(spec, root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); err == nil || !strings.HasSuffix(err.Error(), "is not installed") {
			t.Fatalf("initial Get = %v, want 'is not installed'", err)
		}

		installFakeBinary(t, binDir, "fake-configured-ls")
		c, err := s.Get(ctx)
		if err != nil || c == nil {
			t.Fatalf("recovered Get = %v, %v", c, err)
		}
	})

	t.Run("NewConfiguredServer does not recover from trust denial", func(t *testing.T) {
		root := t.TempDir()
		wsBin := installFakeBinary(t, root, "fake-configured-ls")
		spec := config.LSPConfig{
			Name:       "fake-configured-ls",
			Command:    []string{wsBin},
			Extensions: []string{".xyz"},
			Languages:  []string{"xyz"},
		}
		s := NewConfiguredServer(spec, root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("initial Get = %v, want ErrUntrustedExecutable", err)
		}
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("second Get = %v, want ErrUntrustedExecutable", err)
		}
	})

	t.Run("NewSwiftServer recovers when sourcekit-lsp appears", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_SOURCEKIT_LSP", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv(envHelperMode, "lsp")

		s := NewSwiftServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, ErrNoSourceKitLSP) {
			t.Fatalf("initial Get = %v, want ErrNoSourceKitLSP", err)
		}

		t.Setenv("SEE_SOURCEKIT_LSP", installFakeBinary(t, binDir, "sourcekit-lsp"))
		c, err := s.Get(ctx)
		if err != nil || c == nil {
			t.Fatalf("recovered Get = %v, %v", c, err)
		}
	})

	t.Run("NewSwiftServer does not recover from trust denial", func(t *testing.T) {
		root := t.TempDir()
		binDir := t.TempDir()
		t.Setenv("SEE_SOURCEKIT_LSP", installFakeBinary(t, root, "sourcekit-lsp"))
		t.Setenv("PATH", t.TempDir())

		s := NewSwiftServer(root, nil, nil, nil, t.Logf)
		t.Cleanup(func() { s.StopWait(5 * time.Second) })

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("initial Get = %v, want ErrUntrustedExecutable", err)
		}
		t.Setenv("SEE_SOURCEKIT_LSP", installFakeBinary(t, binDir, "sourcekit-lsp"))
		if _, err := s.Get(ctx); !errors.Is(err, proc.ErrUntrustedExecutable) {
			t.Fatalf("second Get = %v, want ErrUntrustedExecutable", err)
		}
	})
}

func TestStartGoplsStartupFallback(t *testing.T) {
	setupEnv := func(t *testing.T, behaviors map[string]string) (launchLog string) {
		t.Helper()
		launchLog = filepath.Join(t.TempDir(), "launches.log")
		raw, err := json.Marshal(behaviors)
		if err != nil {
			t.Fatal(err)
		}
		home := t.TempDir()
		t.Setenv(envHelperMode, "lsp")
		t.Setenv(envLSPBehaviors, string(raw))
		t.Setenv(envLSPLaunchLog, launchLog)
		t.Setenv("SEE_GOPLS", "")
		t.Setenv("GOBIN", "")
		t.Setenv("GOPATH", "")
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		return launchLog
	}

	t.Run("primary succeeds without spawning fallback", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "pathbin")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		primary := installFakeBinary(t, pathDir, "gopls")
		installFakeBinary(t, goBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"pathbin": "ok",
			"gobin":   "ok",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		c := startWithFakeLSP(t, StartGopls(t.Logf), root)
		if c == nil {
			t.Fatal("expected client")
		}
		launches := readLaunchLog(t, launchLog)
		if len(launches) != 1 || launches[0] != primary {
			t.Fatalf("launches = %v, want single launch of %q", launches, primary)
		}
	})

	t.Run("broken shim falls back to GOBIN, logs diagnostic, and isolates onExit", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		shim := installFakeBinary(t, pathDir, "gopls")
		fallback := installFakeBinary(t, goBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"shimdir": "exit-init",
			"gobin":   "ok",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		var logMu sync.Mutex
		var logs []string
		logf := func(format string, args ...any) {
			logMu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			logMu.Unlock()
		}

		exitCh := make(chan error, 4)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c, err := StartGopls(logf)(ctx, root, nil, func(exitErr error) {
			exitCh <- exitErr
		})
		if err != nil {
			t.Fatalf("StartGopls failed despite working fallback: %v", err)
		}
		t.Cleanup(func() { c.Shutdown(5 * time.Second) })

		launches := readLaunchLog(t, launchLog)
		if len(launches) != 2 || launches[0] != shim || launches[1] != fallback {
			t.Fatalf("launches = %v, want [%q %q]", launches, shim, fallback)
		}
		select {
		case exitErr := <-exitCh:
			t.Fatalf("failed shim candidate polluted outer onExit: %v", exitErr)
		default:
		}
		logMu.Lock()
		joined := strings.Join(logs, "\n")
		logMu.Unlock()
		if !strings.Contains(joined, "shim error: gopls is not active for toolchain") || !strings.Contains(joined, fallback) {
			t.Fatalf("fallback log missing original diagnostic or selected path: %q", joined)
		}
	})

	t.Run("explicit SEE_GOPLS does not fall back", func(t *testing.T) {
		root := t.TempDir()
		explicitDir := filepath.Join(t.TempDir(), "explicit")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(explicitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		explicitBin := installFakeBinary(t, explicitDir, "gopls")
		installFakeBinary(t, goBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"explicit": "exit-init",
			"gobin":    "ok",
		})
		t.Setenv("SEE_GOPLS", explicitBin)
		t.Setenv("PATH", t.TempDir())
		t.Setenv("GOBIN", goBinDir)

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := StartGopls(t.Logf)(ctx, root, nil, func(error) {})
		if err == nil {
			t.Fatal("expected explicit SEE_GOPLS failure without fallback")
		}
		launches := readLaunchLog(t, launchLog)
		if len(launches) != 1 || launches[0] != explicitBin {
			t.Fatalf("launches = %v, want only explicit candidate %q", launches, explicitBin)
		}
	})

	t.Run("workspace fallback candidate is skipped under Policy A", func(t *testing.T) {
		root := t.TempDir()
		secondRoot := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		wsBinDir := filepath.Join(secondRoot, "wsbin")
		safeGoPath := t.TempDir()
		safeBinDir := filepath.Join(safeGoPath, "bin")
		for _, dir := range []string{pathDir, wsBinDir, safeBinDir} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		shim := installFakeBinary(t, pathDir, "gopls")
		wsBin := installFakeBinary(t, wsBinDir, "gopls")
		safeBin := installFakeBinary(t, safeBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"shimdir": "exit-init",
			"wsbin":   "ok",
			"bin":     "ok",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", wsBinDir)
		t.Setenv("GOPATH", safeGoPath)

		folders := []lsp.WorkspaceFolder{
			{URI: uri.FromPath(root), Name: "primary"},
			{URI: uri.FromPath(secondRoot), Name: "secondary"},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c, err := StartGopls(t.Logf)(ctx, root, folders, func(error) {})
		if err != nil {
			t.Fatalf("StartGopls failed to skip workspace candidate and use GOPATH/bin: %v", err)
		}
		t.Cleanup(func() { c.Shutdown(5 * time.Second) })

		launches := readLaunchLog(t, launchLog)
		for _, l := range launches {
			if l == wsBin {
				t.Fatalf("Policy A violated: executed workspace candidate %q (launches=%v)", wsBin, launches)
			}
		}
		if len(launches) != 2 || launches[0] != shim || launches[1] != safeBin {
			t.Fatalf("launches = %v, want [%q %q]", launches, shim, safeBin)
		}
	})

	t.Run("timeout and protocol errors do not retry", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			behavior string
			timeout  time.Duration
			wantErr  error
		}{
			{name: "timeout", behavior: "hang", timeout: 1 * time.Second, wantErr: context.DeadlineExceeded},
			{name: "rpc-error", behavior: "rpc-error", timeout: 5 * time.Second},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				pathDir := filepath.Join(t.TempDir(), "primary")
				goBinDir := filepath.Join(t.TempDir(), "gobin")
				if err := os.MkdirAll(pathDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(goBinDir, 0o755); err != nil {
					t.Fatal(err)
				}
				primary := installFakeBinary(t, pathDir, "gopls")
				installFakeBinary(t, goBinDir, "gopls")
				launchLog := setupEnv(t, map[string]string{
					"primary": tc.behavior,
					"gobin":   "ok",
				})
				t.Setenv("PATH", pathDir)
				t.Setenv("GOBIN", goBinDir)

				ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
				defer cancel()
				_, err := StartGopls(t.Logf)(ctx, root, nil, func(error) {})
				if err == nil {
					t.Fatalf("expected %s failure", tc.name)
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s error = %v, want %v", tc.name, err, tc.wantErr)
				}
				if tc.name == "rpc-error" {
					var rpcErr *lsp.Error
					if !errors.As(err, &rpcErr) || rpcErr.Code != -32603 {
						t.Fatalf("rpc-error = %v, want *lsp.Error with code -32603", err)
					}
				}
				launches := readLaunchLog(t, launchLog)
				if len(launches) != 1 || launches[0] != primary {
					t.Fatalf("launches = %v, want no retry past %q", launches, primary)
				}
			})
		}
	})

	t.Run("all candidates fail keeps primary diagnostic", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		shim := installFakeBinary(t, pathDir, "gopls")
		fallback := installFakeBinary(t, goBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"shimdir": "exit-init",
			"gobin":   "exit-init-fallback",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		var logs []string
		logf := func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := StartGopls(logf)(ctx, root, nil, func(error) {})
		if err == nil {
			t.Fatal("expected failure when all candidates exit")
		}
		if !strings.Contains(err.Error(), "shim error: gopls is not active for toolchain") {
			t.Fatalf("error lost primary failure diagnostic: %v", err)
		}
		joined := strings.Join(logs, "\n")
		if !strings.Contains(joined, fallback) || !strings.Contains(joined, "fallback error: secondary binary crashed") {
			t.Fatalf("logs missing fallback failure diagnostic: %v", logs)
		}
		launches := readLaunchLog(t, launchLog)
		if len(launches) != 2 || launches[0] != shim || launches[1] != fallback {
			t.Fatalf("launches = %v, want [%q %q]", launches, shim, fallback)
		}
	})

	t.Run("broken shim followed by rpc error returns rpc error", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		shim := installFakeBinary(t, pathDir, "gopls")
		fallback := installFakeBinary(t, goBinDir, "gopls")
		launchLog := setupEnv(t, map[string]string{
			"shimdir": "exit-init",
			"gobin":   "rpc-error",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		var logs []string
		logf := func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := StartGopls(logf)(ctx, root, nil, func(error) {})
		if err == nil {
			t.Fatal("expected fallback RPC error")
		}
		var rpcErr *lsp.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != -32603 {
			t.Fatalf("error = %v, want *lsp.Error with code -32603", err)
		}
		if errors.Is(err, lsp.ErrExitedBeforeReady) {
			t.Fatalf("fallback RPC error should not be masked as ErrExitedBeforeReady: %v", err)
		}
		joined := strings.Join(logs, "\n")
		if !strings.Contains(joined, shim) || !strings.Contains(joined, fallback) {
			t.Fatalf("logs missing initial shim or fallback path: %v", logs)
		}
		launches := readLaunchLog(t, launchLog)
		if len(launches) != 2 || launches[0] != shim || launches[1] != fallback {
			t.Fatalf("launches = %v, want [%q %q]", launches, shim, fallback)
		}
	})

	t.Run("symlink to same broken binary is deduplicated", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		shim := installFakeBinary(t, pathDir, "gopls")
		linkName := filepath.Join(goBinDir, filepath.Base(shim))
		if err := os.Symlink(shim, linkName); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		launchLog := setupEnv(t, map[string]string{
			"shimdir": "exit-init",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := StartGopls(t.Logf)(ctx, root, nil, func(error) {})
		if err == nil {
			t.Fatal("expected failure")
		}
		launches := readLaunchLog(t, launchLog)
		if len(launches) != 1 || launches[0] != shim {
			t.Fatalf("launches = %v, want single launch of [%q]", launches, shim)
		}
	})

	t.Run("accepted fallback crashing right after init delivers onExit", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(t.TempDir(), "shimdir")
		goBinDir := filepath.Join(t.TempDir(), "gobin")
		if err := os.MkdirAll(pathDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(goBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		installFakeBinary(t, pathDir, "gopls")
		installFakeBinary(t, goBinDir, "gopls")
		setupEnv(t, map[string]string{
			"shimdir": "exit-init",
			"gobin":   "crash-after-init",
		})
		t.Setenv("PATH", pathDir)
		t.Setenv("GOBIN", goBinDir)

		exitCh := make(chan error, 2)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c, err := StartGopls(t.Logf)(ctx, root, nil, func(exitErr error) {
			exitCh <- exitErr
		})
		if err != nil {
			t.Fatalf("StartGopls = %v", err)
		}
		t.Cleanup(func() { c.Shutdown(5 * time.Second) })
		select {
		case exitErr := <-exitCh:
			if exitErr == nil || !strings.Contains(exitErr.Error(), "post-init crash") {
				t.Fatalf("unexpected onExit error: %v", exitErr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("accepted fallback post-init exit was lost")
		}
	})

	t.Run("attemptExitGate suppresses rejected attempts and flushes handoff exits", func(t *testing.T) {
		var delivered []error
		outer := func(err error) { delivered = append(delivered, err) }

		rejected := &attemptExitGate{forward: outer}
		rejected.onExit(errors.New("late rejected exit"))
		if len(delivered) != 0 {
			t.Fatalf("rejected gate forwarded exit: %v", delivered)
		}

		accepted := &attemptExitGate{forward: outer}
		handoffErr := errors.New("exited during handoff")
		accepted.onExit(handoffErr)
		if len(delivered) != 0 {
			t.Fatalf("unaccepted gate forwarded exit prematurely: %v", delivered)
		}
		accepted.accept()
		if len(delivered) != 1 || delivered[0] != handoffErr {
			t.Fatalf("accepted gate delivered %v, want [%v]", delivered, handoffErr)
		}
	})
}
