package prreview

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestLiveReadOnly196(t *testing.T) {
	if os.Getenv("SEE_TEST_PR196") == "" {
		t.Skip("opt-in public PR read")
	}
	r, e := Load(context.Background(), "../..", 196)
	if e != nil {
		t.Fatal(e)
	}
	if r.Number != 196 || !strings.Contains(r.Diff, "diff --git") || r.Author == "" {
		t.Fatal("missing PR metadata or patch")
	}
	t.Log(r.Number, r.State, len(r.Diff), len(r.Threads))
}
