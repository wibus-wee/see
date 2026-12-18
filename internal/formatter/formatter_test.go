package formatter

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"see/internal/proc"
)

func TestComputeMinimalLineEditsAndUndoSpan(t *testing.T) {
	before := "line 1\nline 2\nline 3\nline 4\nline 5\n"
	after := "line 1\nline TWO\nline 3\nline 4\nline FIVE\n"
	edits := ComputeMinimalLineEdits(before, after)
	if len(edits) != 2 {
		t.Fatalf("expected 2 isolated line edits, got %+v", edits)
	}
	if edits[0].Text != "line TWO\n" || edits[1].Text != "line FIVE\n" {
		t.Fatalf("unexpected minimal edits: %+v", edits)
	}
	got := before
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		got = got[:e.Start] + e.Text + got[e.End:]
	}
	if got != after {
		t.Fatalf("reconstructed %q != %q", got, after)
	}
}

func TestConvertByteRangeUTF16WithEmoji(t *testing.T) {
	text := "a😀b\nc\n"
	ro := ConvertByteRange(text, 5, 6)
	if ro.RuneStart != 2 || ro.RuneEnd != 3 || ro.UTF16Start != 3 || ro.UTF16End != 4 {
		t.Fatalf("unexpected surrogate UTF-16 offsets: %+v", ro)
	}
}

func buildUpperCaseTestFormatter(t *testing.T, outBin string) {
	t.Helper()
	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "main.go")
	src := `package main

import (
	"io"
	"os"
	"strings"
)

func main() {
	if len(os.Args) > 1 {
		in, err := os.ReadFile(os.Args[1])
		if err != nil {
			os.Exit(1)
		}
		if err := os.WriteFile(os.Args[1], []byte(strings.ToUpper(string(in))), 0o600); err != nil {
			os.Exit(1)
		}
		return
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	_, _ = io.WriteString(os.Stdout, strings.ToUpper(string(in)))
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := proc.Command("go", "build", "-o", outBin, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build test formatter %s: %v\n%s", outBin, err, out)
	}
}

func TestProbeCachePolicyAAndMarkerInvalidation(t *testing.T) {
	ws := t.TempDir()
	extDir := t.TempDir()
	binName := "customfmt"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	goodBin := filepath.Join(extDir, binName)
	buildUpperCaseTestFormatter(t, goodBin)
	goodBytes, err := os.ReadFile(goodBin)
	if err != nil {
		t.Fatal(err)
	}
	evilBin := filepath.Join(ws, binName)
	if err := os.WriteFile(evilBin, goodBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(ws, ".customfmt")
	_ = os.WriteFile(marker, []byte("{}"), 0o600)
	target := filepath.Join(ws, "sub", "hello.cstm")
	_ = os.MkdirAll(filepath.Dir(target), 0o755)
	_ = os.WriteFile(target, []byte("hello"), 0o600)

	evilPreset := Preset{
		ID:         "custom",
		Binaries:   []string{evilBin},
		Extensions: []string{".cstm"},
		Markers:    []string{".customfmt"},
	}
	evilCache := NewProbeCache(evilPreset)
	if _, err := evilCache.Resolve([]string{ws}, target); !errors.Is(err, proc.ErrUntrustedExecutable) {
		t.Fatalf("expected Policy A denial for workspace formatter, got %v", err)
	}

	goodPreset := Preset{
		ID:             "custom",
		Binaries:       []string{goodBin},
		Extensions:     []string{".cstm"},
		Markers:        []string{".customfmt"},
		SupportsStream: true,
		BuildArgs:      func(string, *RangeOffsets) []string { return nil },
		BuildFileArgs:  func(p string) []string { return []string{p} },
	}
	cache := NewProbeCache(goodPreset)
	tool, err := cache.Resolve([]string{ws}, target)
	if err != nil {
		t.Fatal(err)
	}
	edits, formatted, err := FormatText(context.Background(), tool, target, "hello\n", RunOptions{DenyRoots: []string{ws}})
	if err != nil || formatted != "HELLO\n" || len(edits) != 1 {
		t.Fatalf("unexpected format result: edits=%+v fmt=%q err=%v", edits, formatted, err)
	}

	// Delete marker and invalidate -> formatter no longer activates!
	_ = os.Remove(marker)
	cache.Invalidate(marker)
	if _, err := cache.Resolve([]string{ws}, target); !errors.Is(err, ErrNoFormatter) {
		t.Fatalf("expected ErrNoFormatter after marker removal, got %v", err)
	}

	// FormatLargeFileStream works without buffering string in memory
	streamTool := ResolvedTool{
		Preset: Preset{
			ID:             "custom-stream",
			SupportsStream: true,
			BuildFileArgs:  func(p string) []string { return []string{p} },
		},
		Executable: goodBin,
		Root:       ws,
	}
	outTmp, cleanup, err := FormatLargeFileStream(context.Background(), streamTool, target, func(w io.Writer) error {
		_, e := io.WriteString(w, "big stream payload\n")
		return e
	}, RunOptions{DenyRoots: []string{ws}})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	b, _ := os.ReadFile(outTmp)
	if string(b) != "BIG STREAM PAYLOAD\n" {
		t.Fatalf("unexpected streamed output %q", b)
	}
}
