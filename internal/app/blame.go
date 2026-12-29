package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/git"
	"see/locales"
)

const (
	blamePatchCacheLimit = 64
	blamePatchTimeout    = 5 * time.Second
)

var blameCommitPatchSummary = git.CommitPatchSummary

type blamePatchEntry struct {
	sig      *ui.Signal[string]
	fetched  bool
	inFlight bool
}

type blamePatchCache struct {
	entries map[string]*blamePatchEntry
	order   []string
}

var (
	blamePatchCachesMu sync.Mutex
	blamePatchCaches   = make(map[weak.Pointer[App]]*blamePatchCache)
)

func (a *App) blamePatchCache() *blamePatchCache {
	wp := weak.Make(a)
	blamePatchCachesMu.Lock()
	c, ok := blamePatchCaches[wp]
	if !ok {
		c = &blamePatchCache{entries: make(map[string]*blamePatchEntry)}
		blamePatchCaches[wp] = c
		runtime.AddCleanup(a, func(key weak.Pointer[App]) {
			blamePatchCachesMu.Lock()
			delete(blamePatchCaches, key)
			blamePatchCachesMu.Unlock()
		}, wp)
	}
	blamePatchCachesMu.Unlock()
	return c
}

func blamePatchCacheKey(root, hash string, trusted bool) string {
	if trusted {
		return root + "\x00" + hash + "\x00t"
	}
	return root + "\x00" + hash + "\x00u"
}

func (c *blamePatchCache) getOrCreate(key string) *blamePatchEntry {
	if e, ok := c.entries[key]; ok {
		return e
	}
	for len(c.entries) >= blamePatchCacheLimit && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	e := &blamePatchEntry{sig: ui.NewSignal("")}
	c.entries[key] = e
	c.order = append(c.order, key)
	return e
}

func (a *App) blamePatchSignal(root, hash string) *ui.Signal[string] {
	cache := a.blamePatchCache()
	key := blamePatchCacheKey(root, hash, a.workspaceTrusted())
	entry := cache.getOrCreate(key)
	if entry.fetched || entry.inFlight {
		return entry.sig
	}
	baseCtx := a.gitCtx()
	if baseCtx == nil {
		return entry.sig
	}
	entry.inFlight = true
	gen, scopeSeq := a.gen, a.git.scopeSeq
	ctx, cancel := context.WithTimeout(baseCtx, blamePatchTimeout)
	a.safeGo("app/blame-patch", func() {
		defer cancel()
		patch, err := blameCommitPatchSummary(ctx, root, hash, 12)
		canceled := ctx.Err() != nil
		a.post.Post(func() {
			entry.inFlight = false
			if a.gen != gen || a.git.scopeSeq != scopeSeq || a.git.root != root || canceled {
				return
			}
			entry.fetched = true
			if err == nil {
				entry.sig.Set(patch)
			}
		})
	})
	return entry.sig
}

// ShiftBlameLines adjusts cached blame entries in memory immediately on line
// insertions or deletions (`REQ-VIEW-050`), eliminating blank-column flicker
// while debounced async `git blame --contents -` recomputes exact attribution.
func ShiftBlameLines(cached []git.BlameLine, editStartLine, deltaLines int) []git.BlameLine {
	if len(cached) == 0 || deltaLines == 0 {
		return cached
	}
	editStartLine = max(0, min(editStartLine, len(cached)))
	if deltaLines > 0 {
		out := make([]git.BlameLine, 0, len(cached)+deltaLines)
		out = append(out, cached[:editStartLine]...)
		for range deltaLines {
			out = append(out, git.BlameLine{Uncommitted: true})
		}
		out = append(out, cached[editStartLine:]...)
		return out
	}
	removeCount := min(-deltaLines, len(cached)-editStartLine)
	out := make([]git.BlameLine, 0, max(0, len(cached)-removeCount))
	out = append(out, cached[:editStartLine]...)
	if editStartLine < len(out) {
		out[editStartLine] = git.BlameLine{Uncommitted: true}
	}
	out = append(out, cached[editStartLine+removeCount:]...)
	return out
}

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
	if key == d.blameKey && len(d.blame) > 0 {
		// Zero-flicker line-shifted blame (`REQ-VIEW-050`): immediately shift the
		// cached slice in memory (`d.blameProvisional = true`) while keeping
		// `d.blameReady = false` until async `git blame --contents -` finishes.
		curLines := d.buf.LineCount()
		prevLines := d.blameLineCount
		if prevLines <= 0 {
			prevLines = len(d.blame)
		}
		delta := curLines - prevLines
		d.blameVersion = version
		d.blameLineCount = curLines
		d.blameReady = false
		d.blameProvisional = true
		editLine := 0
		if a.focus != nil {
			if st := a.focus.eds[d.path]; st != nil {
				editLine = st.CursorPos().Line
				if delta > 0 {
					editLine = max(0, editLine-delta)
				}
			}
		}
		if delta != 0 {
			d.blame = ShiftBlameLines(d.blame, editLine, delta)
		} else if editLine >= 0 && editLine < len(d.blame) {
			cp := append([]git.BlameLine(nil), d.blame...)
			cp[editLine] = git.BlameLine{Uncommitted: true}
			d.blame = cp
		}
	} else {
		d.blameKey, d.blameVersion, d.blameLineCount, d.blameReady, d.blameProvisional, d.blame = key, version, d.buf.LineCount(), false, false, nil
	}
	bumpGitView(d.blameRevision)
	rel, ok := a.gitRelPath(d.path)
	if key == "" || !ok || a.wsCtx == nil {
		return
	}
	seq, gen, scopeSeq, root := d.blameSeq, a.gen, a.git.scopeSeq, a.git.root
	ctx, cancel := context.WithCancel(a.gitCtx())
	d.blameCancel = cancel
	start := func() {
		if ctx.Err() != nil || a.gen != gen || a.git.scopeSeq != scopeSeq || a.docs[d.path] != d || d.blameSeq != seq || d.buf.Version() != version {
			return
		}
		contents := []byte(d.buf.String())
		a.safeGo("app/blame/syncBlame", func() {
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
				d.blameProvisional = false
				if err == nil {
					d.blame = lines
					d.blameLineCount = d.buf.LineCount()
				}
				bumpGitView(d.blameRevision)
			})
		})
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
	if p := d.paneInlays(st); p != nil {
		if !a.cfg.HideTypeHints {
			inlays = append(inlays, p.languageInlays...)
		}
		modifier := parameterHintModifier(runtime.GOOS)
		if a.ctx.Modifiers()&modifier == modifier && a.workspaceTrusted() {
			inlays = append(inlays, p.parameterInlays...)
		}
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

func blameAgeHeatColor(t time.Time) s.Color {
	if t.IsZero() {
		return s.RGBA(245, 158, 11, 200)
	}
	age := time.Since(t)
	switch {
	case age < 7*24*time.Hour:
		return s.RGBA(245, 158, 11, 210)
	case age < 30*24*time.Hour:
		return s.RGBA(59, 130, 246, 170)
	default:
		return s.RGBA(120, 125, 135, 110)
	}
}

// lineBlameForGutter returns either the settled blame or the immediately
// line-shifted provisional blame so the gutter never flickers blank while typing.
func (a *App) lineBlameForGutter(d *doc, line int) (git.BlameLine, bool) {
	if d == nil || d.buf == nil || (!d.blameReady && !d.blameProvisional) || len(d.blame) == 0 {
		return git.BlameLine{}, false
	}
	if line < 0 || line >= len(d.blame) {
		return git.BlameLine{}, false
	}
	return d.blame[line], true
}

func (a *App) blameGutterMarks(d *doc) []editor.GutterMark {
	if d == nil || (!d.blameReady && !d.blameProvisional) || len(d.blame) == 0 {
		return nil
	}
	marks := make([]editor.GutterMark, 0, min(len(d.blame), 512))
	limit := min(len(d.blame), 512)
	for i := 0; i < limit; i++ {
		marks = append(marks, editor.GutterMark{
			Line:  i,
			Color: blameAgeHeatColor(d.blame[i].Date),
		})
	}
	return marks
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
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			if a.focus != nil {
				if activeDoc := a.docs[a.activePath()]; activeDoc != nil && !activeDoc.untitled {
					ui.Button(locales.MsgCompareWithWorkingTree()).Style(s.FontSize(10.5), s.Height(20), s.Padding(0, 6)).OnClick(func() {
						a.showRevision(a.focus, activeDoc, b.Hash)
					})
				}
			}
			ui.Button(locales.MsgCopyCommitHash()).Style(s.FontSize(10.5), s.Height(20), s.Padding(0, 6)).OnClick(func() {
				a.copyText(b.Hash)
			})
		})
		if root := a.git.root; root != "" && b.Hash != "" {
			sig := a.blamePatchSignal(root, b.Hash)
			ui.Dynamic(func() {
				if patch := sig.Get(); patch != "" {
					ui.ScrollView().Key("blame-patch:"+b.Hash).Style(s.Width(s.Fill), s.MaxHeight(180), s.Background(colors().Card), s.Radius(4), s.Padding(6)).Children(func() {
						ui.Text(patch).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(mutedColor))
					})
				}
			})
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
