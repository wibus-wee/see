package app

import (
	"regexp"
	"strings"

	"see/internal/doccomment"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type readerCache struct {
	version       uint64
	language      string
	blocks        []doccomment.Block
	font          editor.Font
	muted, accent s.Color
	layouts       map[int]readerLayout
}

type readerLayout struct {
	spans []ui.Span
	width float32
}

type readerSpan struct {
	text                     string
	bold, italic, code, link bool
}

var readerInline = regexp.MustCompile("`([^`]+)`|\\*\\*([^*]+)\\*\\*|\\*([^*]+)\\*|_([^_]+)_|\\[([^]\\n]+)\\](?:\\(([^)]+)\\))?|\\{@(code|link) ([^}]+)\\}")

func readerSpans(text string) []readerSpan {
	if strings.HasPrefix(text, "\t") || strings.HasPrefix(text, "    ") {
		return []readerSpan{{text: strings.ReplaceAll(text, "\t", "    "), code: true}}
	}
	if strings.HasPrefix(text, "# ") {
		return []readerSpan{{text: strings.TrimPrefix(text, "# "), bold: true}}
	}
	if strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
		text = "• " + text[2:]
	}
	var out []readerSpan
	if strings.HasPrefix(text, "@") {
		fields := strings.Fields(text)
		if len(fields) > 0 {
			label, rest := "", strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
			switch fields[0] {
			case "@param":
				if strings.HasPrefix(rest, "{") {
					if end := strings.Index(rest, "}"); end >= 0 {
						rest = strings.TrimSpace(rest[end+1:])
					}
				}
				if parts := strings.Fields(rest); len(parts) > 0 {
					label = parts[0]
					rest = strings.TrimSpace(strings.TrimPrefix(rest, label))
					rest = strings.TrimPrefix(rest, "- ")
				}
			case "@return", "@returns":
				label = "Returns"
			case "@throws":
				label = "Throws"
			}
			if label != "" {
				out = append(out, readerSpan{text: label, bold: true})
				text = " " + rest
			}
		}
	}
	// Consume matches in source order, keeping malformed markup literal.
	pos := 0
	for _, m := range readerInline.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > pos {
			out = append(out, readerSpan{text: text[pos:m[0]]})
		}
		span := readerSpan{}
		for group := 1; group <= 5; group++ {
			if m[group*2] >= 0 {
				span.text = text[m[group*2]:m[group*2+1]]
				span.code = group == 1
				span.bold = group == 2
				span.italic = group == 3 || group == 4
				span.link = group == 5
				break
			}
		}
		if m[14] >= 0 {
			span.text = text[m[16]:m[17]]
			span.code = text[m[14]:m[15]] == "code"
			span.link = !span.code
		}
		out = append(out, span)
		pos = m[1]
	}
	if pos < len(text) {
		out = append(out, readerSpan{text: text[pos:]})
	}
	return out
}

func readerBlockRaw(block doccomment.Block, selections []editor.Selection) bool {
	for _, sel := range selections {
		if min(sel.Anchor, sel.Head) <= block.End && max(sel.Anchor, sel.Head) >= block.Start {
			return true
		}
	}
	return false
}

func mergeReaderReplacements(colors, reader []editor.Replacement) []editor.Replacement {
	out := append([]editor.Replacement(nil), colors...)
	for _, r := range reader {
		overlap := false
		for _, c := range colors {
			if r.Start < c.End && c.Start < r.End {
				overlap = true
				break
			}
		}
		if !overlap {
			out = append(out, r)
		}
	}
	return out
}

func (a *App) readerReplacements(d *doc, st *editor.State) []editor.Replacement {
	if a.cfg.HideDocComments || d.buf.Language() == nil {
		return nil
	}
	language := d.buf.Language().Name
	if d.readerCache == nil || d.readerCache.version != d.buf.Version() || d.readerCache.language != language {
		d.readerCache = &readerCache{version: d.buf.Version(), language: language, blocks: doccomment.Parse(d.buf.String(), language)}
	}
	blocks := d.readerCache.blocks
	cache := d.readerCache
	muted := s.Palette.Text.Alpha(0.72)
	if cache.layouts == nil || cache.font != st.Font || cache.muted != muted || cache.accent != s.Palette.Accent {
		cache.font, cache.muted, cache.accent = st.Font, muted, s.Palette.Accent
		cache.layouts = make(map[int]readerLayout)
	}
	sels := st.Selections()
	var replacements []editor.Replacement
	for _, block := range blocks {
		if readerBlockRaw(block, sels) {
			continue
		}
		for _, line := range block.Lines {
			if line.End <= line.Start {
				continue
			}
			if line.Hidden {
				replacements = append(replacements, editor.Replacement{Start: line.Start, End: line.End})
				continue
			}
			layout, ok := cache.layouts[line.Start]
			if !ok {
				var spans []ui.Span
				for _, part := range readerSpans(line.Text) {
					fontSize := st.Font.Size
					if fontSize <= 0 {
						fontSize = 13
					}
					color := muted
					if part.link {
						color = s.Palette.Accent
					}
					look := s.Of(s.FontSize(fontSize), s.TextColor(color), s.Italic(part.italic))
					if part.bold {
						look = s.Of(look, s.FontWeight(600))
					}
					if part.code {
						family := st.Font.Family
						if family == "" {
							family = "monospace"
						}
						look = s.Of(look, s.Font(family), s.Background(s.Palette.Text.Alpha(0.06)), s.Radius(2))
					}
					spans = append(spans, ui.Span{Text: part.text, Style: look})
				}
				width := ui.ShapeRichText(spans, s.FontSize(st.Font.Size), 0).Width
				layout = readerLayout{spans: spans, width: max(1, width)}
				cache.layouts[line.Start] = layout
			}
			replacements = append(replacements, editor.Replacement{Start: line.Start, End: line.End, Width: layout.width, Interactive: true, Label: strings.TrimSpace(line.Text), Content: func(e ui.Element, r editor.Replacement) {
				e.Style(s.Cursor(s.CursorText)).OnClick(func() { st.SetSelections(editor.Selection{Anchor: r.Start, Head: r.Start}) }).Children(func() {
					ui.Spans(layout.spans).Style(s.FontSize(st.Font.Size))
				})
			}})
		}
	}
	return replacements
}
