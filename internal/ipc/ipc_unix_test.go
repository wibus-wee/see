//go:build unix

package ipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"see/internal/datadir"
)

func TestStartupLockExclusivityTimeoutAndUnlock(t *testing.T) {
	var nilLock *Lock
	nilLock.Unlock() // must not panic

	lockPath := filepath.Join(t.TempDir(), "locks", "see.lock")
	lk1, err := AcquireStartupLock(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("AcquireStartupLock(1): %v", err)
	}
	defer lk1.Unlock()

	// Second acquisition while held must fail when context times out.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	lk2, err := AcquireStartupLock(ctx, lockPath)
	if !errors.Is(err, context.DeadlineExceeded) {
		if lk2 != nil {
			lk2.Unlock()
		}
		t.Fatalf("contended AcquireStartupLock = (%v, %v), want context.DeadlineExceeded", lk2, err)
	}

	// Unlock releases the lock (and calling Unlock twice is safe).
	lk1.Unlock()
	lk1.Unlock()

	lk3, err := AcquireStartupLock(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("AcquireStartupLock after Unlock: %v", err)
	}
	lk3.Unlock()
}

func TestDefaultEndpointShortLongHashingAndEnv(t *testing.T) {
	t.Run("env override", func(t *testing.T) {
		want := "/tmp/custom-see-ipc.sock"
		t.Setenv(EnvEndpoint, want)
		got, err := DefaultEndpoint()
		if err != nil || got != want {
			t.Fatalf("DefaultEndpoint() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})

	t.Run("empty locks dir returns error", func(t *testing.T) {
		t.Setenv(EnvEndpoint, "")
		t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: ""}))
		if got, err := DefaultEndpoint(); err == nil {
			t.Fatalf("DefaultEndpoint() with empty Cache = %q, want error", got)
		}
	})

	t.Run("short cache path stays inside locks dir", func(t *testing.T) {
		t.Setenv(EnvEndpoint, "")
		shortBase, err := os.MkdirTemp("/tmp", "s-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(shortBase) })
		t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: shortBase}))

		got, err := DefaultEndpoint()
		if err != nil {
			t.Fatalf("DefaultEndpoint(): %v", err)
		}
		want := filepath.Join(shortBase, "locks", "see-ipc-v1.sock")
		if got != want {
			t.Fatalf("DefaultEndpoint() = %q, want %q", got, want)
		}
		if len(got) > maxUnixSunPath {
			t.Fatalf("short endpoint %q exceeded %d bytes", got, maxUnixSunPath)
		}
	})

	t.Run("long path above 96 bytes hashes to short socket", func(t *testing.T) {
		t.Setenv(EnvEndpoint, "")
		longCache := filepath.Join("/tmp", strings.Repeat("long-segment-", 10), "cache")
		t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: longCache}))

		got, err := DefaultEndpoint()
		if err != nil {
			t.Fatalf("DefaultEndpoint(long): %v", err)
		}
		if len(got) > maxUnixSunPath {
			t.Fatalf("hashed DefaultEndpoint %q has len %d > %d", got, len(got), maxUnixSunPath)
		}
		if !strings.HasSuffix(got, "/v1.sock") {
			t.Fatalf("hashed DefaultEndpoint %q missing /v1.sock suffix", got)
		}

		// Deterministic hash for the same locksDir.
		got2, err := DefaultEndpoint()
		if err != nil || got2 != got {
			t.Fatalf("hashed DefaultEndpoint not deterministic: %q vs %q (err=%v)", got, got2, err)
		}

		// Even with an oversized TMPDIR, fallback to /tmp keeps path <= maxUnixSunPath.
		t.Setenv("TMPDIR", filepath.Join("/tmp", strings.Repeat("x", 80)))
		gotFallback, err := DefaultEndpoint()
		if err != nil {
			t.Fatalf("DefaultEndpoint(long TMPDIR): %v", err)
		}
		if len(gotFallback) > maxUnixSunPath || !strings.HasPrefix(gotFallback, "/tmp/") {
			t.Fatalf("DefaultEndpoint(long TMPDIR) = %q (len %d), want /tmp/... <= %d", gotFallback, len(gotFallback), maxUnixSunPath)
		}

		// IsolatedEndpoint also respects the 96-byte budget with long cache & TMPDIR.
		iso, err := IsolatedEndpoint()
		if err != nil {
			t.Fatalf("IsolatedEndpoint(long TMPDIR): %v", err)
		}
		if len(iso) > maxUnixSunPath || !strings.HasPrefix(iso, "/tmp/") {
			t.Fatalf("IsolatedEndpoint(long TMPDIR) = %q (len %d), want /tmp/... <= %d", iso, len(iso), maxUnixSunPath)
		}
	})
}

func TestUnixSocketHardening(t *testing.T) {
	t.Run("stale socket replacement", func(t *testing.T) {
		ep := testEndpoint(t)
		// Create a stale socket file by binding and closing a raw listener without removing the file.
		rawLn, err := net.Listen("unix", ep)
		if err != nil {
			t.Fatalf("raw net.Listen: %v", err)
		}
		rawLn.(*net.UnixListener).SetUnlinkOnClose(false)
		_ = rawLn.Close()

		if _, err := os.Lstat(ep); err != nil {
			t.Fatalf("expected stale socket file to exist: %v", err)
		}

		srv, err := Listen(ep, nil)
		if err != nil {
			t.Fatalf("Listen failed to replace stale socket: %v", err)
		}
		defer srv.Close()
		if !Probe(context.Background(), ep) {
			t.Fatal("Probe returned false after replacing stale socket")
		}
	})

	t.Run("active endpoint rejection", func(t *testing.T) {
		ep := testEndpoint(t)
		srv1, err := Listen(ep, nil)
		if err != nil {
			t.Fatalf("Listen(1): %v", err)
		}
		defer srv1.Close()

		srv2, err := Listen(ep, nil)
		if err == nil || !strings.Contains(err.Error(), "ipc endpoint already active") {
			if srv2 != nil {
				_ = srv2.Close()
			}
			t.Fatalf("second Listen on active endpoint = (%v, %v), want 'ipc endpoint already active'", srv2, err)
		}
	})

	t.Run("symlink directory rejection", func(t *testing.T) {
		base, err := os.MkdirTemp("/tmp", "see-sym-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(base) })

		realDir := filepath.Join(base, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		symDir := filepath.Join(base, "link")
		if err := os.Symlink(realDir, symDir); err != nil {
			t.Fatal(err)
		}

		symEP := filepath.Join(symDir, "s.sock")
		if srv, err := Listen(symEP, nil); err == nil || !strings.Contains(err.Error(), "must not be a symlink") {
			if srv != nil {
				_ = srv.Close()
			}
			t.Fatalf("Listen in symlink dir = (%v, %v), want symlink rejection", srv, err)
		}

		// Create a real socket inside realDir, then attempt to dial it through symDir.
		realEP := filepath.Join(realDir, "s.sock")
		srv, err := Listen(realEP, nil)
		if err != nil {
			t.Fatalf("Listen(realEP): %v", err)
		}
		defer srv.Close()

		if _, err := Send(context.Background(), symEP, OpenPayload{}); err == nil || !strings.Contains(err.Error(), "must not be a symlink") {
			t.Fatalf("Send via symlink dir = %v, want symlink rejection", err)
		}
	})

	t.Run("loose directory permissions tightened to 0700", func(t *testing.T) {
		base, err := os.MkdirTemp("/tmp", "see-perm-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(base) })

		looseDir := filepath.Join(base, "loose")
		if err := os.Mkdir(looseDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(looseDir, 0o755); err != nil {
			t.Fatal(err)
		}

		ep := filepath.Join(looseDir, "s.sock")
		srv, err := Listen(ep, nil)
		if err != nil {
			t.Fatalf("Listen(looseDir): %v", err)
		}
		defer srv.Close()

		fi, err := os.Lstat(looseDir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("directory permissions after Listen = %o, want 0700", fi.Mode().Perm())
		}
	})

	t.Run("insecure socket mode rejection", func(t *testing.T) {
		ep := testEndpoint(t)
		srv, err := Listen(ep, nil)
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		defer srv.Close()

		if err := os.Chmod(ep, 0o666); err != nil {
			t.Fatalf("chmod 0666: %v", err)
		}
		if _, err := Send(context.Background(), ep, OpenPayload{}); err == nil || !strings.Contains(err.Error(), "insecure ipc socket permissions") {
			t.Fatalf("Send to 0666 socket = %v, want insecure socket permissions error", err)
		}
		if Probe(context.Background(), ep) {
			t.Fatal("Probe returned true for 0666 socket, want false")
		}
	})
}
