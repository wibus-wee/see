package staticnav

import (
	"regexp"
	"strings"

	"see/internal/lsp"
)

// LSP SymbolKind values matching VS Code / LSP specification.
const (
	KindFile      = 1
	KindModule    = 2
	KindNamespace = 3
	KindPackage   = 4
	KindClass     = 5
	KindMethod    = 6
	KindProperty  = 7
	KindField     = 8
	KindCtor      = 9
	KindEnum      = 10
	KindInterface = 11
	KindFunction  = 12
	KindVariable  = 13
	KindConstant  = 14
	KindString    = 15
	KindStruct    = 23
)

var (
	reGoFunc      = regexp.MustCompile(`^\s*func\s+(?:\(([^)]+)\)\s+)?([A-Za-z_]\w*)\s*\(`)
	reGoType      = regexp.MustCompile(`^\s*type\s+([A-Za-z_]\w*)\s+(struct|interface|.)`)
	reGoConstVar  = regexp.MustCompile(`^\s*(const|var)\s+([A-Za-z_]\w*)\b`)
	rePyClass     = regexp.MustCompile(`^(\s*)class\s+([A-Za-z_]\w*)\b`)
	rePyDef       = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
	reTSClass     = regexp.MustCompile(`^\s*(?:export\s+(?:default\s+)?)?(?:abstract\s+)?(class|interface|enum|type)\s+([A-Za-z_$][\w$]*)\b`)
	reTSFunc      = regexp.MustCompile(`^\s*(?:export\s+(?:default\s+)?)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*[(<]`)
	reTSVarFunc   = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>)`)
	reTSMethod    = regexp.MustCompile(`^\s+(?:public|private|protected|static|async|readonly|override|\s)*([A-Za-z_$][\w$]*)\s*\([^;]*\)\s*(?::[^{;]+)?\{`)
	reRsItem      = regexp.MustCompile(`^\s*(?:pub(?:\s*\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(fn|struct|enum|trait|mod|type|const|static)\s+([A-Za-z_]\w*)\b`)
	reRsImpl      = regexp.MustCompile(`^\s*impl(?:<[^>]*>)?\s+(?:[A-Za-z_][\w:<>]*\s+for\s+)?([A-Za-z_]\w*)`)
	reCFunc       = regexp.MustCompile(`^\s*(?:static|inline|virtual|extern|constexpr|public|private|protected|override|final|\s)*(?:[A-Za-z_][\w:*&<>\[\]\s]+?)\s+([A-Za-z_~]\w*)\s*\([^;]*\)\s*(?:const\s*)?(?:noexcept\s*)?(?:override\s*)?\{`)
	reCContainer  = regexp.MustCompile(`^\s*(?:template\s*<[^>]*>\s*)?(class|struct|enum(?:\s+class)?|interface|namespace|union)\s+([A-Za-z_]\w*)\b`)
	reSwiftDecl   = regexp.MustCompile(`^\s*(?:public|private|fileprivate|internal|open|static|class|final|override|\s)*(func|class|struct|enum|protocol|extension)\s+([A-Za-z_]\w*)`)
	reRbDef       = regexp.MustCompile(`^(\s*)(?:(class|module)\s+([A-Za-z_][\w:]*)|def\s+(?:self\.)?([A-Za-z_]\w*[?!]?))`)
	reShFunc      = regexp.MustCompile(`^\s*(?:function\s+)?([A-Za-z_]\w*)\s*\(\)\s*\{`)
	reCSSRule     = regexp.MustCompile(`^\s*([.#@]?[A-Za-z_-][A-Za-z0-9_.*#,: >+~()\[\]="-]*?)\s*\{\s*$`)
	reMDHeading   = regexp.MustCompile(`^\s*(#{1,6})\s+(.+?)\s*#*\s*$`)
)

// ExtractSymbols extracts hierarchical outline/breadcrumb symbols strictly in
// process using ScanTokens for cross-line comment/string/fence exclusion.
func ExtractSymbols(path string, lines []string) []lsp.DocumentSymbol {
	lang := DetectLanguage(path)
	if lang == "" {
		return nil
	}
	tokens := ScanTokens(lang, lines)
	if lang == "md" {
		return extractMarkdownSymbols(lines, tokens)
	}
	type braceFrame struct {
		depth      int
		symIdx     int
		braceLevel int
	}
	type indentFrame struct {
		indent int
		symIdx int
	}
	var syms []lsp.DocumentSymbol
	var braceStack []braceFrame
	var indentStack []indentFrame
	braceDepth := 0

	pushBraceSym := func(sym lsp.DocumentSymbol, openBrace bool, indentDelta int) {
		depth := len(braceStack)
		sym.Depth = depth
		idx := len(syms)
		syms = append(syms, sym)
		if openBrace {
			braceStack = append(braceStack, braceFrame{depth: depth, symIdx: idx, braceLevel: braceDepth})
		}
		_ = indentDelta
	}

	isIndentLang := lang == "py" || lang == "rb"

	for li, raw := range lines {
		masked := MaskCode(raw, tokens[li])
		if strings.TrimSpace(masked) == "" {
			continue
		}
		if isIndentLang {
			indent := countIndent(raw)
			for len(indentStack) > 0 && indent <= indentStack[len(indentStack)-1].indent {
				top := indentStack[len(indentStack)-1]
				indentStack = indentStack[:len(indentStack)-1]
				endLine := max(top.symIdx, li-1)
				if endLine >= syms[top.symIdx].Range.Start.Line {
					syms[top.symIdx].Range.End = lsp.Position{Line: endLine, Character: len(lines[endLine])}
				}
			}
			var sym *lsp.DocumentSymbol
			if lang == "py" {
				if m := rePyClass.FindStringSubmatchIndex(masked); m != nil {
					name := raw[m[4]:m[5]]
					sym = &lsp.DocumentSymbol{
						Name: name, Detail: "class", Kind: KindClass, Depth: len(indentStack),
						Position: lsp.Position{Line: li, Character: m[4]},
						Range:    lsp.Range{Start: lsp.Position{Line: li, Character: 0}, End: lsp.Position{Line: li, Character: len(raw)}},
					}
				} else if m := rePyDef.FindStringSubmatchIndex(masked); m != nil {
					name := raw[m[4]:m[5]]
					k := KindFunction
					if len(indentStack) > 0 {
						k = KindMethod
					}
					sym = &lsp.DocumentSymbol{
						Name: name, Detail: "def()", Kind: k, Depth: len(indentStack),
						Position: lsp.Position{Line: li, Character: m[4]},
						Range:    lsp.Range{Start: lsp.Position{Line: li, Character: 0}, End: lsp.Position{Line: li, Character: len(raw)}},
					}
				}
			} else if lang == "rb" {
				if m := reRbDef.FindStringSubmatchIndex(masked); m != nil {
					var name, detail string
					var nameStart, kind int
					if m[4] >= 0 {
						kw := raw[m[4]:m[5]]
						name = raw[m[6]:m[7]]
						nameStart = m[6]
						detail = kw
						kind = KindClass
						if kw == "module" {
							kind = KindModule
						}
					} else if m[8] >= 0 {
						name = raw[m[8]:m[9]]
						nameStart = m[8]
						detail = "def"
						kind = KindFunction
						if len(indentStack) > 0 {
							kind = KindMethod
						}
					}
					if name != "" {
						sym = &lsp.DocumentSymbol{
							Name: name, Detail: detail, Kind: kind, Depth: len(indentStack),
							Position: lsp.Position{Line: li, Character: nameStart},
							Range:    lsp.Range{Start: lsp.Position{Line: li, Character: 0}, End: lsp.Position{Line: li, Character: len(raw)}},
						}
					}
				}
			}
			if sym != nil {
				idx := len(syms)
				syms = append(syms, *sym)
				indentStack = append(indentStack, indentFrame{indent: indent, symIdx: idx})
			}
			continue
		}

		// Brace-based languages
		lineOpenBefore := braceDepth
		var detected *lsp.DocumentSymbol
		switch lang {
		case "go":
			if m := reGoFunc.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[4]:m[5]]
				kind := KindFunction
				display := name
				if m[2] >= 0 {
					kind = KindMethod
					recv := strings.TrimSpace(raw[m[2]:m[3]])
					if fields := strings.Fields(recv); len(fields) > 0 {
						display = "(" + fields[len(fields)-1] + ")." + name
					}
				}
				detected = &lsp.DocumentSymbol{
					Name: display, Detail: "func()", Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reGoType.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				kw := raw[m[4]:m[5]]
				kind := KindClass
				switch kw {
				case "struct":
					kind = KindStruct
				case "interface":
					kind = KindInterface
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[2]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reGoConstVar.FindStringSubmatchIndex(masked); m != nil {
				kw := raw[m[2]:m[3]]
				name := raw[m[4]:m[5]]
				kind := KindVariable
				if kw == "const" {
					kind = KindConstant
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			}
		case "ts", "js":
			if m := reTSClass.FindStringSubmatchIndex(masked); m != nil {
				kw := raw[m[2]:m[3]]
				name := raw[m[4]:m[5]]
				kind := KindClass
				switch kw {
				case "interface":
					kind = KindInterface
				case "enum":
					kind = KindEnum
				case "type":
					kind = KindClass
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reTSFunc.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: "function()", Kind: KindFunction,
					Position: lsp.Position{Line: li, Character: m[2]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reTSVarFunc.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: "=>", Kind: KindFunction,
					Position: lsp.Position{Line: li, Character: m[2]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if len(braceStack) > 0 {
				if m := reTSMethod.FindStringSubmatchIndex(masked); m != nil {
					name := raw[m[2]:m[3]]
					if !isControlKeyword(name) {
						detected = &lsp.DocumentSymbol{
							Name: name, Detail: "()", Kind: KindMethod,
							Position: lsp.Position{Line: li, Character: m[2]},
							Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
						}
					}
				}
			}
		case "rs":
			if m := reRsItem.FindStringSubmatchIndex(masked); m != nil {
				kw, name := raw[m[2]:m[3]], raw[m[4]:m[5]]
				kind := KindFunction
				switch kw {
				case "struct":
					kind = KindStruct
				case "enum":
					kind = KindEnum
				case "trait":
					kind = KindInterface
				case "mod":
					kind = KindModule
				case "const", "static":
					kind = KindConstant
				case "fn":
					if len(braceStack) > 0 {
						kind = KindMethod
					}
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reRsImpl.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				detected = &lsp.DocumentSymbol{
					Name: "impl " + name, Detail: "impl", Kind: KindClass,
					Position: lsp.Position{Line: li, Character: m[2]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			}
		case "c", "cpp", "java", "cs":
			if m := reCContainer.FindStringSubmatchIndex(masked); m != nil {
				kw, name := raw[m[2]:m[3]], raw[m[4]:m[5]]
				kind := KindClass
				switch {
				case strings.HasPrefix(kw, "struct"):
					kind = KindStruct
				case strings.HasPrefix(kw, "enum"):
					kind = KindEnum
				case kw == "interface":
					kind = KindInterface
				case kw == "namespace":
					kind = KindNamespace
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			} else if m := reCFunc.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				if !isControlKeyword(name) {
					kind := KindFunction
					if len(braceStack) > 0 {
						kind = KindMethod
					}
					detected = &lsp.DocumentSymbol{
						Name: name, Detail: "()", Kind: kind,
						Position: lsp.Position{Line: li, Character: m[2]},
						Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
					}
				}
			}
		case "swift":
			if m := reSwiftDecl.FindStringSubmatchIndex(masked); m != nil {
				kw, name := raw[m[2]:m[3]], raw[m[4]:m[5]]
				kind := KindFunction
				switch kw {
				case "class", "extension":
					kind = KindClass
				case "struct":
					kind = KindStruct
				case "enum":
					kind = KindEnum
				case "protocol":
					kind = KindInterface
				case "func":
					if len(braceStack) > 0 {
						kind = KindMethod
					}
				}
				detected = &lsp.DocumentSymbol{
					Name: name, Detail: kw, Kind: kind,
					Position: lsp.Position{Line: li, Character: m[4]},
					Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
				}
			}
		case "sh":
			if m := reShFunc.FindStringSubmatchIndex(masked); m != nil {
				name := raw[m[2]:m[3]]
				if !isControlKeyword(name) {
					detected = &lsp.DocumentSymbol{
						Name: name, Detail: "function", Kind: KindFunction,
						Position: lsp.Position{Line: li, Character: m[2]},
						Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
					}
				}
			}
		case "css":
			if m := reCSSRule.FindStringSubmatchIndex(masked); m != nil {
				sel := strings.TrimSpace(raw[m[2]:m[3]])
				if sel != "" {
					detected = &lsp.DocumentSymbol{
						Name: sel, Detail: "rule", Kind: KindProperty,
						Position: lsp.Position{Line: li, Character: m[2]},
						Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
					}
				}
			}
		}

		// Update brace depth across masked line and close any finished blocks.
		opens := strings.Count(masked, "{")
		closes := strings.Count(masked, "}")
		if detected != nil {
			opensBlock := strings.Contains(masked, "{") && opens > closes
			pushBraceSym(*detected, opensBlock, lineOpenBefore)
		}
		braceDepth += opens - closes
		if braceDepth < 0 {
			braceDepth = 0
		}
		for len(braceStack) > 0 && braceDepth <= braceStack[len(braceStack)-1].braceLevel {
			top := braceStack[len(braceStack)-1]
			braceStack = braceStack[:len(braceStack)-1]
			syms[top.symIdx].Range.End = lsp.Position{Line: li, Character: len(raw)}
		}
	}
	if len(lines) > 0 {
		lastLine := len(lines) - 1
		for _, bf := range braceStack {
			syms[bf.symIdx].Range.End = lsp.Position{Line: lastLine, Character: len(lines[lastLine])}
		}
		for _, inf := range indentStack {
			syms[inf.symIdx].Range.End = lsp.Position{Line: lastLine, Character: len(lines[lastLine])}
		}
	}
	return syms
}

func extractMarkdownSymbols(lines []string, tokens []LineTokens) []lsp.DocumentSymbol {
	var syms []lsp.DocumentSymbol
	type hFrame struct {
		level  int
		symIdx int
	}
	var stack []hFrame
	for li, raw := range lines {
		if len(tokens[li].Spans) > 0 && tokens[li].Spans[0].Kind == TokenFence {
			continue
		}
		masked := MaskCode(raw, tokens[li])
		m := reMDHeading.FindStringSubmatchIndex(masked)
		if m == nil {
			continue
		}
		level := m[3] - m[2]
		title := strings.TrimSpace(raw[m[4]:m[5]])
		if title == "" {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			endLine := max(top.symIdx, li-1)
			if endLine >= syms[top.symIdx].Range.Start.Line {
				syms[top.symIdx].Range.End = lsp.Position{Line: endLine, Character: len(lines[endLine])}
			}
		}
		sym := lsp.DocumentSymbol{
			Name:     title,
			Detail:   raw[m[2]:m[3]],
			Kind:     KindString,
			Depth:    len(stack),
			Position: lsp.Position{Line: li, Character: m[4]},
			Range:    lsp.Range{Start: lsp.Position{Line: li}, End: lsp.Position{Line: li, Character: len(raw)}},
		}
		idx := len(syms)
		syms = append(syms, sym)
		stack = append(stack, hFrame{level: level, symIdx: idx})
	}
	if len(lines) > 0 {
		last := len(lines) - 1
		for _, f := range stack {
			syms[f.symIdx].Range.End = lsp.Position{Line: last, Character: len(lines[last])}
		}
	}
	return syms
}

func countIndent(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			n++
		} else if s[i] == '\t' {
			n += 4
		} else {
			break
		}
	}
	return n
}

func isControlKeyword(s string) bool {
	switch s {
	case "if", "else", "for", "while", "switch", "case", "return", "catch", "try", "do", "sizeof", "typeof":
		return true
	}
	return false
}
