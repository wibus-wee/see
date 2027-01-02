package app

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"
)

// embeddedDiffViewportHeight is the height a large patch gets in a
// commit or branch comparison's scrolling document. Small patches fit
// their content; large ones scroll inside this viewport so that opening
// them stays bounded like opening a large file in an editor.
const embeddedDiffViewportHeight = 360

// largeDiffMaxLines and largeDiffMaxBytes bound the changed content whose
// measurement and word diff may run in one frame.
const (
	largeDiffMaxLines = 1200
	largeDiffMaxBytes = 128 << 10
)

func patchLarge(p editor.FilePatch) bool {
	lines, bytes := 0, 0
	for _, h := range p.Hunks {
		for _, line := range h.Lines {
			if len(line) == 0 || line[0] == ' ' || line[0] == '\\' {
				continue
			}
			lines++
			bytes += len(line)
		}
	}
	return lines > largeDiffMaxLines || bytes > largeDiffMaxBytes
}

func patchHunkLarge(p editor.FilePatch) bool {
	for _, h := range p.Hunks {
		lines, bytes := 0, 0
		for _, line := range h.Lines {
			if len(line) == 0 || line[0] == ' ' || line[0] == '\\' {
				continue
			}
			lines++
			bytes += len(line)
		}
		if lines > largeDiffMaxLines || bytes > largeDiffMaxBytes {
			return true
		}
	}
	return false
}

func disableInlineForLargeDiff(d *editor.DiffState) {
	for _, h := range d.Hunks() {
		lines, bytes := 0, 0
		for i := h.OldStart; i < h.OldEnd; i++ {
			lines++
			bytes += len(d.Old.Line(i))
		}
		for i := h.NewStart; i < h.NewEnd; i++ {
			lines++
			bytes += len(d.New.Line(i))
		}
		if lines > largeDiffMaxLines || bytes > largeDiffMaxBytes {
			d.Inline = editor.DiffInlineNone
			return
		}
	}
}

// newEmbeddedPatchDiff is the diff of a patch shown inside a scrolling
// list of files. Large patches get a bounded viewport without soft wrap;
// a huge hunk also loses its inline word diff. These are the costs that
// otherwise land in the frame that first shows them.
func (a *App) newEmbeddedPatchDiff(p editor.FilePatch, full bool) *editor.DiffState {
	d := &editor.DiffState{Theme: a.edTheme, FitContent: true}
	large := patchLarge(p)
	if large {
		d.FitContent = false
	}
	if patchHunkLarge(p) {
		d.Inline = editor.DiffInlineNone
	}
	a.setDiffPatch(d, p, full)
	a.applyDiffPrefs(d)
	if large {
		d.Wrap = false
	}
	return d
}

func embeddedPatchDiffView(d *editor.DiffState) {
	view := editor.DiffView(d).Style(style.Width(style.Fill))
	if !d.FitContent {
		view.Style(style.Height(embeddedDiffViewportHeight), style.NoShrink(true))
	}
}

// setPatch shows p in d. A patch holding both of the files whole, as
// the ones made with --unified=max are, becomes a diff of them whose
// unchanged stretches collapse; any other is shown hunk by hunk.
func setPatch(d *editor.DiffState, p editor.FilePatch) {
	if old, nw, ok := patchFiles(p); ok && d.SetPatchFiles(p, old, nw) == nil {
		setPatchLanguage(d, p)
		return
	}
	d.SetPatch(p)
	setPatchLanguage(d, p)
}

func setPatchLanguage(d *editor.DiffState, p editor.FilePatch) {
	if d.New == nil {
		return
	}
	name := p.NewName
	if name == "" {
		name = p.OldName
	}
	if language := languageFor(name, d.New.Snapshot().Line(0)); language != nil {
		if d.Old != nil {
			d.Old.SetLanguage(language)
		}
		d.New.SetLanguage(language)
	}
}

// patchFiles rebuilds the texts of a patch holding one hunk starting
// at the files' first line — the shape a --unified=max diff has, and
// the only one that proves it leaves nothing out.
func patchFiles(p editor.FilePatch) (old, new string, ok bool) {
	if len(p.Hunks) != 1 || p.Binary {
		return "", "", false
	}
	h := p.Hunks[0]
	if h.OldStart > 1 || h.NewStart > 1 {
		return "", "", false
	}
	var oldB, newB strings.Builder
	oldLine, newLine := 0, 0
	prev := byte(0)
	oldEOL, newEOL := true, true
	for _, l := range h.Lines {
		if l != "" && l[0] == '\\' {
			oldEOL = oldEOL && prev != '-' && prev != ' '
			newEOL = newEOL && prev != '+' && prev != ' '
			continue
		}
		if l == "" {
			continue
		}
		prev = l[0]
		text := strings.TrimSuffix(l[1:], "\r")
		if l[0] != '+' {
			if oldLine > 0 {
				oldB.WriteByte('\n')
			}
			oldB.WriteString(text)
			oldLine++
		}
		if l[0] != '-' {
			if newLine > 0 {
				newB.WriteByte('\n')
			}
			newB.WriteString(text)
			newLine++
		}
	}
	if oldEOL && oldLine > 0 {
		oldB.WriteByte('\n')
	}
	if newEOL && newLine > 0 {
		newB.WriteByte('\n')
	}
	return oldB.String(), newB.String(), true
}
