//go:build unix

package ipc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"see/internal/datadir"
)

const maxUnixSunPath = 96

// Lock represents an exclusive cross-process startup lock held during cold start.
type Lock struct {
	f *os.File
}

// Unlock releases the startup lock.
func (l *Lock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// DefaultEndpoint resolves a user-private Unix domain socket path for IPC.
func DefaultEndpoint() (string, error) {
	if env := os.Getenv(EnvEndpoint); env != "" {
		return env, nil
	}
	r, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	locksDir := r.LocksDir()
	if locksDir == "" {
		return "", errors.New("ipc: cannot resolve locks directory")
	}
	sock := filepath.Join(locksDir, fmt.Sprintf("see-ipc-v%d.sock", ProtocolVersion))
	if len(sock) <= maxUnixSunPath {
		return sock, nil
	}
	// macOS caps sun_path at 104 bytes; hash long app-data paths under a
	// user-private short directory.
	sum := sha256.Sum256([]byte(locksDir))
	baseDir := os.TempDir()
	shortDir := filepath.Join(baseDir, fmt.Sprintf("see-ipc-%d-%s", os.Getuid(), hex.EncodeToString(sum[:6])))
	shortSock := filepath.Join(shortDir, fmt.Sprintf("v%d.sock", ProtocolVersion))
	if len(shortSock) > maxUnixSunPath {
		shortDir = filepath.Join("/tmp", fmt.Sprintf("see-ipc-%d-%s", os.Getuid(), hex.EncodeToString(sum[:6])))
		shortSock = filepath.Join(shortDir, fmt.Sprintf("v%d.sock", ProtocolVersion))
	}
	return shortSock, nil
}

// DefaultLockPath returns the mutex file paired with endpoint for cold-start races.
func DefaultLockPath(endpoint string) string {
	return endpoint + ".lock"
}

// IsolatedEndpoint returns a unique user-private Unix socket path for an isolated
// (-n / --new-instance) See process, staying within macOS's 104-byte sun_path limit.
func IsolatedEndpoint() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	suffix := hex.EncodeToString(raw[:])
	if r, err := datadir.Resolve(); err == nil {
		if locksDir := r.LocksDir(); locksDir != "" {
			sock := filepath.Join(locksDir, fmt.Sprintf("see-ipc-v%d-%s.sock", ProtocolVersion, suffix))
			if len(sock) <= maxUnixSunPath {
				return sock, nil
			}
		}
	}
	baseDir := os.TempDir()
	shortDir := filepath.Join(baseDir, fmt.Sprintf("see-ipc-%d-%s", os.Getuid(), suffix))
	shortSock := filepath.Join(shortDir, fmt.Sprintf("v%d.sock", ProtocolVersion))
	if len(shortSock) > maxUnixSunPath {
		shortDir = filepath.Join("/tmp", fmt.Sprintf("see-ipc-%d-%s", os.Getuid(), suffix))
		shortSock = filepath.Join(shortDir, fmt.Sprintf("v%d.sock", ProtocolVersion))
	}
	return shortSock, nil
}

// AcquireStartupLock acquires an exclusive lock serializing instance startup.
func AcquireStartupLock(ctx context.Context, lockPath string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(filepath.Dir(lockPath), 0o700)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Lock{f: f}, nil
		}
		if ctx != nil && ctx.Err() != nil {
			_ = f.Close()
			return nil, ctx.Err()
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func listenPlatform(endpoint string) (net.Listener, string, string, func(), error) {
	dir := filepath.Dir(endpoint)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", "", nil, err
	}
	if err := verifyPrivateDir(dir); err != nil {
		return nil, "", "", nil, err
	}
	// Remove a stale socket only if nobody is actively listening on it.
	if _, err := os.Lstat(endpoint); err == nil {
		if Probe(context.Background(), endpoint) {
			return nil, "", "", nil, fmt.Errorf("ipc endpoint already active: %s", endpoint)
		}
		_ = os.Remove(endpoint)
	}
	ln, err := net.Listen("unix", endpoint)
	if err != nil {
		return nil, "", "", nil, err
	}
	if err := os.Chmod(endpoint, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(endpoint)
		return nil, "", "", nil, err
	}
	cleanup := func() { _ = os.Remove(endpoint) }
	return ln, endpoint, "", cleanup, nil
}

func dialPlatform(ctx context.Context, endpoint string) (net.Conn, string, error) {
	if fi, err := os.Lstat(endpoint); err == nil {
		if err := verifyPrivateDir(filepath.Dir(endpoint)); err != nil {
			return nil, "", err
		}
		if fi.Mode()&0o077 != 0 {
			return nil, "", fmt.Errorf("insecure ipc socket permissions: %o", fi.Mode().Perm())
		}
	}
	var d net.Dialer
	if ctx == nil {
		d.Timeout = 2 * time.Second
		ctx = context.Background()
	}
	conn, err := d.DialContext(ctx, "unix", endpoint)
	return conn, "", err
}

func verifyPrivateDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("ipc directory must not be a symlink: %s", dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("ipc directory owned by uid %d, expected %d", st.Uid, os.Getuid())
	}
	if fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(dir, 0o700)
	}
	return nil
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
