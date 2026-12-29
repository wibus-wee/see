package github

import (
	"testing"
	"time"
)

func TestBuildStacksLinearAndStandalone(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	prs := []PullRequestSummary{
		{Number: 103, State: "OPEN", BaseRefName: "feat/client", HeadRefName: "feat/ui", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(3 * time.Minute)},
		{Number: 101, State: "OPEN", BaseRefName: "main", HeadRefName: "feat/types", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(1 * time.Minute)},
		{Number: 102, State: "OPEN", BaseRefName: "feat/types", HeadRefName: "feat/client", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(2 * time.Minute)},
		{Number: 200, State: "OPEN", BaseRefName: "main", HeadRefName: "fix/typo", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(5 * time.Minute)},
	}

	forest := BuildStacks("o/r", "main", prs)
	if len(forest.Stacks) != 1 || len(forest.Standalone) != 1 {
		t.Fatalf("got %d stacks and %d standalone, want 1 and 1", len(forest.Stacks), len(forest.Standalone))
	}
	if forest.Standalone[0].Number != 200 {
		t.Fatalf("standalone = #%d, want #200", forest.Standalone[0].Number)
	}
	st := forest.Stacks[0]
	if st.RootNumber != 101 || st.IsBranching || len(st.Nodes) != 3 || len(st.Paths) != 1 {
		t.Fatalf("unexpected stack: %+v", st)
	}
	wantOrder := []int{101, 102, 103}
	for i, want := range wantOrder {
		if st.Nodes[i].PR.Number != want || st.Nodes[i].Position != i+1 || st.Nodes[i].Total != 3 || st.Nodes[i].Depth != i {
			t.Fatalf("node[%d] = %+v, want #%d", i, st.Nodes[i], want)
		}
	}
	path := forest.PreferredPathForPR(102)
	if len(path) != 3 || path[0].Number != 101 || path[2].Number != 103 {
		t.Fatalf("PreferredPathForPR(102) = %+v", path)
	}
}

func TestBuildStacksBranchingTreeAndPaths(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	prs := []PullRequestSummary{
		{Number: 10, State: "OPEN", BaseRefName: "main", HeadRefName: "base-a", HeadRepoFullName: "o/r", UpdatedAt: t0},
		{Number: 11, State: "OPEN", BaseRefName: "base-a", HeadRefName: "child-1", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(2 * time.Minute)},
		{Number: 12, State: "OPEN", BaseRefName: "base-a", HeadRefName: "child-2", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(1 * time.Minute)},
	}

	forest := BuildStacks("o/r", "main", prs)
	if len(forest.Stacks) != 1 || !forest.Stacks[0].IsBranching || len(forest.Stacks[0].Paths) != 2 {
		t.Fatalf("expected 1 branching stack with 2 paths, got %+v", forest.Stacks)
	}
	p12 := forest.PathToPR(12)
	if len(p12) != 2 || p12[0].Number != 10 || p12[1].Number != 12 {
		t.Fatalf("PathToPR(12) = %+v", p12)
	}
}

func TestBuildStacksBreaksCycles(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	prs := []PullRequestSummary{
		{Number: 1, State: "OPEN", BaseRefName: "b", HeadRefName: "a", HeadRepoFullName: "o/r", UpdatedAt: t0},
		{Number: 2, State: "OPEN", BaseRefName: "a", HeadRefName: "b", HeadRepoFullName: "o/r", UpdatedAt: t0.Add(time.Minute)},
	}
	forest := BuildStacks("o/r", "main", prs)
	total := len(forest.Standalone)
	for _, s := range forest.Stacks {
		total += len(s.Nodes)
	}
	if total != 2 {
		t.Fatalf("cycle lost PR nodes: total=%d", total)
	}
}

func TestBuildStacksIgnoresCrossForkDeletedForkAndDefaultBranch(t *testing.T) {
	prs := []PullRequestSummary{
		{Number: 1, State: "OPEN", BaseRefName: "main", HeadRefName: "feat", HeadRepoFullName: "fork-user/r"},
		{Number: 2, State: "OPEN", BaseRefName: "feat", HeadRefName: "feat-2", HeadRepoFullName: "o/r"},
		{Number: 3, State: "OPEN", BaseRefName: "main", HeadRefName: "main", HeadRepoFullName: "o/r"},
		// Deleted fork (empty HeadRepoFullName) must NOT link with same-repo PRs.
		{Number: 4, State: "OPEN", BaseRefName: "feat-2", HeadRefName: "feat-3", HeadRepoFullName: ""},
	}
	forest := BuildStacks("o/r", "main", prs)
	if len(forest.Stacks) != 0 || len(forest.Standalone) != 4 {
		t.Fatalf("cross-fork / deleted-fork / default branch should not form stack: stacks=%+v standalone=%+v", forest.Stacks, forest.Standalone)
	}
}

func TestBuildStacksMergesDuplicatesAcrossQueries(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	prs := []PullRequestSummary{
		{Number: 50, State: "OPEN", BaseRefName: "main", HeadRefName: "a", HeadRepoFullName: "o/r", ReviewRequested: true, UpdatedAt: t0},
		{Number: 50, State: "OPEN", BaseRefName: "main", HeadRefName: "a", HeadRepoFullName: "o/r", AuthoredByViewer: true, UpdatedAt: t0.Add(time.Minute)},
	}
	forest := BuildStacks("o/r", "main", prs)
	if len(forest.Standalone) != 1 || !forest.Standalone[0].ReviewRequested || !forest.Standalone[0].AuthoredByViewer {
		t.Fatalf("duplicate merge failed: %+v", forest.Standalone)
	}
}
