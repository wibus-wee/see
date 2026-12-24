package app

import (
	"github.com/egoist/mygo/ui"

	"see/internal/config"
)

const maxTermLayoutDepth = 32

// ratioSignal is the signal the split view follows as the divider moves.
func (n *termNode) ratioSignal() *ui.Signal[float32] {
	if n.ratioSig == nil {
		n.ratioSig = ui.NewSignal(n.ratio)
	}
	return n.ratioSig
}

// setRatio records the first branch's share and tells the split view.
func (n *termNode) setRatio(v float32) {
	n.ratio = v
	if n.ratioSig != nil {
		n.ratioSig.Set(v)
	}
}

// panes lists the terminals of a tab in the order its splits read: the
// first branch, then the second.
func (t *termTab) panes() []*termPane {
	if t == nil {
		return nil
	}
	var out []*termPane
	t.root.each(func(p *termPane) { out = append(out, p) })
	return out
}

// each calls fn for every pane of a split tree, left or top first.
func (n *termNode) each(fn func(*termPane)) {
	if n == nil {
		return
	}
	if n.pane != nil {
		fn(n.pane)
		return
	}
	n.first.each(fn)
	n.second.each(fn)
}

// split turns the leaf of anchor into two branches: anchor and add,
// across when vertical is false and down when it is true.
func (n *termNode) split(anchor, add *termPane, vertical bool, id int) bool {
	if n == nil {
		return false
	}
	if n.pane == anchor {
		n.id = id
		n.first = &termNode{id: anchor.id, pane: anchor}
		n.second = &termNode{id: add.id, pane: add}
		n.pane = nil
		n.vertical = vertical
		n.setRatio(50)
		return true
	}
	if n.pane != nil {
		return false
	}
	return n.first.split(anchor, add, vertical, id) || n.second.split(anchor, add, vertical, id)
}

// equalize puts every split of the tree at half, as Rex's equalize.
func (n *termNode) equalize() {
	if n == nil || n.pane != nil {
		return
	}
	n.setRatio(50)
	n.first.equalize()
	n.second.equalize()
}

// remove takes p out of the tree, which returns the new root: the
// remaining branch where p's branch held only it.
func (n *termNode) remove(p *termPane) (*termNode, bool) {
	if n == nil {
		return nil, false
	}
	if n.pane != nil {
		if n.pane == p {
			return nil, true
		}
		return n, false
	}
	if n.first != nil {
		left, ok := n.first.remove(p)
		if ok {
			if left == nil {
				return n.second, true
			}
			n.first = left
			return n, true
		}
	}
	if n.second != nil {
		right, ok := n.second.remove(p)
		if ok {
			if right == nil {
				return n.first, true
			}
			n.second = right
			return n, true
		}
	}
	return n, false
}

// saveTermLayout writes a split tree, its panes as indices in the tab's
// saved panes.
func saveTermLayout(n *termNode, index map[*termPane]int) *config.TermLayout {
	if n == nil {
		return nil
	}
	if n.pane != nil {
		i, ok := index[n.pane]
		if !ok {
			return nil
		}
		return &config.TermLayout{Leaf: true, Pane: i}
	}
	first := saveTermLayout(n.first, index)
	second := saveTermLayout(n.second, index)
	switch {
	case first == nil:
		return second
	case second == nil:
		return first
	}
	return &config.TermLayout{Vertical: n.vertical, Ratio: n.ratio, First: first, Second: second}
}

// restoreTermLayout rebuilds a saved split tree over its panes, rejecting
// out-of-range or duplicate pane indices and capping recursion at depth 32.
func restoreTermLayout(l *config.TermLayout, panes []*termPane) *termNode {
	seen := make([]bool, len(panes))
	return restoreTermLayoutBounded(l, panes, seen, 0)
}

func restoreTermLayoutBounded(l *config.TermLayout, panes []*termPane, seen []bool, depth int) *termNode {
	if l == nil || depth > maxTermLayoutDepth {
		return nil
	}
	if l.Leaf || (l.First == nil && l.Second == nil) {
		if l.Pane < 0 || l.Pane >= len(panes) || panes[l.Pane] == nil || seen[l.Pane] {
			return nil
		}
		seen[l.Pane] = true
		return &termNode{id: panes[l.Pane].id, pane: panes[l.Pane]}
	}
	first := restoreTermLayoutBounded(l.First, panes, seen, depth+1)
	second := restoreTermLayoutBounded(l.Second, panes, seen, depth+1)
	switch {
	case first == nil:
		return second
	case second == nil:
		return first
	}
	ratio := l.Ratio
	if ratio <= 0 || ratio >= 100 {
		ratio = 50
	}
	return &termNode{id: first.id, first: first, second: second, vertical: l.Vertical, ratio: ratio}
}

// legacyTermTree lays panes saved before splits were a tree side by side.
func legacyTermTree(panes []*termPane) *termNode {
	last := len(panes) - 1
	n := &termNode{id: panes[last].id, pane: panes[last]}
	for i := last - 1; i >= 0; i-- {
		n = &termNode{
			id:     panes[i].id,
			first:  &termNode{id: panes[i].id, pane: panes[i]},
			second: n,
			ratio:  100 / float32(last-i+1),
		}
	}
	return n
}
