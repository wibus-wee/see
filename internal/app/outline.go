package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/staticnav"
	"see/locales"
)

// outlineDebounce lets typing settle before the outline asks for symbols again.
const outlineDebounce = 350 * time.Millisecond

type outlineKey struct {
	path     string
	doc      *doc
	buf      *editor.Buffer
	version  uint64
	server   *langserver.Server
	editable bool
	static   bool
	trusted  bool
	trustGen uint64
}

type outlineState struct {
	query       string
	input       *ui.Signal[string]
	revision    *ui.Signal[int]
	groupByType bool
	files       map[string]*outlineFileState
	viewPath    string

	// requested is the document the latest request is for; shown is what
	// symbols describe, kept on screen while a newer request runs.
	requested, shown outlineKey
	seq              int
	cancel           context.CancelFunc
	afterFunc        func(time.Duration, func()) stoppableTimer
	loading          bool
	err              error
	symbols          []lsp.DocumentSymbol
	enc              string
	followed         int
}

type outlineFileState struct {
	tree                       *ui.TreeElement[string, string]
	expanded, filteredExpanded *ui.Set[string]
	selected, filteredSelected *ui.Signal[string]
	knownBranches              map[string]bool
	filterActive               bool
	filterVersion              uint64
	filterQuery                string
	filterGroupByType          bool
	suppressFollow             bool
	visited                    bool
	scrollRow                  int
}

type outlineWidgetKey struct {
	path     string
	filtered bool
}

func newOutlineFileState() *outlineFileState {
	return &outlineFileState{
		knownBranches: make(map[string]bool),
		expanded:      ui.NewSet[string](), filteredExpanded: ui.NewSet[string](),
		selected: ui.NewSignal(""), filteredSelected: ui.NewSignal(""),
	}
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
	state.filteredExpanded.Clear()
	state.filteredSelected.Set("")
	state.filterQuery = ""
}

func (state *outlineFileState) openNewBranches(tree outlineTree) {
	for key, children := range tree.children {
		if len(children) == 0 {
			continue
		}
		if !state.knownBranches[key] {
			state.expanded.Add(key)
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
	var buf *editor.Buffer
	editable := a.activeEditor() != nil
	if d != nil && d.buf != nil {
		buf = d.buf
	} else if _, navDoc, navPath, navBuf, _, ok := a.activeNavContext(); ok {
		path = navPath
		d = navDoc
		buf = navBuf
		editable = true
	}
	key := outlineKey{
		path:     path,
		doc:      d,
		buf:      buf,
		editable: editable,
		static:   staticnav.SupportsLanguage(path),
		trusted:  a.workspaceTrusted(),
		trustGen: a.trustGeneration(),
	}
	if buf != nil {
		key.version = buf.Version()
	}
	if buf != nil && key.editable {
		key.server = a.serverFor(path)
	}
	if key == o.requested {
		return
	}
	defer o.refreshView()
	if o.cancel != nil {
		o.cancel()
		o.cancel = nil
	}
	o.requested, o.seq = key, o.seq+1
	if o.shown.path != path || o.shown.doc != d || o.shown.server != key.server || o.shown.buf != key.buf || o.shown.trusted != key.trusted {
		o.shown, o.symbols, o.err, o.followed = outlineKey{}, nil, nil, -1
	}
	// Static fallback runs in-process without starting any language server
	// when workspace is untrusted or no LSP is configured (`REQ-NAV-010`, `REQ-NAV-020`).
	if buf == nil || !key.editable {
		o.loading = false
		return
	}
	useLSP := key.server != nil && a.wsCtx != nil && a.workspaceTrusted()
	if !useLSP && !key.static {
		o.loading = false
		return
	}
	delay := time.Duration(0)
	if o.shown.doc == d && o.shown.buf == buf {
		delay = outlineDebounce
	}
	m, snap, docURI, gen, seq := key.server, buf.Snapshot(), "", a.gen, o.seq
	if d != nil {
		docURI = d.uri
	}
	parentCtx := a.wsCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
	o.cancel, o.loading = cancel, true
	unsupported := outlineText("fileSymbolsUnsupported")
	run := func() {
		defer cancel()
		var symbols []lsp.DocumentSymbol
		var enc string
		err := ctx.Err()
		if !useLSP {
			if err == nil {
				symbols = staticnav.ExtractSymbols(key.path, snapshotLines(snap))
				enc = "utf-8"
				err = ctx.Err()
			}
		} else {
			var client langserver.Client
			if err == nil && docURI != "" {
				client, err = m.Get(ctx)
			}
			if err == nil && docURI != "" {
				err = m.Sync(ctx, client, docURI, snap)
			}
			if err == nil && docURI != "" {
				enc = client.Encoding()
				if provider, ok := client.(interface {
					DocumentSymbols(context.Context, string) ([]lsp.DocumentSymbol, error)
				}); ok {
					symbols, err = provider.DocumentSymbols(ctx, docURI)
				} else {
					err = errors.New(unsupported)
				}
			}
			if (err != nil || len(symbols) == 0) && !errors.Is(err, context.Canceled) && key.static {
				if staticSyms := staticnav.ExtractSymbols(key.path, snapshotLines(snap)); len(staticSyms) > 0 || err != nil {
					symbols = staticSyms
					enc = "utf-8"
					err = nil
				}
			}
		}
		ctxErr := ctx.Err()
		a.post.Post(func() {
			if a.gen != gen || o.seq != seq || o.requested != key || errors.Is(err, context.Canceled) || (!useLSP && ctxErr != nil) {
				return
			}
			defer o.refreshView()
			o.cancel, o.loading = nil, false
			o.shown, o.err = key, err
			if err == nil {
				o.symbols, o.enc = symbols, enc
			}
		})
	}
	if delay > 0 {
		af := o.afterFunc
		if af == nil {
			af = func(d time.Duration, fn func()) stoppableTimer { return time.AfterFunc(d, fn) }
		}
		var timer stoppableTimer
		o.cancel = func() {
			if timer != nil {
				timer.Stop()
			}
			cancel()
		}
		timer = af(delay, func() {
			if ctx.Err() != nil {
				cancel()
				return
			}
			a.safeGo("app/outline/refreshOutline", run)
		})
		return
	}
	a.safeGo("app/outline/refreshOutline", run)
}

// currentSymbol is the innermost symbol around the active editor's cursor.
func (a *App) currentSymbol() int {
	o := &a.outline
	_, d, _, buf, pos, ok := a.activeNavContext()
	if !ok || buf == nil || (o.shown.doc != d && o.shown.buf != buf) || len(o.symbols) == 0 {
		return -1
	}
	at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(buf.Line(pos.Line), pos.Col, o.enc)}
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
	o := &a.outline
	if o.input == nil {
		o.input = ui.NewSignal(o.query)
	}
	revision := o.viewRevision()
	ui.Column().Style(style.Width(style.Fill), style.Padding(navigatorContentTop, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.SearchField(o.input).OnChange(func() { o.setQuery(o.input.Peek()) }).
				Placeholder(outlineText("filterSymbols")).Label(outlineText("filterSymbols")).Style(style.Grow(1), style.MinWidth(0))
			ui.Dynamic(func() {
				revision.Get()
				if len(o.symbols) > 0 {
					text := fmt.Sprint(len(o.symbols))
					if o.loading {
						text = outlineText("outlineUpdating")
					}
					ui.Text(text).Style(style.FontSize(11), style.TextColor(dimColor), style.SingleLine(true), style.NoShrink(true))
				}
			})
			a.outlineOptions()
		})
	})
	type resultsKey struct {
		query    string
		revision int
	}
	results := ui.NewSignal((*outlineResultsModel)(nil))
	ui.Watch(func() resultsKey {
		return resultsKey{o.input.Get(), revision.Get()}
	}, func(_, _ resultsKey) {
		model := a.prepareOutlineResults()
		results.Set(&model)
	})
	ui.Dynamic(func() {
		if model := results.Get(); model != nil {
			a.outlineResults(*model)
		}
	})
}

func (o *outlineState) setQuery(query string) {
	o.query = query
	if o.input != nil {
		o.input.Set(query)
	}
}

func (o *outlineState) viewRevision() *ui.Signal[int] {
	if o.revision == nil {
		o.revision = ui.NewSignal(0)
	}
	return o.revision
}

func (o *outlineState) refreshView() {
	if o.revision != nil {
		o.revision.Set(o.revision.Peek() + 1)
	}
}

type outlineResultsModel struct {
	path      string
	view      *outlineFileState
	display   outlineTree
	filtering bool
}

func (a *App) outlineActivePath() string {
	if path := a.activePath(); path != "" {
		return path
	}
	if _, _, navPath, _, _, ok := a.activeNavContext(); ok {
		return navPath
	}
	return ""
}

func (a *App) prepareOutlineResults() outlineResultsModel {
	o := &a.outline
	path := a.outlineActivePath()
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
	model := outlineResultsModel{path: path, view: view, filtering: filtering}
	if len(o.symbols) == 0 || view == nil {
		return model
	}

	tree := buildOutlineTree(o.symbols, o.groupByType)
	view.openNewBranches(tree)
	display := tree
	if filtering {
		display = tree.filtered(o.query)
		if expandFiltered {
			for _, key := range display.open {
				if !view.filteredExpanded.Has(key) {
					view.filteredExpanded.Add(key)
				}
			}
		}
	}
	model.display = display
	return model
}

func (a *App) outlineResults(model outlineResultsModel) {
	o := &a.outline
	path, view, display, filtering := model.path, model.view, model.display, model.filtering
	if len(display.roots) == 0 {
		ui.Text(a.outlineEmptyText()).Style(style.TextColor(mutedColor), style.FontSize(12), style.Padding(6, 10), style.Width(style.Fill))
		return
	}
	expanded, selected := view.expanded, view.selected
	if filtering {
		expanded, selected = view.filteredExpanded, view.filteredSelected
	}

	current := a.currentSymbol()

	children := func(key string) []string { return display.children[key] }
	outline := ui.Tree(display.roots, treeKey[string], children, func(key string, _ ui.TreeRow) {
		a.outlineTreeRow(display, key, current)
	}).Expanded(expanded).Prefix(outlinePrefix(14)).Select(selected).OnActivate(func(key string) {
		a.openOutlineSymbol(display.nodes[key].jumpIndex)
	}).Style(style.Grow(1), style.Width(style.Fill)).Label(outlineText("outlineTitle"))
	outline.Element.Key(outlineWidgetKey{path: path, filtered: filtering})
	suppressFollow := view.suppressFollow
	view.suppressFollow = false
	follow := -1
	if current != o.followed {
		o.followed = current
		if !filtering && !suppressFollow && current >= 0 && current < len(display.symbolKeys) {
			follow = slices.Index(selectedTreeRows(display.roots, children, expanded), display.symbolKeys[current])
		}
	}
	if !filtering {
		view.tree = outline
		if view.scrollRow > 0 {
			outline.ScrollTo(view.scrollRow, style.Start)
		}
		if follow >= 0 {
			ui.OnFrame(func(ui.Frame) bool {
				first, last := outline.Visible()
				if first >= last {
					return true
				}
				view.scrollRow = first
				if follow < first || follow >= last {
					outline.ScrollTo(follow, style.Center)
				}
				return false
			})
		}
		ui.OnCleanup(func() {
			if first, last := outline.Visible(); first < last {
				view.scrollRow = first
			}
		})
	}
}

func (a *App) outlineOptions() {
	o := &a.outline
	button := ui.ButtonBase().Key("outline-options").Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center), style.Radius(5)).Label(outlineText("outlineOptions"))
	button.Style(hoverBackground(pillColor))
	button.Children(func() {
		symbolIcon(icons.Ellipsis, 14, colors().Muted)
	})
	button.PopoverMenuButton(func(m *ui.Menu) {
		label := outlineText("outlineGroupByType")

		m.Item(label).Checked(o.groupByType).OnClick(func() {
			o.groupByType = !o.groupByType
			o.refreshView()
		})
	}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: style.End}, Panel: popoverMenuPanel()})
}

func (a *App) outlineTreeRow(tree outlineTree, key string, current int) {
	node, ok := tree.nodes[key]
	if !ok {
		return
	}
	kind, color := symbolKind(node.kind)
	line := fmt.Sprint(node.line)
	label := node.name + " — " + outlineKindName(node.kind) + ", " + locales.Catalog.Format(i18n.Locale(), "outlineLine", map[string]any{"line": line})
	row := ui.ButtonBase().Style(style.Grow(1), style.Width(style.Fill), style.Height(a.sidebarRowHeight), style.Padding(0, 6), style.Radius(5)).Label(label).Tooltip(node.name + " " + node.detail)
	if node.symbolIndex >= 0 && node.symbolIndex == current {
		row.Style(style.Background(func() style.Color { return colors().SelectedRow }))
	} else {
		row.Style(hoverBackground(pillColor))
	}
	index := node.jumpIndex
	row.OnClick(func() { a.openOutlineSymbol(index) })
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(a.sidebarIconSize), style.Height(a.sidebarIconSize), style.Radius(4), style.NoShrink(true), style.Background(color.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(kind).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
			})
			ui.Text(node.name).Style(style.FontSize(a.sidebarFontSize), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			if node.detail != "" && !strings.Contains(node.detail, "\n") && !callableKind(node.kind) {
				ui.Text(node.detail).Style(style.FontSize(a.sidebarFontSize), style.TextColor(dimColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(100))
			}
			ui.Box().Style(style.Grow(1))
			ui.Text(line).Style(style.FontSize(a.sidebarFontSize), style.TextColor(dimColor), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

func (a *App) outlineEmptyText() string {
	o := &a.outline
	switch {
	case o.requested.buf == nil || !o.requested.editable:
		return outlineText("outlineOpenText")
	case o.requested.server == nil && !o.requested.static:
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
