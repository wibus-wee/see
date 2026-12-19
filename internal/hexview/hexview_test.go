package hexview

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"see/internal/rangeio"
)

func TestFormat(t *testing.T) {
	got := Format(16, []byte{'A', 0, 0x7f, 'z'})
	if !strings.HasPrefix(got, "0000000000000010  41 00 7F 7A") || !strings.HasSuffix(got, "|A..z|") {
		t.Fatal(got)
	}
	if Rows(0) != 0 || Rows(17) != 2 {
		t.Fatal("wrong row count")
	}
	if PageLen(0, PageBytes) != PageBytes || PageLen(0, PageBytes+3) != PageBytes || PageLen(PageBytes, PageBytes+3) != 3 {
		t.Fatal("wrong page length")
	}
}

func BenchmarkFormatRow(b *testing.B) {
	data := []byte("0123456789abcdef")
	b.ReportAllocs()
	for b.Loop() {
		_ = Format(0x12345678, data)
	}
}

func sessionFor(t *testing.T, data []byte) *rangeio.Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := rangeio.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFindAcrossChunks(t *testing.T) {
	data := bytes.Repeat([]byte{'x'}, rangeio.ScanChunk+32)
	copy(data[rangeio.ScanChunk-2:], "needle")
	s := sessionFor(t, data)
	off, err := Find(context.Background(), s, 0, []byte("needle"))
	if err != nil || off != rangeio.ScanChunk-2 {
		t.Fatalf("offset %d: %v", off, err)
	}
	if _, err = Find(context.Background(), s, off+1, []byte("needle")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected no match: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Find(ctx, s, 0, []byte("needle")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	p, err := Pattern("hex: 00 ff 41")
	if err != nil || !bytes.Equal(p, []byte{0, 255, 65}) {
		t.Fatalf("pattern %x %v", p, err)
	}
	if _, err := Pattern("hex: 0"); err == nil {
		t.Fatal("accepted odd hex")
	}

	// A negative start is an error like Scan's and ReadAt's, never a
	// match outside the file — an empty pattern included.
	if _, err := Find(context.Background(), s, -5, nil); err == nil {
		t.Fatal("empty pattern matched at a negative start")
	}
	if _, err := Find(context.Background(), s, -5, []byte("needle")); err == nil {
		t.Fatal("accepted a negative start")
	}
}

func TestFindEdgeCases(t *testing.T) {
	ctx := context.Background()

	t.Run("boundary match beats later in-chunk match", func(t *testing.T) {
		data := bytes.Repeat([]byte{'x'}, rangeio.ScanChunk+64)
		copy(data[rangeio.ScanChunk-3:], "needle")
		copy(data[rangeio.ScanChunk+10:], "needle")
		s := sessionFor(t, data)

		off, err := Find(ctx, s, 0, []byte("needle"))
		if err != nil || off != rangeio.ScanChunk-3 {
			t.Fatalf("got (%d, %v), want (%d, nil)", off, err, rangeio.ScanChunk-3)
		}
		off, err = Find(ctx, s, off+1, []byte("needle"))
		if err != nil || off != rangeio.ScanChunk+10 {
			t.Fatalf("second match: got (%d, %v), want (%d, nil)", off, err, rangeio.ScanChunk+10)
		}
	})

	t.Run("pattern longer than one chunk", func(t *testing.T) {
		// Pattern spans more than two full ScanChunks, exercising the
		// shift-and-append path in overlap maintenance.
		pattern := make([]byte, 2*rangeio.ScanChunk+37)
		for i := range pattern {
			pattern[i] = byte('a' + (i % 23))
		}
		pattern[0] = 'S'
		pattern[len(pattern)-1] = 'E'

		const matchOff = rangeio.ScanChunk/2 + 19
		data := bytes.Repeat([]byte{'z'}, matchOff+len(pattern)+rangeio.ScanChunk/3)
		copy(data[matchOff:], pattern)
		s := sessionFor(t, data)

		off, err := Find(ctx, s, 0, pattern)
		if err != nil || off != matchOff {
			t.Fatalf("long pattern: got (%d, %v), want (%d, nil)", off, err, matchOff)
		}
		if _, err := Find(ctx, s, matchOff+1, pattern); !errors.Is(err, ErrNotFound) {
			t.Fatalf("long pattern after match: got %v, want ErrNotFound", err)
		}
	})

	t.Run("short chunks and short final chunk", func(t *testing.T) {
		pattern := []byte("0123456789abcdef") // 16 bytes, keep = 15

		// File shorter than pattern.
		sShort := sessionFor(t, []byte("0123456789"))
		if _, err := Find(ctx, sShort, 0, pattern); !errors.Is(err, ErrNotFound) {
			t.Fatalf("short file: got %v, want ErrNotFound", err)
		}

		// Final chunk shorter than keep, with a match ending at EOF.
		data := bytes.Repeat([]byte{'x'}, rangeio.ScanChunk+4)
		wantOff := int64(len(data) - len(pattern))
		copy(data[wantOff:], pattern)
		sTail := sessionFor(t, data)

		off, err := Find(ctx, sTail, 0, pattern)
		if err != nil || off != wantOff {
			t.Fatalf("short final chunk match: got (%d, %v), want (%d, nil)", off, err, wantOff)
		}

		// Final chunk shorter than keep, no match.
		dataNoMatch := bytes.Repeat([]byte{'x'}, rangeio.ScanChunk+4)
		sNoMatch := sessionFor(t, dataNoMatch)
		if _, err := Find(ctx, sNoMatch, 0, pattern); !errors.Is(err, ErrNotFound) {
			t.Fatalf("short final chunk no match: got %v, want ErrNotFound", err)
		}
	})

	t.Run("single-byte pattern", func(t *testing.T) {
		data := bytes.Repeat([]byte{'x'}, 2*rangeio.ScanChunk+5)
		data[rangeio.ScanChunk-1] = 'A'
		data[rangeio.ScanChunk] = 'B'
		data[len(data)-1] = 'C'
		s := sessionFor(t, data)

		for _, tc := range []struct {
			pat  []byte
			want int64
		}{
			{[]byte{'A'}, rangeio.ScanChunk - 1},
			{[]byte{'B'}, rangeio.ScanChunk},
			{[]byte{'C'}, int64(len(data) - 1)},
		} {
			off, err := Find(ctx, s, 0, tc.pat)
			if err != nil || off != tc.want {
				t.Fatalf("pattern %q: got (%d, %v), want (%d, nil)", tc.pat, off, err, tc.want)
			}
		}
		if _, err := Find(ctx, s, 0, []byte{'Z'}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("absent single byte: got %v, want ErrNotFound", err)
		}
	})
}

func TestFindBoundedAllocs(t *testing.T) {
	// Scan 16 chunks so any per-chunk allocation in Find stands out
	// clearly above the baseline cost of rangeio.Session.Scan.
	data := bytes.Repeat([]byte{'x'}, 16*rangeio.ScanChunk)
	s := sessionFor(t, data)
	ctx := context.Background()

	scanAllocs := testing.AllocsPerRun(5, func() {
		if err := s.Scan(ctx, 0, 0, func(off int64, chunk []byte) bool {
			return true
		}); err != nil {
			t.Fatal(err)
		}
	})

	multiPat := []byte("absent-needle")
	multiAllocs := testing.AllocsPerRun(5, func() {
		if _, err := Find(ctx, s, 0, multiPat); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	})
	if extra := multiAllocs - scanAllocs; extra > 2 {
		t.Fatalf("multi-byte Find allocated %.1f extra allocs over Scan (Find=%.1f, Scan=%.1f), want <= 2", extra, multiAllocs, scanAllocs)
	}

	singlePat := []byte{'Z'}
	singleAllocs := testing.AllocsPerRun(5, func() {
		if _, err := Find(ctx, s, 0, singlePat); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	})
	if extra := singleAllocs - scanAllocs; extra > 1 {
		t.Fatalf("single-byte Find allocated %.1f extra allocs over Scan (Find=%.1f, Scan=%.1f), want <= 1", extra, singleAllocs, scanAllocs)
	}
}

func TestFindReportsTheFileChanging(t *testing.T) {
	// The scan of a multi-gigabyte sparse file stays in flight long
	// enough that the version is guaranteed to change mid-scan, so no
	// match position of it can be trusted and the scan must fail
	// loudly rather than mix versions.
	path := filepath.Join(t.TempDir(), "data")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2 << 30); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	s, err := rangeio.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		when := time.Now().Add(2 * time.Second)
		os.Chtimes(path, when, when)
	}()
	if _, err := Find(context.Background(), s, 0, []byte("absent-needle")); !errors.Is(err, rangeio.ErrChanged) {
		t.Fatalf("change mid-scan: %v", err)
	}
}

func BenchmarkFindInSparseFile(b *testing.B) {
	f, err := os.CreateTemp(b.TempDir(), "sparse")
	if err != nil {
		b.Fatal(err)
	}
	const size = int64(1 << 30)
	if err := f.Truncate(size); err != nil {
		b.Fatal(err)
	}
	f.Close()
	s, err := rangeio.Open(f.Name())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Find(context.Background(), s, 0, []byte("absent-needle")); !errors.Is(err, ErrNotFound) {
			b.Fatal(err)
		}
	}
}
