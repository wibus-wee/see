package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

// callDir is the tree's direction: Incoming grows toward callers,
// Outgoing toward callees, a switch of which restarts the tree.
type callDir int

const (
	callsIncoming callDir = iota
	callsOutgoing
)

// calls is the call hierarchy panel's state: the tree of items, which
// direction it grows, and the requests whose answers fill it.
type calls struct {
	types      bool
	expanded   *ui.Set[int]
	selected   *ui.Signal[int]
	sel        *ui.Signal[int]
	split      *ui.Signal[float32]
	revision   *ui.Signal[int]
	dir        callDir
	items      []lsp.CallItem // items prepared at the anchor
	roots      []int
	nodes      []callNode
	seq        int64
	cancel     context.CancelFunc
	server     *langserver.Server
	anchor     callAnchor
	gen        int                       // the workspace the tree belongs to
	preview    *editor.State             // the peek code view of the selected row
	previewFor int                       // the node it shows
	buffers    map[string]*editor.Buffer // files read for previews
	docVersion uint64                    // the anchor buffer the tree is of
}

type callAnchor struct {
	path string
	uri  string
	pos  lsp.Position
	enc  string
	name string // what the root row shows
}

// A callNode is one row of the tree: an item, its depth, the edge that
// put it under its parent, and what its children know so far.
type callNode struct {
	item        lsp.CallItem
	parent      int // index in nodes of the node that expanded it, -1 roots
	depth       int
	edge        *lsp.CallEdge // nil on the root
	children    []int
	status      int   // its status row's index, -1 until asked
	fetched     bool  // the server answered this level
	pending     bool  // a request for it runs
	err         error // its request failed
	empty       bool  // the server answered with no calls
	leaf        bool  // it can have no calls, as the anchor file's item
	unsupported bool  // the direction's row, when the server has none
}

// callClient is the part of a language client call hierarchy needs.
type callClient interface {
	PrepareCallHierarchy(context.Context, string, lsp.Position) ([]lsp.CallItem, error)
	IncomingCalls(context.Context, lsp.CallItem) ([]lsp.CallEdge, error)
	OutgoingCalls(context.Context, lsp.CallItem) ([]lsp.CallEdge, error)
	HasCallHierarchy() bool
}

// errCallsUnsupported is a server that cannot answer call hierarchy.
var errCallsUnsupported = errors.New("call hierarchy unsupported")

// callNodeIDs give each tree node a stable identity across appends.
var callNodeID atomic.Int64

func (a *App) callsInit() {
	cs := &a.calls
	cs.expanded = ui.NewSet[int]()
	cs.selected = ui.NewSignal(-1)
	cs.sel = ui.NewSignal(0)
	cs.split = ui.NewSignal[float32](40)
	cs.revision = ui.NewSignal(0)
}

// showCallHierarchy opens the panel's Calls view on the symbol under
// the active editor's caret, as the command, key and menu entry run it.
func (a *App) showCallHierarchy() {
	a.showCallHierarchyAt(a.focus)
}

// showCallHierarchyAt asks the hierarchy of the group g's anchor:
// where its editor's caret is, from the command; where the pointer
// last was, from the Related Items menu.
func (a *App) showCallHierarchyAt(g *group) {
	a.showHierarchyAt(g, false)
}

func (a *App) showHierarchyAt(g *group, types bool) {
	if g == nil {
		return
	}
	d := a.docs[g.active]
	st := g.eds[g.active]
	if d == nil || d.buf == nil || st == nil || d.uri == "" {
		return
	}
	m := a.serverFor(d.path)
	if m == nil {
		a.note(locales.MsgNoLanguageServerIsConfiguredForThisFile())
		return
	}
	if !a.workspaceTrusted() {
		a.requestTrust(func() { a.showHierarchyAt(g, types) })
		return
	}
	cs := &a.calls
	defer cs.refreshView()
	a.cancelCalls()
	cs.types = types
	a.term.maximized = false
	a.showPanelView(panelCalls)
	snap := d.buf.Snapshot()
	pos := st.CursorPos()
	anchor := callAnchor{path: d.path, uri: d.uri}
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	cs.cancel = cancel
	cs.seq++
	cs.server = m
	cs.anchor = anchor
	cs.gen = a.gen

	cs.expanded.Clear()
	cs.selected.Set(-1)
	cs.nodes = nil
	cs.roots = nil
	cs.items = nil
	cs.preview = nil
	cs.buffers = nil
	cs.docVersion = 0
	cs.dir = callDir(cs.sel.Peek())
	a.setFinding(true, a.hierarchyText("Preparing"))
	seq, gen := cs.seq, a.gen
	a.safeGo("app/calls/showHierarchyAt", func() {
		defer cancel()
		c, err := m.Get(ctx)
		var items []lsp.CallItem
		if err == nil {
			err = m.Sync(ctx, c, d.uri, snap)
		}
		if err == nil {
			anchor.enc = c.Encoding()
			anchor.pos = lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(snap.Line(pos.Line), pos.Col, anchor.enc)}
			cc, ok := hierarchyClient(c, types)
			if !ok || !cc.HasCallHierarchy() {
				err = errCallsUnsupported
			} else {
				items, err = cc.PrepareCallHierarchy(ctx, d.uri, anchor.pos)
			}
		}
		a.post.Post(func() {
			// A buffer that moved on makes the answer describe text that
			// is gone, so it drops with a moved generation or request.
			if a.gen != gen || cs.seq != seq || a.docs[d.path] == nil || d.buf == nil || d.buf.Version() != snap.Version() {
				return
			}
			cs.docVersion = snap.Version()
			a.setFinding(false, "")
			cs.cancel = nil
			cs.anchor = anchor
			if err != nil {
				a.callsMessage(err)
				return
			}
			a.callsBuilt(items)
		})
	})
}

// callsBuilt roots the tree at the prepared items and expands the
// first level, so a hierarchy opens showing calls, not a bare symbol.
func (a *App) callsBuilt(items []lsp.CallItem) {
	cs := &a.calls
	defer cs.refreshView()
	cs.items = items
	var root callNode
	if len(items) == 1 {
		cs.anchor.name = items[0].Name
		root.item = items[0]
	} else {
		cs.anchor.name = filepath.Base(cs.anchor.path)
	}
	root.parent, root.status = -1, -1
	cs.roots = []int{a.addCallNode(root)}
	a.expandCall(cs.roots[0])
}

// callsMessage puts a whole-panel message where the tree would be: no
// item at the anchor, a failed prepare, or no call hierarchy support.
func (a *App) callsMessage(err error) {
	cs := &a.calls
	defer cs.refreshView()
	n := callNode{parent: -1, status: -1, fetched: true, empty: true, err: err, unsupported: errors.Is(err, errCallsUnsupported)}
	cs.nodes = nil
	cs.roots = []int{a.addCallNode(n)}
}

// addCallNode appends a node and returns its key: the node's index in
// nodes, stable as nodes only ever grows.
func (a *App) addCallNode(n callNode) int {
	cs := &a.calls
	cs.nodes = append(cs.nodes, n)
	return len(cs.nodes) - 1
}

// expandCall asks the children of a row whose expansion the user
// opened; one already answered, loading or failed returns, a failure
// only retries through its row's Retry.
func (a *App) expandCall(k int) {
	cs := &a.calls
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := &cs.nodes[k]
	if n.fetched || n.pending || n.leaf || n.empty || n.err != nil {
		return
	}
	m := cs.server
	if m == nil {
		return
	}
	n.pending = true
	cs.refreshView()
	cs.expanded.Add(k)
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	seq, gen := cs.seq, a.gen
	dir := cs.dir
	types := cs.types
	item := n.item
	items := cs.items
	a.safeGo("app/calls/expandCall", func() {
		var edges []lsp.CallEdge
		var err error
		c, err := m.Get(ctx)
		if err == nil {
			cc, ok := hierarchyClient(c, types)
			switch {
			case !ok || !cc.HasCallHierarchy():
				err = errCallsUnsupported
			case item.Name == "" && item.URI == "":
				// The root row's children are its prepared items' calls.
				if len(items) == 0 {
					err = lsp.ErrNoCallItem
				} else {
					for _, it := range items {
						var es []lsp.CallEdge
						es, err = callsOf(ctx, cc, dir, it)
						if err != nil {
							break
						}
						for i := range es {
							es[i].Item.ID = it.ID
						}
						edges = append(edges, es...)
					}
				}
			default:
				edges, err = callsOf(ctx, cc, dir, item)
			}
		}
		cancel()
		a.post.Post(func() {
			if a.gen != gen || cs.seq != seq || a.callsDocMoved() {
				return
			}
			n := &cs.nodes[k]
			defer cs.refreshView()
			n.pending = false
			switch {
			case err != nil:
				n.err = err
				n.unsupported = errors.Is(err, errCallsUnsupported)
			case len(edges) == 0:
				n.fetched, n.empty = true, true
			default:
				depth := n.depth + 1
				for i := range edges {
					e := edges[i]
					// addCallNode grows nodes, so index back in each time.
					cs.nodes[k].children = append(cs.nodes[k].children, a.addCallNode(callNode{item: e.Item, parent: k, status: -1, depth: depth, edge: &e}))
				}
				cs.nodes[k].fetched = true
			}
		})
	})
}

// callsDocMoved reports whether the anchor's buffer has changed since
// the tree's prepare, after which the answers no longer describe it.
func (a *App) callsDocMoved() bool {
	cs := &a.calls
	if cs.docVersion == 0 {
		return false
	}
	d := a.docs[cs.anchor.path]
	return d == nil || d.buf == nil || d.buf.Version() != cs.docVersion
}

// callsOf answers a direction's calls of an item.
func callsOf(ctx context.Context, cc callClient, dir callDir, item lsp.CallItem) ([]lsp.CallEdge, error) {
	if dir == callsOutgoing {
		return cc.OutgoingCalls(ctx, item)
	}
	return cc.IncomingCalls(ctx, item)
}

// callsChildren are the rows under a row, as the outline asks: its
// items once answered, or one status row while it loads, fails or is
// empty.
func (a *App) callsChildren(k int) []int {
	cs := &a.calls
	if k < 0 || k >= len(cs.nodes) {
		return nil
	}
	n := &cs.nodes[k]
	if cs.types && !n.fetched && !n.pending && !n.leaf && n.err == nil && !n.empty {
		return []int{a.callStatus(k)}
	}
	if n.pending || n.err != nil || n.empty {
		return []int{a.callStatus(k)}
	}
	return n.children
}

// callStatus is the status row under a node: a spinner while it loads,
// its error and Retry on failure, a muted no-calls line when empty. It
// lives outside the children so an answer does not have to remove it.
func (a *App) callStatus(k int) int {
	cs := &a.calls
	if cs.nodes[k].status >= 0 {
		return cs.nodes[k].status
	}
	i := a.addCallNode(callNode{parent: k, status: -1, depth: cs.nodes[k].depth + 1, leaf: true, item: lsp.CallItem{Name: statusRow}})
	cs.nodes[k].status = i
	return i
}

const statusRow = "\x00status"

// switchCallDir turns the tree to the other direction: the same anchor
// answers it, so only the expansions start over.
func (a *App) switchCallDir(dir callDir) {
	cs := &a.calls
	defer cs.refreshView()
	if cs.dir == dir {
		return
	}
	a.cancelCalls()
	cs.dir = dir

	cs.expanded.Clear()
	cs.selected.Set(-1)
	cs.preview = nil
	if len(cs.items) > 0 {
		items := cs.items
		cs.items = nil
		cs.nodes = nil
		cs.roots = nil
		a.callsBuilt(items)
	} else {
		n := callNode{parent: -1, status: -1, fetched: true, empty: true}
		cs.nodes = nil
		cs.roots = []int{a.addCallNode(n)}
	}
}

func (a *App) cancelCalls() {
	cs := &a.calls
	if cs.cancel != nil {
		cs.cancel()
		cs.cancel = nil
	}
	cs.seq++
}

// callsPanel is the panel's Calls view: the segmented direction switch
// over a tree of calls beside a code preview of the selected row.
func (cs *calls) refreshView() {
	if cs.revision != nil {
		cs.revision.Set(cs.revision.Peek() + 1)
	}
}

func (a *App) callsPanel() {
	cs := &a.calls
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 10, 4, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
		seg := ui.SegmentedBase(cs.sel)
		seg.Group.Label(a.hierarchyText("")).OnChange(func() { a.switchCallDir(callDir(cs.sel.Peek())) }).Children(func() {
			a.callSegment(seg.Segment(), a.hierarchyText("Incoming"), func() bool { return cs.sel.Get() == 0 })

			a.callSegment(seg.Segment(), a.hierarchyText("Outgoing"), func() bool { return cs.sel.Get() == 1 })
		})
		ui.Show(func() bool {
			cs.revision.Get()
			a.activitySignal().Get()
			return a.finding && a.findingLabel != ""
		}, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text(a.findingLabel).Style(s.FontSize(11), s.TextColor(mutedColor))
			})
		})
		ui.Box().Style(s.Grow(1))
		ui.Text(func() string {
			cs.revision.Get()
			return a.callAnchorLabel()
		}).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.Shrink(1))
	})
	ui.Show(func() bool { cs.revision.Get(); return len(cs.roots) > 0 }, func() {
		ui.SplitPercent(cs.split, func() {
			ui.Column().Style(s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
				ui.DynamicOn(func() *editor.State { cs.revision.Get(); return cs.preview }, func(preview *editor.State) {
					if preview != nil {
						editor.View(preview).Key("call-code").Style(s.Grow(1), s.Width(s.Fill))
					} else {
						ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Text(a.hierarchyText("SelectToPreview")).Style(s.FontSize(12), s.TextColor(mutedColor))
						})
					}
				})
			})
		}, func() {
			ui.Column().Style(s.Height(s.Fill), s.BorderColor(separatorColor), s.BorderWidth(0, 0, 0, 1)).Children(func() {
				ui.Tree(func() []int { cs.revision.Get(); return cs.roots }, treeKey[int], func(k int) []int {
					cs.revision.Get()
					return a.callsChildren(k)
				}, func(k int, _ ui.TreeRow) {
					ui.Dynamic(func() { cs.revision.Get(); a.callRow(k) })
				}).Expanded(cs.expanded).Prefix(outlinePrefix(12)).Select(cs.selected).OnActivate(a.openCallRow).
					Style(s.Grow(1), s.Width(s.Fill)).Label(a.hierarchyText(""))
			})
		}).Key("call-hierarchy-panes").
			Style(s.Grow(1), s.Height(s.Fill))
	})
	ui.Effect(func() {
		cs.revision.Get()
		a.callSelection()
	})
	ui.Effect(func() {
		if cs.types {
			for _, k := range cs.expanded.Keys() {
				a.expandCall(k)
			}
		}
	})
}

// callSegment is one direction's label in the switch.
func (a *App) callSegment(seg ui.Element, label string, on func() bool) {
	seg.Style(s.Padding(2, 10), s.Radius(4), s.Dynamic(func() s.Attr {
		if on() {
			return s.Background(colors().SelectedRow)
		}
		return s.Of()
	}))
	seg.Children(func() {
		ui.Text(label).Style(s.FontSize(12))
	})
}

// callAnchorLabel is the anchor's name and file the tree answers of.
func (a *App) callAnchorLabel() string {
	cs := &a.calls
	if cs.anchor.name == "" {
		return ""
	}
	base := filepath.Base(cs.anchor.path)
	name := cs.anchor.name
	if cs.types && len(cs.items) == 1 {
		item := cs.items[0]
		name = hierarchyTypeName(item)
		if p, err := uri.ToPath(item.URI); err == nil {
			base = filepath.Base(p)
		}
	}
	if cs.anchor.name == base {
		return base
	}
	return name + " · " + base
}

// callSelection previews the selected row's call site, as relatedView
// previews a reference: the file's buffer with the call line lit.
func (a *App) callSelection() {
	cs := &a.calls
	k := cs.selected.Get()
	if k == cs.previewFor && cs.preview != nil {
		return
	}
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := &cs.nodes[k]
	if n.item.Name == statusRow || n.item.URI == "" {
		return
	}
	p, err := uri.ToPath(n.item.URI)
	if err != nil {
		return
	}
	buf := cs.buffers[p]
	if buf == nil {
		a.loadCallBuffer(p)
		buf = cs.buffers[p]
		if buf == nil {
			return
		}
	}
	defer cs.refreshView()
	cs.previewFor = k
	if cs.preview == nil || cs.preview.Buffer != buf {
		cs.preview = &editor.State{Buffer: buf, ReadOnly: true, Label: a.hierarchyText("Preview"), Theme: a.edTheme}
		a.applyEditorPrefs(cs.preview)
	}
	rng := a.callSiteRange(n)
	line := min(max(rng.Start.Line, 0), buf.LineCount()-1)
	col := lsp.ColumnFromLSP(buf.Line(line), rng.Start.Character, cs.anchor.enc)
	cs.preview.LineBackgrounds = []editor.LineBackground{{First: line, Last: line, Color: a.colors().Pill}}
	cs.preview.GoTo(editor.Pos{Line: line, Col: col})
	if rng.End.Line == rng.Start.Line && rng.End.Character > rng.Start.Character {
		end := lsp.ColumnFromLSP(buf.Line(line), rng.End.Character, cs.anchor.enc)
		cs.preview.TextBackgrounds = []editor.TextBackground{{Start: buf.Offset(editor.Pos{Line: line, Col: col}), End: buf.Offset(editor.Pos{Line: line, Col: end}), Color: a.colors().Match}}
	} else {
		cs.preview.TextBackgrounds = nil
	}
}

// callSiteRange is where a row's call happens: the first range its
// edge names, the item's own selection range on the root.
func (a *App) callSiteRange(n *callNode) lsp.Range {
	if n.edge != nil && len(n.edge.FromRanges) > 0 {
		return n.edge.FromRanges[0]
	}
	return n.item.SelectionRange
}

// loadCallBuffer reads a file for a preview, from its open document
// when it is one, else from disk, as loadRelatedPreviews does.
func (a *App) loadCallBuffer(path string) {
	cs := &a.calls
	if cs.buffers == nil {
		cs.buffers = map[string]*editor.Buffer{}
	}
	if d := a.docs[a.docPath(path)]; d != nil && d.buf != nil {
		cs.buffers[path] = d.buf
		return
	}
	gen, seq := a.gen, cs.seq
	a.safeGo("app/calls/loadCallBuffer", func() {
		f, err := workspace.ReadFile(path)
		if err != nil || f.Kind != workspace.Text {
			return
		}
		a.post.Post(func() {
			if a.gen != gen || cs.seq != seq {
				return
			}
			buf := editor.NewBuffer(f.Text)
			buf.SetLanguage(languageFor(path, f.Text))
			cs.buffers[path] = buf
			cs.refreshView()
		})
	})
}

// callRow draws one tree row: a kind glyph, the item's name, its file
// and line muted at the right, or a status line under the parent.
func (a *App) callRow(k int) {
	cs := &a.calls
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := &cs.nodes[k]
	if n.item.Name == statusRow {
		a.callStatusRow(k)
		return
	}
	row := ui.Row().Style(s.Grow(1), s.Height(a.sidebarRowHeight), s.Align(s.Center), s.Gap(6))
	row.Children(func() {
		a.callItemRow(n)
	})
	if cs.types {
		row.OnClick(func() {
			cs.selected.Set(k)
			a.openCallRow(k)
		})
	}

	row.ContextMenu(func(m *ui.Menu) {
		m.Item(a.hierarchyText("MakeRoot")).OnClick(func() {
			a.makeCallRoot(k)
		})
		m.Item(a.hierarchyText("CopyLocation")).OnClick(func() {
			a.copyCallLocation(k)
		})
	})
}

// callStatusRow is the one child of a loading, failed or empty node:
// a spinner, the error with Retry, or a muted no-calls line.
func (a *App) callStatusRow(k int) {
	cs := &a.calls
	parent := &cs.nodes[cs.nodes[k].parent]
	row := ui.Row().Style(s.Grow(1), s.Height(a.sidebarRowHeight), s.Align(s.Center), s.Gap(6))
	row.Children(func() {
		switch {
		case parent.pending:
			ui.Spinner()
			ui.Text(a.hierarchyText("Loading")).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.SingleLine(true), s.Shrink(1))
		case parent.err != nil:
			ui.Text(a.callErrorText(parent)).Style(s.FontSize(a.sidebarFontSize), s.TextColor(errColor), s.SingleLine(true), s.Shrink(1))
			ui.Button(locales.Retry()).Style(s.Padding(0, 6)).OnClick(func() {
				parent.err = nil
				a.expandCall(cs.nodes[k].parent)
			})
		default:
			ui.Text(a.callEmptyText(cs.dir)).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.SingleLine(true), s.Shrink(1))
		}
	})
}

// callErrorText is what a failed level says: that the server does not
// answer the direction, or the error's text.
func (a *App) callErrorText(n *callNode) string {
	if n.unsupported {
		if a.calls.dir == callsOutgoing {
			return a.hierarchyText("NoOutgoing")
		}
		return a.hierarchyText("NoIncoming")
	}
	if errors.Is(n.err, lsp.ErrNoCallItem) {
		return a.hierarchyText("NoItem")
	}
	return n.err.Error()
}

// callEmptyText is the no-calls line of the tree's direction.
func (a *App) callEmptyText(dir callDir) string {
	if dir == callsOutgoing {
		return a.hierarchyText("NoCallees")
	}
	return a.hierarchyText("NoCallers")
}

// callItemRow is a row's kind glyph, name and muted file:line; the
// root reads as one more row, as the spec asks.
func (a *App) callItemRow(n *callNode) {
	kind, color := symbolKind(n.item.Kind)
	ui.Box().Style(s.Width(a.sidebarIconSize), s.Height(a.sidebarIconSize), s.Radius(4), s.NoShrink(true), s.Background(color.Alpha(0.16)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(kind).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(color), s.SingleLine(true))
	})
	name := n.item.Name
	if a.calls.types {
		name = hierarchyTypeName(n.item)
	}
	ui.Text(name).Style(s.FontSize(a.sidebarFontSize), s.SingleLine(true), s.NoShrink(true))
	if label := a.callItemPlace(n); label != "" {
		ui.Text(label).Style(s.FontSize(a.sidebarFontSize), s.TextColor(mutedColor), s.SingleLine(true), s.Shrink(1))
	}
}

// callItemPlace is a row's file and line, relative to the workspace as
// the related results show them.
func (a *App) callItemPlace(n *callNode) string {
	if n.item.URI == "" {
		return ""
	}
	p, err := uri.ToPath(n.item.URI)
	if err != nil {
		return filepath.Base(n.item.URI)
	}
	rel := filepath.Base(p)
	for _, other := range a.calls.nodes {
		otherPath, err := uri.ToPath(other.item.URI)
		if err == nil && otherPath != p && filepath.Base(otherPath) == rel {
			rel = filepath.Join(filepath.Base(filepath.Dir(p)), rel)
			break
		}
	}
	return fmt.Sprintf("%s:%d", rel, a.callSiteRange(n).Start.Line+1)
}

// openCallRow jumps to the row's call site in the focused group, as a
// definition target does, recording where the reader came from.
func (a *App) openCallRow(k int) {
	cs := &a.calls
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := &cs.nodes[k]
	if n.item.Name == statusRow || n.item.URI == "" {
		return
	}
	p, err := uri.ToPath(n.item.URI)
	if err != nil {
		return
	}
	rng := a.callSiteRange(n)
	a.openIn(a.focus, p, goTo{lsp: &rng.Start, enc: cs.anchor.enc})
}

// makeCallRoot re-centers the tree on a row's item: the item prepares
// no further, its calls build the first level again.
func (a *App) makeCallRoot(k int) {
	cs := &a.calls
	defer cs.refreshView()
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := cs.nodes[k]
	if n.item.Name == statusRow || n.item.URI == "" {
		return
	}
	a.cancelCalls()
	cs.items = []lsp.CallItem{n.item}
	cs.anchor.name = n.item.Name
	cs.docVersion = 0 // the new anchor's version is its own question
	if p, err := uri.ToPath(n.item.URI); err == nil {
		cs.anchor.path = p
		cs.anchor.uri = n.item.URI
		if d := a.docs[p]; d != nil && d.buf != nil {
			cs.docVersion = d.buf.Version()
		}
	}

	cs.expanded.Clear()
	cs.selected.Set(-1)
	cs.nodes = nil
	cs.roots = nil
	cs.preview = nil
	cs.roots = []int{a.addCallNode(callNode{parent: -1, status: -1, item: n.item})}
	a.expandCall(cs.roots[0])
}

// copyCallLocation puts the row's file:line on the clipboard.
func (a *App) copyCallLocation(k int) {
	cs := &a.calls
	if k < 0 || k >= len(cs.nodes) {
		return
	}
	n := &cs.nodes[k]
	if n.item.URI == "" {
		return
	}
	p, err := uri.ToPath(n.item.URI)
	if err != nil {
		return
	}
	a.copyText(fmt.Sprintf("%s:%d", p, a.callSiteRange(n).Start.Line+1))
}

// callsStop ends the panel's request: the workspace closed or the
// server stopped.
func (a *App) callsStop() {
	a.cancelCalls()
	cs := &a.calls
	defer cs.refreshView()
	cs.items = nil
	cs.nodes = nil
	cs.roots = nil
	cs.server = nil
	cs.preview = nil
	cs.buffers = nil
}
