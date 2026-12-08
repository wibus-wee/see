package doccomment

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

func (s source) pythonBlocks() []Block {
	lines := s.lines
	continuation := make([]bool, len(lines))
	var state uint64
	for i, line := range lines {
		continuation[i] = state != 0
		_, state = editor.LanguageNamed("Python").Tokenizer.Tokenize(line, state, nil)
	}
	var blocks []Block
	expect, parentIndent := true, -1
	for i := 0; i < len(lines); i++ {
		if continuation[i] {
			continue
		}
		raw := strings.TrimSpace(lines[i])
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		column := indent(lines[i])
		quote := ""
		if strings.HasPrefix(raw, `"""`) {
			quote = `"""`
		} else if strings.HasPrefix(raw, "'''") {
			quote = "'''"
		}
		if quote != "" {
			first, eligible := i, expect && column > parentIndent
			var rendered []Line
			closed := false
			for ; i < len(lines); i++ {
				body := strings.TrimSpace(lines[i])
				if i == first {
					body = strings.TrimPrefix(body, quote)
				}
				if end := strings.Index(body, quote); end >= 0 {
					eligible = eligible && strings.TrimSpace(body[end+3:]) == ""
					body = body[:end]
					closed = true
				}
				line := s.line(i, body)
				if strings.TrimSpace(body) == "" && (i == first || closed) {
					line = s.hiddenLine(i)
				}
				rendered = append(rendered, line)
				if closed {
					break
				}
			}
			if eligible && closed {
				blocks = append(blocks, s.block(first, i, rendered))
			}
			expect = false
			continue
		}
		expect = (strings.HasPrefix(raw, "def ") || strings.HasPrefix(raw, "async def ") || strings.HasPrefix(raw, "class ")) && strings.HasSuffix(raw, ":")
		parentIndent = column
	}
	return blocks
}
