package staticnav

import (
	"regexp"
	"strings"
)

// DeclKind classifies whether an occurrence is a symbol declaration,
// binding/parameter, or ordinary usage/reassignment.
type DeclKind uint8

const (
	DeclNone DeclKind = iota
	DeclTopLevel
	DeclLocalBinding
	DeclParam
	DeclMember
)

// ScopeBounds describes the enclosing function/method/block line interval.
type ScopeBounds struct {
	StartLine int
	EndLine   int
}

// IsDeclarationAt reports whether identifier ident starting at byte col on
// lineIdx is a symbol declaration or binding (excluding plain secondary
// reassignments such as "x = 2" or "obj.x = 2") so Go-to-Definition flips to
// Usages consistently on declarations (`REQ-NAV-030`).
func IsDeclarationAt(lang string, lines []string, tokens []LineTokens, lineIdx, col int, ident string) (bool, DeclKind) {
	if lineIdx < 0 || lineIdx >= len(lines) || ident == "" {
		return false, DeclNone
	}
	if len(tokens) != len(lines) {
		tokens = ScanTokens(lang, lines)
	}
	masked := MaskCode(lines[lineIdx], tokens[lineIdx])
	if col < 0 || col+len(ident) > len(masked) {
		return false, DeclNone
	}
	before := strings.TrimSpace(masked[:col])
	after := strings.TrimSpace(masked[col+len(ident):])
	sp := specFor(lang)

	// Reassignments ("x = 2", "x += 1") and selector access ("a.x") are usages, not declarations.
	if strings.HasSuffix(before, ".") || strings.HasSuffix(before, "::") || strings.HasSuffix(before, "->") {
		if !hasLeadingDeclKeyword(before) {
			return false, DeclNone
		}
	}

	// Go method receiver or function declaration: "func (r *T) Ident(" or "func Ident("
	if sp.id == "go" {
		if m := reGoFunc.FindStringSubmatchIndex(masked); m != nil && m[4] == col {
			return true, DeclTopLevel
		}
	}
	// Go short variable declaration: "ident := ..." or "a, ident := ..."
	if sp.id == "go" && (strings.HasPrefix(after, ":=") || commaChainHasShortDecl(after)) {
		return true, DeclLocalBinding
	}

	// Keyword-introduced declarations across languages:
	if hasLeadingDeclKeyword(before) {
		switch sp.id {
		case "ts", "js":
			if strings.Contains(before, "const") || strings.Contains(before, "let") || strings.Contains(before, "var") {
				if !strings.HasPrefix(strings.TrimSpace(before), "export ") && countLeadingIndent(lines[lineIdx]) > 0 {
					return true, DeclLocalBinding
				}
			}
		case "rs":
			if strings.Contains(before, "let") {
				return true, DeclLocalBinding
			}
		}
		return true, DeclTopLevel
	}

	// Python function def / class / typed local annotation "ident: Type ="
	if sp.id == "py" {
		if reLastWord(before) == "def" || reLastWord(before) == "class" {
			return true, DeclTopLevel
		}
		if strings.HasPrefix(after, ":") && before == "" && !strings.HasPrefix(after, "::") {
			return true, DeclLocalBinding
		}
	}

	// Ruby def / class / module
	if sp.id == "rb" {
		w := reLastWord(before)
		if w == "def" || w == "class" || w == "module" {
			return true, DeclTopLevel
		}
	}

	// C / C++ / Java / C# function definition or prototype declaration: e.g. `void EngineCore() {}`
	if sp.id == "c" || sp.id == "cpp" || sp.id == "java" || sp.id == "cs" {
		if m := reCFunc.FindStringSubmatchIndex(masked); m != nil && m[2] == col {
			return true, DeclTopLevel
		}
	}

	// Function parameter check across signatures (single or multi-line).
	if isParameterDecl(sp.id, lines, tokens, lineIdx, col, ident) {
		return true, DeclParam
	}

	// Enum variant / struct field / interface method declaration inside enclosing container.
	if inEnumOrStructContext(sp.id, lines, tokens, lineIdx, before, after) {
		return true, DeclMember
	}

	return false, DeclNone
}

func hasLeadingDeclKeyword(before string) bool {
	if before == "" {
		return false
	}
	last := reLastWord(before)
	switch last {
	case "func", "type", "const", "var", "let", "function", "class", "interface", "enum", "struct",
		"trait", "fn", "mod", "def", "module", "protocol", "extension", "namespace", "union":
		return true
	case "mut":
		// Rust "let mut ident"
		prev := strings.TrimSpace(strings.TrimSuffix(before, "mut"))
		return reLastWord(prev) == "let"
	}
	return false
}

func commaChainHasShortDecl(after string) bool {
	if !strings.HasPrefix(after, ",") {
		return false
	}
	idx := strings.Index(after, ":=")
	if idx < 0 {
		return false
	}
	seg := after[:idx]
	return !strings.ContainsAny(seg, ";(){}")
}

func isParameterDecl(lang string, lines []string, tokens []LineTokens, lineIdx, col int, ident string) bool {
	masked := MaskCode(lines[lineIdx], tokens[lineIdx])
	before := strings.TrimSpace(masked[:col])
	after := strings.TrimSpace(masked[col+len(ident):])

	// Check current or recent preceding lines for a function signature header.
	sigFound := false
	for back := 0; back <= 4 && lineIdx-back >= 0; back++ {
		m := MaskCode(lines[lineIdx-back], tokens[lineIdx-back])
		if strings.Contains(m, "func ") || strings.Contains(m, "func(") ||
			strings.Contains(m, "function ") || strings.Contains(m, "def ") ||
			strings.Contains(m, "fn ") || strings.Contains(m, ") =>") {
			sigFound = true
			break
		}
	}
	if !sigFound {
		return false
	}
	if strings.Contains(before, "(") && !strings.Contains(before, ")") {
		switch lang {
		case "go":
			// `func f(ident int)` or `func f(a, ident string)`
			return strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",")
		case "py", "rb", "js":
			return (strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",")) &&
				(after == "" || strings.HasPrefix(after, ",") || strings.HasPrefix(after, ")") || strings.HasPrefix(after, ":") || strings.HasPrefix(after, "="))
		case "ts", "rs", "swift":
			return (strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",") || reLastWord(before) == "mut") &&
				(strings.HasPrefix(after, ":") || strings.HasPrefix(after, ",") || strings.HasPrefix(after, ")"))
		case "c", "cpp", "java", "cs":
			// `int ident,` or `int ident)`
			return before != "" && !strings.HasSuffix(before, "(") && !strings.HasSuffix(before, "=") &&
				(strings.HasPrefix(after, ",") || strings.HasPrefix(after, ")"))
		}
	}
	return false
}

func inEnumOrStructContext(lang string, lines []string, tokens []LineTokens, lineIdx int, before, after string) bool {
	if before != "" {
		// Typed struct field like "string Name;" in C/Java
		if (lang == "c" || lang == "cpp" || lang == "java" || lang == "cs") &&
			(strings.HasPrefix(after, ";") || strings.HasPrefix(after, "=") || strings.HasPrefix(after, "(")) {
			// Check parent brace is enum/struct/class
		} else {
			return false
		}
	} else if after == "" || (!strings.HasPrefix(after, " ") && !strings.HasPrefix(after, ":") && !strings.HasPrefix(after, ",") && !strings.HasPrefix(after, "=") && !strings.HasPrefix(after, ";") && !strings.HasPrefix(after, "(")) {
		return false
	}
	// Walk upward checking for an enclosing enum / struct / interface header.
	depth := 0
	for i := lineIdx; i >= max(0, lineIdx-40); i-- {
		m := MaskCode(lines[i], tokens[i])
		if i == lineIdx {
			m = MaskCode(lines[i][:len(lines[i])], tokens[i])
		}
		depth += strings.Count(m, "}") - strings.Count(m, "{")
		if depth < 0 {
			trim := strings.TrimSpace(m)
			if strings.Contains(trim, "enum ") || strings.Contains(trim, "struct ") ||
				strings.Contains(trim, "interface ") || strings.Contains(trim, "trait ") {
				return true
			}
			return false
		}
	}
	return false
}

// EnclosingLocalScope determines whether ident at lineIdx is bound as a local
// parameter or local variable inside its enclosing function/method block.
func EnclosingLocalScope(lang string, lines []string, tokens []LineTokens, lineIdx int, ident string) (ScopeBounds, bool) {
	if lineIdx < 0 || lineIdx >= len(lines) || ident == "" {
		return ScopeBounds{}, false
	}
	if len(tokens) != len(lines) {
		tokens = ScanTokens(lang, lines)
	}
	bounds, ok := findEnclosingFuncBounds(lang, lines, tokens, lineIdx)
	if !ok {
		return ScopeBounds{}, false
	}
	sp := specFor(lang)
	reWord := regexp.MustCompile(`\b` + regexp.QuoteMeta(ident) + `\b`)
	for i := bounds.StartLine; i <= bounds.EndLine && i < len(lines); i++ {
		masked := MaskCode(lines[i], tokens[i])
		for _, loc := range reWord.FindAllStringIndex(masked, -1) {
			if i == bounds.StartLine && isFunctionNameAtDecl(sp.id, masked, loc[0]) {
				continue
			}
			if isDecl, kind := IsDeclarationAt(lang, lines, tokens, i, loc[0], ident); isDecl && (kind == DeclLocalBinding || kind == DeclParam) {
				return bounds, true
			}
			if sp.id == "py" {
				// Inside a Python function body, bare `ident = expr` is local unless global/nonlocal.
				trimBefore := strings.TrimSpace(masked[:loc[0]])
				trimAfter := strings.TrimSpace(masked[loc[1]:])
				if i > bounds.StartLine && trimBefore == "" && strings.HasPrefix(trimAfter, "=") && !strings.HasPrefix(trimAfter, "==") {
					return bounds, true
				}
			}
		}
	}
	return ScopeBounds{}, false
}

func isFunctionNameAtDecl(lang, masked string, col int) bool {
	before := strings.TrimSpace(masked[:col])
	w := reLastWord(before)
	return w == "func" || w == "def" || w == "fn" || w == "function"
}

func findEnclosingFuncBounds(lang string, lines []string, tokens []LineTokens, lineIdx int) (ScopeBounds, bool) {
	sp := specFor(lang)
	if sp.id == "py" || sp.id == "rb" {
		start := -1
		fnIndent := 0
		for i := lineIdx; i >= 0; i-- {
			m := MaskCode(lines[i], tokens[i])
			trim := strings.TrimSpace(m)
			if strings.HasPrefix(trim, "def ") || strings.HasPrefix(trim, "async def ") {
				ind := countIndent(lines[i])
				if i == lineIdx || countIndent(lines[lineIdx]) > ind || strings.TrimSpace(lines[lineIdx]) == "" {
					start = i
					fnIndent = ind
					break
				}
			}
		}
		if start < 0 {
			return ScopeBounds{}, false
		}
		end := len(lines) - 1
		for i := start + 1; i < len(lines); i++ {
			if strings.TrimSpace(MaskCode(lines[i], tokens[i])) == "" {
				continue
			}
			if countIndent(lines[i]) <= fnIndent {
				end = i - 1
				break
			}
		}
		return ScopeBounds{StartLine: start, EndLine: end}, true
	}

	// Brace languages: walk backward tracking braces until we find the enclosing func/method `{`
	start := -1
	depth := 0
	for i := lineIdx; i >= 0; i-- {
		m := MaskCode(lines[i], tokens[i])
		closes := strings.Count(m, "}")
		opens := strings.Count(m, "{")
		if i == lineIdx {
			// On cursor line, count opening braces on the line as enclosing if func header is here
			if isFuncHeaderLine(sp.id, m) {
				start = i
				break
			}
		}
		depth += closes - opens
		if depth < 0 && isFuncHeaderLine(sp.id, m) {
			start = i
			break
		}
	}
	if start < 0 {
		return ScopeBounds{}, false
	}
	depth = 0
	end := len(lines) - 1
	sawBrace := false
	for i := start; i < len(lines); i++ {
		m := MaskCode(lines[i], tokens[i])
		for j := 0; j < len(m); j++ {
			if m[j] == '{' {
				depth++
				sawBrace = true
			} else if m[j] == '}' {
				depth--
				if sawBrace && depth <= 0 {
					return ScopeBounds{StartLine: start, EndLine: i}, true
				}
			}
		}
	}
	return ScopeBounds{StartLine: start, EndLine: end}, true
}

func isFuncHeaderLine(lang, masked string) bool {
	trim := strings.TrimSpace(masked)
	switch lang {
	case "go":
		return strings.HasPrefix(trim, "func ") || strings.HasPrefix(trim, "func(")
	case "ts", "js":
		return reTSFunc.MatchString(masked) || reTSVarFunc.MatchString(masked) || strings.Contains(trim, "=> {")
	case "rs":
		return reRsItem.MatchString(masked) && strings.Contains(trim, "fn ")
	case "c", "cpp", "java", "cs":
		return reCFunc.MatchString(masked)
	case "swift":
		return strings.Contains(trim, "func ")
	case "sh":
		return reShFunc.MatchString(masked)
	}
	return false
}

var (
	reHintColonType = regexp.MustCompile(`([A-Za-z_]\w*)\s*:\s*([A-Z][A-Za-z0-9_]*)`)
	reHintNewType   = regexp.MustCompile(`([A-Za-z_]\w*)\s*(?::?=)\s*(?:new\s+|&|New)([A-Z][A-Za-z0-9_]*)`)
	reHintCType     = regexp.MustCompile(`\b([A-Z][A-Za-z0-9_]*)\s*(?:\*|&)?\s+([A-Za-z_]\w*)\b`)
)

// InferReceiverTypes scans [scopeStart, cursorLine] for local type annotations
// or constructor bindings for receiver (e.g. "svc := NewAuthService()" -> "AuthService").
func InferReceiverTypes(lines []string, tokens []LineTokens, scopeStart, cursorLine int, receiver string) []string {
	if receiver == "" || len(lines) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	lo := max(0, scopeStart)
	hi := min(len(lines)-1, cursorLine)
	for i := lo; i <= hi; i++ {
		m := MaskCode(lines[i], tokens[i])
		for _, sub := range reHintColonType.FindAllStringSubmatch(m, -1) {
			if sub[1] == receiver {
				add(sub[2])
			}
		}
		for _, sub := range reHintNewType.FindAllStringSubmatch(m, -1) {
			if sub[1] == receiver {
				add(sub[2])
			}
		}
		for _, sub := range reHintCType.FindAllStringSubmatch(m, -1) {
			if sub[2] == receiver {
				add(sub[1])
			}
		}
	}
	return out
}

func reLastWord(s string) string {
	s = strings.TrimSpace(s)
	end := len(s)
	for end > 0 && !isIdentChar(s[end-1]) {
		return ""
	}
	start := end
	for start > 0 && isIdentChar(s[start-1]) {
		start--
	}
	return s[start:end]
}

func countLeadingIndent(s string) int {
	return countIndent(s)
}
