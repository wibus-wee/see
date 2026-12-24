package lsp

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestParseFoldingRanges(t *testing.T) {
	for _, raw := range []string{"", "null", "  null  "} {
		got, err := ParseFoldingRanges(json.RawMessage(raw))
		if err != nil || got != nil {
			t.Fatalf("ParseFoldingRanges(%q) = %+v, %v; want nil, nil", raw, got, err)
		}
	}

	got, err := ParseFoldingRanges(json.RawMessage(`[
		{"startLine":1,"endLine":5,"kind":"comment","startCharacter":2,"endCharacter":10,"collapsedText":"/* ... */"},
		{"startLine":7,"endLine":12,"kind":"imports"},
		{"startLine":15,"endLine":20,"kind":"region"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []FoldingRange{
		{StartLine: 1, EndLine: 5, Kind: FoldingComment, StartCharacter: 2, EndCharacter: 10, CollapsedText: "/* ... */"},
		{StartLine: 7, EndLine: 12, Kind: FoldingImports},
		{StartLine: 15, EndLine: 20, Kind: FoldingRegion},
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	if _, err := ParseFoldingRanges(json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestHasFoldingRangeAndFoldingRanges(t *testing.T) {
	t.Run("supported boolean capability and valid response", func(t *testing.T) {
		f, r, w := newFake(t)
		f.caps = `{"positionEncoding":"utf-8","foldingRangeProvider":true}`
		c := connect(t, f, r, w, nil)
		if !c.HasFoldingRange() {
			t.Fatal("HasFoldingRange = false, want true")
		}

		f.navigation = func(method string, params json.RawMessage) string {
			if method != "textDocument/foldingRange" {
				t.Errorf("unexpected method %q", method)
			}
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			if err := json.Unmarshal(params, &p); err != nil || p.TextDocument.URI != "file:///w/main.go" {
				t.Errorf("unexpected params: %s", params)
			}
			return `[{"startLine":0,"endLine":3,"kind":"imports"},{"startLine":5,"endLine":9}]`
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		ranges, err := c.FoldingRanges(ctx, "file:///w/main.go")
		if err != nil {
			t.Fatal(err)
		}
		if len(ranges) != 2 || ranges[0].Kind != FoldingImports || ranges[1].EndLine != 9 {
			t.Fatalf("ranges = %+v", ranges)
		}
	})

	t.Run("null and error responses", func(t *testing.T) {
		f, r, w := newFake(t)
		f.caps = `{"positionEncoding":"utf-8","foldingRangeProvider":{}}`
		c := connect(t, f, r, w, nil)
		if !c.HasFoldingRange() {
			t.Fatal("HasFoldingRange = false for object capability")
		}

		calls := 0
		f.navigation = func(method string, params json.RawMessage) string {
			calls++
			if calls == 1 {
				return "null"
			}
			return "ERROR" // triggers JSON-RPC error in fakeServer
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		ranges, err := c.FoldingRanges(ctx, "file:///w/main.go")
		if err != nil || ranges != nil {
			t.Fatalf("null folding ranges = %+v, %v", ranges, err)
		}
		if _, err := c.FoldingRanges(ctx, "file:///w/main.go"); err == nil {
			t.Fatal("expected error from failing foldingRange request")
		}
	})

	t.Run("unsupported capability", func(t *testing.T) {
		f, r, w := newFake(t)
		f.caps = `{"positionEncoding":"utf-8"}`
		c := connect(t, f, r, w, nil)
		if c.HasFoldingRange() {
			t.Fatal("HasFoldingRange = true, want false")
		}
	})
}
