package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/locales"
)

// outlineDebounce lets typing settle before the outline asks for symbols again.
const outlineDebounce = 350 * time.Millisecond

type outlineKey struct {
	path    string
	doc     *doc
	version uint64
	server  *langserver.Server
}

type outlineState struct {
	query       string
	groupByType bool
	files       map[string]*outlineFileState
	viewPath    string

	// requested is the document the latest request is for; shown is what
	// symbols describe, kept on screen while a newer request runs.
	requested, shown outlineKey
	seq              int
	cancel           context.CancelFunc
	loading          bool
	err              error
	symbols          []lsp.DocumentSymbol
	enc              string
	followed         int
}

// TODO(mygo 1.0): ui.OutlineState is gone: ui.Tree and ui.OutlineTable take the items, a key and their children; what is open is .Expanded(set), a *ui.Set of keys
type outlineFileState struct {
	tree, filteredTree ui.OutlineState[string]
	row, filteredRow   int
	knownBranches      map[string]bool
	filterActive       bool
	filterVersion      uint64
	filterQuery        string
	filterGroupByType  bool
	suppressFollow     bool
	visited            bool
}

type outlineWidgetKey struct {
	path     string
	filtered bool
}

func newOutlineFileState() *outlineFileState {
	state := &outlineFileState{row: -1, filteredRow: -1, knownBranches: make(map[string]bool)}
	state.tree.List.Selected = &state.row
	state.filteredTree.List.Selected = &state.filteredRow
	state.tree.Indent = 14
	state.filteredTree.Indent = 14
	return state
}

func (o *outlineState) file(path string) *outlineFileState {
	if path == "" {
		return nil
	}
	if o.files == nil {
		o.files = make(map[string]*outlineFileState)
	}
	if o.files[path] == nil {
		o.files[path] = newOutlineFileState()
	}
	return o.files[path]
}

func (state *outlineFileState) resetFiltered() {
	// TODO(mygo 1.0): ui.OutlineState is gone: ui.Tree and ui.OutlineTable take the items, a key and their children; what is open is .Expanded(set), a *ui.Set of keys
	state.filteredTree = ui.OutlineState[string]{}
	state.filteredTree.Indent = 14
	state.filteredRow = -1
	state.filteredTree.List.Selected = &state.filteredRow
	state.filterQuery = ""
}

func (state *outlineFileState) openNewBranches(tree outlineTree) {
	for key, children := range tree.children {
		if len(children) == 0 {
			continue
		}
		if !state.knownBranches[key] {
			state.tree.Open.Add(key)
			state.knownBranches[key] = true
		}
	}
}

func outlineText(key string) string { return locales.Catalog.Format(i18n.Locale(), key, nil) }

// refreshOutline requests the active document's symbols when it, its text or
// its language server differ from the latest request.
func (a *App) refreshOutline() {
	o := &a.outline
	path := a.activePath()
	d := a.docs[path]
	key := outlineKey{path: path, doc: d}
	if d != nil && d.buf != nil {
		key.version = d.buf.Version()
	}
	if d != nil && d.buf != nil && a.activeEditor() != nil {
		key.server = a.serverFor(path)
	}
	if key == o.requested {
		return
	}
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
	o.requested, o.seq = key, o.seq+1
	if o.shown.path != path || o.shown.doc != d || o.shown.server != key.server {
		o.shown, o.symbols, o.err, o.followed = outlineKey{}, nil, nil, -1
	}
	// Asking for symbols would start the server: only a trusted
	// workspace runs one, as hoverAt's check does.
	if d == nil || d.buf == nil || a.activeEditor() == nil || key.server == nil || a.wsCtx == nil || !a.workspaceTrusted() {
		o.loading = false
		return
	}
	delay := time.Duration(0)
	if o.shown.doc == d {
		delay = outlineDebounce
	}
	m, snap, docURI, gen, seq := key.server, d.buf.Snapshot(), d.uri, a.gen, o.seq
	ctx, cancel := context.WithTimeout(a.wsCtx, 20*time.Second)
	o.cancel, o.loading = cancel, true
	unsupported := outlineText("fileSymbolsUnsupported")
	go func() {
		defer cancel()
		var symbols []lsp.DocumentSymbol
		var enc string
		err := ctx.Err()
		if delay > 0 {
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(delay):
			}
		}
		var client langserver.Client
		if err == nil {
			client, err = m.Get(ctx)
		}
		if err == nil {
			err = m.Sync(ctx, client, docURI, snap)
		}
		if err == nil {
			enc = client.Encoding()
			if provider, ok := client.(interface {
				DocumentSymbols(context.Context, string) ([]lsp.DocumentSymbol, error)
			}); ok {
				symbols, err = provider.DocumentSymbols(ctx, docURI)
			} else {
				err = errors.New(unsupported)
			}
		}
		a.post.Post(func() {
			if a.gen != gen || o.seq != seq || o.requested != key || errors.Is(err, context.Canceled) {
				return
			}
			o.cancel, o.loading = nil, false
			o.shown, o.err = key, err
			if err == nil {
				o.symbols, o.enc = symbols, enc
			}
		})
	}()
}

// currentSymbol is the innermost symbol around the active editor's cursor.
func (a *App) currentSymbol() int {
	o := &a.outline
	st := a.activeEditor()
	d := a.docs[a.activePath()]
	if st == nil || d == nil || o.shown.doc != d || len(o.symbols) == 0 {
		return -1
	}
	pos := st.CursorPos()
	at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(st.Buffer.Line(pos.Line), pos.Col, o.enc)}
	current := -1
	for i, s := range o.symbols {
		if !positionBefore(at, s.Range.Start) && positionBefore(at, s.Range.End) && (current < 0 || s.Depth >= o.symbols[current].Depth) {
			current = i
		}
	}
	return current
}

func positionBefore(a, b lsp.Position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

func (a *App) openOutlineSymbol(i int) {
	o := &a.outline
	if i < 0 || i >= len(o.symbols) || a.docs[o.shown.path] != o.shown.doc || a.focus == nil {
		return
	}
	if here, ok := a.here(); ok {
		a.hist.Push(here)
	}
	a.cancelNav()
	pos := o.symbols[i].Position
	a.openIn(a.focus, o.shown.path, goTo{lsp: &pos, enc: o.enc})
}

func (a *App) outlineNavigator() {
	a.refreshOutline()
	o := &a.outline
	path := a.activePath()
	view := o.file(path)
	if path != o.viewPath {
		if view != nil {
			if view.visited {
				view.suppressFollow = true
			}
			view.visited = true
		}
		o.viewPath = path
		o.followed = -1
	}
	filteredQuery := strings.ToLower(strings.TrimSpace(o.query))
	filtering := filteredQuery != ""
	expandFiltered := false
	if view != nil {
		if filtering {
			if !view.filterActive || view.filterVersion != o.shown.version {
				view.resetFiltered()
				view.filterActive = true
				view.filterVersion = o.shown.version
				view.filterQuery = filteredQuery
				view.filterGroupByType = o.groupByType
				expandFiltered = true
			} else if view.filterQuery != filteredQuery || view.filterGroupByType != o.groupByType {
				view.filterQuery = filteredQuery
				view.filterGroupByType = o.groupByType
				expandFiltered = true
			}
		} else if view.filterActive {
			view.resetFiltered()
			view.filterActive = false
			view.suppressFollow = true
		}
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep o.query in a *ui.Signal and pass it
			ui.SearchField(&o.query).Placeholder(outlineText("filterSymbols")).Label(outlineText("filterSymbols")).Style(style.Grow(1), style.MinWidth(0))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if o.loading && len(o.symbols) > 0 {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(outlineText("outlineUpdating")).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.NoShrink(true))
			} else if len(o.symbols) > 0 {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(fmt.Sprint(len(o.symbols))).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.NoShrink(true))
			}
			a.outlineOptions()
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(o.symbols) == 0 {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.outlineEmptyText()).Style(style.TextColor(colors().Muted), style.FontSize(12), style.Padding(6, 10), style.Width(style.Fill))
		return
	}
	if view == nil {
		return
	}

	tree := buildOutlineTree(o.symbols, o.groupByType)
	view.openNewBranches(tree)
	display := tree
	state := &view.tree
	selected := &view.row
	if filtering {
		display = tree.filtered(o.query)
		if expandFiltered {
			for _, key := range display.open {
				if !view.filteredTree.Open.Has(key) {
					view.filteredTree.Open.Add(key)
				}
			}
		}
		state = &view.filteredTree
		selected = &view.filteredRow
	}
	state.Indent = 14
	state.Prefix = outlinePrefix(14)
	state.List.Selected = selected
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(display.roots) == 0 {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.outlineEmptyText()).Style(style.TextColor(colors().Muted), style.FontSize(12), style.Padding(6, 10), style.Width(style.Fill))
		return
	}

	current := a.currentSymbol()
	// TODO(mygo 1.0): ui.Outline is ui.Tree in 1.0: ui.Tree(roots, key, children, func(it T, r ui.TreeRow) { … }); what is open is .Expanded(set), a *ui.Set of keys
	outline := ui.Outline(state, display.roots, func(key string) []string {
		return display.children[key]
	}, func(key string) {
		a.outlineTreeRow(display, key, current)
	}).Key(outlineWidgetKey{path: path, filtered: filtering}).
		Style(style.Grow(1), style.Width(style.Fill)).Label(outlineText("outlineTitle"))
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if outline.Submitted() && *selected >= 0 && *selected < state.Rows() {
		node := display.nodes[state.Item(*selected)]
		a.openOutlineSymbol(node.jumpIndex)
	}
	suppressFollow := view.suppressFollow
	view.suppressFollow = false
	if current != o.followed {
		o.followed = current
		if !filtering && !suppressFollow && current >= 0 && current < len(display.symbolKeys) {
			currentKey := display.symbolKeys[current]
			for row := 0; row < state.Rows(); row++ {
				if state.Item(row) == currentKey {
					state.List.ScrollIntoView(row)
					break
				}
			}
		}
	}
}

func (a *App) outlineOptions() {
	o := &a.outline
	button := ui.ButtonBase().Key("outline-options").Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center), style.Radius(5)).Label(outlineText("outlineOptions"))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if button.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		button.Background(colors().Pill)
	}
	button.Children(func() {
		symbolIcon(icons.Ellipsis, 14, colors().Muted)
	})
	button.PopoverMenuButton(func(m *ui.Menu) {
		label := outlineText("outlineGroupByType")
		// TODO(mygo 1.0): this handler changes o.groupByType, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.Item(label).Checked(o.groupByType).OnClick(func() {
			o.groupByType = !o.groupByType
		})
	}, ui.PopoverMenuButtonOptions{At: style.AnchorBottomEnd, Self: style.AnchorTopEnd, Panel: popoverMenuPanel})
}

func (a *App) outlineTreeRow(tree outlineTree, key string, current int) {
	node, ok := tree.nodes[key]
	if !ok {
		return
	}
	kind, color := symbolKind(node.kind)
	line := fmt.Sprint(node.line)
	label := node.name + " — " + outlineKindName(node.kind) + ", " + locales.Catalog.Format(i18n.Locale(), "outlineLine", map[string]any{"line": line})
	row := ui.ButtonBase().Style(style.Grow(1), style.Width(style.Fill), style.Padding(4, 6, 4, 6), style.Radius(5)).Label(label).Tooltip(node.name + " " + node.detail)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if node.symbolIndex >= 0 && node.symbolIndex == current {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().SelectedRow)
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(colors().Pill)
	}
	index := node.jumpIndex
	row.OnClick(func() { a.openOutlineSymbol(index) })
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(color.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(16), style.Height(16), style.Radius(4), style.NoShrink(true), style.Background(color.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(kind).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
			})
			ui.Text(node.name).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if node.detail != "" && !strings.Contains(node.detail, "\n") && !callableKind(node.kind) {
				// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(node.detail).Style(style.FontSize(11), style.TextColor(colors().Dim), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(100))
			}
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): .TextColor(colors().Dim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(line).Style(style.FontSize(10), style.TextColor(colors().Dim), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

func (a *App) outlineEmptyText() string {
	o := &a.outline
	switch {
	case o.requested.doc == nil || o.requested.doc.buf == nil || a.activeEditor() == nil:
		return outlineText("outlineOpenText")
	case o.requested.server == nil:
		return locales.MsgNoLanguageServerIsConfiguredForThisFile()
	case len(o.symbols) > 0:
		return outlineText("noMatchingSymbols")
	case o.loading:
		return outlineText("outlineLoading")
	case o.err != nil:
		return o.err.Error()
	}
	return outlineText("outlineEmpty")
}

// symbolKind gives a symbol kind's badge letter and color.
func symbolKind(kind int) (string, style.Color) {
	purple, blue, orange, green, teal := style.RGB(0xb0, 0x7c, 0xf0), style.RGB(0x4a, 0x9e, 0xf5), style.RGB(0xf0, 0x9a, 0x3e), style.RGB(0x4c, 0xbf, 0x7a), style.RGB(0x2f, 0xb8, 0xc0)
	switch kind {
	case 2, 3, 4: // module, namespace, package
		return "M", colors().Muted
	case 5: // class
		return "C", orange
	case 6: // method
		return "m", purple
	case 7, 8: // property, field
		return "F", teal
	case 9: // constructor
		return "c", purple
	case 10: // enum
		return "E", orange
	case 11: // interface
		return "I", blue
	case 12: // function
		return "f", purple
	case 13: // variable
		return "v", green
	case 14: // constant
		return "K", green
	case 22: // enum member
		return "e", teal
	case 23: // struct
		return "S", orange
	case 24: // event
		return "!", orange
	case 25: // operator
		return "o", purple
	case 26: // type parameter
		return "T", blue
	case outlineReceiverGroupKind:
		return "T", colors().Muted
	}
	return "•", colors().Muted
}

func outlineKindName(kind int) string {
	if kind == outlineReceiverGroupKind {
		return outlineText("outlineKindType")
	}
	names := map[int]string{2: "outlineKindModule", 3: "outlineKindModule", 4: "outlineKindModule", 5: "outlineKindClass", 6: "outlineKindMethod", 7: "outlineKindField", 8: "outlineKindField", 9: "outlineKindConstructor", 10: "outlineKindEnum", 11: "outlineKindInterface", 12: "outlineKindFunction", 13: "outlineKindVariable", 14: "outlineKindConstant", 22: "outlineKindEnumMember", 23: "outlineKindStruct", 26: "outlineKindTypeParameter"}
	if key, ok := names[kind]; ok {
		return outlineText(key)
	}
	return outlineText("outlineKindSymbol")
}

// callableKind reports a method, constructor or function, whose signature
// would crowd out its name.
func callableKind(kind int) bool { return kind == 6 || kind == 9 || kind == 12 }
