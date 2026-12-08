package doccomment

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

var lineMarkers = [...]string{"///", "//!"}
var blockMarkers = [...]string{"/**", "/*!"}

func matchingMarker(line string, markers []string) string {
	for _, marker := range markers {
		if strings.HasPrefix(line, marker) {
			return marker
		}
	}
	return ""
}

func (s source) explicitBlocks(language string) []Block {
	lang := editor.LanguageNamed(language)
	if lang == nil || lang.Tokenizer == nil {
		return nil
	}
	markers := make([]string, len(s.lines))
	closed := make([]bool, len(s.lines))
	var state uint64
	var tokens []editor.Token
	for i, line := range s.lines {
		fresh := state == 0
		tokens, state = lang.Tokenizer.Tokenize(line, state, tokens[:0])
		closed[i] = state == 0
		if !fresh {
			continue
		}
		column := indent(line)
		for _, token := range tokens {
			if token.End <= column {
				continue
			}
			if token.Kind == editor.TokenComment {
				raw := line[column:]
				markers[i] = matchingMarker(raw, lineMarkers[:])
				if markers[i] == "" && !strings.HasPrefix(raw, "/**/") {
					markers[i] = matchingMarker(raw, blockMarkers[:])
				}
			}
			break
		}
	}
	var blocks []Block
	for i := 0; i < len(s.lines); {
		marker := markers[i]
		switch {
		case strings.HasPrefix(marker, "//"):
			first := i
			var lines []Line
			for i < len(markers) && strings.HasPrefix(markers[i], "//") {
				raw := s.lines[i]
				lines = append(lines, s.line(i, lineBody(raw[indent(raw):], markers[i])))
				i++
			}
			blocks = append(blocks, s.block(first, i-1, lines))
		case marker != "":
			block, last, ok := s.blockComment(i, marker)
			if ok && closed[last] {
				blocks = append(blocks, block)
			}
			i = last + 1
		default:
			i++
		}
	}
	return blocks
}
