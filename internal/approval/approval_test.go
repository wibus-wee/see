package approval

import (
	"path/filepath"
	"testing"
)

func TestDigestSensitivityAndStoreLifecycle(t *testing.T) {
	base := EntrySpec{
		Root:    "/tmp/repo",
		Kind:    KindRunTask,
		Command: "go",
		Args:    []string{"test", "./..."},
		Cwd:     "/tmp/repo",
		Env:     map[string]string{"FOO": "1", "BAR": "2"},
		Options: map[string]any{"verbose": true},
	}
	d1, err := ComputeDigest(base)
	if err != nil || d1 == "" {
		t.Fatalf("ComputeDigest failed: %v", err)
	}

	// Reordered map produces identical digest
	reordered := base
	reordered.Env = map[string]string{"BAR": "2", "FOO": "1"}
	d2, err := ComputeDigest(reordered)
	if err != nil || d2 != d1 {
		t.Fatalf("expected deterministic digest across map order, got %s != %s", d1, d2)
	}

	// Single-byte mutation in args/env/command/options changes digest
	mutArg := base
	mutArg.Args = []string{"test", "./pkg"}
	if d3, _ := ComputeDigest(mutArg); d3 == d1 {
		t.Fatal("arg mutation did not invalidate digest")
	}
	mutEnv := base
	mutEnv.Env = map[string]string{"FOO": "1", "BAR": "3"}
	if d4, _ := ComputeDigest(mutEnv); d4 == d1 {
		t.Fatal("env mutation did not invalidate digest")
	}
	mutCmd := base
	mutCmd.Command = "sh"
	if d5, _ := ComputeDigest(mutCmd); d5 == d1 {
		t.Fatal("command mutation did not invalidate digest")
	}

	// Store persistence and revocation
	storePath := filepath.Join(t.TempDir(), "approvals.json")
	st, err := Load(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.IsApproved("task:test", d1) {
		t.Fatal("unexpected initial approval")
	}
	if err := st.Approve(Record{ID: "task:test", Kind: KindRunTask, Root: base.Root, Digest: d1, Summary: "go test ./..."}); err != nil {
		t.Fatal(err)
	}

	reloaded, err := Load(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.IsApproved("task:test", d1) {
		t.Fatal("expected persisted approval to match digest d1")
	}
	dMut, _ := ComputeDigest(mutArg)
	if reloaded.IsApproved("task:test", dMut) {
		t.Fatal("mutated command incorrectly inherited old digest approval")
	}
	if err := reloaded.Revoke("task:test"); err != nil {
		t.Fatal(err)
	}
	if reloaded.IsApproved("task:test", d1) {
		t.Fatal("expected revoked approval to fail")
	}
}
