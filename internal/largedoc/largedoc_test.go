package largedoc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
