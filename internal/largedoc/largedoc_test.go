package largedoc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"see/internal/encoding"
	"see/internal/rangeio"
)

func TestSparseCheckpointsBoundedOnLargeFileAndTruncationSafe(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "huge.log")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	// Construct a >2 MiB file with smallLimit=256 KiB and maxCheckpoints=64 to verify bounded index & viewport.
	line := "2026-12-17 INFO log record payload example line for sparse checkpoint test\n"
	data := bytes.Repeat([]byte(line), 40000) // ~2.88 MiB, 40k lines
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	doc, err := Open(p, Options{SmallLimit: 256 << 10, MaxCheckpoints: 64})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if doc.Tier() != TierDiskBacked {
		t.Fatalf("Tier = %v, want TierDiskBacked", doc.Tier())
	}
	if doc.CheckpointCount() > 64 {
		t.Fatalf("CheckpointCount = %d exceeded budget 64", doc.CheckpointCount())
	}
	if doc.LineCount() < 40000 {
		t.Fatalf("LineCount = %d, want >= 40000", doc.LineCount())
	}

	// Far jump near EOF reads only bounded viewport.
	lines, err := doc.Viewport(context.Background(), 39990, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "2026-12-17 INFO") {
		t.Fatalf("Viewport near EOF unexpected: %+v", lines)
	}

	// External truncation during read must surface ErrChanged cleanly with ZERO SIGBUS / panic.
	if err := os.Truncate(p, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Viewport(context.Background(), 100, 5); !errors.Is(err, rangeio.ErrChanged) {
		t.Fatalf("expected rangeio.ErrChanged after external truncate, got %v", err)
	}
}

func TestCoalescedTypingAndLinearBatchEditAndLongLineGuard(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "edit.txt")
	base := strings.Repeat("alpha beta gamma delta\n", 100)
	if err := os.WriteFile(p, []byte(base), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := Open(p, Options{SmallLimit: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	for i := 0; i < 50; i++ {
		if err := doc.Insert(int64(i), "x"); err != nil {
			t.Fatal(err)
		}
	}
	// Sequential typing coalesces into at most 2 pieces (prefix add + base suffix).
	if doc.PieceCount() > 2 {
		t.Fatalf("sequential typing did not coalesce: pieces=%d", doc.PieceCount())
	}

	// O(N) sorted batch edit replacing multiple spans.
	var edits []TextEdit
	for i := 0; i < 200; i++ {
		pos := int64(i * 5)
		edits = append(edits, TextEdit{Start: pos, End: pos + 1, Text: "Z"})
	}
	if err := doc.BatchEdit(edits); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "out.txt")
	if err := doc.SaveTo(outPath, nil, true); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(saved), "ZxxxxZxxxx") {
		t.Fatalf("batch edit output mismatch prefix: %q", string(saved[:20]))
	}

	// Single long line exceeding limit switches into ReadOnlyLongLine protection.
	longPath := filepath.Join(dir, "minified.js")
	if err := os.WriteFile(longPath, bytes.Repeat([]byte("a"), 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	longDoc, err := Open(longPath, Options{SmallLimit: 2048, MaxSafeEditLineBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer longDoc.Close()
	if !longDoc.LongLineProtected() || longDoc.Writable() {
		t.Fatalf("expected ReadOnly long-line protection, got longLineRO=%v writable=%v", longDoc.LongLineProtected(), longDoc.Writable())
	}
	if err := longDoc.Insert(0, "y"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("expected ErrReadOnly on protected long line, got %v", err)
	}
}

func TestIncrementalAppendPartialUTF8AndNonUTF8MirrorConflict(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	seed := strings.Repeat("header log line\n", 100)
	if err := os.WriteFile(logPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(logPath, Options{SmallLimit: 512})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	// Append first 2 bytes of 3-byte UTF-8 rune '中' (E4 B8 AD) -> held in pendingUTF8.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	runeBytes := []byte("中文\n")
	if _, err := f.Write(runeBytes[:2]); err != nil {
		t.Fatal(err)
	}
	if added, ok, err := doc.RefreshAppended(); err != nil || !ok || added != 0 {
		t.Fatalf("partial UTF-8 refresh = (%d, %v, %v)", added, ok, err)
	}
	if _, err := f.Write(runeBytes[2:]); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	added, ok, err := doc.RefreshAppended()
	if err != nil || !ok || added != 1 {
		t.Fatalf("completed UTF-8 append = (%d, %v, %v)", added, ok, err)
	}

	// Non-UTF-8 disk-backed mirror anchors external conflict check on original encoded file.
	gbPath := filepath.Join(dir, "big.gb18030")
	gbEnc := simplifiedchinese.GB18030.NewEncoder()
	gbData, _, err := transform.Bytes(gbEnc, []byte(strings.Repeat("中文日志记录第一行\n", 600)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gbPath, gbData, 0o600); err != nil {
		t.Fatal(err)
	}
	gbDoc, err := Open(gbPath, Options{SmallLimit: 1024, LocaleHint: "zh-Hans"})
	if err != nil {
		t.Fatal(err)
	}
	defer gbDoc.Close()
	if gbDoc.Spec().Charset != encoding.CharsetGB18030 || !gbDoc.Writable() {
		t.Fatalf("expected writable GB18030 mirror doc, got %+v writable=%v", gbDoc.Spec(), gbDoc.Writable())
	}
	// External modification of raw disk file must be caught on SaveTo(overwrite=false).
	if err := gbDoc.Insert(0, fmt.Sprintf("// %s\n", "新增")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gbPath, append(append([]byte{}, gbData...), 'x'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := gbDoc.SaveTo("", nil, false); !errors.Is(err, rangeio.ErrChanged) {
		t.Fatalf("expected external conflict against raw file, got %v", err)
	}
	// Streaming transform converts GB18030 CRLF -> UTF-8 LF cleanly.
	dstUTF8 := filepath.Join(dir, "converted.txt")
	specUTF8 := encoding.Spec{Charset: encoding.CharsetUTF8}
	if err := TransformFileStream(gbPath, dstUTF8, encoding.Spec{Charset: encoding.CharsetGB18030}, TransformOptions{
		Ending:         NormalizeLF,
		TargetEncoding: &specUTF8,
	}); err != nil {
		t.Fatal(err)
	}
	gotUTF8, err := os.ReadFile(dstUTF8)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotUTF8), "中文日志记录第一行") {
		t.Fatal("streaming transform lost decoded content")
	}
}

func TestSaveToConcurrentInsertNoRace(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "concurrent.txt")
	base := strings.Repeat("concurrent line content for race detection test\n", 3000) // ~144 KiB
	if err := os.WriteFile(p, []byte(base), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := Open(p, Options{SmallLimit: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	outPath := filepath.Join(dir, "snapshot.txt")
	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if err := doc.Insert(0, "edit\n"); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			if err := doc.SaveTo(outPath, nil, true); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent SaveTo/Insert failed: %v", err)
	}
}

func TestSaveToPropagatesEncodingError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "utf8.txt")
	// Put an unrepresentable rune near the start followed by >256 KiB of ASCII so
	// EncodeStream closes the pipe reader while streamLogicalRange is still writing.
	content := "😀 unrepresentable in Windows-1252\n" + strings.Repeat("plain ascii payload line\n", 12000)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := Open(p, Options{SmallLimit: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	dst := filepath.Join(dir, "win1252.txt")
	win1252 := encoding.Spec{Charset: encoding.CharsetWin1252}
	err = doc.SaveTo(dst, &win1252, true)
	if err == nil {
		t.Fatal("expected encoding error when saving emoji to Windows-1252, got nil")
	}
	if errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("SaveTo masked encoding error with io.ErrClosedPipe: %v", err)
	}
	if !errors.Is(err, encoding.ErrUnrepresentable) {
		t.Fatalf("SaveTo error = %v, want encoding.ErrUnrepresentable", err)
	}
}

func TestSaveToConsecutiveSavesUpdateFingerprint(t *testing.T) {
	cases := []struct {
		name       string
		smallLimit int64
		wantTier   Tier
		repeat     int
	}{
		{name: "InMemory", smallLimit: 1 << 20, wantTier: TierInMemory, repeat: 40},
		{name: "DiskBackedUTF8", smallLimit: 4 << 10, wantTier: TierDiskBacked, repeat: 400},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "doc.txt")
			var sb strings.Builder
			for i := 0; i < tc.repeat; i++ {
				fmt.Fprintf(&sb, "orig-line-%04d padding payload text here\n", i)
			}
			if err := os.WriteFile(p, []byte(sb.String()), 0o600); err != nil {
				t.Fatal(err)
			}

			doc, err := Open(p, Options{SmallLimit: tc.smallLimit, MaxCheckpoints: 16})
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()

			if doc.Tier() != tc.wantTier {
				t.Fatalf("Tier = %v, want %v", doc.Tier(), tc.wantTier)
			}

			// First edit + save.
			if err := doc.Insert(0, "first-save\n"); err != nil {
				t.Fatal(err)
			}
			if err := doc.SaveTo("", nil, false); err != nil {
				t.Fatalf("first SaveTo failed: %v", err)
			}

			// Viewport after first save must still work (including disk-backed session).
			lines, err := doc.Viewport(context.Background(), 0, 2)
			if err != nil {
				t.Fatalf("Viewport after first SaveTo failed: %v", err)
			}
			if len(lines) < 2 || lines[0] != "first-save" || !strings.HasPrefix(lines[1], "orig-line-0000") {
				t.Fatalf("Viewport after first SaveTo = %q, want [first-save orig-line-0000...]", lines)
			}

			// Second consecutive edit + save must succeed against refreshed fingerprint.
			if err := doc.Insert(0, "second-save\n"); err != nil {
				t.Fatal(err)
			}
			if err := doc.SaveTo("", nil, false); err != nil {
				t.Fatalf("second consecutive SaveTo failed: %v", err)
			}

			saved, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			wantPrefix := "second-save\nfirst-save\norig-line-0000"
			if !strings.HasPrefix(string(saved), wantPrefix) {
				t.Fatalf("saved file prefix = %q, want prefix %q", string(saved[:min(len(saved), 80)]), wantPrefix)
			}

			lines, err = doc.Viewport(context.Background(), 0, 3)
			if err != nil {
				t.Fatalf("Viewport after second SaveTo failed: %v", err)
			}
			if len(lines) < 3 || lines[0] != "second-save" || lines[1] != "first-save" || !strings.HasPrefix(lines[2], "orig-line-0000") {
				t.Fatalf("Viewport after second SaveTo = %q", lines)
			}

			if tc.repeat >= 300 {
				far, err := doc.Viewport(context.Background(), 250, 2)
				if err != nil {
					t.Fatalf("Viewport past checkpoint after second SaveTo failed: %v", err)
				}
				if len(far) < 2 || !strings.HasPrefix(far[0], "orig-line-0248") || !strings.HasPrefix(far[1], "orig-line-0249") {
					t.Fatalf("far Viewport = %q, want orig-line-0248..0249", far)
				}
			}

			// Genuine external disk modification between saves must still trigger rangeio.ErrChanged.
			if err := os.WriteFile(p, []byte("external modification on disk\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := doc.SaveTo("", nil, false); !errors.Is(err, rangeio.ErrChanged) {
				t.Fatalf("SaveTo after external modification = %v, want rangeio.ErrChanged", err)
			}
		})
	}
}

func TestBatchEditDeletionUpdatesLineCountAndViewport(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "lines.txt")

	const totalOrig = 600
	var sb strings.Builder
	var deleteEnd int64
	const deleteCount = 20
	for i := 0; i < totalOrig; i++ {
		line := fmt.Sprintf("line-%05d payload padding to exceed sparse checkpoint stride\n", i)
		if i == deleteCount {
			deleteEnd = int64(sb.Len())
		}
		sb.WriteString(line)
	}
	if err := os.WriteFile(p, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := Open(p, Options{SmallLimit: 1 << 20, MaxCheckpoints: 32})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if doc.CheckpointCount() < 3 {
		t.Fatalf("expected >= 3 checkpoints for test setup, got %d", doc.CheckpointCount())
	}
	origLineCount := doc.LineCount()

	// Pure deletion with Text: "" (so addBuf remains empty).
	if err := doc.BatchEdit([]TextEdit{{Start: 0, End: deleteEnd, Text: ""}}); err != nil {
		t.Fatal(err)
	}

	wantLineCount := origLineCount - deleteCount
	if got := doc.LineCount(); got != wantLineCount {
		t.Fatalf("LineCount after deleting %d lines = %d, want %d", deleteCount, got, wantLineCount)
	}

	// Query viewport well past the first checkpoint; lines must be shifted by deleteCount.
	const queryStart = 250
	lines, err := doc.Viewport(context.Background(), queryStart, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 5 {
		t.Fatalf("Viewport returned %d lines, want 5", len(lines))
	}
	for i, got := range lines {
		wantPrefix := fmt.Sprintf("line-%05d ", queryStart+deleteCount+i)
		if !strings.HasPrefix(got, wantPrefix) {
			t.Fatalf("Viewport line[%d] = %q, want prefix %q", i, got, wantPrefix)
		}
	}

	// Verify CRLF deletion also decrements line count by exact CRLF count (not 2 per CRLF).
	crlfPath := filepath.Join(dir, "crlf.txt")
	crlfText := "one\r\ntwo\r\nthree\r\nfour\r\n"
	if err := os.WriteFile(crlfPath, []byte(crlfText), 0o600); err != nil {
		t.Fatal(err)
	}
	crlfDoc, err := Open(crlfPath, Options{SmallLimit: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer crlfDoc.Close()

	beforeCRLF := crlfDoc.LineCount()
	// Delete "one\r\ntwo\r\n" (2 CRLF line breaks).
	if err := crlfDoc.BatchEdit([]TextEdit{{Start: 0, End: int64(len("one\r\ntwo\r\n")), Text: ""}}); err != nil {
		t.Fatal(err)
	}
	if got := crlfDoc.LineCount(); got != beforeCRLF-2 {
		t.Fatalf("CRLF LineCount after deleting 2 lines = %d, want %d", got, beforeCRLF-2)
	}
}
