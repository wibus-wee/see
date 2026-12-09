package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
)

func (a *App) syncBlame(d *doc) {
	if d.buf == nil || d.lossy || d.plain {
		return
	}
	key, version := a.gitBaseKey(d), d.buf.Version()
	if key == d.blameKey && version == d.blameVersion {
		return
	}
	d.blameSeq++
	if d.blameTimer != nil {
		d.blameTimer.Stop()
	}
	if d.blameCancel != nil {
		d.blameCancel()
	}
	d.blameKey, d.blameVersion, d.blameReady, d.blame = key, version, false, nil
	bumpGitView(d.blameRevision)
	rel, ok := a.gitRelPath(d.path)
	if key == "" || !ok || a.wsCtx == nil {
		return
	}
	seq, gen, scopeSeq, root := d.blameSeq, a.gen, a.git.scopeSeq, a.git.root
	ctx, cancel := context.WithCancel(a.wsCtx)
	d.blameCancel = cancel
	start := func() {
		if ctx.Err() != nil || a.gen != gen || a.git.scopeSeq != scopeSeq || a.docs[d.path] != d || d.blameSeq != seq || d.buf.Version() != version {
			return
		}
		contents := []byte(d.buf.String())
		go func() {
			defer cancel()
			_, err := git.Command(ctx, root, "ls-files", "--error-unmatch", "--", rel)
			var lines []git.BlameLine
			if err == nil {
				lines, err = git.Blame(ctx, root, rel, contents)
			}
			a.post.Post(func() {
				if a.gen != gen || a.git.scopeSeq != scopeSeq || a.docs[d.path] != d || d.blameSeq != seq || d.buf.Version() != version || a.gitBaseKey(d) != key {
					return
				}
				d.blameReady = true
				if err == nil {
					d.blame = lines
				}
				bumpGitView(d.blameRevision)
			})
		}()
	}
	d.blameTimer = time.AfterFunc(250*time.Millisecond, func() { a.post.Post(start) })
}

func (d *doc) watchBlame() {
	if d.blameRevision == nil {
		d.blameRevision = ui.NewSignal(uint64(0))
	}
	d.blameRevision.Get()
}

func (a *App) lineBlame(d *doc, st *editor.State) (git.BlameLine, bool) {
	if d == nil || st == nil || d.buf == nil || !d.blameReady || d.blameVersion != d.buf.Version() || d.blameKey != a.gitBaseKey(d) {
		return git.BlameLine{}, false
	}
	line := st.CursorPos().Line
	if line < 0 || line >= len(d.blame) {
		return git.BlameLine{}, false
	}
	return d.blame[line], true
}

// lineBlameAt is the blame of line, valid or not, wherever the pointer
// is: hover reads it as lineBlame does the caret's.
func (a *App) lineBlameAt(d *doc, line int) (git.BlameLine, bool) {
	if d == nil || d.buf == nil || !d.blameReady || d.blameVersion != d.buf.Version() || d.blameKey != a.gitBaseKey(d) {
		return git.BlameLine{}, false
	}
	if line < 0 || line >= len(d.blame) {
		return git.BlameLine{}, false
	}
	return d.blame[line], true
}

func blameInlineText(b git.BlameLine) string {
	if b.Uncommitted {
		return logText("blameUncommitted")
	}
	return fmt.Sprintf(logText("blameInlineFormat"), b.Author, blameDate(b.Date), b.Subject)
}

func blameDate(t time.Time) string {
	return relativeTime(t, time.Now())
}

func parameterHintModifier(goos string) ui.Modifiers {
	if goos == "darwin" {
		return ui.Alt
	}
	return ui.Ctrl | ui.Alt
}

func (a *App) editorInlays(d *doc, st *editor.State) []editor.Inlay {
	st.CursorPos() // Follow buffer edits before copying the cached hint offsets.
	var inlays []editor.Inlay
	if !a.cfg.HideTypeHints {
		inlays = append(inlays, d.languageInlays...)
	}
	modifier := parameterHintModifier(runtime.GOOS)
	if a.ctx.Modifiers()&modifier == modifier && a.workspaceTrusted() {
		inlays = append(inlays, d.parameterInlays...)
	}
	cursorDiagnostic := false
	for _, diagnostic := range a.inlineDiagnostics(d) {
		line := diagnostic.line
		offset := d.buf.Offset(editor.Pos{Line: line, Col: len(d.buf.Line(line))})
		inlays = append(inlays, editor.Inlay{Offset: offset, Text: "    " + diagnostic.message, Trailing: true, Ellipsis: "…"})
		cursorDiagnostic = cursorDiagnostic || line == st.CursorPos().Line
	}
	if b, ok := a.lineBlame(d, st); ok && !a.cfg.HideInlineBlame && !cursorDiagnostic {
		line := st.CursorPos().Line
		offset := d.buf.Offset(editor.Pos{Line: line, Col: len(d.buf.Line(line))})
		inlays = append(inlays, editor.Inlay{Offset: offset, Text: "    " + blameInlineText(b), Trailing: true, Ellipsis: "…"})
	}
	return inlays
}

// blameHoverContent is the commit card a line's trailing blame shows
// under the pointer: author and relative date on the left, short hash
// jumping to the Git Log on the right, and the commit subject below.
func (a *App) blameHoverContent(b git.BlameLine) {
	if b.Uncommitted {
		ui.Text(logText("blameUncommitted")).Style(s.FontSize(12), s.TextColor(mutedColor))
		return
	}
	ui.Column().Style(s.MaxWidth(360), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
			a.personAvatar(b.Author, b.Email, 18)
			ui.Text(b.Author).Style(s.FontSize(12), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			ui.Text(blameDate(b.Date)).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true), s.NoShrink(true)).
				Tooltip(b.Date.Local().Format("Mon, Jan 2, 2006 at 15:04"))
			ui.Box().Style(s.Grow(1))
			hashBtn := ui.ButtonBase().Label(commandLabel("git.revealLineCommit")+": "+b.Short).
				Tooltip(logText("blameViewInGitLog")).Style(s.Padding(2, 5), s.Radius(4), s.Cursor(s.CursorPointer), s.NoShrink(true))
			hashBtn.Style(hoverBackground(pillColor))
			hashBtn.OnClick(func() { a.revealLogCommit(b.Hash) }).Children(func() {
				ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
					ui.Text(b.Short).Style(s.FontSize(11.5), s.TextColor(s.Palette.Accent), s.SingleLine(true))
					symbolIcon(icons.Chevron, 8, colors().Dim)
				})
			})
		})
		if b.Subject != "" {
			commitSubject(b.Subject, commitSubjectPreview).Style(s.TextColor(textColor))
		}
	})
}

func (a *App) blameStatus(d *doc, st *editor.State) {
	if d == nil {
		return
	}
	ui.Dynamic(func() {
		d.watchBlame()
		a.blameStatusContent(d, st)
	})
}

func (a *App) blameStatusContent(d *doc, st *editor.State) {
	st.CursorPos()
	b, ok := a.lineBlame(d, st)
	if !ok {
		return
	}
	if b.Uncommitted {
		ui.Text(logText("blameUncommitted")).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
		return
	}
	label := strings.Join([]string{b.Short, b.Author, blameDate(b.Date)}, " · ")
	button := ui.ButtonBase().Label(label).Tooltip(b.Subject+"\n"+b.Date.Local().Format("2006-01-02 15:04:05 MST")+"\n"+commandLabel("git.revealLineCommit")).
		Style(s.Padding(2, 5), s.Radius(4), s.MaxWidth(480), s.Shrink(1), s.Cursor(s.CursorPointer))
	button.Style(hoverBackground(pillColor))
	button.OnClick(func() { a.revealLogCommit(b.Hash) }).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(mutedColor), s.SingleLine(true))
	})
}

func (a *App) canRevealLineCommit() bool {
	if a.focus == nil {
		return false
	}
	b, ok := a.lineBlame(a.docs[a.focus.active], a.activeEditor())
	return ok && !b.Uncommitted
}

func (a *App) revealLineCommit() {
	if a.canRevealLineCommit() {
		b, _ := a.lineBlame(a.docs[a.focus.active], a.activeEditor())
		a.revealLogCommit(b.Hash)
	}
}
