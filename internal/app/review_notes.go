package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/reviewstate"
	"see/locales"
)

type localNoteAnchor struct {
	path      string
	section   string
	side      string
	startLine int
	endLine   int
	quote     string
	editingID string
}

type localNotesUI struct {
	anchor     localNoteAnchor
	body       string
	bodySig    *ui.Signal[string]
	drawerOpen bool
}

func (u *localNotesUI) bodySignal() *ui.Signal[string] {
	if u.bodySig == nil {
		u.bodySig = ui.NewSignal(u.body)
	}
	return u.bodySig
}

func (u *localNotesUI) setBody(text string) {
	u.body = text
	if u.bodySig != nil {
		u.bodySig.Set(text)
	}
}

func cloneReviewState(s reviewstate.State) reviewstate.State {
	out := reviewstate.State{
		Viewed: make(map[string]string, len(s.Viewed)),
		Drafts: append([]reviewstate.Draft(nil), s.Drafts...),
		Notes:  append([]reviewstate.LocalNote(nil), s.Notes...),
	}
	for k, v := range s.Viewed {
		out.Viewed[k] = v
	}
	return out
}

func (a *App) saveReviewStateAsync(repo, scope string, state reviewstate.State, corrupt bool, onErr func(string)) {
	if repo == "" || scope == "" || corrupt {
		return
	}
	snap := cloneReviewState(state)
	gen := a.gen
	a.reviewStateSaves++
	a.safeGo("app/reviewstate/save", func() {
		err := reviewstate.Save(repo, scope, snap)
		a.post.Post(func() {
			if a.reviewStateSaves > 0 {
				a.reviewStateSaves--
			}
			if a.gen != gen || err == nil {
				return
			}
			if onErr != nil {
				onErr(err.Error())
			} else {
				a.fail(err.Error())
			}
		})
	})
}

func diffAnnotationsEqual(a, b []editor.DiffAnnotation) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func localNoteAnnotationHeight(n reviewstate.LocalNote) float32 {
	lines := max(1, strings.Count(n.Body, "\n")+1+len(n.Body)/64)
	return min(float32(34+lines*18), 220)
}

func formatReviewNotesMarkdown(scopeTitle string, notes []reviewstate.LocalNote) string {
	var b strings.Builder
	openCount := 0
	for _, n := range notes {
		if !n.Resolved {
			openCount++
		}
	}
	if scopeTitle != "" {
		fmt.Fprintf(&b, "## Code Review Notes (%s)\n\n", scopeTitle)
	} else {
		b.WriteString("## Code Review Notes\n\n")
	}
	for _, n := range notes {
		if n.Resolved {
			continue
		}
		loc := fmt.Sprintf("%s:%d", filepath.ToSlash(n.Path), n.StartLine)
		if n.EndLine > n.StartLine {
			loc = fmt.Sprintf("%s:%d-%d", filepath.ToSlash(n.Path), n.StartLine, n.EndLine)
		}
		fmt.Fprintf(&b, "### `%s` (%s)\n\n", loc, n.Side)
		if q := strings.TrimSpace(n.CodeQuote); q != "" {
			ext := strings.TrimPrefix(filepath.Ext(n.Path), ".")
			fmt.Fprintf(&b, "```%s\n%s\n```\n\n", ext, q)
		}
		b.WriteString(strings.TrimSpace(n.Body))
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "---\nTotal open notes: %d\n", openCount)
	return b.String()
}

func formatReviewNotesJSON(notes []reviewstate.LocalNote) (string, error) {
	b, err := json.MarshalIndent(notes, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func extractDiffQuote(d *editor.DiffState, r editor.DiffLineRange) string {
	if d == nil {
		return ""
	}
	buf := d.New
	if r.Side == editor.DiffOld {
		buf = d.Old
	}
	if buf == nil {
		return ""
	}
	start := max(0, r.Start)
	end := min(r.End, buf.LineCount()-1)
	if end < start {
		return ""
	}
	const maxQuoteLines = 12
	if end-start+1 > maxQuoteLines {
		end = start + maxQuoteLines - 1
	}
	var lines []string
	for i := start; i <= end; i++ {
		lines = append(lines, strings.TrimRight(buf.Line(i), "\r\n"))
	}
	return strings.Join(lines, "\n")
}

// sendReviewNotesToTerminal pastes structured Markdown into the active
// integrated terminal session using bracketed paste without appending a
// newline so nothing executes automatically.
func (a *App) sendReviewNotesToTerminal(markdown string) bool {
	text := strings.TrimRight(markdown, "\r\n")
	if strings.TrimSpace(text) == "" {
		return false
	}
	p := a.term.focus
	if p == nil && a.term.active != nil {
		p = a.term.active.active
	}
	if p == nil || p.term == nil {
		a.fail(locales.MsgNoActiveTerminal())
		return false
	}
	in, ok := p.term.(terminalInput)
	if !ok {
		a.fail(locales.MsgNoActiveTerminal())
		return false
	}
	in.Paste(text)
	a.term.requestFocus(p)
	a.term.refreshContent()
	return true
}

func (a *App) attachLocalNotesToDiff(root, scope string, state *reviewstate.State, corrupt bool, notesUI *localNotesUI, rel, section string, d *editor.DiffState, bump func()) {
	if d == nil || state == nil || notesUI == nil {
		return
	}
	d.LineSelection = true
	openNote := func(r editor.DiffLineRange) {
		if sel, ok := d.SelectedLines(); ok && sel.Side == r.Side && r.Start >= sel.Start && r.End <= sel.End {
			r = sel
		}
		side := prStringFromDiffSide(r.Side)
		start1 := max(1, r.Start+1)
		end1 := max(start1, r.End+1)
		notesUI.anchor = localNoteAnchor{
			path:      rel,
			section:   section,
			side:      side,
			startLine: start1,
			endLine:   end1,
			quote:     extractDiffQuote(d, r),
		}
		notesUI.setBody("")
		bump()
	}
	d.OnGutterButton = openNote

	var anns []editor.DiffAnnotation
	for _, n := range state.Notes {
		if n.Path != rel || (section != "" && n.Section != "" && n.Section != section) {
			continue
		}
		side := prDiffSideFromString(n.Side)
		line0 := max(0, n.EndLine-1)
		anns = append(anns, editor.DiffAnnotation{
			Side:   side,
			Line:   line0,
			Height: localNoteAnnotationHeight(n),
			Key:    "local-note:" + n.ID,
		})
	}
	d.RenderAnnotation = func(ann editor.DiffAnnotation) {
		key, _ := ann.Key.(string)
		id := strings.TrimPrefix(key, "local-note:")
		a.localNoteAnnotationCard(root, scope, state, corrupt, notesUI, id, bump)
	}
	if !diffAnnotationsEqual(d.Annotations, anns) {
		d.Annotations = anns
		d.Refresh()
	}
}

func (a *App) localNoteAnnotationCard(root, scope string, state *reviewstate.State, corrupt bool, notesUI *localNotesUI, id string, bump func()) {
	var found *reviewstate.LocalNote
	for i := range state.Notes {
		if state.Notes[i].ID == id {
			found = &state.Notes[i]
			break
		}
	}
	if found == nil {
		return
	}
	n := *found
	p := colors()
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.Background(p.InfoBg), s.Radius(6)).Children(func() {
		loc := fmt.Sprintf("L%d", n.StartLine)
		if n.EndLine > n.StartLine {
			loc = fmt.Sprintf("L%d–%d", n.StartLine, n.EndLine)
		}
		ui.Text(loc).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		bodyText := ui.Text(n.Body).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0))
		if n.Resolved {
			bodyText.Style(s.TextColor(mutedColor))
		}
		ui.Button(locales.MsgEdit()).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			notesUI.anchor = localNoteAnchor{
				path: n.Path, section: n.Section, side: n.Side, startLine: n.StartLine, endLine: n.EndLine, quote: n.CodeQuote, editingID: n.ID,
			}
			notesUI.setBody(n.Body)
			bump()
		})
		resLbl := prText("prDiffResolve")
		if n.Resolved {
			resLbl = prText("prDiffReopen")
		}
		ui.Button(resLbl).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			for i := range state.Notes {
				if state.Notes[i].ID == n.ID {
					state.Notes[i].Resolved = !state.Notes[i].Resolved
					break
				}
			}
			if root != "" {
				a.saveReviewStateAsync(root, scope, *state, corrupt, nil)
			}
			bump()
		})
		ui.Button(prText("prRemove")).Style(s.FontSize(11), s.Height(20), s.Padding(0, 6)).OnClick(func() {
			a.deleteLocalNote(root, scope, state, corrupt, n.ID)
			bump()
		})
	})
}

func (a *App) saveLocalNote(root, scope string, state *reviewstate.State, notesUI *localNotesUI) bool {
	return a.saveLocalNoteWithCorrupt(root, scope, state, false, notesUI)
}

func (a *App) saveLocalNoteWithCorrupt(root, scope string, state *reviewstate.State, corrupt bool, notesUI *localNotesUI) bool {
	if state == nil || notesUI == nil || notesUI.anchor.path == "" || strings.TrimSpace(notesUI.body) == "" {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if notesUI.anchor.editingID != "" {
		for i := range state.Notes {
			if state.Notes[i].ID == notesUI.anchor.editingID {
				state.Notes[i].Body = strings.TrimSpace(notesUI.body)
				state.Notes[i].UpdatedAt = now
				break
			}
		}
	} else {
		state.Notes = append(state.Notes, reviewstate.LocalNote{
			ID:        strconv.FormatInt(time.Now().UnixNano(), 36),
			Path:      notesUI.anchor.path,
			Section:   notesUI.anchor.section,
			Side:      notesUI.anchor.side,
			StartLine: max(1, notesUI.anchor.startLine),
			EndLine:   max(max(1, notesUI.anchor.startLine), notesUI.anchor.endLine),
			CodeQuote: notesUI.anchor.quote,
			Body:      strings.TrimSpace(notesUI.body),
			UpdatedAt: now,
		})
	}
	notesUI.anchor = localNoteAnchor{}
	notesUI.setBody("")
	if root != "" {
		a.saveReviewStateAsync(root, scope, *state, corrupt, nil)
	}
	return true
}

func (a *App) deleteLocalNote(root, scope string, state *reviewstate.State, corrupt bool, id string) {
	if state == nil {
		return
	}
	for i := range state.Notes {
		if state.Notes[i].ID == id {
			state.Notes = append(state.Notes[:i], state.Notes[i+1:]...)
			if root != "" {
				a.saveReviewStateAsync(root, scope, *state, corrupt, nil)
			}
			return
		}
	}
}

func localNoteAnchorFromDiff(path, section string, d *editor.DiffState) localNoteAnchor {
	if d != nil {
		if sel, ok := d.SelectedLines(); ok {
			start1 := max(1, sel.Start+1)
			end1 := max(start1, sel.End+1)
			return localNoteAnchor{
				path:      path,
				section:   section,
				side:      prStringFromDiffSide(sel.Side),
				startLine: start1,
				endLine:   end1,
				quote:     extractDiffQuote(d, sel),
			}
		}
		side := d.ActiveSide()
		line0 := d.CursorPos().Line
		if line0 <= 0 && side == editor.DiffNew {
			line0 = diffTargetLine(d)
		}
		line0 = max(0, line0)
		r := editor.DiffLineRange{Side: side, Start: line0, End: line0}
		return localNoteAnchor{
			path:      path,
			section:   section,
			side:      prStringFromDiffSide(side),
			startLine: line0 + 1,
			endLine:   line0 + 1,
			quote:     extractDiffQuote(d, r),
		}
	}
	return localNoteAnchor{path: path, section: section, side: "RIGHT", startLine: 1, endLine: 1}
}

func (a *App) openLocalNoteForActiveDiff(v *gitDiffTab) bool {
	if v == nil {
		return false
	}
	switch {
	case v.uncommitted != nil:
		u := v.uncommitted
		idx := u.activeFileIndex()
		if idx < 0 {
			return false
		}
		f := u.files[idx]
		u.notesUI.anchor = localNoteAnchorFromDiff(f.change.Path, uncommittedNoteSection(f.staged), f.diff)
		u.notesUI.setBody("")
		bumpGitView(u.revisionSignal())
		return true
	case v.branch != nil:
		b := v.branch
		idx := b.activeFileIndex()
		if idx < 0 {
			return false
		}
		f := b.files[idx]
		b.notesUI.anchor = localNoteAnchorFromDiff(f.Path, "", f.diff)
		b.notesUI.setBody("")
		bumpGitView(b.revisionSignal())
		return true
	default:
		return false
	}
}

func (a *App) localNotesComposerAndDrawer(root, scope, title string, state *reviewstate.State, corrupt bool, notesUI *localNotesUI, bump func()) {
	if state == nil || notesUI == nil {
		return
	}
	if notesUI.anchor.path != "" {
		anc := notesUI.anchor
		loc := fmt.Sprintf("%s:%d", anc.path, anc.startLine)
		if anc.endLine > anc.startLine {
			loc = fmt.Sprintf("%s:%d–%d", anc.path, anc.startLine, anc.endLine)
		}
		ui.Column().Style(s.Gap(5), s.Width(s.Fill), s.Padding(8, 12), s.Background(func() s.Color { return colors().Sidebar }), s.BorderColor(separatorColor), s.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Style(s.Gap(7), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				prCaption(loc + " · " + anc.side)
				ui.Box().Style(s.Grow(1))
				ui.Button(locales.Cancel()).OnClick(func() {
					notesUI.anchor = localNoteAnchor{}
					notesUI.setBody("")
					bump()
				})
			})
			ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
				body := notesUI.bodySignal()
				ui.TextInput(body).OnChange(func() { notesUI.body = body.Get() }).Placeholder(locales.MsgLocalNoteHint()).Label(locales.MsgLocalNoteHint()).Style(s.Grow(1))
				ui.Button(locales.MsgSaveNote()).Disabled(func() bool { return strings.TrimSpace(body.Get()) == "" }).OnClick(func() {
					if a.saveLocalNoteWithCorrupt(root, scope, state, corrupt, notesUI) {
						bump()
					}
				})
			})
		})
	} else if notesUI.drawerOpen {
		openNotes := 0
		for _, n := range state.Notes {
			if !n.Resolved {
				openNotes++
			}
		}
		ui.Column().Style(s.Width(s.Fill), s.Background(func() s.Color { return colors().Sidebar }), s.BorderColor(separatorColor), s.BorderWidth(1, 0, 0, 0), s.Padding(8, 12), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				prCaption(fmt.Sprintf("%s · %d", locales.MsgReviewNotes(), len(state.Notes)))
				ui.Box().Style(s.Grow(1))
				ui.Button(locales.MsgCopyMarkdown()).Style(s.FontSize(11), s.Height(22), s.Padding(0, 8)).Disabled(openNotes == 0).OnClick(func() {
					a.copyText(formatReviewNotesMarkdown(title, state.Notes))
				})
				ui.Button(locales.MsgCopyJSON()).Style(s.FontSize(11), s.Height(22), s.Padding(0, 8)).Disabled(len(state.Notes) == 0).OnClick(func() {
					if raw, err := formatReviewNotesJSON(state.Notes); err == nil {
						a.copyText(raw)
					}
				})
				ui.Button(locales.MsgSendToTerminal()).Style(s.FontSize(11), s.Height(22), s.Padding(0, 8)).Disabled(openNotes == 0).OnClick(func() {
					a.sendReviewNotesToTerminal(formatReviewNotesMarkdown(title, state.Notes))
				})
				glyphButton(icons.Close, locales.MsgClose(), locales.MsgClose(), false, false).OnClick(func() {
					notesUI.drawerOpen = false
					bump()
				})
			})
			for _, n := range state.Notes {
				note := n
				ui.Row().Key("drawer-note:"+note.ID).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					loc := fmt.Sprintf("%s:%d", note.Path, note.StartLine)
					if note.EndLine > note.StartLine {
						loc = fmt.Sprintf("%s:%d–%d", note.Path, note.StartLine, note.EndLine)
					}
					ui.Text(loc+" · "+note.Body).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
					ui.Button(prText("prRemove")).Style(s.FontSize(11)).OnClick(func() {
						a.deleteLocalNote(root, scope, state, corrupt, note.ID)
						bump()
					})
				})
			}
		})
	}
}
