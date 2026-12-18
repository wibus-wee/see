package staticnav

import (
	"path/filepath"
	"strings"
)

// TokenKind classifies characters/tokens on a line for lexical denoising.
type TokenKind uint8

const (
	TokenCode TokenKind = iota
	TokenComment
	TokenString
	TokenRegex
	TokenFence
)

// Span covers half-open byte offsets [Start, End) of kind within a line.
type Span struct {
	Start int
	End   int
	Kind  TokenKind
}

// LineTokens stores denoised lexical spans on one source line.
type LineTokens struct {
	Spans []Span
}

// KindAt returns the lexical token kind containing byte column col.
func (lt LineTokens) KindAt(col int) TokenKind {
	for _, sp := range lt.Spans {
		if col >= sp.Start && col < sp.End {
			return sp.Kind
		}
	}
	return TokenCode
}

// MaskCode replaces non-code (comment, string, regex, fence) byte positions on
// line with ASCII spaces so byte offsets of code tokens remain invariant.
func MaskCode(line string, lt LineTokens) string {
	if len(lt.Spans) == 0 || line == "" {
		return line
	}
	b := []byte(line)
	for _, sp := range lt.Spans {
		if sp.Kind == TokenCode {
			continue
		}
		lo := max(0, sp.Start)
		hi := min(len(b), sp.End)
		for i := lo; i < hi; i++ {
			b[i] = ' '
		}
	}
	return string(b)
}

type langSpec struct {
	id            string
	family        string
	lineComments  []string
	blockStart    string
	blockEnd      string
	backtickRaw   bool
	tripleQuotes  bool
	regexLiterals bool
	fences        bool
	sigilPrefix   string
	suffixPunct   string
	allowHyphen   bool
	foldCase      bool
}

var langSpecs = map[string]langSpec{
	"go":         {id: "go", family: "go", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/", backtickRaw: true},
	"ts":         {id: "ts", family: "js", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/", backtickRaw: true, regexLiterals: true},
	"js":         {id: "js", family: "js", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/", backtickRaw: true, regexLiterals: true},
	"py":         {id: "py", family: "py", lineComments: []string{"#"}, tripleQuotes: true},
	"rs":         {id: "rs", family: "rs", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/"},
	"c":          {id: "c", family: "c", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/"},
	"cpp":        {id: "cpp", family: "c", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/"},
	"java":       {id: "java", family: "java", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/"},
	"cs":         {id: "cs", family: "cs", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/"},
	"swift":      {id: "swift", family: "swift", lineComments: []string{"//"}, blockStart: "/*", blockEnd: "*/", tripleQuotes: true},
	"rb":         {id: "rb", family: "rb", lineComments: []string{"#"}, suffixPunct: "?!", sigilPrefix: "@", regexLiterals: true},
	"php":        {id: "php", family: "php", lineComments: []string{"//", "#"}, blockStart: "/*", blockEnd: "*/", sigilPrefix: "$"},
	"lua":        {id: "lua", family: "lua", lineComments: []string{"--"}, blockStart: "--[[", blockEnd: "]]"},
	"sh":         {id: "sh", family: "sh", lineComments: []string{"#"}, sigilPrefix: "$"},
	"css":        {id: "css", family: "web", blockStart: "/*", blockEnd: "*/", allowHyphen: true},
	"html":       {id: "html", family: "web", blockStart: "<!--", blockEnd: "-->", allowHyphen: true, foldCase: true},
	"md":         {id: "md", family: "md", blockStart: "<!--", blockEnd: "-->", fences: true},
	"sql":        {id: "sql", family: "sql", lineComments: []string{"--"}, blockStart: "/*", blockEnd: "*/", foldCase: true},
	"cmake":      {id: "cmake", family: "cmake", lineComments: []string{"#"}, foldCase: true},
	"yaml":       {id: "yaml", family: "config", lineComments: []string{"#"}},
	"toml":       {id: "toml", family: "config", lineComments: []string{"#"}, tripleQuotes: true},
	"json":       {id: "json", family: "config"},
}

var extToLang = map[string]string{
	".go": "go", ".mod": "go",
	".ts": "ts", ".tsx": "ts", ".mts": "ts", ".cts": "ts",
	".js": "js", ".jsx": "js", ".mjs": "js", ".cjs": "js",
	".py": "py", ".pyi": "py",
	".rs": "rs",
	".c": "c", ".h": "c",
	".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hh": "cpp", ".hpp": "cpp", ".hxx": "cpp", ".m": "cpp", ".mm": "cpp",
	".java": "java",
	".cs":   "cs",
	".swift": "swift",
	".rb": "rb", ".rake": "rb",
	".php": "php",
	".lua": "lua",
	".sh": "sh", ".bash": "sh", ".zsh": "sh",
	".css": "css", ".scss": "css", ".less": "css",
	".html": "html", ".htm": "html", ".xml": "html", ".svg": "html",
	".md": "md", ".mdx": "md", ".markdown": "md",
	".sql":   "sql",
	".cmake": "cmake",
	".yaml":  "yaml", ".yml": "yaml",
	".toml": "toml",
	".json": "json", ".jsonc": "json",
}

// DetectLanguage returns the normalized staticnav language id for path, or ""
// when unsupported (e.g. plain .txt files).
func DetectLanguage(path string) string {
	base := filepath.Base(path)
	if base == "CMakeLists.txt" {
		return "cmake"
	}
	if base == "Makefile" || base == "GNUmakefile" {
		return "sh"
	}
	ext := strings.ToLower(filepath.Ext(base))
	return extToLang[ext]
}

// SupportsLanguage reports whether path maps to a language supported by
// zero-trust static code navigation.
func SupportsLanguage(path string) bool {
	return DetectLanguage(path) != ""
}

// RelatedLanguages reports whether two file paths share a static analysis
// language family (e.g. .c/.cpp/.h/.hpp or .js/.ts/.tsx or .html/.css).
func RelatedLanguages(pathA, pathB string) bool {
	la, lb := DetectLanguage(pathA), DetectLanguage(pathB)
	if la == "" || lb == "" {
		return false
	}
	if la == lb {
		return true
	}
	sa, okA := langSpecs[la]
	sb, okB := langSpecs[lb]
	return okA && okB && sa.family == sb.family
}

func specFor(langOrPath string) langSpec {
	if s, ok := langSpecs[langOrPath]; ok {
		return s
	}
	if id := DetectLanguage(langOrPath); id != "" {
		if s, ok := langSpecs[id]; ok {
			return s
		}
	}
	return langSpec{}
}

// ScanTokens runs a stateful cross-line lexer across lines.
func ScanTokens(lang string, lines []string) []LineTokens {
	sp := specFor(lang)
	out := make([]LineTokens, len(lines))
	inBlockComment := false
	inTripleQuote := byte(0)
	inBacktick := false
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	for li, line := range lines {
		var spans []Span
		addSpan := func(s, e int, k TokenKind) {
			if e <= s {
				return
			}
			if n := len(spans); n > 0 && spans[n-1].Kind == k && spans[n-1].End == s {
				spans[n-1].End = e
				return
			}
			spans = append(spans, Span{Start: s, End: e, Kind: k})
		}

		if sp.fences {
			trimmed := strings.TrimLeft(line, " \t")
			if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
				fc := trimmed[0]
				cnt := 0
				for cnt < len(trimmed) && trimmed[cnt] == fc {
					cnt++
				}
				if !inFence && cnt >= 3 {
					inFence = true
					fenceChar = fc
					fenceLen = cnt
					addSpan(0, len(line), TokenFence)
					out[li] = LineTokens{Spans: spans}
					continue
				} else if inFence && fc == fenceChar && cnt >= fenceLen && strings.TrimSpace(trimmed[cnt:]) == "" {
					inFence = false
					addSpan(0, len(line), TokenFence)
					out[li] = LineTokens{Spans: spans}
					continue
				}
			}
			if inFence {
				addSpan(0, len(line), TokenFence)
				out[li] = LineTokens{Spans: spans}
				continue
			}
		}

		i := 0
		n := len(line)
		for i < n {
			if inBlockComment {
				end := sp.blockEnd
				if idx := strings.Index(line[i:], end); idx >= 0 {
					e := i + idx + len(end)
					addSpan(i, e, TokenComment)
					i = e
					inBlockComment = false
					continue
				}
				addSpan(i, n, TokenComment)
				i = n
				continue
			}
			if inBacktick {
				if idx := strings.IndexByte(line[i:], '`'); idx >= 0 {
					e := i + idx + 1
					addSpan(i, e, TokenString)
					i = e
					inBacktick = false
					continue
				}
				addSpan(i, n, TokenString)
				i = n
				continue
			}
			if inTripleQuote != 0 {
				delim := string([]byte{inTripleQuote, inTripleQuote, inTripleQuote})
				if idx := strings.Index(line[i:], delim); idx >= 0 {
					e := i + idx + 3
					addSpan(i, e, TokenString)
					i = e
					inTripleQuote = 0
					continue
				}
				addSpan(i, n, TokenString)
				i = n
				continue
			}

			// Line comment check before block comment (e.g. Lua --[[ vs --).
			if sp.blockStart != "" && strings.HasPrefix(line[i:], sp.blockStart) {
				start := i
				i += len(sp.blockStart)
				if idx := strings.Index(line[i:], sp.blockEnd); idx >= 0 {
					e := i + idx + len(sp.blockEnd)
					addSpan(start, e, TokenComment)
					i = e
				} else {
					inBlockComment = true
					addSpan(start, n, TokenComment)
					i = n
				}
				continue
			}

			matchedLineComment := false
			for _, lc := range sp.lineComments {
				if strings.HasPrefix(line[i:], lc) {
					addSpan(i, n, TokenComment)
					i = n
					matchedLineComment = true
					break
				}
			}
			if matchedLineComment {
				continue
			}

			c := line[i]
			if sp.backtickRaw && c == '`' {
				start := i
				i++
				if idx := strings.IndexByte(line[i:], '`'); idx >= 0 {
					e := i + idx + 1
					addSpan(start, e, TokenString)
					i = e
				} else {
					inBacktick = true
					addSpan(start, n, TokenString)
					i = n
				}
				continue
			}
			if sp.tripleQuotes && i+2 < n && (c == '"' || c == '\'') && line[i+1] == c && line[i+2] == c {
				start := i
				q := c
				i += 3
				delim := string([]byte{q, q, q})
				if idx := strings.Index(line[i:], delim); idx >= 0 {
					e := i + idx + 3
					addSpan(start, e, TokenString)
					i = e
				} else {
					inTripleQuote = q
					addSpan(start, n, TokenString)
					i = n
				}
				continue
			}
			if sp.id == "rs" && c == 'r' && i+1 < n && (line[i+1] == '"' || line[i+1] == '#') {
				hashes := 0
				j := i + 1
				for j < n && line[j] == '#' {
					hashes++
					j++
				}
				if j < n && line[j] == '"' {
					start := i
					endDelim := `"` + strings.Repeat("#", hashes)
					j++
					if idx := strings.Index(line[j:], endDelim); idx >= 0 {
						e := j + idx + len(endDelim)
						addSpan(start, e, TokenString)
						i = e
						continue
					}
					addSpan(start, n, TokenString)
					i = n
					continue
				}
			}
			if c == '"' || c == '\'' {
				// Avoid treating Rust lifetime 'a as a string literal!
				if c == '\'' && sp.id == "rs" && i+1 < n && isIdentStart(line[i+1]) && (i+2 >= n || line[i+2] != '\'') {
					i++
					continue
				}
				start := i
				q := c
				i++
				for i < n {
					if line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == q {
						i++
						break
					}
					i++
				}
				addSpan(start, i, TokenString)
				continue
			}
			if sp.regexLiterals && c == '/' && isRegexStart(line, i) {
				start := i
				i++
				inClass := false
				closed := false
				for i < n {
					if line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == '[' {
						inClass = true
					} else if line[i] == ']' {
						inClass = false
					} else if line[i] == '/' && !inClass {
						i++
						for i < n && line[i] >= 'a' && line[i] <= 'z' {
							i++
						}
						closed = true
						break
					}
					i++
				}
				if closed {
					addSpan(start, i, TokenRegex)
					continue
				}
				i = start + 1
				continue
			}
			i++
		}
		out[li] = LineTokens{Spans: spans}
	}
	return out
}

func isRegexStart(line string, slashPos int) bool {
	j := slashPos - 1
	for j >= 0 && (line[j] == ' ' || line[j] == '\t') {
		j--
	}
	if j < 0 {
		return true
	}
	switch line[j] {
	case '(', '[', '{', ',', ';', '=', ':', '!', '&', '|', '?', '~', '+', '-', '*':
		return true
	}
	// Check keywords like return / typeof / case / else / throw
	k := j
	for k >= 0 && isIdentChar(line[k]) {
		k--
	}
	prev := line[k+1 : j+1]
	switch prev {
	case "return", "throw", "case", "else", "in", "of", "typeof", "await", "yield", "delete", "void":
		return true
	}
	return false
}

// IsWhitelistedStringAt checks if a match inside a string literal should still
// be permitted by language whitelist (e.g. HTML class/id attribute selectors or CSS).
func IsWhitelistedStringAt(lang, line string, startCol, endCol int) bool {
	sp := specFor(lang)
	if sp.id != "html" && sp.id != "css" {
		return false
	}
	if startCol <= 0 {
		return false
	}
	prefix := strings.ToLower(line[:startCol])
	if q := strings.LastIndexAny(prefix, "\"'"); q > 0 {
		attr := strings.TrimSpace(prefix[:q])
		return strings.HasSuffix(attr, "class=") || strings.HasSuffix(attr, "classname=") ||
			strings.HasSuffix(attr, "id=") || strings.HasSuffix(attr, "for=")
	}
	return false
}

// IdentInfo describes a language-aware identifier under a caret/position.
type IdentInfo struct {
	Name        string // full extracted identifier (may include prefix sigil / suffix ?!)
	Bare        string // core name without leading sigil or trailing ?!
	Start       int
	End         int
	Receiver    string
	Separator   string // ".", "::", or "->" when receiver is present
	Whitelisted bool
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c >= 0x80
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// IdentAt extracts a language-aware identifier at byte column col on line.
func IdentAt(lang, line string, col int, lt LineTokens) (IdentInfo, bool) {
	if line == "" || col < 0 {
		return IdentInfo{}, false
	}
	if col > len(line) {
		col = len(line)
	}
	sp := specFor(lang)
	isChar := func(c byte) bool {
		if isIdentChar(c) {
			return true
		}
		if sp.allowHyphen && c == '-' {
			return true
		}
		return false
	}
	if col == len(line) || !isChar(line[col]) {
		if col > 0 && isChar(line[col-1]) {
			col--
		} else {
			return IdentInfo{}, false
		}
	}
	kind := lt.KindAt(col)
	whitelisted := false
	if kind == TokenComment || kind == TokenRegex || kind == TokenFence {
		return IdentInfo{}, false
	}
	if kind == TokenString {
		whitelisted = IsWhitelistedStringAt(lang, line, col, col+1)
		if !whitelisted {
			return IdentInfo{}, false
		}
	}
	start := col
	for start > 0 && isChar(line[start-1]) {
		start--
	}
	// Strip leading '-' if hyphen started CSS negative number or unary minus.
	for start < col && line[start] == '-' && !isIdentStart(line[start+1]) {
		start++
	}
	end := col + 1
	for end < len(line) && isChar(line[end]) {
		end++
	}
	bare := line[start:end]
	if bare == "" || (bare[0] >= '0' && bare[0] <= '9') {
		return IdentInfo{}, false
	}
	fullStart := start
	if sp.sigilPrefix != "" && fullStart > 0 && strings.ContainsRune(sp.sigilPrefix, rune(line[fullStart-1])) {
		fullStart--
	}
	fullEnd := end
	if sp.suffixPunct != "" && fullEnd < len(line) && strings.ContainsRune(sp.suffixPunct, rune(line[fullEnd])) {
		fullEnd++
	}
	info := IdentInfo{
		Name:        line[fullStart:fullEnd],
		Bare:        bare,
		Start:       fullStart,
		End:         fullEnd,
		Whitelisted: whitelisted,
	}
	// Receiver check: receiver.Method / receiver::Method / receiver->Field
	sepStart := fullStart
	sep := ""
	switch {
	case sepStart >= 2 && line[sepStart-2:sepStart] == "::":
		sep, sepStart = "::", sepStart-2
	case sepStart >= 2 && line[sepStart-2:sepStart] == "->":
		sep, sepStart = "->", sepStart-2
	case sepStart >= 1 && line[sepStart-1] == '.':
		sep, sepStart = ".", sepStart-1
	}
	if sep != "" && sepStart > 0 && isIdentChar(line[sepStart-1]) {
		rEnd := sepStart
		rStart := rEnd - 1
		for rStart > 0 && isIdentChar(line[rStart-1]) {
			rStart--
		}
		info.Receiver = line[rStart:rEnd]
		info.Separator = sep
	}
	return info, true
}
