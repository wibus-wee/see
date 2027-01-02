package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/regexplayground"
	"see/locales"
)

type regexPlayground struct {
	group                     *group
	doc                       *doc
	sourceEditor              *editor.State
	line                      int
	pattern                   string
	patternSig                *ui.Signal[string]
	patternVersion            uint64
	unsupportedFlags          []string
	javascript                bool
	activeUnsupportedFeatures []string
	flags                     regexplayground.Flags
	ignoreCaseSig             *ui.Signal[bool]
	multilineSig              *ui.Signal[bool]
	dotAllSig                 *ui.Signal[bool]
	sample                    *editor.State
	selected                  int
	selectedSig               *ui.Signal[int]
	cachePatternVersion       uint64
	cacheSampleVersion        uint64
	cacheSample               string
	cacheFlags                regexplayground.Flags
	cached                    bool
	result                    regexplayground.Result
	diagramPattern            string
	diagramFlags              regexplayground.Flags
	diagramCached             bool
	diagramParseFailed        bool
	diagram                   regexplayground.Diagram
	diagramValid              bool
	backgroundPattern         string
	backgroundPatternVersion  uint64
	backgroundSampleVersion   uint64
	backgroundFlags           regexplayground.Flags
	backgroundSelected        int
	backgroundDark            bool
	backgroundsCached         bool
}

type regexActionCache struct {
	doc     *doc
	editor  *editor.State
	path    string
	version uint64
	line    int
	column  int
	literal regexplayground.Literal
	found   bool
}

const (
	maxCapturePreviewRunes = 72
	maxRegexDetectBytes    = 8 * 1024
	regexDetectWindowLines = 16
)

func (g *group) regexAtCaret(d *doc, st *editor.State) (regexplayground.Literal, bool) {
	pos := st.CursorPos()
	version := st.Buffer.Version()
	cache := &g.regexAction
	if cache.doc != d || cache.editor != st || cache.path != d.path || cache.version != version || cache.line != pos.Line || cache.column != pos.Col {
		cache.doc, cache.editor, cache.path, cache.version = d, st, d.path, version
		cache.line, cache.column = pos.Line, pos.Col
		cache.literal, cache.found = detectRegexNearCaret(st.Buffer, d.path, pos)
	}
	return cache.literal, cache.found
}

func detectRegexNearCaret(buf *editor.Buffer, path string, pos editor.Pos) (regexplayground.Literal, bool) {
	if buf == nil {
		return regexplayground.Literal{}, false
	}
	ext := strings.ToLower(filepath.Ext(path))
	isGo := ext == ".go"
	isJS := regexplayground.IsJavaScriptPath(path)
	if !isGo && !isJS {
		return regexplayground.Literal{}, false
	}
	snap := buf.Snapshot()
	lineCount := snap.LineCount()
	if pos.Line < 0 || pos.Line >= lineCount {
		return regexplayground.Literal{}, false
	}
	lineStart := snap.LineStart(pos.Line)
	lineEnd := snap.LineEnd(pos.Line)
	if lineEnd-lineStart > maxRegexDetectBytes {
		return regexplayground.Literal{}, false
	}
	if isJS {
		line := snap.Slice(lineStart, lineEnd)
		if !strings.ContainsRune(line, '/') {
			return regexplayground.Literal{}, false
		}
		relOffset := snap.Offset(pos) - lineStart
		lit, ok := regexplayground.Detect(line, path, relOffset)
		if !ok {
			return regexplayground.Literal{}, false
		}
		lit.Start += lineStart
		lit.End += lineStart
		return lit, true
	}

	winStart, winEnd := lineStart, lineEnd
	minLine := max(0, pos.Line-regexDetectWindowLines)
	maxLine := min(lineCount-1, pos.Line+regexDetectWindowLines)
	lo, hi := pos.Line, pos.Line
	for lo > minLine || hi < maxLine {
		grew := false
		if lo > minLine {
			candStart := snap.LineStart(lo - 1)
			if winEnd-candStart <= maxRegexDetectBytes {
				lo--
				winStart = candStart
				grew = true
			} else {
				minLine = lo
			}
		}
		if hi < maxLine {
			candEnd := snap.LineEnd(hi + 1)
			if candEnd-winStart <= maxRegexDetectBytes {
				hi++
				winEnd = candEnd
				grew = true
			} else {
				maxLine = hi
			}
		}
		if !grew {
			break
		}
	}
	window := snap.Slice(winStart, winEnd)
	if !strings.Contains(window, "regexp") || !strings.Contains(window, "Compile") {
		return regexplayground.Literal{}, false
	}
	relOffset := snap.Offset(pos) - winStart
	if lo == 0 {
		if lit, ok := detectGoWindow(window, "", "", path, winStart, relOffset); ok {
			return lit, true
		}
	}
	if lit, ok := detectGoWindow(window, "package p\nfunc _() {\n", "\n}", path, winStart, relOffset); ok {
		return lit, true
	}
	return detectGoWindow(window, "package p\n", "", path, winStart, relOffset)
}

func detectGoWindow(window, prefix, suffix, path string, baseOffset, relOffset int) (regexplayground.Literal, bool) {
	lit, ok := regexplayground.Detect(prefix+window+suffix, path, len(prefix)+relOffset)
	if !ok || lit.Start < len(prefix) || lit.End > len(prefix)+len(window) {
		return regexplayground.Literal{}, false
	}
	lit.Start = baseOffset + lit.Start - len(prefix)
	lit.End = baseOffset + lit.End - len(prefix)
	return lit, true
}

func (a *App) openRegexPlayground() {
	g := a.focus
	if g == nil {
		return
	}
	d := a.docs[tabPath(g.active)]
	st := g.eds[g.active]
	if d != nil && st != nil {
		a.openRegexPlaygroundFor(g, d, st)
	}
}

func (a *App) openRegexPlaygroundFor(g *group, d *doc, st *editor.State) {
	if g == nil || d == nil || st == nil || st.Buffer == nil {
		return
	}
	literal, found := g.regexAtCaret(d, st)
	if !found {
		selection := st.Selection()
		if !selection.Empty() {
			start, end := selection.Start(), selection.End()
			if start >= 0 && end <= st.Buffer.Len() {
				literal.Pattern = st.Buffer.Slice(start, end)
			}
		}
	}
	line := st.CursorPos().Line
	sample := editor.NewBuffer("")
	sample.SetLanguage(editor.LanguageFor("sample.txt"))
	playground := &regexPlayground{
		group:            g,
		doc:              d,
		sourceEditor:     st,
		line:             line,
		pattern:          literal.Pattern,
		unsupportedFlags: literal.UnsupportedFlags,
		javascript:       regexplayground.IsJavaScriptPath(d.path),
		flags: regexplayground.Flags{
			IgnoreCase: strings.ContainsRune(literal.Flags, 'i'),
			Multiline:  strings.ContainsRune(literal.Flags, 'm'),
			DotAll:     strings.ContainsRune(literal.Flags, 's'),
		},
		sample: &editor.State{
			Buffer:       sample,
			Font:         st.Font,
			LineHeight:   1.4,
			SoftWrap:     true,
			NoFolding:    true,
			NoActiveLine: true,
			Label:        locales.RegexSample(),
			Placeholder:  locales.RegexSamplePlaceholder(),
			Theme:        a.edTheme,
		},
	}
	playground.patternSig = ui.NewSignal(playground.pattern)
	playground.selectedSig = ui.NewSignal(0)
	playground.ignoreCaseSig = ui.NewSignal(playground.flags.IgnoreCase)
	playground.multilineSig = ui.NewSignal(playground.flags.Multiline)
	playground.dotAllSig = ui.NewSignal(playground.flags.DotAll)
	a.observeFocusedGroup(g)
	a.regexPlayground = playground
	a.focusEditor = playground.sample
	a.regexToolWindow.fitToSourceOnOpen = true
	a.regexToolWindow.minimumSet = false
	a.regexToolWindow.minWidth, a.regexToolWindow.minHeight = 0, 0
	bumpGitView(a.regexToolRevision)
}

func (a *App) closeRegexPlayground(p *regexPlayground) {
	if a.regexPlayground != p {
		return
	}
	a.regexPlayground = nil
	bumpGitView(a.regexToolRevision)
	if a.regexPlaygroundSourceLive(p) {
		a.observeFocusedGroup(p.group)
		if p.group.active != p.doc.path {
			a.activateIn(p.group, p.doc.path)
		}
		if p.group.textFocusHandle.Valid() {
			p.group.textFocusHandle.Focus()
		} else {
			a.focusEditor = p.sourceEditor
		}
		return
	}
	a.focusEditor = a.currentValidEditor()
}

func (a *App) regexPlaygroundSourceLive(p *regexPlayground) bool {
	return p != nil && p.group != nil && p.doc != nil && p.sourceEditor != nil && a.layout != nil &&
		a.layout.find(p.group) != nil && p.group.has(p.doc.path) && a.docs[p.doc.path] == p.doc &&
		p.group.eds[p.doc.path] == p.sourceEditor
}

func (a *App) closeRegexPlaygroundForSource(g *group, path string) {
	p := a.regexPlayground
	if p == nil || p.group != g || p.doc == nil || path != "" && p.doc.path != path {
		return
	}
	if !a.regexPlaygroundSourceLive(p) {
		a.closeRegexPlayground(p)
	}
}

func (a *App) currentValidEditor() *editor.State {
	if a.layout != nil && a.focus != nil && a.layout.find(a.focus) != nil {
		if st := a.activeEditor(); st != nil {
			return st
		}
	}
	for _, g := range a.groups() {
		if st := g.eds[g.active]; st != nil {
			a.observeFocusedGroup(g)
			return st
		}
	}
	return nil
}

type regexPlaygroundResultKey struct {
	pattern  string
	sample   uint64
	flags    regexplayground.Flags
	selected int
	dark     bool
}

// resultKey reads the playground's inputs as signals, for a Watch to
// follow: the pattern field, the sample's buffer, the flag checkboxes, the
// chosen match and the window's appearance.
func (p *regexPlayground) resultKey(c *ui.Context) regexPlaygroundResultKey {
	pattern := p.pattern
	if p.patternSig != nil {
		pattern = p.patternSig.Get()
	}
	flags := p.flags
	if p.ignoreCaseSig != nil {
		flags.IgnoreCase = p.ignoreCaseSig.Get()
	}
	if p.multilineSig != nil {
		flags.Multiline = p.multilineSig.Get()
	}
	if p.dotAllSig != nil {
		flags.DotAll = p.dotAllSig.Get()
	}
	selected := p.selected
	if p.selectedSig != nil {
		selected = p.selectedSig.Get()
	}
	return regexPlaygroundResultKey{
		pattern:  pattern,
		sample:   p.sample.Version(),
		flags:    flags,
		selected: selected,
		dark:     c.Theme().Dark,
	}
}

// applyResultKey moves what resultKey read into the playground's fields
// and evaluates the pattern again, returning the key the view settled on.
func (p *regexPlayground) applyResultKey(key regexPlaygroundResultKey) regexPlaygroundResultKey {
	if p.pattern != key.pattern {
		p.pattern = key.pattern
		p.patternVersion++
		p.unsupportedFlags = nil
	}
	p.flags = key.flags
	p.selected = key.selected
	p.refresh()
	if p.selected != key.selected && p.selectedSig != nil {
		p.selectedSig.Set(p.selected)
	}
	key.pattern = p.pattern
	key.flags = p.flags
	key.selected = p.selected
	return key
}

func (p *regexPlayground) setPattern(pattern string) {
	if p.patternSig != nil {
		p.patternSig.Set(pattern)
		return
	}
	if p.pattern == pattern {
		return
	}
	p.pattern = pattern
	p.patternVersion++
	p.unsupportedFlags = nil
}

func (p *regexPlayground) selectMatch(index int) {
	if p.selectedSig != nil {
		p.selectedSig.Set(index)
		return
	}
	p.selected = index
}

func (p *regexPlayground) refresh() {
	sampleVersion := p.sample.Buffer.Version()
	if !p.cached || p.patternVersion != p.cachePatternVersion || sampleVersion != p.cacheSampleVersion || p.flags != p.cacheFlags {
		p.cachePatternVersion, p.cacheSampleVersion, p.cacheFlags, p.cached = p.patternVersion, sampleVersion, p.flags, true
		p.cacheSample = p.sample.Buffer.String()
		switch {
		case len(p.unsupportedFlags) > 0:
			p.result = regexplayground.Result{Error: "unsupported JavaScript flags"}
		case p.javascript && len(regexplayground.UnsupportedJSFeatures(p.pattern)) > 0:
			p.activeUnsupportedFeatures = regexplayground.UnsupportedJSFeatures(p.pattern)
			p.result = regexplayground.Result{Error: "unsupported JavaScript features"}
		default:
			p.activeUnsupportedFeatures = nil
			p.result = regexplayground.Evaluate(p.pattern, p.cacheSample, p.flags)
		}
		if p.selected >= len(p.result.Matches) {
			p.selected = 0
		}
	}
	p.refreshDiagram()
	p.refreshSampleHighlights()
	p.sample.Refresh()
}

func (p *regexPlayground) refreshSampleHighlights() {
	c := ui.Current()
	sampleVersion := p.sample.Buffer.Version()
	dark := c.Theme().Dark
	if p.backgroundsCached && p.backgroundPattern == p.pattern && p.backgroundPatternVersion == p.patternVersion && p.backgroundSampleVersion == sampleVersion && p.backgroundFlags == p.flags && p.backgroundSelected == p.selected && p.backgroundDark == dark {
		return
	}
	p.backgroundPattern, p.backgroundPatternVersion = p.pattern, p.patternVersion
	p.backgroundSampleVersion, p.backgroundFlags = sampleVersion, p.flags
	p.backgroundSelected, p.backgroundDark, p.backgroundsCached = p.selected, dark, true
	p.sample.TextBackgrounds = nil
	if p.pattern == "" || p.result.Error != "" || p.result.Limited != "" {
		return
	}
	for i, match := range p.result.Matches {
		if match.Start != match.End {
			color := colors().Muted.Alpha(0.08)
			if i == p.selected {
				color = colors().Match.Alpha(0.20)
			}
			p.sample.TextBackgrounds = append(p.sample.TextBackgrounds, editor.TextBackground{Start: match.Start, End: match.End, Color: color})
		}
		if i == p.selected {
			for _, span := range regexplayground.CaptureHighlights(match.Captures) {
				p.sample.TextBackgrounds = append(p.sample.TextBackgrounds, editor.TextBackground{
					Start: span.Start,
					End:   span.End,
					Color: regexCapturePalette(span.Number).fill,
				})
			}
		}
	}
}

func (p *regexPlayground) refreshDiagram() {
	if p.pattern == "" || len(p.pattern) > regexplayground.MaxPatternBytes || len(p.unsupportedFlags) > 0 || len(p.activeUnsupportedFeatures) > 0 {
		p.diagramValid = false
		return
	}
	if p.diagramCached && p.diagramPattern == p.pattern && p.diagramFlags == p.flags {
		p.diagramValid = !p.diagramParseFailed
		return
	}
	p.diagramPattern, p.diagramFlags, p.diagramCached = p.pattern, p.flags, true
	diagram, err := regexplayground.ParseDiagram(p.pattern, p.flags)
	if err != nil {
		p.diagram = regexplayground.Diagram{}
		p.diagramValid = false
		p.diagramParseFailed = true
		return
	}
	p.diagram, p.diagramValid = diagram, true
	p.diagramParseFailed = false
}

func (a *App) regexPlaygroundResults(p *regexPlayground) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.RegexMatches()).Style(s.FontSize(12), s.FontWeight(600))
			ui.Show(func() bool { return len(p.result.Matches) > 0 && p.pattern != "" }, func() {
				ui.Textf(locales.RegexMatchCount(), len(p.result.Matches)).Style(s.FontSize(10), s.TextColor(colors().Muted))
			})
			ui.Box().Style(s.Grow(1))
		})
		ui.Dynamic(func() {
			switch {
			case len(p.unsupportedFlags) > 0:
				ui.Textf(locales.RegexUnsupportedFlags(), strings.Join(p.unsupportedFlags, ", ")).Style(s.FontSize(12), s.TextColor(colors().Err))
			case len(p.activeUnsupportedFeatures) > 0:
				ui.Textf(locales.RegexUnsupportedFeatures(), strings.Join(p.activeUnsupportedFeatures, ", ")).Style(s.FontSize(12), s.TextColor(colors().Err))
			case p.pattern == "":
				ui.Text(locales.RegexEnterPattern()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(5, 0))
			case len(p.pattern) > regexplayground.MaxPatternBytes:
				ui.Textf(locales.RegexPatternTooLarge(), regexplayground.MaxPatternBytes).Style(s.FontSize(12), s.TextColor(colors().Err))
			case len(p.cacheSample) > regexplayground.MaxSampleBytes:
				ui.Textf(locales.RegexSampleTooLarge(), regexplayground.MaxSampleBytes).Style(s.FontSize(12), s.TextColor(colors().Err))
			case p.result.Error != "":
				ui.Column().Style(s.Gap(4), s.Padding(5, 0)).Children(func() {
					ui.Text(locales.RegexInvalidPattern()).Style(s.FontSize(12), s.TextColor(colors().Err))
					ui.Text(p.result.Error).Style(s.FontSize(11), s.TextColor(colors().Muted))
				})
			case p.cacheSample == "" && len(p.result.Matches) == 0:
				ui.Text(locales.RegexEmptySample()).Style(s.FontSize(12), s.TextColor(colors().Muted), s.Padding(5, 0))
			case len(p.result.Matches) == 0:
				ui.Column().Style(s.Gap(4), s.Padding(5, 0)).Children(func() {
					ui.Text(locales.RegexNoMatches()).Style(s.FontSize(12))
					ui.Text(locales.RegexNoMatchesDetail()).Style(s.FontSize(11), s.TextColor(colors().Muted))
				})
			default:
				if p.result.Truncated {
					ui.Textf(locales.RegexMatchesLimited(), regexplayground.MaxMatches).Style(s.FontSize(10), s.TextColor(colors().Muted))
				}
				a.regexMatchDetails(p)
			}
		})
		ui.Column().Style(s.NoShrink(true), s.Gap(1), s.BorderColor(separatorColor), s.BorderWidth(1, 0, 0, 0), s.Padding(4, 0, 0)).Children(func() {
			ui.Text(locales.RegexRangeNote()).Style(s.FontSize(8), s.TextColor(colors().Muted))
			ui.Text(locales.RegexEngineNote()).Style(s.FontSize(8), s.TextColor(colors().Muted))
		})
	})
}

func (a *App) regexMatchDetails(p *regexPlayground) {
	c := ui.Current()
	ui.ScrollView().Style(s.MaxHeight(92), s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Dynamic(func() {
				for i, match := range p.result.Matches {
					index := i
					label := locales.Catalog.Format(i18n.Locale(), "msgMatchNInSample", map[string]any{
						"n":     i + 1,
						"text":  regexMatchPreview(match),
						"range": regexCharacterRange(p.cacheSample, match.Start, match.End),
					})
					button := ui.ButtonBase().Key(struct {
						Playground *regexPlayground
						Match      int
					}{p, i}).
						Style(s.Width(s.Fill), s.MinHeight(31), s.NoShrink(true), s.Padding(3, 5), s.Radius(6)).Label(label).AccessSelected(i == p.selected)
					if index == p.selected {
						button.Style(s.Background(func() s.Color { return colors().SelectedRow }), s.BorderWidth(1), s.BorderColor(s.Palette.Accent.Alpha(0.28)))
					} else {
						button.Style(hoverBackground(pillColor))
					}
					button.Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
							bar := colors().Separator
							if index == p.selected {
								bar = s.Palette.Accent
							}
							ui.Box().Style(s.Width(3), s.Height(18), s.NoShrink(true), s.Radius(2), s.Background(bar))
							ui.Textf("%d", index+1).Style(s.FontSize(9), s.TextColor(colors().Muted), s.Width(14), s.NoShrink(true))
							ui.Text(regexMatchPreview(match)).Style(s.FontSize(11), s.Font("monospace"), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
							ui.Box().Style(s.Grow(1))
							ui.Text(regexCharacterRange(p.cacheSample, match.Start, match.End)).Style(s.FontSize(9), s.TextColor(colors().Muted), s.SingleLine(true))
						})
					})
					button.OnClick(func() { p.selectMatch(index) })
				}
			})
		})
	})
	if p.selected < 0 || p.selected >= len(p.result.Matches) {
		return
	}
	match := p.result.Matches[p.selected]
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.BorderColor(separatorColor), s.Gap(3), s.BorderWidth(1, 0, 0, 0), s.Padding(5, 0, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(regexMatchPreview(match)).Style(s.FontSize(13), s.FontWeight(600), s.Font("monospace"), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
			ui.Textf("%s %d", locales.RegexMatch(), p.selected+1).Style(s.FontSize(9), s.TextColor(mutedColor), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			wholeMatch := regexWholeMatch(match)
			if utf8.RuneCountInString(wholeMatch) > maxCapturePreviewRunes {
				copy := ui.Button(locales.Copy()).Key(struct {
					Playground *regexPlayground
					Match      int
					Whole      bool
				}{p, p.selected, true}).Style(s.FontSize(9), s.Padding(1, 5), s.NoShrink(true))
				copy.OnClick(func() { c.WriteClipboard(wholeMatch) })
			}
			ui.Text(regexCharacterRange(p.cacheSample, match.Start, match.End)).Style(s.FontSize(9), s.TextColor(colors().Muted), s.SingleLine(true))
		})
		ui.Text(locales.RegexCaptures()).Style(s.FontSize(9), s.TextColor(colors().Muted))
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Dynamic(func() {
					foundCapture := false
					for _, capture := range match.Captures {
						if capture.Number == 0 {
							continue
						}
						foundCapture = true
						capture := capture
						palette := regexCapturePalette(capture.Number)
						value := capturePreview(capture.Value)
						valueColor := colors().Text
						if !capture.Matched {
							value, valueColor = locales.RegexNoCapture(), colors().Muted
						} else if capture.Start == capture.End {
							value = locales.RegexEmptyCapture()
						}
						ui.Row().Style(s.Width(s.Fill), s.MinHeight(32), s.NoShrink(true), s.Gap(7), s.Align(s.Center), s.Padding(3, 6), s.Radius(6), s.Background(palette.fill.Alpha(0.09)), s.BorderWidth(1), s.BorderColor(palette.stroke.Alpha(0.28))).Children(func() {
							ui.Box().Style(s.Width(3), s.Height(26), s.NoShrink(true), s.Radius(2), s.Background(palette.stroke))
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.NoShrink(true), s.Gap(2)).Children(func() {
								ui.Text(value).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(valueColor), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
								name := fmt.Sprintf("%d", capture.Number)
								if capture.Name != "" {
									name += " · " + capture.Name
								}
								if capture.Matched {
									name += " · " + regexCharacterRange(p.cacheSample, capture.Start, capture.End)
								}
								ui.Text(name).Style(s.FontSize(10), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"))
							})
							if capture.Matched && utf8.RuneCountInString(capture.Value) > maxCapturePreviewRunes {
								copy := ui.Button(locales.Copy()).Key(struct {
									Playground *regexPlayground
									Capture    int
								}{p, capture.Number}).Style(s.FontSize(9), s.Padding(1, 5), s.NoShrink(true)).Label(fmt.Sprintf(locales.RegexCopyCapture(), capture.Number))
								copy.OnClick(func() { c.WriteClipboard(capture.Value) })
							}
						})
					}
					if !foundCapture {
						ui.Text(locales.RegexNoCapture()).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Padding(4, 0))
					}
				})
			})
		})
	})
}

func regexMatchPreview(match regexplayground.Match) string {
	value := regexWholeMatch(match)
	if strings.ContainsAny(value, "\r\n\t") {
		value = fmt.Sprintf("%q", value)
	}
	return regexRailTrim(value, 40)
}

func regexWholeMatch(match regexplayground.Match) string {
	for _, capture := range match.Captures {
		if capture.Number == 0 {
			return capture.Value
		}
	}
	return ""
}

func regexCharacterRange(sample string, start, end int) string {
	start = min(max(start, 0), len(sample))
	end = min(max(end, start), len(sample))
	return fmt.Sprintf(locales.RegexCharacterRange(), utf8.RuneCountInString(sample[:start]), utf8.RuneCountInString(sample[:end]))
}

func capturePreview(value string) string {
	runes := []rune(value)
	if len(runes) > maxCapturePreviewRunes {
		return fmt.Sprintf("%q…", string(runes[:maxCapturePreviewRunes]))
	}
	return fmt.Sprintf("%q", value)
}
