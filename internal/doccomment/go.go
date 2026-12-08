package doccomment

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

func goDirective(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(strings.TrimLeft(raw, "/!")))
	for _, prefix := range []string{"go:", "nolint", "lint:", "+build", "export ", "line ", "#region", "#endregion", "region", "endregion"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func (s source) goBlocks(text string) []Block {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "", text, parser.ParseComments|parser.SkipObjectResolution)
	if file == nil {
		return nil
	}
	var blocks []Block
	appendDoc := func(doc *ast.CommentGroup) {
		if doc == nil {
			return
		}
		first, last := -1, -1
		var lines []Line
		flush := func() {
			if len(lines) > 0 {
				blocks = append(blocks, s.block(first, last, lines))
			}
			first, last, lines = -1, -1, nil
		}
		for _, comment := range doc.List {
			pos := fset.PositionFor(comment.Pos(), false)
			i := pos.Line - 1
			raw := s.lines[i]
			if pos.Column-1 != indent(raw) {
				flush()
				continue
			}
			raw = raw[pos.Column-1:]
			if strings.HasPrefix(raw, "//") {
				if i != last+1 {
					flush()
				}
				if first < 0 {
					first = i
				}
				last = i
				if !goDirective(raw) {
					marker := matchingMarker(raw, lineMarkers[:])
					if marker == "" {
						marker = "//"
					}
					lines = append(lines, s.line(i, lineBody(raw, marker)))
				}
				continue
			}
			flush()
			if strings.HasPrefix(raw, "/**/") {
				continue
			}
			marker := "/*"
			if explicit := matchingMarker(raw, blockMarkers[:]); explicit != "" {
				marker = explicit
			}
			if block, _, ok := s.blockComment(i, marker); ok {
				blocks = append(blocks, block)
			}
		}
		flush()
	}
	appendDoc(file.Doc)
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			appendDoc(decl.Doc)
		case *ast.GenDecl:
			if !isCgoImport(decl) {
				appendDoc(decl.Doc)
			}
		}
	}
	return blocks
}

func isCgoImport(decl *ast.GenDecl) bool {
	if decl.Tok != token.IMPORT || decl.Lparen.IsValid() || len(decl.Specs) != 1 {
		return false
	}
	spec, ok := decl.Specs[0].(*ast.ImportSpec)
	return ok && spec.Path != nil && (spec.Path.Value == `"C"` || spec.Path.Value == "`C`")
}
