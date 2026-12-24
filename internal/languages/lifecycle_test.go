package languages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/proc"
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
