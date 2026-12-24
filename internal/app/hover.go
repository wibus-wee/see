package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"see/locales"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/lsp"
	"see/internal/nav"

	"see/internal/langserver"
)

// hoverState follows language server hover requests: only the latest
// one shows. The link Cmd+click goes from is the editor's own, drawn as
// the modifier is held; with it held, a hover is the definition's code
// in the card.
type hoverState struct {
	seq    uint64
	cancel context.CancelFunc
	cmd    bool // Cmd held, as the last frame saw
	cache  map[hoverKey]hoverResult
	epoch  uint64
	blame  map[*editor.State]*blameHover
}

// quickHelpState tracks the active Quick Help popover, its anchored byte span,
// delayed dismissal timer, and any in-flight Quick Help request.
type quickHelpState struct {
	editor  *editor.State
	span    [2]int
	hide    func()
	request *editor.State
	seq     uint64
}

type blameHover struct {
	end    int
	cancel func()
}

func (h *blameHover) stopHide() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
}

func (a *App) moveBlameHover(c *ui.Context, st *editor.State, p ui.Point) {
	h := a.hover.blame[st]
	if h == nil {
		return
	}
	r, ok := st.Rect(h.end)
	if ok && p.X >= r.X && p.Y >= r.Y && p.Y < r.Y+r.H {
		h.stopHide()
	} else if h.cancel == nil {
		h.cancel = c.After(300*time.Millisecond, func() {
			h.cancel = nil
			if a.hover.blame[st] == h {
				st.Run(editor.Cancel)
			}
		})
	}
}

type hoverKey struct {
	path    string
	version uint64
	offset  int
	cmd     bool
}

type hoverResult struct {
	start, end int
	markdown   string
	declared   *target
	enc        string
	from       nav.Entry
	at         time.Time
}

const hoverCacheTTL = 10 * time.Second
const hoverCacheLimit = 128
const quickHelpDefinitionTimeout = 300 * time.Millisecond

func (a *App) invalidateHover() {
	a.hover.epoch++
	a.hover.seq++
	if a.hover.cancel != nil {
		a.hover.cancel()
		a.hover.cancel = nil
	}
	a.hover.cache = nil
	if st := a.quickHelp.editor; st != nil {
		a.dismissQuickHelp(st)
	}
	a.quickHelp.editor = nil
	a.quickHelp.request = nil
	a.quickHelp.seq = 0
}

func (a *App) groupShowingEditor(path string, st *editor.State) *group {
	for _, g := range a.groups() {
		if g.active == path && g.eds[path] == st {
			return g
		}
	}
	return nil
}

func (a *App) showHover(d *doc, st *editor.State, cmd bool, r hoverResult) {
	if cmd && !a.hover.cmd {
		return // the modifier was let go as the answer came back
	}
	var declared *target
	if cmd {
		declared = r.declared
	}
	st.ShowHover(r.start, r.end, "", func() {
		popoverDocContent(r.markdown, declared, func() {
			if declared == nil {
				return
			}
			if g := a.groupShowingEditor(d.path, st); g != nil {
				st.Run(editor.Cancel)
				a.jump(g, r.from, *declared, r.enc)
			}
		}, a.root, a.openDocLink, 340)
	})
}

// hoverAt answers an editor's hover request with the symbol's signature and
// documentation from a language server; when Cmd is held and the symbol is
// declared elsewhere, it appends a compact link to that declaration.
// It does not query servers in an untrusted workspace.
func (a *App) hoverAt(d *doc, st *editor.State, r editor.HoverRequest) {
	if a.quickHelp.editor != nil || a.quickHelp.request == st {
		return
	}
	if a.quickHelp.request != nil {
		a.cancelQuickHelpRequest()
	}
	if d.buf == nil {
		return
	}
	snap := d.buf.Snapshot()
	pos := snap.Pos(r.Offset)
	line := snap.Line(pos.Line)
	// Past the line's end the pointer is on its trailing decoration,
	// which is blame: answer with the commit, whatever a server says.
	if pos.Col >= len(line) {
		if a.cfg.HideInlineBlame {
			return
		}
		if b, ok := a.lineBlameAt(d, pos.Line); ok {
			end := snap.LineStart(pos.Line) + len(line)
			if a.hover.blame == nil {
				a.hover.blame = make(map[*editor.State]*blameHover)
			}
			a.hover.blame[st] = &blameHover{end: end}
			st.ShowHover(end, end, "", func() { a.blameHoverContent(b) })
		}
		return
	}
	m := a.serverFor(d.path)
	if m == nil || !a.workspaceTrusted() {
		return
	}
	if s, _ := m.Status(); s == langserver.Failed {
		return
	}
	if a.hover.cancel != nil {
		a.hover.cancel()
	}
	a.hover.seq++
	seq, gen, cmd, epoch := a.hover.seq, a.gen, a.hover.cmd, a.hover.epoch
	ws, we := wordAt(line, pos.Col)
	if ws == we {
		return // not on a word
	}
	lineStart := snap.LineStart(pos.Line)
	key := hoverKey{path: d.path, version: snap.Version(), offset: lineStart + ws, cmd: cmd}
	if cached, ok := a.hover.cache[key]; ok && r.Offset >= cached.start && r.Offset < cached.end && time.Since(cached.at) < hoverCacheTTL {
		a.showHover(d, st, cmd, cached)
		return
	}
	ctx, cancel := context.WithTimeout(a.wsCtx, 10*time.Second)
	a.hover.cancel = cancel
	a.safeGo("app/hover/hoverAt", func() {
		defer cancel()
		c, err := m.Get(ctx)
		if err != nil {
			a.logLSPWorkerError(m, "hover", err)
			return
		}
		if err := m.Sync(ctx, c, d.uri, snap); err != nil {
			a.logLSPWorkerError(m, "hover", err)
			return
		}
		enc := c.Encoding()
		at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
		start, end := lineStart+ws, lineStart+we
		text, rng, err := c.Hover(ctx, d.uri, at)
		md := ""
		if err != nil {
			a.logLSPWorkerError(m, "hover", err)
		} else {
			md = strings.TrimSpace(text)
			if rng != nil && rng.Start.Line == pos.Line && rng.End.Line == pos.Line {
				start = lineStart + lsp.ColumnFromLSP(line, rng.Start.Character, enc)
				end = lineStart + lsp.ColumnFromLSP(line, rng.End.Character, enc)
			}
		}
		var declared *target
		if cmd && c.HasDefinition() {
			defCtx := ctx
			var cancelDef context.CancelFunc
			if md != "" {
				defCtx, cancelDef = context.WithTimeout(ctx, quickHelpDefinitionTimeout)
			}
			locs, defErr := c.Definition(defCtx, d.uri, at)
			if cancelDef != nil {
				cancelDef()
			}
			if defErr == nil {
				targets, _ := targetsOf(locs)
				if len(targets) > 0 && (targets[0].path != d.path || targets[0].pos.Line != pos.Line) {
					declared = &targets[0]
				}
			}
			if md == "" && declared != nil {
				md = declarationLineFence(*declared)
			}
		}
		if md == "" && declared == nil {
			return
		}
		from := nav.Entry{Path: d.path, Line: pos.Line, ByteColumn: pos.Col}
		a.post.Post(func() {
			if a.gen != gen || a.hover.seq != seq || a.hover.epoch != epoch || a.docs[d.path] != d || d.buf == nil || d.buf.Version() != key.version {
				return // the pointer has moved on
			}
			if a.groupShowingEditor(d.path, st) == nil {
				return
			}
			if a.hover.cache == nil || len(a.hover.cache) >= hoverCacheLimit {
				a.hover.cache = make(map[hoverKey]hoverResult)
			}
			result := hoverResult{start: start, end: end, markdown: md, declared: declared, enc: enc, from: from, at: time.Now()}
			a.hover.cache[key] = result
			a.showHover(d, st, cmd, result)
		})
	})
}

// renderHover keeps the editor's selectable hover and gives it the app's
// glass material and popover elevation.
func (a *App) renderHover(st *editor.State, panel ui.Element, h *editor.HoverCard) {
	c := ui.Current()
	editor.DefaultHover(panel, h)
	near, far := style.RGBA(0, 0, 0, 0.08), style.RGBA(0, 0, 0, 0.16)
	if c.Theme().Dark {
		near, far = style.RGBA(0, 0, 0, 0.28), style.RGBA(0, 0, 0, 0.42)
	}
	if a.quickHelp.editor == st {
		panel.Label(quickHelpText("quickHelp")).Style(
			style.Width(480),
			style.MaxWidth(style.Percent(100)),
		)
		panel.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissQuickHelp(st) })
		panel.OnPointerMove(func(_, _ float32) { a.cancelQuickHelpHide() })
		ui.OnCleanup(func() {
			if a.quickHelp.editor == st {
				a.cancelQuickHelpHide()
				a.quickHelp.editor = nil
			}
		})
	} else {
		if blame := a.hover.blame[st]; blame != nil {
			panel.OnPointerMove(func(_, _ float32) { blame.stopHide() })
			ui.OnCleanup(func() {
				blame.stopHide()
				if a.hover.blame[st] == blame {
					delete(a.hover.blame, st)
				}
			})
		}
		panel.Style(style.MaxWidth(520))
	}
	panel.Material(popoverGlass()).Style(
		style.Padding(10, 12),
		style.Radius(10),
		style.BorderWidth(1),
		style.BorderColor(colors().PopoverEdge),
		style.Shadow(
			style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: near},
			style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: far},
		),
	)
}

type quickHelpSections struct {
	declaration string
	summary     string
	discussion  string
}

func splitQuickHelp(md string) quickHelpSections {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	lines := strings.Split(md, "\n")
	var section quickHelpSections
	docs := make([]string, 0, len(lines))
	fence, fenceSize, fenceStart, fenceEnd := byte(0), 0, -1, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceStart < 0 {
			if marker, size := markdownFence(trimmed); size > 0 {
				fence, fenceSize, fenceStart = marker, size, i
				continue
			}
			docs = append(docs, line)
			continue
		}
		if fenceEnd < 0 && markdownFenceClose(trimmed, fence, fenceSize) {
			fenceEnd = i
			continue
		}
	}
	if fenceStart >= 0 {
		if fenceEnd < 0 {
			fenceEnd = len(lines) - 1
		}
		section.declaration = strings.TrimSpace(strings.Join(lines[fenceStart:fenceEnd+1], "\n"))
		docs = docs[:0]
		for i, line := range lines {
			if i < fenceStart || i > fenceEnd {
				docs = append(docs, line)
			}
		}
	}
	doc := strings.TrimSpace(strings.Join(docs, "\n"))
	if doc == "" {
		return section
	}
	docLines := strings.Split(doc, "\n")
	start := 0
	for start < len(docLines) && (strings.TrimSpace(docLines[start]) == "" || markdownSeparator(docLines[start])) {
		start++
	}
	if start == len(docLines) {
		return section
	}
	end := start
	for end < len(docLines) && strings.TrimSpace(docLines[end]) != "" {
		end++
	}
	section.summary = strings.TrimSpace(strings.Join(docLines[start:end], "\n"))
	if end < len(docLines) {
		section.discussion = strings.TrimSpace(strings.Join(docLines[end:], "\n"))
	}
	return section
}

func markdownFence(line string) (byte, int) {
	if len(line) < 3 || line[0] != '`' && line[0] != '~' {
		return 0, 0
	}
	n := 0
	for n < len(line) && line[n] == line[0] {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	return line[0], n
}

func markdownFenceClose(line string, fence byte, size int) bool {
	marker, n := markdownFence(line)
	return marker == fence && n >= size && strings.TrimSpace(line[n:]) == ""
}

func markdownSeparator(line string) bool {
	marker := byte(0)
	count := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '-', '*', '_':
			if marker != 0 && line[i] != marker {
				return false
			}
			marker = line[i]
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func quickHelpText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (a *App) showQuickHelpAtCaret() {
	g := a.focus
	if g == nil || g.active == "" {
		return
	}
	d, st := a.docs[g.active], a.activeEditor()
	if d != nil && st != nil {
		g.textFocusHandle.Focus()
		a.quickHelpAt(g, d, st, st.Cursor())
	}
}

func (a *App) quickHelpAt(g *group, d *doc, st *editor.State, offset int) {
	if a.quickHelp.editor != nil {
		a.dismissQuickHelp(a.quickHelp.editor)
	}
	if a.quickHelp.request != nil {
		a.cancelQuickHelpRequest()
	}
	m := a.serverFor(d.path)
	if m == nil || d.buf == nil || !a.workspaceTrusted() {
		return
	}
	if state, _ := m.Status(); state == langserver.Failed {
		return
	}
	snap := d.buf.Snapshot()
	pos := snap.Pos(offset)
	line := snap.Line(pos.Line)
	wordStart, wordEnd := wordAt(line, pos.Col)
	if wordStart == wordEnd {
		return
	}
	lineStart := snap.LineStart(pos.Line)
	start, end := lineStart+wordStart, lineStart+wordEnd
	if a.hover.cancel != nil {
		a.hover.cancel()
	}
	a.hover.seq++
	seq, gen, epoch := a.hover.seq, a.gen, a.hover.epoch
	a.quickHelp.request, a.quickHelp.seq = st, seq
	ctx, cancel := context.WithTimeout(a.wsCtx, 10*time.Second)
	a.hover.cancel = cancel
	a.safeGo("app/hover/quickHelpAt", func() {
		defer cancel()
		posted := false
		defer func() {
			if !posted {
				a.post.Post(func() {
					if a.quickHelp.seq == seq {
						a.quickHelp.request = nil
						a.quickHelp.seq = 0
					}
				})
			}
		}()
		client, err := m.Get(ctx)
		if err != nil {
			a.logLSPWorkerError(m, "quick-help", err)
			return
		}
		if err := m.Sync(ctx, client, d.uri, snap); err != nil {
			a.logLSPWorkerError(m, "quick-help", err)
			return
		}
		enc := client.Encoding()
		at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
		md, rng, err := client.Hover(ctx, d.uri, at)
		if err != nil {
			a.logLSPWorkerError(m, "quick-help", err)
			return
		}
		if strings.TrimSpace(md) == "" {
			return
		}
		if rng != nil && rng.Start.Line == pos.Line && rng.End.Line == pos.Line {
			start = lineStart + lsp.ColumnFromLSP(line, rng.Start.Character, enc)
			end = lineStart + lsp.ColumnFromLSP(line, rng.End.Character, enc)
		}
		var declared *target
		if client.HasDefinition() {
			definitionCtx, cancelDefinition := context.WithTimeout(ctx, quickHelpDefinitionTimeout)
			locations, _ := client.Definition(definitionCtx, d.uri, at)
			cancelDefinition()
			targets, _ := targetsOf(locations)
			if len(targets) > 0 {
				declared = &targets[0]
			}
		}
		from := nav.Entry{Path: d.path, Line: pos.Line, ByteColumn: pos.Col}
		posted = true
		a.post.Post(func() {
			if a.quickHelp.seq == seq {
				a.quickHelp.request = nil
				a.quickHelp.seq = 0
			}
			if a.gen != gen || a.hover.seq != seq || a.hover.epoch != epoch || a.docs[d.path] != d || d.buf == nil || d.buf.Version() != snap.Version() {
				return
			}
			if g.active != d.path || g.eds[d.path] != st {
				return
			}
			a.quickHelp.editor = st
			a.quickHelp.span = [2]int{start, end}
			st.ShowHover(start, end, "", func() {
				quickHelpContent(md, declared, func() {
					if declared != nil {
						a.dismissQuickHelp(st)
						a.jump(g, from, *declared, enc)
					}
				}, a.root, a.openDocLink)
			})
		})
	})
}

func quickHelpContent(md string, declared *target, open func(), root string, onLink func(string)) {
	popoverDocContent(md, declared, open, root, onLink, 380)
}

func popoverDeclarationOptions() *markdown.Options {
	return &markdown.Options{
		WrapCode:       true,
		ShareSelection: true,
		Theme: &markdown.Theme{
			FontSize:         12,
			CodeSize:         1,
			CodeLineHeight:   1.45,
			CodeBlockPadding: 0.01,
		},
		CodeBlock: func(b *markdown.CodeBlockView) {
			b.Body()
		},
	}
}

func popoverProseOptions(onLink func(string)) *markdown.Options {
	return &markdown.Options{
		OnLink:         markdownLinkHandler(onLink),
		WrapCode:       true,
		ShareSelection: true,
		Theme: &markdown.Theme{
			FontSize:         12,
			LineHeight:       1.45,
			CodeSize:         0.92,
			CodeLineHeight:   1.4,
			CodeBlockPadding: 0.45,
			BlockSpacing:     0.55,
			Rule:             colors().Hairline,
		},
		CodeBlock: func(b *markdown.CodeBlockView) {
			// TODO(mygo 1.0): .Background(colors().Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Width(style.Fill), style.Background(colors().Card), style.Radius(6), style.Overflow(style.Clip)).Children(func() {
				b.Body()
			})
		},
	}
}

func declaredLocationLabel(root string, declared target) string {
	path := declared.path
	if rel, err := filepath.Rel(root, path); err == nil && root != "" && !strings.HasPrefix(rel, "..") {
		path = rel
	} else {
		path = filepath.Base(path)
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(path), declared.pos.Line+1)
}

func popoverDocContent(md string, declared *target, open func(), root string, onLink func(string), maxHeight float32) {
	sections := splitQuickHelp(md)
	prose := sections.summary
	if sections.discussion != "" {
		if prose != "" {
			prose += "\n\n" + sections.discussion
		} else {
			prose = sections.discussion
		}
	}
	ui.ScrollView().Style(style.MaxWidth(style.Percent(100)), style.MaxHeight(maxHeight), style.Shrink(1)).Label(locales.MsgHoverDocumentation()).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			if sections.declaration != "" {
				markdown.View(sections.declaration, popoverDeclarationOptions())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if prose != "" {
				if sections.declaration != "" {
					// TODO(mygo 1.0): .Background(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(colors().Hairline))
				}
				markdown.View(prose, popoverProseOptions(onLink))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if declared != nil {
				if sections.declaration != "" || prose != "" {
					// TODO(mygo 1.0): .Background(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(colors().Hairline))
				}
				line := declaredLocationLabel(root, *declared)
				row := ui.ButtonBase().Label(line).Tooltip(declared.path).Style(
					style.Width(style.Fill),
					style.Padding(3, 4),
					style.Radius(5),
					style.Cursor(style.CursorPointer),
					hoverBackground(pillColor),
				)
				if open != nil {
					row.OnClick(open)
				}
				row.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						fileIcon(filepath.Base(declared.path), 13)
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(line).Style(style.FontSize(11.5), style.TextColor(colors().Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
						ui.Box().Style(style.Grow(1))
						symbolIcon(icons.Chevron, 8, colors().Dim)
					})
				})
			}
		})
	})
}

func (a *App) observeQuickHelp(ev ui.InputEvent) {
	st := a.quickHelp.editor
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown, ui.InputText, ui.InputCommand:
	default:
		return
	}
	if st != nil {
		a.dismissQuickHelp(st)
	} else {
		a.cancelQuickHelpRequest()
	}
}

func (a *App) quickHelpEditorInput(g *group, d *doc, st *editor.State, ev ui.InputEvent) bool {
	if a.quickHelp.editor == st && (ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputText || ev.Kind == ui.InputCommand) {
		a.dismissQuickHelp(st)
	} else if a.quickHelp.request == st && (ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputText || ev.Kind == ui.InputCommand) {
		a.cancelQuickHelpRequest()
	}
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 && ev.Mods == ui.Alt {
		a.post.Post(func() {
			if a.docs[d.path] == d && g.eds[d.path] == st && g.active == d.path {
				a.quickHelpAt(g, d, st, st.Cursor())
			}
		})
	}
	return false
}

func (a *App) dismissQuickHelp(st *editor.State) {
	if a.quickHelp.editor == st {
		a.cancelQuickHelpHide()
		a.quickHelp.editor = nil
		st.Run(editor.Cancel)
	}
	if a.quickHelp.request == st {
		a.cancelQuickHelpRequest()
	}
}

func (a *App) moveQuickHelpPointer(c *ui.Context, st *editor.State, p ui.Point) {
	if a.quickHelp.editor != st {
		return
	}
	start, end := a.quickHelp.span[0], a.quickHelp.span[1]
	if off, ok := st.OffsetAt(p); ok && off >= start && off <= end {
		a.cancelQuickHelpHide()
	} else if a.quickHelp.hide == nil {
		a.quickHelp.hide = c.After(200*time.Millisecond, func() {
			a.quickHelp.hide = nil
			a.dismissQuickHelp(st)
		})
	}
}

func (a *App) cancelQuickHelpHide() {
	if a.quickHelp.hide != nil {
		a.quickHelp.hide()
		a.quickHelp.hide = nil
	}
}

func (a *App) cancelQuickHelpRequest() {
	if a.quickHelp.request == nil {
		return
	}
	a.quickHelp.request = nil
	a.quickHelp.seq = 0
	a.hover.seq++
	if a.hover.cancel != nil {
		a.hover.cancel()
		a.hover.cancel = nil
	}
}

// declarationLineFence reads only the single declaration line at t as a
// syntax-highlighted code block when a language server returned no hover text.
func declarationLineFence(t target) string {
	data, err := os.ReadFile(t.path)
	if err != nil || len(data) > 4<<20 {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if t.pos.Line < 0 || t.pos.Line >= len(lines) {
		return ""
	}
	line := strings.TrimSpace(strings.ReplaceAll(lines[t.pos.Line], "\r", ""))
	if line == "" {
		return ""
	}
	lang := strings.TrimPrefix(filepath.Ext(t.path), ".")
	return fmt.Sprintf("```%s\n%s\n```", lang, line)
}

// wordAt finds the identifier around byte col of line.
func wordAt(line string, col int) (start, end int) {
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	col = min(max(col, 0), len(line))
	start, end = col, col
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:start])
		if !isWord(r) {
			break
		}
		start -= n
	}
	for end < len(line) {
		r, n := utf8.DecodeRuneInString(line[end:])
		if !isWord(r) {
			break
		}
		end += n
	}
	return start, end
}
