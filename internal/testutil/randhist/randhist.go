// Package randhist makes random commit histories for graph property tests.
package randhist

import (
	"fmt"
	"math/rand"
	"slices"
)

// Node is a commit's hash and its parents' hashes.
type Node struct {
	Hash    string
	Parents []string
}

// Make returns n nodes in the order a topological git log walks them:
// every parent is already seen, and a node may be a root or have up to
// three parents.
func Make(rng *rand.Rand, n int) []Node {
	nodes := make([]Node, n)
	for i := range nodes {
		nodes[i].Hash = fmt.Sprintf("c%02d", i)
		if i == 0 || rng.Intn(6) == 0 {
			continue
		}
		parents := []string{nodes[rng.Intn(i)].Hash}
		if rng.Intn(3) == 0 {
			for k := 0; k < rng.Intn(3); k++ {
				if h := nodes[rng.Intn(i)].Hash; !slices.Contains(parents, h) {
					parents = append(parents, h)
				}
			}
		}
		nodes[i].Parents = parents
	}
	return nodes
}
