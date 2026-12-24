package doccomment

import "strings"

// Block covers the source rows of one documentation comment, in byte offsets.
type Block struct {
	Start, End int
	Lines      []Line
}

// Line is a byte range to replace with Text, or to hide if it holds only a delimiter.
type Line struct {
	Start, End int
	Text       string
	Hidden     bool
}

// Parse extracts standalone documentation without altering the source.
func Parse(text, language string) []Block {
	language = strings.ToLower(language)
	switch language {
	case "go":
		return newSource(text).goBlocks(text)
	case "python":
		return newSource(text).pythonBlocks()
	case "c", "c++", "objective-c", "objective-c++", "javascript", "typescript", "javascriptreact", "typescriptreact", "java", "kotlin", "swift", "c#", "rust", "scala", "dart", "php":
		return newSource(text).explicitBlocks(language)
	default:
		return nil
	}
}

type source struct {
	lines   []string
	offsets []int
}

func newSource(text string) source {
	lines := strings.Split(text, "\n")
	offsets := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		offsets[i] = offsets[i-1] + len(lines[i-1]) + 1
	}
	return source{lines, offsets}
}

func indent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func (s source) line(i int, body string) Line {
	raw := s.lines[i]
	return Line{Start: s.offsets[i] + indent(raw), End: s.offsets[i] + len(strings.TrimSuffix(raw, "\r")), Text: body}
}

func (s source) hiddenLine(i int) Line {
	end := s.offsets[i] + len(s.lines[i])
	if i+1 < len(s.offsets) {
		end = s.offsets[i+1]
	}
	return Line{Start: s.offsets[i], End: end, Hidden: true}
}

func (s source) block(first, last int, lines []Line) Block {
	return Block{Start: s.offsets[first], End: s.offsets[last] + len(s.lines[last]), Lines: lines}
}

func lineBody(raw, marker string) string {
	body := strings.TrimSuffix(strings.TrimPrefix(raw, marker), "\r")
	if strings.HasPrefix(body, "    ") {
		return body
	}
	return strings.TrimPrefix(body, " ")
}

func (s source) blockComment(first int, marker string) (Block, int, bool) {
	column := indent(s.lines[first])
	var rendered []Line
	for i := first; i < len(s.lines); i++ {
		body := s.lines[i]
		if i == first {
			body = body[column+len(marker):]
		}
		end := strings.Index(body, "*/")
		if end >= 0 {
			if strings.TrimSpace(body[end+2:]) != "" {
				return Block{}, i, false
			}
			body = body[:end]
		}
		if i != first {
			body = strings.TrimPrefix(strings.TrimSpace(body), "*")
		}
		line := s.line(i, strings.TrimSpace(body))
		line.Start = min(line.Start, s.offsets[i]+column)
		if line.Text == "" && (i == first || end >= 0) {
			line = s.hiddenLine(i)
		}
		rendered = append(rendered, line)
		if end >= 0 {
			return s.block(first, i, rendered), i, true
		}
	}
	return Block{}, len(s.lines) - 1, false
}
