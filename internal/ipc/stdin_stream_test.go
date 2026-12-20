package ipc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"see/internal/datadir"
)

type errAfterBytesReader struct {
	data []byte
	err  error
	sent bool
}

func (r *errAfterBytesReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.data)
		return n, nil
	}
	return 0, r.err
}

func closeAndCleanupStdinStream(t *testing.T, s *StdinStream) {
	t.Helper()
	t.Cleanup(func() {
		if s == nil {
			return
		}
		if s.f != nil {
			_ = s.f.Close()
			s.f = nil
		}
		_ = CleanupStdinStream(s.Path)
	})
}

func TestStdinStatusStates(t *testing.T) {
	// Empty path reports done=true, truncated=false.
	if done, truncated := StdinStatus(""); !done || truncated {
		t.Fatalf("StdinStatus(\"\") = (%v, %v), want (true, false)", done, truncated)
	}

	dir := t.TempDir()
	s, err := CreateStdinStream(dir, 128)
	if err != nil {
		t.Fatalf("CreateStdinStream: %v", err)
	}
	closeAndCleanupStdinStream(t, s)

	// Active stream (no .done marker yet).
	if done, truncated := StdinStatus(s.Path); done || truncated {
		t.Fatalf("StdinStatus(active) = (%v, %v), want (false, false)", done, truncated)
	}

	// EOF state.
	if err := os.WriteFile(s.DonePath, []byte("eof\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if done, truncated := StdinStatus(s.Path); !done || truncated {
		t.Fatalf("StdinStatus(eof) = (%v, %v), want (true, false)", done, truncated)
	}

	// Truncated state.
	if err := os.WriteFile(s.DonePath, []byte("truncated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if done, truncated := StdinStatus(s.Path); !done || !truncated {
		t.Fatalf("StdinStatus(truncated) = (%v, %v), want (true, true)", done, truncated)
	}

	// Error state.
	if err := os.WriteFile(s.DonePath, []byte("error\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if done, truncated := StdinStatus(s.Path); !done || truncated {
		t.Fatalf("StdinStatus(error) = (%v, %v), want (true, false)", done, truncated)
	}
}

func TestStdinStreamPumpErrorsAndEOF(t *testing.T) {
	t.Run("nil and closed stream", func(t *testing.T) {
		var nilStream *StdinStream
		res := nilStream.Pump(context.Background(), strings.NewReader("hi"))
		if res.Err == nil {
			t.Fatalf("nil Pump = %+v, want error", res)
		}

		s, err := CreateStdinStream(t.TempDir(), 64)
		if err != nil {
			t.Fatal(err)
		}
		defer CleanupStdinStream(s.Path)
		_ = s.Pump(context.Background(), strings.NewReader("first"))
		// Second Pump on already-closed stream returns error.
		res2 := s.Pump(context.Background(), strings.NewReader("second"))
		if res2.Err == nil {
			t.Fatalf("closed Pump = %+v, want error", res2)
		}
	})

	t.Run("reader error writes error marker and returns error", func(t *testing.T) {
		s, err := CreateStdinStream(t.TempDir(), 1024)
		if err != nil {
			t.Fatal(err)
		}
		defer CleanupStdinStream(s.Path)

		readErr := errors.New("broken pipe")
		res := s.Pump(context.Background(), &errAfterBytesReader{
			data: []byte("partial-data"),
			err:  readErr,
		})
		if !errors.Is(res.Err, readErr) {
			t.Fatalf("Pump err = %v, want %v", res.Err, readErr)
		}
		if res.BytesWritten != int64(len("partial-data")) {
			t.Fatalf("BytesWritten = %d, want %d", res.BytesWritten, len("partial-data"))
		}
		marker, err := os.ReadFile(s.DonePath)
		if err != nil || string(marker) != "error\n" {
			t.Fatalf("DonePath content = (%q, %v), want \"error\\n\"", string(marker), err)
		}
		if done, truncated := StdinStatus(s.Path); !done || truncated {
			t.Fatalf("StdinStatus after error = (%v, %v), want (true, false)", done, truncated)
		}
	})

	t.Run("context canceled before read", func(t *testing.T) {
		s, err := CreateStdinStream(t.TempDir(), 1024)
		if err != nil {
			t.Fatal(err)
		}
		defer CleanupStdinStream(s.Path)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res := s.Pump(ctx, strings.NewReader("ignored"))
		if !res.Cancelled || res.Err != nil {
			t.Fatalf("canceled Pump = %+v, want Cancelled=true Err=nil", res)
		}
	})

	t.Run("EOF flushes trailing incomplete UTF-8 carry", func(t *testing.T) {
		s, err := CreateStdinStream(t.TempDir(), 1024)
		if err != nil {
			t.Fatal(err)
		}
		defer CleanupStdinStream(s.Path)

		// Pass 2 leading bytes of a 3-byte UTF-8 sequence followed by EOF.
		raw := []byte{'a', 'b', 0xE4, 0xB8}
		res := s.Pump(context.Background(), bytes.NewReader(raw))
		if res.Err != nil || res.Truncated || res.BytesWritten != int64(len(raw)) {
			t.Fatalf("EOF carry Pump = %+v, want BytesWritten=%d", res, len(raw))
		}
		got, err := os.ReadFile(s.Path)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("file content = (%x, %v), want %x", got, err, raw)
		}
		if done, truncated := StdinStatus(s.Path); !done || truncated {
			t.Fatalf("StdinStatus after EOF = (%v, %v), want (true, false)", done, truncated)
		}
	})
}

func TestStdinStreamHelpersAndEdgeCases(t *testing.T) {
	t.Run("CreateStdinStream default dir and empty cache error", func(t *testing.T) {
		cacheDir := t.TempDir()
		t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: cacheDir}))

		s, err := CreateStdinStream("", 0)
		if err != nil {
			t.Fatalf("CreateStdinStream default: %v", err)
		}
		defer CleanupStdinStream(s.Path)
		if s.MaxBytes != DefaultMaxStdinBytes {
			t.Fatalf("MaxBytes = %d, want %d", s.MaxBytes, DefaultMaxStdinBytes)
		}
		_ = s.Pump(context.Background(), io.LimitReader(strings.NewReader(""), 0))

		t.Cleanup(datadir.SetForTest(&datadir.Root{Cache: ""}))
		if _, err := CreateStdinStream("", 64); err == nil {
			t.Fatal("CreateStdinStream with empty Cache succeeded, want error")
		}
	})

	t.Run("empty path no-ops", func(t *testing.T) {
		if err := SignalStdinCancel(""); err != nil {
			t.Fatalf("SignalStdinCancel(\"\") = %v", err)
		}
		if IsStdinCancelled("") {
			t.Fatal("IsStdinCancelled(\"\") = true, want false")
		}
		if err := CleanupStdinStream(""); err != nil {
			t.Fatalf("CleanupStdinStream(\"\") = %v", err)
		}
	})

	t.Run("CompleteUTF8Prefix cases", func(t *testing.T) {
		if c, carry := CompleteUTF8Prefix(nil); c != nil || carry != nil {
			t.Fatalf("empty = (%v, %v), want (nil, nil)", c, carry)
		}
		if c, carry := CompleteUTF8Prefix([]byte("abc")); !bytes.Equal(c, []byte("abc")) || carry != nil {
			t.Fatalf("ascii = (%q, %v)", c, carry)
		}
		full := []byte("世")
		if c, carry := CompleteUTF8Prefix(full); !bytes.Equal(c, full) || carry != nil {
			t.Fatalf("complete multibyte = (%x, %v)", c, carry)
		}
	})

	t.Run("WaitUntilStdinReadyOrClosed states", func(t *testing.T) {
		s, err := CreateStdinStream(t.TempDir(), 64)
		if err != nil {
			t.Fatal(err)
		}
		closeAndCleanupStdinStream(t, s)

		// Timeout returns nil.
		if err := WaitUntilStdinReadyOrClosed(context.Background(), s.Path, 5*time.Millisecond); err != nil {
			t.Fatalf("timeout WaitUntilStdinReadyOrClosed = %v, want nil", err)
		}

		// Canceled context returns context.Canceled.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := WaitUntilStdinReadyOrClosed(ctx, s.Path, time.Second); !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx canceled WaitUntilStdinReadyOrClosed = %v, want context.Canceled", err)
		}

		// Cancel marker returns context.Canceled.
		if err := SignalStdinCancel(s.Path); err != nil {
			t.Fatal(err)
		}
		if err := WaitUntilStdinReadyOrClosed(context.Background(), s.Path, time.Second); !errors.Is(err, context.Canceled) {
			t.Fatalf("signal cancel WaitUntilStdinReadyOrClosed = %v, want context.Canceled", err)
		}

		// Done marker returns nil immediately.
		s2, err := CreateStdinStream(t.TempDir(), 64)
		if err != nil {
			t.Fatal(err)
		}
		closeAndCleanupStdinStream(t, s2)
		_ = os.WriteFile(s2.DonePath, []byte("eof\n"), 0o600)
		if err := WaitUntilStdinReadyOrClosed(context.Background(), s2.Path, time.Second); err != nil {
			t.Fatalf("done marker WaitUntilStdinReadyOrClosed = %v, want nil", err)
		}
	})
}
