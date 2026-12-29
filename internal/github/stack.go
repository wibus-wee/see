package github

import (
	"slices"
	"strings"
	"time"
)

// ReviewDecision mirrors GitHub's PullRequestReviewDecision enum.
type ReviewDecision string

const (
	ReviewDecisionNone             ReviewDecision = ""
	ReviewDecisionApproved         ReviewDecision = "APPROVED"
	ReviewDecisionChangesRequested ReviewDecision = "CHANGES_REQUESTED"
	ReviewDecisionReviewRequired   ReviewDecision = "REVIEW_REQUIRED"
)

// CheckRollupState mirrors GitHub's StatusState enum for PR check rollups.
type CheckRollupState string

const (
	CheckStateNone     CheckRollupState = ""
	CheckStateSuccess  CheckRollupState = "SUCCESS"
	CheckStateFailure  CheckRollupState = "FAILURE"
	CheckStateError    CheckRollupState = "ERROR"
	CheckStatePending  CheckRollupState = "PENDING"
	CheckStateExpected CheckRollupState = "EXPECTED"
)

// PullRequestSummary holds high-signal metadata for a PR row and stack graph building.
type PullRequestSummary struct {
	Number            int
	Title             string
	URL               string
	State             string // OPEN, CLOSED, MERGED
	IsDraft           bool
	Author            string
	AuthorAvatarURL   string
	BaseRefName       string
	HeadRefName       string
	BaseSHA           string
	HeadSHA           string
	HeadRepoFullName  string
	Additions         int
	Deletions         int
	ChangedFiles      int
	UnresolvedThreads int
	ReviewDecision    ReviewDecision
	CheckState        CheckRollupState
	Labels            []string
	ReviewRequested   bool
	AuthoredByViewer  bool
	UpdatedAt         time.Time
}

// StackNode is one pull request positioned inside a StackGroup tree.
type StackNode struct {
	PR           PullRequestSummary
	ParentNumber int // 0 for the root PR of the stack
	Depth        int // 0 for root, 1 for direct child, etc.
	Position     int // 1-indexed order in the group
	Total        int // total PRs in the group
	IsLeaf       bool
}

// StackGroup represents a connected stack of 2 or more related open PRs.
type StackGroup struct {
	RootNumber int
	Nodes      []StackNode
	// Paths lists every root-to-leaf chain in the stack (1 path for a linear stack, >1 for branching stacks).
	Paths       [][]PullRequestSummary
	UpdatedAt   time.Time
	IsBranching bool
}

// StackForest separates open PRs into grouped stacks and standalone PRs.
type StackForest struct {
	Stacks     []StackGroup
	Standalone []PullRequestSummary
	byNumber   map[int]PullRequestSummary
	groupByPR  map[int]int // PR number -> index in Stacks
	parentByPR map[int]int // PR number -> parent PR number
}

// BuildStacks constructs a cycle-free Stacked PR forest from a slice of PR summaries.
// Only same-repository OPEN PRs whose baseRefName matches another open PR's headRefName
// (and is not the repository's default branch) are linked.
func BuildStacks(repoFullName, defaultBranch string, prs []PullRequestSummary) StackForest {
	forest := StackForest{
		byNumber:   make(map[int]PullRequestSummary, len(prs)),
		groupByPR:  make(map[int]int),
		parentByPR: make(map[int]int),
	}

	// Deduplicate by PR number, preferring richer/more recent records.
	deduped := make([]PullRequestSummary, 0, len(prs))
	indexByNum := make(map[int]int, len(prs))
	for _, pr := range prs {
		if pr.Number <= 0 {
			continue
		}
		if idx, exists := indexByNum[pr.Number]; exists {
			merged := mergePRSummary(deduped[idx], pr)
			deduped[idx] = merged
			forest.byNumber[pr.Number] = merged
			continue
		}
		indexByNum[pr.Number] = len(deduped)
		deduped = append(deduped, pr)
		forest.byNumber[pr.Number] = pr
	}

	// Index same-repo OPEN PRs by headRefName.
	// If multiple open PRs share a headRefName, pick the most recently updated deterministically.
	byHead := make(map[string]PullRequestSummary)
	for _, pr := range deduped {
		if !strings.EqualFold(pr.State, "OPEN") || pr.HeadRefName == "" {
			continue
		}
		if repoFullName != "" && pr.HeadRepoFullName != "" && !strings.EqualFold(pr.HeadRepoFullName, repoFullName) {
			continue
		}
		prev, exists := byHead[pr.HeadRefName]
		if !exists || pr.UpdatedAt.After(prev.UpdatedAt) || (pr.UpdatedAt.Equal(prev.UpdatedAt) && pr.Number > prev.Number) {
			byHead[pr.HeadRefName] = pr
		}
	}

	// Candidate parent edges: child -> parent.
	parent := make(map[int]int)
	for _, pr := range deduped {
		if !strings.EqualFold(pr.State, "OPEN") || pr.BaseRefName == "" {
			continue
		}
		if defaultBranch != "" && pr.BaseRefName == defaultBranch {
			continue
		}
		if repoFullName != "" && pr.HeadRepoFullName != "" && !strings.EqualFold(pr.HeadRepoFullName, repoFullName) {
			continue
		}
		p, ok := byHead[pr.BaseRefName]
		if !ok || p.Number == pr.Number {
			continue
		}
		parent[pr.Number] = p.Number
	}

	// Break cycles deterministically using 3-color DFS on the parent pointers.
	// 0 = unvisited, 1 = visiting, 2 = done.
	color := make(map[int]uint8, len(deduped))
	nums := make([]int, 0, len(deduped))
	for _, pr := range deduped {
		nums = append(nums, pr.Number)
	}
	slices.Sort(nums)
	for _, start := range nums {
		if color[start] != 0 {
			continue
		}
		curr := start
		var trail []int
		for curr != 0 && color[curr] == 0 {
			color[curr] = 1
			trail = append(trail, curr)
			next := parent[curr]
			if next != 0 && color[next] == 1 {
				// Cycle detected: break edge curr -> next.
				delete(parent, curr)
				break
			}
			curr = next
		}
		for _, n := range trail {
			color[n] = 2
		}
	}

	// Build children adjacency list.
	children := make(map[int][]int)
	for child, par := range parent {
		children[par] = append(children[par], child)
		forest.parentByPR[child] = par
	}
	for par := range children {
		slices.SortFunc(children[par], func(a, b int) int {
			pa, pb := forest.byNumber[a], forest.byNumber[b]
			if !pa.UpdatedAt.Equal(pb.UpdatedAt) {
				if pa.UpdatedAt.After(pb.UpdatedAt) {
					return -1
				}
				return 1
			}
			return a - b
		})
	}

	// Identify roots (nodes with no parent) and build components.
	for _, pr := range deduped {
		if parent[pr.Number] != 0 {
			continue
		}
		if len(children[pr.Number]) == 0 {
			forest.Standalone = append(forest.Standalone, pr)
			continue
		}
		group := buildStackGroup(pr.Number, forest.byNumber, children)
		idx := len(forest.Stacks)
		forest.Stacks = append(forest.Stacks, group)
		for _, node := range group.Nodes {
			forest.groupByPR[node.PR.Number] = idx
		}
	}

	// Sort stacks and standalone PRs by most recent UpdatedAt descending.
	slices.SortFunc(forest.Stacks, func(a, b StackGroup) int {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return b.RootNumber - a.RootNumber
	})
	// Refresh groupByPR indices after sorting Stacks.
	clear(forest.groupByPR)
	for idx, g := range forest.Stacks {
		for _, n := range g.Nodes {
			forest.groupByPR[n.PR.Number] = idx
		}
	}

	slices.SortFunc(forest.Standalone, func(a, b PullRequestSummary) int {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return b.Number - a.Number
	})

	return forest
}

func buildStackGroup(root int, byNum map[int]PullRequestSummary, children map[int][]int) StackGroup {
	g := StackGroup{RootNumber: root}
	var walk func(num, parentNum, depth int, path []PullRequestSummary)
	walk = func(num, parentNum, depth int, path []PullRequestSummary) {
		pr := byNum[num]
		if pr.UpdatedAt.After(g.UpdatedAt) {
			g.UpdatedAt = pr.UpdatedAt
		}
		kids := children[num]
		if len(kids) > 1 {
			g.IsBranching = true
		}
		g.Nodes = append(g.Nodes, StackNode{
			PR:           pr,
			ParentNumber: parentNum,
			Depth:        depth,
			IsLeaf:       len(kids) == 0,
		})
		curPath := append(slices.Clone(path), pr)
		if len(kids) == 0 {
			g.Paths = append(g.Paths, curPath)
			return
		}
		for _, kid := range kids {
			walk(kid, num, depth+1, curPath)
		}
	}
	walk(root, 0, 0, nil)
	total := len(g.Nodes)
	for i := range g.Nodes {
		g.Nodes[i].Position = i + 1
		g.Nodes[i].Total = total
	}
	return g
}

func mergePRSummary(a, b PullRequestSummary) PullRequestSummary {
	out := a
	if b.UpdatedAt.After(a.UpdatedAt) {
		out = b
	}
	out.ReviewRequested = a.ReviewRequested || b.ReviewRequested
	out.AuthoredByViewer = a.AuthoredByViewer || b.AuthoredByViewer
	if out.HeadRepoFullName == "" {
		out.HeadRepoFullName = firstNonEmpty(a.HeadRepoFullName, b.HeadRepoFullName)
	}
	if out.AuthorAvatarURL == "" {
		out.AuthorAvatarURL = firstNonEmpty(a.AuthorAvatarURL, b.AuthorAvatarURL)
	}
	if len(out.Labels) == 0 {
		if len(a.Labels) > 0 {
			out.Labels = a.Labels
		} else if len(b.Labels) > 0 {
			out.Labels = b.Labels
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// GroupForPR returns the StackGroup containing prNumber, if it belongs to a stack.
func (f *StackForest) GroupForPR(prNumber int) (*StackGroup, bool) {
	if f == nil {
		return nil, false
	}
	idx, ok := f.groupByPR[prNumber]
	if !ok || idx < 0 || idx >= len(f.Stacks) {
		return nil, false
	}
	return &f.Stacks[idx], true
}

// PathToPR returns the ordered chain from the stack root down to prNumber.
func (f *StackForest) PathToPR(prNumber int) []PullRequestSummary {
	if f == nil {
		return nil
	}
	pr, ok := f.byNumber[prNumber]
	if !ok {
		return nil
	}
	chain := []PullRequestSummary{pr}
	seen := map[int]bool{prNumber: true}
	curr := prNumber
	for {
		par := f.parentByPR[curr]
		if par == 0 || seen[par] {
			break
		}
		ppr, ok := f.byNumber[par]
		if !ok {
			break
		}
		seen[par] = true
		chain = append(chain, ppr)
		curr = par
	}
	slices.Reverse(chain)
	return chain
}

// PreferredPathForPR returns the full root-to-leaf stack path passing through prNumber.
// For a linear stack this is the entire stack; for a branching stack it picks the first
// (most recently updated) leaf path containing prNumber.
func (f *StackForest) PreferredPathForPR(prNumber int) []PullRequestSummary {
	group, ok := f.GroupForPR(prNumber)
	if !ok {
		return nil
	}
	for _, path := range group.Paths {
		for _, pr := range path {
			if pr.Number == prNumber {
				return slices.Clone(path)
			}
		}
	}
	return f.PathToPR(prNumber)
}
