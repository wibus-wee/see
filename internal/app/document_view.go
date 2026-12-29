package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/workspace"
	"see/locales"
)

func (a *App) documentNonTextMode(g *group, d *doc, st *editor.State) bool {
	switch {
	case d.err != nil:
		a.message(locales.MsgCouldNotOpen()+d.name, describeErr(d.err), locales.Retry(), func() { a.reloadDoc(d) })
	case d.loadingVisible && st == nil:
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text(locales.MsgLoading2() + d.name + "…").Style(style.TextColor(colors().Muted))
		})
	case !g.hexPreview[g.active] && d.video:
		a.videoPreview(g, d)
	case (!isMarkdownTab(g.active) && g.hexPreview[g.active]) || d.kind == workspace.Binary && d.image == nil:
		a.hexView(g, d)
	case d.image != nil:
		a.imagePreview(g, d)
	case d.largeDoc != nil:
		a.largeDocView(g, d)
	case d.kind == workspace.TooLarge:
		a.message(locales.TooLargeTitle(d.name),
			locales.TooLargeDetail(size(d.size), size(workspace.MaxSize)), locales.MsgHEXVIEW(), func() {
				if g.hexPreview == nil {
					g.hexPreview = map[string]bool{}
				}
				g.hexPreview[g.active] = true
				a.onTabVisibilityChanged()
				g.touch()
			})
	case d.kind == workspace.BadEncoding:
		a.message(locales.BadEncodingTitle(d.name),
			locales.BadEncodingDetail(), locales.ShowReplacement(), func() {
				d.lossy = true
				a.reloadDoc(d)
			})
	default:
		return false
	}
	return true
}

func (a *App) watchDocumentVersion(d *doc, st *editor.State) {
	ui.Watch(st.Version, func(_, _ uint64) {
		a.onDocBufferEdited(d, true)
	})
}

func (a *App) documentBanners(g *group, d *doc, st *editor.State) {
	ui.DynamicOn(d.diskStatusSignal().Get, func(status documentDiskStatus) {
		if status.conflict {
			a.banner(colors().WarnBg, locales.FileChangedBanner(), []action{
				{locales.Reload(), func() { a.reloadDocFromDisk(d) }},
				{locales.Overwrite(), func() {
					if d.buf != nil && d.buf.Len() > largeSaveThreshold {
						a.saveDocAsync(d, true, nil)
					} else {
						a.saveDoc(d, true)
					}
				}},
			})
		}
		if status.gone {
			a.banner(colors().WarnBg, locales.FileDeletedBanner(), []action{
				{locales.Reload(), func() { a.reloadDoc(d) }},
				{locales.Close(), func() { a.closeTab(g, g.active) }},
			})
		}
	})
	ui.Dynamic(func() {
		a.scopeEdit.revision.Get()
		if status := a.scopeEditStatus(st); status != "" {
			ui.Text(status).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(6, 12), style.Width(style.Fill), style.Background(colors().TabBar))
		}
	})
	if msg := documentBannerText(d); msg != "" {
		ui.Text(msg).Style(style.FontSize(11), style.TextColor(colors().Muted), style.Padding(3, 12), style.Width(style.Fill), style.Background(colors().TabBar))
	}
	a.inFileFindBar(g, d, st, false)
}

func (a *App) setupDocumentDecorations(g *group, d *doc, st *editor.State) {
	if p := g.colorPreview; p != nil && (g != a.focus || g.active != d.path || p.path != d.path || d.buf == nil || p.version != d.buf.Version()) {
		g.dismissColorPreview()
	}
	a.syncBlame(d)
	if d.linkRevision == nil {
		d.linkRevision = ui.NewSignal(uint64(0))
	}
	ui.Effect(func() {
		st.Version()
		d.linkRevision.Get()
		a.serverEpochValue(a.serverFor(d.path))
		a.syncDocumentLinks(d, st)
	})
	ui.Effect(func() {
		st.Version()
		a.serverEpochValue(a.serverFor(d.path))
		a.syncFoldingRanges(d, st)
	})
	ui.Effect(func() {
		st.Version()
		a.serverEpochValue(a.serverFor(d.path))
		a.syncInlayHints(d, st)
	})
	textBackgrounds := st.TextBackgrounds
	symbols := &a.symbolHighlights
	if symbols.revision == nil {
		symbols.revision = ui.NewSignal(uint64(0))
	}
	type textBackgroundKey struct {
		text, links, highlights uint64
	}
	ui.Watch(func() textBackgroundKey {
		return textBackgroundKey{st.Version(), d.linkRevision.Get(), symbols.revision.Get()}
	}, func(_, _ textBackgroundKey) {
		st.TextBackgrounds = textBackgrounds
		if symbols.target.editor == st && len(symbols.backgrounds) > 0 {
			st.TextBackgrounds = append(slices.Clone(symbols.backgrounds), textBackgrounds...)
		}
		a.linkBackgrounds(st, d)
		st.Refresh()
	})
	ui.OnCleanup(func() { st.TextBackgrounds = textBackgrounds })
	ui.Effect(func() {
		d.watchBlame()
		st.SetInlays(a.editorInlays(d, st))
	})
}

func (a *App) watchDocumentColorReplacements(g *group, d *doc, st *editor.State) *[]editor.Replacement {
	if a.editorSettingsRevision == nil {
		a.editorSettingsRevision = ui.NewSignal(uint64(0))
	}
	var previousReplacements []editor.Replacement
	var previousVersion uint64
	var previousFont editor.Font
	ui.Effect(func() {
		version := st.Version()
		a.editorSettingsRevision.Get()
		if preview := g.colorPreview; preview != nil && preview.path == d.path && preview.version != version {
			g.dismissColorPreview()
		}
		replacements := a.colorReplacements(g, d, st)
		if previousVersion == version && previousFont == st.Font && slices.EqualFunc(previousReplacements, replacements, func(a, b editor.Replacement) bool {
			return a.Start == b.Start && a.End == b.End && a.Width == b.Width && a.Label == b.Label &&
				(a.Content == nil) == (b.Content == nil)
		}) {
			return
		}
		previousVersion, previousFont = version, st.Font
		previousReplacements = replacements
		st.SetReplacements(replacements)
	})
	return &previousReplacements
}

func (a *App) documentEditorRow(c *ui.Context, g *group, d *doc, st *editor.State) (ui.Element, *ui.Signal[uint64], func()) {
	backgrounds := st.LineBackgrounds
	st.LineBackgrounds = a.diagnosticLineBackgrounds(d, st)
	st.LineBackgrounds = append(st.LineBackgrounds, bookmarkLineBackgrounds(a.bookmarkedLines(d.path), st.Theme)...)
	gutterMarks := st.GutterMarks
	st.GutterMarks = append(slices.Clone(a.bookmarkGutterMarks(d.path)), a.blameGutterMarks(d)...)
	st.OnGutterClick = func(line int) { a.bookmarks.Toggle(d.path, line); a.saveConfigSoon() }
	var ed ui.Element
	edViewRev := ui.NewSignal(uint64(0))
	type editorViewKey struct {
		scrollY   float64
		viewportH float64
		firstLine int
		lastLine  int
		lines     int
		version   uint64
		findQuery editor.FindQuery
		bounds    ui.Rect
	}
	var lastEdView editorViewKey
	syncEditorView := func() {
		first, last := st.VisibleLines()
		next := editorViewKey{
			scrollY:   st.ScrollY(),
			viewportH: st.ViewportHeight(),
			firstLine: first,
			lastLine:  last,
			lines:     d.buf.LineCount(),
			version:   d.buf.Version(),
			findQuery: st.FindQuery(),
			bounds:    ed.LayoutBounds(),
		}
		if next != lastEdView {
			lastEdView = next
			edViewRev.Set(edViewRev.Peek() + 1)
		}
	}
	row := ui.Row().Style(style.Grow(1), style.Width(style.Fill)).OnHover(func(over bool) {
		if !over {
			g.pointerInEditor = false
		}
	})
	rowSize := row.Size()
	row.Children(func() {
		cs := a.completionFor(g)
		if g != a.focus && (cs.visible || cs.cancel != nil || cs.resolvePending) {
			a.cancelCompletions(g, st)
		}
		wasVisible := cs.visible
		cs.visible = false
		st.RenderCompletions = func(panel ui.Element, menu *editor.CompletionMenu) {
			cs.visible = g == a.focus
			if cs.visible {
				cs.displayedSeq = cs.resultSeq
			}
			a.renderCompletions(panel, menu, g, st)
		}
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			ed = editor.View(st).Key(d.path).Ref(&g.textFocusHandle).Style(style.Grow(1), style.Width(style.Fill))
			// The unsaved state is a reactive description so assistive
			// technology hears it as edits and saves land, without a
			// rebuild of the editor view.
			ed = ed.Description(func() string {
				d.bufVersionSignal().Get()
				if d.buf != nil && d.buf.Modified() {
					return locales.MsgUnsavedChanges()
				}
				return ""
			})
			a.stickyScopeHeaders(g, d, st, edViewRev)
		})
		if wasVisible && !cs.visible && cs.seq == cs.displayedSeq {
			a.cancelCompletions(g, st)
		}
		ui.Show(func() bool {
			a.editorSettingsRevision.Get()
			room := rowSize.Get().Width
			return !mobileUI && !a.cfg.HideMinimap && (room == 0 || room >= minimapMinEditor+minimapWidth)
		}, func() {
			a.minimap(g, d, st, edViewRev)
		})
	})
	st.LineBackgrounds = backgrounds
	st.GutterMarks = gutterMarks
	st.OnGutterClick = nil
	ed.OnPointerMove(func(x, y float32) {
		wx, wy := ed.LocalToWindow(x, y)
		g.pointerAnchor = ui.Point{X: wx, Y: wy}
		g.pointerInEditor = true
		a.moveQuickHelpPointer(c, st, ui.Point{X: x, Y: y})
		a.moveBlameHover(c, st, ui.Point{X: x, Y: y})
	})
	ui.OnCleanup(func() { g.pointerInEditor = false })
	ed.OnPinch(func(ui.Pinch) {
		if g.colorPreview != nil {
			g.dismissColorPreview()
		}
	})
	return ed, edViewRev, syncEditorView
}

func (a *App) documentInputHandler(c *ui.Context, g *group, d *doc, st *editor.State) func(editor.InputEvent) bool {
	var activity *editorActivity
	if a.activityEnabled() && !d.untitled {
		activity = &editorActivity{}
	}
	return func(ev editor.InputEvent) bool {
		if ev.Kind != editor.InputScroll {
			a.scheduleEditorStatus(c)
		}
		if ev.Kind == editor.InputScroll {
			if activity != nil && ev.DX != 0 {
				a.recordWakaTime(d.path, false, false)
			}
			if g.colorPreview != nil {
				g.dismissColorPreview()
			}
		}
		editorBounds := g.textFocusHandle.Bounds()
		if a.changeBarInput(g, d, st, ui.Point{X: editorBounds.X, Y: editorBounds.Y}, ev) {
			return true
		}
		if activity != nil {
			activity.before(st, ev)
			c.After(0, func() {
				if activity.changed(st) {
					a.recordWakaTime(d.path, false, false)
				}
			})
		}
		in, ok := editorObservedInput(ev)
		if !ok {
			return false
		}
		if a.navCancel != nil && (completionInputEdits(in) || (in.Kind == ui.InputKeyDown && navCancelingKey(ev.Key))) {
			a.cancelNav()
		}
		a.handleDocumentCompletionInput(g, st, ev, in)
		if ev.Kind == editor.InputKeyDown && ev.Key == ui.KeyF && ev.Mods == ui.Cmd && d.buf != nil && d.plain {
			a.openInFileFind(g, d)
			return true
		}
		if a.signatureInput(g, st, in) {
			return true
		}
		if a.modalEditorInput(g, d, st, ev) {
			return true
		}
		return a.quickHelpEditorInput(g, d, st, in)
	}
}

func navCancelingKey(k ui.Key) bool {
	switch k {
	case ui.KeyEscape, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight:
		return true
	}
	return false
}

func (a *App) handleDocumentCompletionInput(g *group, st *editor.State, ev editor.InputEvent, in ui.InputEvent) {
	if cs := a.completionFor(g); completionInputEdits(in) {
		hasSourceResults := cs.incomplete || (cs.visible && len(cs.originals) > 0)
		backspace := completionInputBackspace(in)
		if hasSourceResults || (backspace && cs.cancel != nil) {
			var refresh *completionEditRefresh
			if backspace && cs.resultSeq != 0 && st.Buffer != nil {
				refresh = &completionEditRefresh{start: cs.resultStart, version: st.Buffer.Version()}
			}
			a.cancelCompletions(g, st)
			cs.refreshAfterEdit = refresh
		}
	}
	if cs := a.completionFor(g); cs.visible && completionNavigationInput(in) {
		a.cancelCompletionResolve(cs)
		cs.hasResolveSelected = false
	}
	if cs := a.completionFor(g); cs.visible && completionAcceptInput(in) {
		a.cancelCompletionResolve(cs)
		cs.hasResolveSelected = false
	}
	if in.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
		cs := a.completionFor(g)
		if cs.visible || cs.cancel != nil {
			a.cancelCompletions(g, st)
		}
	}
}

func (a *App) documentPeekOverlays(g *group, d *doc, st *editor.State, ed ui.Element) {
	edSize := ed.Size()
	ui.Dynamic(func() {
		a.gitPeekRevision().Get()
		edSize.Get()
		a.gitPeekView(g, d, st, g.textFocusHandle.Bounds())
	})
	ui.Dynamic(func() {
		a.overlayRevision().Get()
		edSize.Get()
		peekBounds := g.textFocusHandle.Bounds()
		if peekBounds.W <= 0 || peekBounds.H <= 0 {
			return
		}
		if p := a.peek; p != nil && p.group == g && p.doc == d {
			openDef := &peekAction{
				icon:  icons.OpenInTab,
				label: commandLabel("definition.goto"),
				tip:   commandLabel("definition.goto"),
				do: func() {
					a.jump(p.group, p.from, p.t, p.enc)
					a.setPeek(nil)
				},
			}
			a.editorPeekAction(peekBounds, st, p.from.Line, a.peekTitle(p.t), locales.PeekDefinitionClose(), peekContentHeight(st, p), false, openDef, func() { a.setPeek(nil) }, func() {
				a.peekView(p)
			})
		}
		if ch := a.choices; ch != nil && ch.g == g && ch.from.Path == d.path {
			closeLabel := locales.MsgCloseReferencesPreview()
			if ch.title == "definitions" {
				closeLabel = locales.MsgCloseDefinitionsPreview()
			}
			if ch.navigation != "" {
				closeLabel = navigationText(ch.navigation, "Close")
			}
			var pin *peekAction
			if ch.title == "references" {
				pin = &peekAction{icon: icons.Pin, label: commandLabel("references.pin"), tip: commandLabel("references.pin"), do: func() { a.pinReferences(ch) }}
			}
			a.editorPeekAction(peekBounds, st, ch.from.Line, fmt.Sprintf("%d %s", len(ch.locs), referenceTitle(ch.title)), closeLabel, 264, false,
				pin, func() { a.setChoices(nil) }, func() { a.relatedView(ch) })
		}
	})
}

func documentEditorMetrics(c *ui.Context, d *doc, st *editor.State) (fontSize, lineHeight, charWidth, gutter float32) {
	fontSize = st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	lineHeight = st.LineHeight
	if lineHeight <= 0 {
		lineHeight = 1.5
	}
	charWidth = c.ShapeText("0", style.Of(style.Font(st.Font.Family), style.FontSize(fontSize)), 0).Width
	gutter = 8
	if st.LineNumbers != editor.LineNumbersOff {
		gutter += float32(max(3, len(fmt.Sprint(d.buf.LineCount())))+2) * charWidth
	}
	if !st.NoFolding {
		gutter += fontSize * lineHeight * 0.8
	}
	gutter += 6
	return fontSize, lineHeight, charWidth, gutter
}

func (a *App) documentDrawOverAndFocus(c *ui.Context, g *group, d *doc, st *editor.State, ed ui.Element, replacements *[]editor.Replacement, edViewRev *ui.Signal[uint64], onDrawOver func()) {
	bounds := ed.LayoutBounds()
	pos := st.CursorPos()
	fontSize, lineHeight, charWidth, gutter := documentEditorMetrics(c, d, st)
	line := d.buf.Line(pos.Line)
	prefix := strings.ReplaceAll(line[:min(pos.Col, len(line))], "\t", "    ")
	width := c.ShapeText(prefix, style.Of(style.Font(st.Font.Family), style.FontSize(fontSize)), 0).Width
	caretX := min(bounds.X+bounds.W-4, max(bounds.X+gutter, bounds.X+gutter+width))
	g.caretAnchor = ui.Point{X: caretX, Y: min(bounds.Y+bounds.H-4, max(bounds.Y, bounds.Y+float32(st.LineTop(pos.Line)-st.ScrollY())+fontSize*lineHeight))}
	if a.signature.revision == nil {
		a.signature.revision = ui.NewSignal(uint64(0))
	}
	sigRev := a.signature.revision
	reader := a.captureReaderPaint(d, st)
	ed.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.paintReader(p, r, d, st, *replacements, reader)
		if cs := a.completionFor(g); cs.resolvePending && !a.completionResolveCurrent(g, cs, st) {
			a.cancelCompletionResolve(cs)
		}
		if onDrawOver != nil {
			onDrawOver()
		}
	})
	focusRev := a.focusSignal()
	groupRev := g.revisionSignal()
	trustRev := a.trustSignal()
	trustGenRev := a.trustGenSignal()
	ui.Effect(func() {
		edViewRev.Get()
		trustRev.Get()
		trustGenRev.Get()
		st.Version()
		a.serverEpochValue(a.serverFor(d.path))
		a.syncInlayHints(d, st)
	})
	ui.Effect(func() {
		edViewRev.Get()
		focusRev.Get()
		groupRev.Get()
		st.Version()
		a.editorSettingsRevision.Get()
		d.readerVersionSignal().Get()
		next := a.captureReaderPaint(d, st)
		if !reader.equal(next) {
			reader = next
			ed.Repaint()
		}
		st.Selections()
		cs := a.completionFor(g)
		refreshCompletionsAfterDeletion(st, cs)
		if cs.resolvePending && !a.completionResolveCurrent(g, cs, st) {
			a.cancelCompletionResolve(cs)
		}
		a.syncSignature(g, d, st)
	})
	ui.Effect(func() {
		a.editorSettingsRevision.Get()
		ed.Repaint()
	})
	ui.Dynamic(func() {
		sigRev.Get()
		edViewRev.Get()
		a.signatureStrip(ed.LayoutBounds(), st, g, d, gutter)
	})
	ui.Dynamic(func() {
		edViewRev.Get()
		st.Version()
		a.editorGitChangeBars(g, d, st, ed.LayoutBounds(), st.ScrollY(), charWidth, fontSize*lineHeight)
	})
	a.renameStrip(bounds, st, d, gutter)
	ui.Dynamic(func() {
		edViewRev.Get()
		a.codeActionLightbulb(g, d, st, ed.LayoutBounds(), gutter, fontSize, lineHeight)
	})
	switch {
	case a.focusEditor == st || a.focusGroupTarget == g:
		// A navigation went here: the keys read on from it.
		ed.Focus()
		a.focusEditor = nil
	case g == a.focus && !a.term.open && !d.previewOpened && !a.inFileFindOpen(g, d):
		// An editor opened to be edited takes the keyboard as it
		// appears; a preview's does not, so that a click in the tree
		// keeps the keys walking its rows.
		ed.AutoFocus()
	}
	if a.focusGroupTarget == nil && ed.FocusWithin() && a.focus != g {
		a.observeFocusedGroup(g)
	}
}
