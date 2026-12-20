//go:build windows

package ipc

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"see/internal/atomicfile"
	"see/internal/datadir"
)

type windowsEndpointDescriptor struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

// Lock represents an exclusive cross-process startup lock held during cold start.
type Lock struct {
	f *os.File
}

// Unlock releases the startup lock.
func (l *Lock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, &ol)
	_ = l.f.Close()
	l.f = nil
}

// DefaultEndpoint returns the user-private endpoint metadata file path.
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
	return filepath.Join(locksDir, fmt.Sprintf("see-ipc-v%d.endpoint", ProtocolVersion)), nil
}

// DefaultLockPath returns the lock file paired with endpoint.
func DefaultLockPath(endpoint string) string {
	return endpoint + ".lock"
}

// IsolatedEndpoint returns a unique user-private endpoint path for an isolated
// (-n / --new-instance) See process.
func IsolatedEndpoint() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	suffix := hex.EncodeToString(raw[:])
	if r, err := datadir.Resolve(); err == nil {
		if locksDir := r.LocksDir(); locksDir != "" {
			return filepath.Join(locksDir, fmt.Sprintf("see-ipc-v%d-inst-%s.endpoint", ProtocolVersion, suffix)), nil
		}
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("see-ipc-v%d-inst-%s.endpoint", ProtocolVersion, suffix)), nil
}

// AcquireStartupLock acquires an exclusive Windows file lock serializing cold start.
func AcquireStartupLock(ctx context.Context, lockPath string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		var ol windows.Overlapped
		err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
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
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, "", "", nil, err
	}
	token := hex.EncodeToString(raw[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", "", nil, err
	}
	desc := windowsEndpointDescriptor{
		Addr:  ln.Addr().String(),
		Token: token,
	}
	// If caller passed a file path (default), store descriptor atomically in 0600 file.
	if !strings.Contains(endpoint, "#") {
		if err := os.MkdirAll(filepath.Dir(endpoint), 0o700); err != nil {
			_ = ln.Close()
			return nil, "", "", nil, err
		}
		b, _ := json.Marshal(desc)
		if err := atomicfile.WriteFilePerm(endpoint, 0o600, func(w io.Writer) error {
			_, werr := w.Write(b)
			return werr
		}); err != nil {
			_ = ln.Close()
			return nil, "", "", nil, err
		}
		cleanup := func() { _ = os.Remove(endpoint) }
		return ln, endpoint, token, cleanup, nil
	}
	inline := desc.Addr + "#" + token
	return ln, inline, token, func() {}, nil
}

func dialPlatform(ctx context.Context, endpoint string) (net.Conn, string, error) {
	var addr, token string
	if left, right, ok := strings.Cut(endpoint, "#"); ok {
		addr, token = left, right
	} else {
		b, err := os.ReadFile(endpoint)
		if err != nil {
			return nil, "", err
		}
		var desc windowsEndpointDescriptor
		if err := json.Unmarshal(b, &desc); err != nil {
			return nil, "", err
		}
		addr, token = desc.Addr, desc.Token
	}
	var d net.Dialer
	if ctx == nil {
		d.Timeout = 2 * time.Second
		ctx = context.Background()
	}
	conn, err := d.DialContext(ctx, "tcp", addr)
	return conn, token, err
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
