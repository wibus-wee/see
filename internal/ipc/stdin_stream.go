package ipc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"see/internal/datadir"
)

// DefaultMaxStdinBytes caps streamed standard input size to protect memory (`REQ-CLI-050`).
const DefaultMaxStdinBytes int64 = 64 << 20

// StdinStream represents an isolated per-invocation standard input buffer file.
type StdinStream struct {
	Path       string
	CancelPath string
	DonePath   string
	MaxBytes   int64
	f          *os.File
}

// StdinPumpResult describes the final state of a streamed stdin pump.
type StdinPumpResult struct {
	BytesWritten int64
	Truncated    bool
	Cancelled    bool
	Err          error
}

// CreateStdinStream allocates a unique 0600 file inside dir (or datadir StdinDir
// when dir == "") so concurrent piped `see -` invocations never overwrite each other.
func CreateStdinStream(dir string, maxBytes int64) (*StdinStream, error) {
	if dir == "" {
		r, err := datadir.Resolve()
		if err != nil {
			return nil, err
		}
		dir = r.StdinDir()
	}
	if dir == "" {
		return nil, errors.New("ipc: cannot resolve stdin directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxStdinBytes
	}
	for {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, fmt.Sprintf("stdin-%s.txt", hex.EncodeToString(raw[:])))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &StdinStream{
			Path:       path,
			CancelPath: path + ".cancel",
			DonePath:   path + ".done",
			MaxBytes:   maxBytes,
			f:          f,
		}, nil
	}
}

// Pump incrementally copies r to the stream file up to MaxBytes, preserving UTF-8
// rune boundaries on cap truncation and aborting promptly if the host cancels.
func (s *StdinStream) Pump(ctx context.Context, r io.Reader) StdinPumpResult {
	if s == nil || s.f == nil {
		return StdinPumpResult{Err: errors.New("ipc: closed stdin stream")}
	}
	defer func() {
		if s.f != nil {
			_ = s.f.Close()
			s.f = nil
		}
	}()

	buf := make([]byte, 32*1024)
	var written int64
	var carry []byte
	for {
		if IsStdinCancelled(s.Path) || (ctx != nil && ctx.Err() != nil) {
			_ = CleanupStdinStream(s.Path)
			return StdinPumpResult{BytesWritten: written, Cancelled: true}
		}
		n, err := r.Read(buf)
		if IsStdinCancelled(s.Path) || (ctx != nil && ctx.Err() != nil) {
			_ = CleanupStdinStream(s.Path)
			return StdinPumpResult{BytesWritten: written, Cancelled: true}
		}
		if n > 0 {
			combined := make([]byte, len(carry)+n)
			copy(combined, carry)
			copy(combined[len(carry):], buf[:n])

			remaining := s.MaxBytes - written
			if int64(len(combined)) > remaining {
				slice := combined[:remaining]
				slice = trimIncompleteUTF8Tail(slice)
				if len(slice) > 0 {
					nw, werr := s.f.Write(slice)
					written += int64(nw)
					if werr != nil {
						return StdinPumpResult{BytesWritten: written, Err: werr}
					}
					_ = s.f.Sync()
				}
				_ = os.WriteFile(s.DonePath, []byte("truncated\n"), 0o600)
				return StdinPumpResult{BytesWritten: written, Truncated: true}
			}

			complete, nextCarry := CompleteUTF8Prefix(combined)
			carry = nextCarry
			if len(complete) > 0 {
				nw, werr := s.f.Write(complete)
				written += int64(nw)
				if werr != nil {
					return StdinPumpResult{BytesWritten: written, Err: werr}
				}
				_ = s.f.Sync()
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(carry) > 0 {
					remaining := s.MaxBytes - written
					if int64(len(carry)) > remaining {
						carry = carry[:remaining]
					}
					nw, werr := s.f.Write(carry)
					written += int64(nw)
					if werr != nil {
						return StdinPumpResult{BytesWritten: written, Err: werr}
					}
				}
				_ = os.WriteFile(s.DonePath, []byte("eof\n"), 0o600)
				return StdinPumpResult{BytesWritten: written}
			}
			_ = os.WriteFile(s.DonePath, []byte("error\n"), 0o600)
			return StdinPumpResult{BytesWritten: written, Err: err}
		}
	}
}

// CompleteUTF8Prefix splits data into a prefix ending cleanly at a UTF-8 rune
// boundary and up to 3 trailing bytes of an incomplete multi-byte sequence.
func CompleteUTF8Prefix(data []byte) (complete, carry []byte) {
	n := len(data)
	if n == 0 {
		return nil, nil
	}
	// Check up to the last 3 bytes for an incomplete UTF-8 sequence start.
	start := max(0, n-3)
	for i := n - 1; i >= start; i-- {
		b := data[i]
		if b&0x80 == 0 {
			// ASCII byte terminates any prior sequence.
			return data, nil
		}
		if b&0xC0 == 0xC0 {
			// Leading byte of a multi-byte rune.
			if utf8.FullRune(data[i:]) {
				return data, nil
			}
			return data[:i], append([]byte(nil), data[i:]...)
		}
	}
	return data, nil
}

func trimIncompleteUTF8Tail(data []byte) []byte {
	complete, _ := CompleteUTF8Prefix(data)
	return complete
}

// SignalStdinCancel notifies the producer reading stdin for path to stop and clean up.
func SignalStdinCancel(streamPath string) error {
	if streamPath == "" {
		return nil
	}
	return os.WriteFile(streamPath+".cancel", []byte("cancel\n"), 0o600)
}

// IsStdinCancelled returns true if the host cancelled the streaming stdin tab.
func IsStdinCancelled(streamPath string) bool {
	if streamPath == "" {
		return false
	}
	_, err := os.Stat(streamPath + ".cancel")
	return err == nil
}

// StdinStatus reads the stream completion status ("eof", "truncated", "error", or "" if active).
func StdinStatus(streamPath string) (done bool, truncated bool) {
	if streamPath == "" {
		return true, false
	}
	b, err := os.ReadFile(streamPath + ".done")
	if err != nil {
		return false, false
	}
	return true, string(b) == "truncated\n"
}

// CleanupStdinStream removes the stream buffer file and companion state markers.
func CleanupStdinStream(streamPath string) error {
	if streamPath == "" {
		return nil
	}
	var firstErr error
	for _, p := range []string{streamPath, streamPath + ".cancel", streamPath + ".done"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// WaitUntilStdinReadyOrClosed polls briefly until either the first chunk arrives or DonePath appears.
func WaitUntilStdinReadyOrClosed(ctx context.Context, streamPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if fi, err := os.Stat(streamPath); err == nil && fi.Size() > 0 {
			return nil
		}
		if _, err := os.Stat(streamPath + ".done"); err == nil {
			return nil
		}
		if IsStdinCancelled(streamPath) {
			return context.Canceled
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}
