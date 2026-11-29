package git

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"see/internal/testutil/randhist"
)

// TestGraphLaneInvariants is a property test over random histories: a
// lane never carries the same hash twice, a line that enters a row either
// ends at its dot or leaves in the same lane, and every parent lands in
// one lane below its child. Paging the same history must not change any
// of it, since the log reads a page at a time.
func TestGraphLaneInvariants(t *testing.T) {
	for seed := int64(0); seed < 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		commits := randomHistory(rng, 40)
		Graph(commits, nil)
		checkGraphInvariants(t, commits, "whole")

		paged := slices.Clone(commits)
		var lanes []string
		for start := 0; start < len(paged); {
			end := min(start+1+rng.Intn(9), len(paged))
			lanes = Graph(paged[start:end], lanes)
			start = end
		}
		checkGraphInvariants(t, paged, "paged")
		if !slices.Equal(lanes, commits[len(commits)-1].After) {
			t.Fatalf("seed %d: paged lanes %q, whole %q", seed, lanes, commits[len(commits)-1].After)
		}
		for i := range commits {
			if a, b := commits[i], paged[i]; a.Lane != b.Lane || !slices.Equal(a.Before, b.Before) || !slices.Equal(a.After, b.After) {
				t.Fatalf("seed %d: page boundary changed %s: %+v vs %+v", seed, a.Hash, a, b)
			}
		}
	}
}

func randomHistory(rng *rand.Rand, n int) []Commit {
	nodes := randhist.Make(rng, n)
	cs := make([]Commit, n)
	for i, nd := range nodes {
		cs[i] = Commit{Hash: nd.Hash, Short: nd.Hash, Parents: nd.Parents}
	}
	return cs
}

func checkGraphInvariants(t *testing.T, commits []Commit, label string) {
	t.Helper()
	unique := func(where string, lanes []string) {
		seen := map[string]bool{}
		for _, h := range lanes {
			if h == "" {
				continue
			}
			if seen[h] {
				t.Fatalf("%s %s: %q waits in two lanes: %q", label, where, h, lanes)
			}
			seen[h] = true
		}
	}
	for i := range commits {
		c := &commits[i]
		where := fmt.Sprintf("%s row %d %s", label, i, c.Hash)
		unique(where+" before", c.Before)
		unique(where+" after", c.After)
		if i > 0 && !slices.Equal(c.Before, commits[i-1].After) {
			t.Fatalf("%s: before %q does not follow %q", where, c.Before, commits[i-1].After)
		}
		wantLane := slices.Index(c.Before, c.Hash)
		if wantLane < 0 {
			wantLane = slices.Index(c.Before, "")
			if wantLane < 0 {
				wantLane = len(c.Before)
			}
		}
		if c.Lane != wantLane {
			t.Fatalf("%s: dot in lane %d, want %d (before %q)", where, c.Lane, wantLane, c.Before)
		}
		for j, h := range c.Before {
			if h == "" {
				continue
			}
			if h == c.Hash {
				if j < len(c.After) && c.After[j] == c.Hash {
					t.Fatalf("%s: lane %d did not end at the dot: %q", where, j, c.After)
				}
				continue
			}
			if j >= len(c.After) || c.After[j] != h {
				t.Fatalf("%s: lane %d lost %q: after %q", where, j, h, c.After)
			}
		}
		for _, p := range c.Parents {
			var n int
			for _, h := range c.After {
				if h == p {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("%s: parent %q waits in %d lanes: %q", where, p, n, c.After)
			}
		}
		for _, h := range c.After {
			if h != "" && !slices.Contains(c.Before, h) && !slices.Contains(c.Parents, h) {
				t.Fatalf("%s: unexplained %q below the row", where, h)
			}
		}
	}
}

// TestLogGraphMergedTipKeepsOneLane is the history of the screenshot: a
// branch tip whose parent is the commit HEAD still points at, merged
// with --no-ff. The tip's parent must not be copied into the tip's lane,
// or the next row draws a line into the dot from a lane with no line
// above it, leaving a stub under the avatar.
func TestLogGraphMergedTipKeepsOneLane(t *testing.T) {
	root, run := newRepo(t)
	ctx := context.Background()
	write(t, root, "a", "a\n")
	run("add", "a")
	run("commit", "-qm", "fix: keep the keyboard")
	run("switch", "-qc", "feature")
	write(t, root, "b", "b\n")
	run("add", "b")
	run("commit", "-qm", "feat(git): improve sidebar")
	run("switch", "-q", "main")
	run("merge", "-q", "--no-ff", "-m", "Merge feature", "feature")

	commits, err := Log(ctx, root, true, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	Graph(commits, nil)
	if len(commits) != 3 {
		t.Fatalf("commits %d, want 3", len(commits))
	}
	tip, base := commits[1], commits[2]
	if tip.Lane != 1 || !slices.Equal(tip.After, []string{base.Hash}) {
		t.Fatalf("tip: lane %d, after %q", tip.Lane, tip.After)
	}
	if !slices.Equal(base.Before, []string{base.Hash}) || base.Lane != 0 || len(base.After) != 0 {
		t.Fatalf("base: lane %d, before %q, after %q", base.Lane, base.Before, base.After)
	}
}
