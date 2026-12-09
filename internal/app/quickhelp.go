package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"see/internal/config"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/nav"
)

// The Quick Help inspector is a persistent pane beside the editors, as
// Xcode's right-side inspector: it follows the caret's symbol so that
// documentation stays on screen while the code it explains is read, and
// pins so that one symbol's notes survive a move elsewhere.

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// quickHelpInspector is the pane's state, for the window rather than a
// group: it follows the focused group's caret.
type quickHelpInspector struct {
	layout config.WorkspaceInspector
	pinned bool
	// subject is the symbol shown or asked for; identity is doc +
	// buffer version + offset, so an edit marks the shown text stale
	// and a request for where the caret went is told from its answer.
	subject    inspectorSubject
	hasSubject bool
	// content is what stays on screen: the last answer's markdown and
	// declaration target, or what err says failed, over which loading
	// draws a progress line.
	markdown  string
	declared  *target
	enc       string
	hasResult bool
	err       error
	// seq and cancel make only the latest request land; loading reports
	// whether one is on its way, for the header's progress line.
	seq     uint64
	cancel  context.CancelFunc
	loading bool
	// pending is the caret position the debounce timer asks about.
	pending    inspectorSubject
	hasPending bool
	timer      *time.Timer
	scroll     ui.ScrollState
	// tab is the strip's selected page; fileScroll and history are the
	// other pages' state.
	tab        int
	fileScroll ui.ScrollState
	history    inspectorFileHistory
}

// inspectorSubject identifies a symbol request and its answer.
type inspectorSubject struct {
	path    string
	doc     *doc
	version uint64 // of the buffer the offset is of
	offset  int    // byte offset of the symbol's start
	name    string // the word the request was made for
}

const (
	inspectorDebounce = 250 * time.Millisecond
	inspectorMinWidth = 220
	inspectorMaxWidth = 420
	inspectorDefWidth = 280
)

// inspectorOpen reports whether the pane is up.
func (a *App) inspectorOpen() bool { return a.inspector.layout.Open }

// toggleInspector opens and closes the pane from its command or toolbar.
func (a *App) toggleInspector() {
	a.setInspectorOpen(!a.inspectorOpen())
}

func (a *App) setInspectorOpen(open bool) {
	in := &a.inspector
	if in.layout.Open == open {
		return
	}
	in.layout.Open = open
	a.saveInspectorSoon()
	if !open {
		in.stopFollowing()
	}
}

func (in *quickHelpInspector) stopFollowing() {
	in.pinned = false
	in.hasPending = false
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
	if in.cancel != nil {
		in.cancel()
		in.cancel = nil
	}
	in.seq++
	in.loading = false
}

func (a *App) saveInspectorSoon() {
	if a.root != "" {
		a.saveConfigSoon()
	}
}

// inspectorW gives the pane's width, clamped to the divider's bounds.
func (a *App) inspectorW() float32 {
	w := a.inspector.layout.Width
	if w <= 0 {
		return inspectorDefWidth
	}
	return min(max(w, inspectorMinWidth), inspectorMaxWidth)
}

// followInspector is called every frame the pane is up: it notices the
// caret move and starts the debounce toward a request for what it moved
// to. Pinned, it notices nothing.
func (a *App) followInspector() {
	in := &a.inspector
	if !a.inspectorOpen() || in.pinned {
		return
	}
	d, st := a.inspectorTarget()
	if d == nil || st == nil || d.buf == nil {
		in.hasPending = false
		return
	}
	snap := d.buf.Snapshot()
	offset := st.Buffer.Offset(st.CursorPos())
	pos := snap.Pos(offset)
	line := snap.Line(pos.Line)
	ws, we := wordAt(line, pos.Col)
	if ws == we {
		// Whitespace does not chase the last symbol away, but a word
		// there stops being the subject.
		in.hasPending = false
		return
	}
	sub := inspectorSubject{path: d.path, doc: d, version: snap.Version(), offset: snap.LineStart(pos.Line) + ws, name: line[ws:we]}
	if in.hasSubject && sub == in.subject && !in.hasPending {
		return
	}
	if in.hasPending && in.pending == sub {
		return // already on its way
	}
	in.pending = sub
	in.hasPending = true
	if in.timer != nil {
		in.timer.Stop()
	}
	in.timer = time.AfterFunc(inspectorDebounce, func() {
		a.post.Post(func() {
			in.timer = nil
			if !in.hasPending || in.pending != sub || in.pinned {
				return
			}
			in.hasPending = false
			a.requestInspector(sub)
		})
	})
}

// inspectorTarget is the document and editor the pane follows: the
// focused group's, as Xcode's inspector follows the active editor.
func (a *App) inspectorTarget() (*doc, *editor.State) {
	g := a.focus
	if g == nil {
		return nil, nil
	}
	path := tabPath(g.active)
	d := a.docs[path]
	return d, g.eds[path]
}

// requestInspector asks the language server about sub, as the popover
// does: hover for the documentation, then, briefly, definition for the
// source row. Only the latest answer lands; a stale one is dropped, as
// is one for a buffer since edited.
func (a *App) requestInspector(sub inspectorSubject) {
	in := &a.inspector
	m := a.serverFor(sub.path)
	if m == nil || !a.workspaceTrusted() {
		in.subject = sub
		in.hasSubject = true
		in.err = nil
		in.hasResult = false
		in.loading = false
		return
	}
	if state, _ := m.Status(); state == langserver.Failed {
		in.subject = sub
		in.hasSubject = true
		in.err = errors.New(locales.MsgLanguageServerFailed())
		in.hasResult = false
		in.loading = false
		return
	}
	if in.cancel != nil {
		in.cancel()
	}
	in.seq++
	seq, gen := in.seq, a.gen
	snap := sub.doc.buf.Snapshot()
	in.subject = sub
	in.hasSubject = true
	in.loading = true
	ctx, cancel := context.WithTimeout(a.wsCtx, 10*time.Second)
	in.cancel = cancel
	go func() {
		defer cancel()
		client, err := m.Get(ctx)
		if err == nil {
			err = m.Sync(ctx, client, sub.doc.uri, snap)
		}
		var md string
		var declared *target
		var enc string
		if err == nil {
			enc = client.Encoding()
			pos := snap.Pos(sub.offset)
			line := snap.Line(pos.Line)
			at := lsp.Position{Line: pos.Line, Character: lsp.ColumnToLSP(line, pos.Col, enc)}
			md, _, err = client.Hover(ctx, sub.doc.uri, at)
			if err == nil && client.HasDefinition() {
				definitionCtx, cancelDefinition := context.WithTimeout(ctx, quickHelpDefinitionTimeout)
				locations, _ := client.Definition(definitionCtx, sub.doc.uri, at)
				cancelDefinition()
				targets, _ := targetsOf(locations)
				if len(targets) > 0 {
					declared = &targets[0]
				}
			}
		}
		a.post.Post(func() {
			if a.gen != gen || in.seq != seq || !in.hasSubject || in.subject != sub || a.docs[sub.path] != sub.doc || sub.doc.buf == nil || sub.doc.buf.Version() != sub.version {
				return // the caret or the text moved on
			}
			in.loading = false
			in.cancel = nil
			if err != nil {
				in.err = err
				return // the last good answer stays, under the error line
			}
			in.err = nil
			in.markdown = md
			in.declared = declared
			in.enc = enc
			in.hasResult = true
			in.scroll.ScrollTo(0, 0, ui.Animation{})
		})
	}()
}

// pinInspector holds the shown symbol against the caret's moves, or lets
// the caret lead again. Unlocking asks about where the caret is now.
func (a *App) pinInspector() {
	in := &a.inspector
	in.pinned = !in.pinned
	if !in.pinned {
		in.hasSubject = false
	}
}

// refreshInspector re-asks about the pinned or current symbol.
func (a *App) refreshInspector() {
	in := &a.inspector
	if in.hasSubject {
		sub := in.subject
		in.hasSubject = false
		a.requestInspector(sub)
	}
}

// inspectorView draws the pane: header with symbol name, pin and
// refresh, progress line while loading, then the sections the popover
// shares, the source row, and the actions that hand the symbol to
// navigation.
func (a *App) inspectorView() {
	c := ui.Current()
	in := &a.inspector
	// TODO(mygo 1.0): .Background(sidebarColor(c.Vibrancy())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(sidebarColor(c.Vibrancy())), style.BorderColor(colors().Separator), style.BorderWidth(0, 0, 0, 1))
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	_, over := ui.DragOver[*navigatorDrag](pane)
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if drag, ok := ui.Drop[*navigatorDrag](pane); ok {
		a.queueNavigatorDrop(drag.navigator)
	}
	pane.Children(func() {
		a.inspectorTabs()
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch a.inspectorTab() {
		case inspectorNavigatorTab:
			a.navigatorContent(a.rightNavigator)
		case "file":
			a.inspectorFilePage()
		case "history":
			a.inspectorHistoryPage()
		default:
			a.inspectorHeader()
			if in.loading {
				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Accent), style.NoShrink(true))
			}
			a.inspectorBody()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if over {
			// TODO(mygo 1.0): .Background(colors().DropZone) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Position(style.Absolute), style.Left(3), style.Right(3), style.Top(3), style.Bottom(3), style.Background(colors().DropZone), style.BorderWidth(2), style.BorderColor(style.Palette.
				Accent), style.Radius(6)).PassThrough(true)
		}
	})
}

// inspectorHeader is the pane's top: the symbol's name and kind, as
// Xcode's inspector shows them over the content, and the pin and
// refresh of its following.
func (a *App) inspectorHeader() {
	in := &a.inspector
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Height(44), style.Padding(0, 6, 0, 12), style.Gap(8), style.Align(style.Center), style.BorderColor(colors().Separator), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		name := in.subject.name
		has := in.hasSubject && name != ""
		if !has {
			name = inspectorText("inspectorNoSymbol")
		}
		// The kind badge only means something once it colors a real
		// symbol's kind; a bare "v" next to "No Symbol" read as noise.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if has {
			kind := inspectorSymbolKind(a)
			letter, color := symbolKind(kind)
			// TODO(mygo 1.0): .Background(color.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(20), style.Height(20), style.Radius(5), style.NoShrink(true), style.Background(color.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(letter).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
			})
		}
		ui.Column().Style(style.Shrink(1), style.Gap(1)).Children(func() {
			ui.Text(name).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if has {
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(outlineKindName(inspectorSymbolKind(a))).Style(style.FontSize(10), style.TextColor(colors().Muted), style.SingleLine(true))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if in.hasResult && in.subject.doc != nil && in.subject.doc.buf != nil && in.subject.doc.buf.Version() != in.subject.version {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(inspectorText("inspectorStale")).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true))
		}
		ui.Box().Style(style.Grow(1))
		glyphButton(icons.Refresh, inspectorText("inspectorRefresh"), inspectorText("inspectorRefresh"), false, !in.hasSubject).OnClick(func() {
			a.refreshInspector()
		})
		pin := glyphToggle(icons.Pin, inspectorText("inspectorPin"), inspectorText("inspectorPinTip"), in.pinned, !in.hasSubject)
		pin.OnClick(func() {
			a.pinInspector()
		})
	})
}

// inspectorSymbolKind is the kind badge of the shown symbol, from the
// document outline when it knows the symbol's name, else the generic one.
func inspectorSymbolKind(a *App) int {
	in := &a.inspector
	if !in.hasSubject || in.subject.doc == nil {
		return 13 // variable, the badge a symbol without an outline wears
	}
	o := &a.outline
	if o.shown.doc == in.subject.doc {
		for _, s := range o.symbols {
			if s.Name == in.subject.name {
				return s.Kind
			}
		}
	}
	return 13
}

// inspectorBody is what scrolls: the documentation sections, or the
// reasons they are empty, then the source row and the actions.
func (a *App) inspectorBody() {
	in := &a.inspector
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case !a.workspaceTrusted():
		// Symbol help needs the servers; the editor's banner already
		// explains what they may do, so the pane carries only the decision
		// and its button rather than repeating the detail.
		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(10, 12)).Children(func() {
			ui.Text(a.trustBannerLead()).Style(style.FontSize(12), style.FontWeight(600), style.Width(style.Fill))
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Button(a.trustButtonLabel()).OnClick(a.trust)
				ui.Button(locales.NotNow()).OnClick(func() { a.trustAsk, a.afterTrust = false, nil; a.trustDismissed = true })
			})
		})
	case !in.hasSubject:
		a.inspectorEmpty(inspectorText("inspectorEmpty"))
	case !in.hasResult && in.err != nil:
		a.inspectorEmpty(in.err.Error())
	case !in.hasResult && in.loading:
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
	case !in.hasResult:
		a.inspectorEmpty(inspectorText("inspectorNoDoc"))
	default:
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(&in.scroll).Label(inspectorText("inspectorPane")).Children(func() {
			a.inspectorContent()
		})
	}
}

// inspectorEmpty is the pane's placeholder, centered as Xcode draws its
// "No Quick Help" state: a dim icon over a muted explanation.
func (a *App) inspectorEmpty(text string) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 20), style.Gap(8)).Children(func() {
		symbolIcon(icons.DocQuestion, 32, colors().Dim)
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(style.FontSize(12), style.TextColor(colors().Muted), style.TextAlign(style.Center), style.Width(style.Fill))
	})
}

// inspectorContent draws the subject's sections: declaration, summary,
// discussion, then the Declared In card and the Related actions,
// reusing the popover's split and the declaration's fenced block.
func (a *App) inspectorContent() {
	in := &a.inspector
	sections := splitQuickHelp(in.markdown)
	ui.Column().Style(style.Width(style.Fill), style.Padding(8, 6, 14, 6), style.Gap(16)).Children(func() {
		render := func(label, body string) {
			if body == "" {
				return
			}
			inspectorSection(quickHelpText(label), func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(2, 10)).Children(func() {
					markdown.View(body, popoverProseOptions(a.openDocLink))
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if strings.TrimSpace(in.markdown) == "" && in.declared == nil {
			msg := inspectorText("inspectorNoDoc")
			if in.err != nil {
				msg = in.err.Error()
			}
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(0, 10), style.Width(style.Fill))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if in.err != nil && strings.TrimSpace(in.markdown) != "" {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(in.err.Error()).Style(style.FontSize(12), style.TextColor(colors().Muted), style.Padding(0, 10), style.Width(style.Fill))
		}
		render("quickHelpSummary", sections.summary)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if sections.declaration != "" {
			inspectorSection(quickHelpText("quickHelpDeclaration"), func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(2, 10)).Children(func() {
					// TODO(mygo 1.0): .Background(colors().Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Column().Style(style.Width(style.Fill), style.Background(colors().Card), style.Radius(6), style.Padding(4, 8), style.Overflow(style.Clip)).Children(func() {
						markdown.View(sections.declaration, popoverDeclarationOptions())
					})
				})
			})
		}
		render("quickHelpDiscussion", sections.discussion)
		if in.declared != nil {
			a.inspectorSourceRow()
		}
		a.inspectorDocButton()
		a.inspectorActions()
	})
}

// inspectorDocButton is the pane's way into the library's full
// documentation, as Xcode's "Open in Developer Documentation" button:
// the first web address of the doc comment, when one is there.
func (a *App) inspectorDocButton() {
	u := docURL.FindString(a.inspector.markdown)
	if u == "" {
		return
	}
	inspectorSection(inspectorText("inspectorDocs"), func() {
		row := ui.ButtonBase().Label(inspectorText("inspectorOpenDocs")).Tooltip(u).Style(style.Width(style.Fill), style.Padding(7, 10))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().Pill)
		}
		row.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
				symbolIcon(icons.External, 13, colors().Muted)
				ui.Text(inspectorText("inspectorOpenDocs")).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				ui.Box().Style(style.Grow(1))
				symbolIcon(icons.Chevron, 9, colors().Dim)
			})
		})
		row.OnClick(func() { a.openDocLink(u) })
	})
}

// openDocLink opens the http and https links of a doc comment in the
// browser, as the editor's link items do; a relative target is left
// alone until there is a resolver for it.
func (a *App) openDocLink(dest string) {
	if u, err := url.Parse(dest); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		a.services.OpenURL(dest)
	}
}

// inspectorSection is a labeled group of the pane, as Xcode's
// "Summary" and "Declared In" blocks: a muted title over flat rows,
// which only hairlines divide.
func inspectorSection(label string, children func()) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(colors().Muted), style.SingleLine(true), style.Padding(0, 10))
		ui.Column().Style(style.Width(style.Fill)).Children(children)
	})
}

// inspectorSourceRow is `path:line` where the symbol is declared, which
// opens the file there, as the popover's Declared In row; a card row
// with the file's icon and a chevron, as Xcode's link rows.
func (a *App) inspectorSourceRow() {
	in := &a.inspector
	t := in.declared
	path := a.workspacePath(t.path)
	line := fmt.Sprintf("%s:%d", filepath.ToSlash(path), t.pos.Line+1)
	inspectorSection(quickHelpText("quickHelpDeclaredIn"), func() {
		row := ui.ButtonBase().Label(line).Tooltip(t.path).Style(style.Width(style.Fill), style.Padding(7, 10))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if row.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(colors().Pill)
		}
		row.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				fileIcon(filepath.Base(t.path), 15)
				ui.Text(line).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).TruncateMiddle()
				symbolIcon(icons.Chevron, 9, colors().Dim)
			})
		})
		row.OnClick(func() {
			if g := a.focus; g != nil {
				from := nav.Entry{Path: in.subject.path}
				a.jump(g, from, *t, in.enc)
			}
		})
	})
}

// inspectorActions are the pane's Related section: the symbol goes to
// the views for callers, references and implementations rather than to
// a competing list of its own. Each is a card row, as Xcode's related
// items, with an icon and a chevron.
func (a *App) inspectorActions() {
	in := &a.inspector
	if in.subject.doc == nil {
		return
	}
	acts := []struct {
		icon  *ui.SVG
		label string
		kind  string
	}{
		{icons.Callers, inspectorText("inspectorCallers"), "callers"},
		{icons.Chain, inspectorText("inspectorReferences"), "references"},
		{icons.Layers, inspectorText("inspectorImplementations"), "implementation"},
	}
	inspectorSection(locales.MsgRelatedItems(), func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, act := range acts {
			act := act
			if i > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 32)).Children(func() {
					// TODO(mygo 1.0): .Background(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(colors().Hairline))
				})
			}
			row := ui.ButtonBase().Label(act.label).Style(style.Width(style.Fill), style.Padding(7, 10))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if row.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(colors().Pill)
			}
			row.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
					symbolIcon(act.icon, 13, colors().Muted)
					ui.Text(act.label).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
					ui.Box().Style(style.Grow(1))
					symbolIcon(icons.Chevron, 9, colors().Dim)
				})
			})
			row.OnClick(func() { a.inspectorAction(act.kind) })
		}
	})
}

// inspectorAction asks the subject's navigation, as the jump bar's
// related menu does for the caret's symbol.
func (a *App) inspectorAction(kind string) {
	in := &a.inspector
	if !in.hasSubject || in.subject.doc == nil {
		return
	}
	g := a.focus
	if g == nil {
		return
	}
	offset := in.subject.offset
	st := g.eds[in.subject.path]
	if st != nil && in.subject.doc.buf != nil {
		pos := st.Buffer.Pos(min(offset, st.Buffer.Len()))
		st.GoTo(pos)
	}
	a.observeFocusedGroup(g)
	switch kind {
	case "callers":
		a.findUsagesAt(true, ui.Point{}, false)
	case "implementation":
		a.goToLocation(g, in.subject.doc, offset, "implementation")
	default:
		a.findUsagesAt(false, ui.Point{}, false)
	}
}

// inspectorDivider is the pane's left edge, which the pointer drags to
// resize it between its bounds, as the sidebar's does.
func (a *App) inspectorDivider() {
	edge := ui.Box().Style(style.Position(style.Absolute), style.Left(-3), style.Top(0), style.Bottom(0), style.Width(7), style.Cursor(style.CursorResizeEW))
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if dx, _, ok := edge.Dragged(); ok && dx != 0 {
		w := min(max(a.inspectorW()-dx, inspectorMinWidth), inspectorMaxWidth)
		if w != a.inspector.layout.Width {
			a.inspector.layout.Width = w
			a.saveInspectorSoon()
		}
	}
}

func inspectorText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}
