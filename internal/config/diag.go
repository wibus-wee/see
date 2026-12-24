package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"see/internal/proc"
)

type jsonSpan struct {
	keyLine, keyCol int
	valLine, valCol int
}

// lineColFromOffset maps a 0-based byte offset in data to 1-based line and column.
// Line breaks recognize LF, CRLF, and standalone CR uniformly.
func lineColFromOffset(data []byte, offset int64) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	if int(offset) > len(data) {
		offset = int64(len(data))
	}
	line, col = 1, 1
	for i := 0; i < int(offset); i++ {
		switch data[i] {
		case '\r':
			line++
			col = 1
			if i+1 < int(offset) && data[i+1] == '\n' {
				i++
			}
		case '\n':
			line++
			col = 1
		default:
			col++
		}
	}
	return line, col
}

// scanTopLevelJSONSpans records the 1-based line/column of every top-level key
// and value in a JSON object without failing on later parse issues.
func scanTopLevelJSONSpans(data []byte) map[string]jsonSpan {
	spans := map[string]jsonSpan{}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return spans
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return spans
	}
	for dec.More() {
		keyStart := tokenStartOffset(data, dec.InputOffset())
		kTok, err := dec.Token()
		if err != nil {
			break
		}
		key, ok := kTok.(string)
		if !ok {
			break
		}
		kl, kc := lineColFromOffset(data, keyStart)

		// Advance past ':' to locate the start of the value token.
		afterKey := dec.InputOffset()
		valOff := findValueStartOffset(data, afterKey)
		vl, vc := lineColFromOffset(data, valOff)

		if err := skipJSONValue(dec); err != nil {
			spans[key] = jsonSpan{keyLine: kl, keyCol: kc, valLine: vl, valCol: vc}
			break
		}
		spans[key] = jsonSpan{keyLine: kl, keyCol: kc, valLine: vl, valCol: vc}
	}
	return spans
}

func tokenStartOffset(data []byte, cursor int64) int64 {
	i := int(cursor)
	if i < 0 {
		i = 0
	}
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\r', '\n', ',':
			i++
		default:
			return int64(i)
		}
	}
	return int64(len(data))
}

func findValueStartOffset(data []byte, afterKey int64) int64 {
	i := int(afterKey)
	if i < 0 {
		i = 0
	}
	for i < len(data) {
		if data[i] == ':' {
			i++
			break
		}
		i++
	}
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return int64(i)
		}
	}
	return int64(len(data))
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if d != '{' && d != '[' {
		return nil
	}
	depth := 1
	for depth > 0 {
		t, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if sub, ok := t.(json.Delim); ok {
			switch sub {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}

func levenshtein(a, b string) int {
	ra := []rune(strings.ToLower(a))
	rb := []rune(strings.ToLower(b))
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

func suggestKnownKey(unknown string, known []string) string {
	best := ""
	bestDist := 999
	for _, cand := range known {
		if cand == "" {
			continue
		}
		d := levenshtein(unknown, cand)
		limit := max(1, min(3, len(cand)/2))
		if d <= limit && (d < bestDist || (d == bestDist && len(cand) < len(best))) {
			best = cand
			bestDist = d
		}
	}
	return best
}

var (
	jsonSensitiveKVPattern = regexp.MustCompile(`(?i)("[^"]*(?:api[_-]?key|secret|token|password|passwd|auth|credential|private[_-]?key|proxy)[^"]*"\s*:\s*)("[^"\\]*(?:\\.[^"\\]*)*"|[^\s,}\]]+)`)
	envAssignmentPattern   = regexp.MustCompile(`(")([A-Za-z_][A-Za-z0-9_]*)=([^"\\]*(?:\\.[^"\\]*)*)(")`)
	envObjectEntryPattern  = regexp.MustCompile(`("env"\s*:\s*\{[^}]*\})`)
	quotedPairPattern      = regexp.MustCompile(`("[^"]+"\s*:\s*)("[^"\\]*(?:\\.[^"\\]*)*")`)
)

// RedactConfigText masks sensitive configuration keys, environment values,
// credentials in URLs, and long secret-like tokens in diagnostic previews.
func RedactConfigText(s string) string {
	if s == "" {
		return ""
	}
	redacted := jsonSensitiveKVPattern.ReplaceAllString(s, `$1"***"`)
	redacted = envAssignmentPattern.ReplaceAllString(redacted, `$1$2=***$4`)
	redacted = envObjectEntryPattern.ReplaceAllStringFunc(redacted, func(block string) string {
		// Keep key name "env", mask every entry's string value inside it.
		idx := strings.Index(block, "{")
		if idx < 0 {
			return block
		}
		head := block[:idx]
		body := quotedPairPattern.ReplaceAllString(block[idx:], `$1"***"`)
		return head + body
	})
	return proc.RedactSecrets(redacted, nil)
}

// RedactSnippet returns a bounded, secret-redacted snippet around 1-based line.
func RedactSnippet(data []byte, line int) string {
	if len(data) == 0 || line <= 0 {
		return ""
	}
	lines := splitConfigLines(string(data))
	if line > len(lines) {
		line = len(lines)
	}
	start := max(1, line-1)
	end := min(len(lines), line+1)
	var b strings.Builder
	for ln := start; ln <= end; ln++ {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		text := RedactConfigText(lines[ln-1])
		if len(text) > 160 {
			text = text[:160] + "..."
		}
		fmt.Fprintf(&b, "%4d | %s", ln, text)
	}
	return b.String()
}

func splitConfigLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r':
			lines = append(lines, s[start:i])
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			start = i + 1
		case '\n':
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	lines = append(lines, s[start:])
	return lines
}
