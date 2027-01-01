package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"see/internal/workspace"
)

// EditorConfig files are untrusted repository content: lookups are bounded in
// bytes, time and depth so a large or pathological file cannot stall an open
// document.
const (
	editorConfigFileName        = ".editorconfig"
	editorConfigMaxFileSize     = 128 << 10
	editorConfigMaxTotalBytes   = 512 << 10
	editorConfigMaxSections     = 512
	editorConfigMaxPatternBytes = 4096
	editorConfigMaxDepth        = 64
	// The timeout includes filesystem reads and is wall-clock, so it must leave
	// room for a slow or loaded disk: a 100ms budget dropped valid .editorconfig
	// files on CI runners. Parsing is already bounded by the byte, section and
	// depth caps above; this only stops pathological regex work.
	editorConfigTimeout = 2 * time.Second
)

// editorConfigProps is the subset of EditorConfig properties See applies.
// indentSizeTab records indent_size = tab, which takes tab_width when set.
type editorConfigProps struct {
	indentStyle   string // "", "space" or "tab"
	indentSize    int    // >0 when numeric
	indentSizeTab bool
	tabWidth      int
	maxLineLength int // -1 for off, 0 when unset
}

func (p *editorConfigProps) apply(o editorConfigProps) {
	if o.indentStyle != "" {
		p.indentStyle = o.indentStyle
	}
	if o.indentSize > 0 || o.indentSizeTab {
		p.indentSize, p.indentSizeTab = o.indentSize, o.indentSizeTab
	}
	if o.tabWidth > 0 {
		p.tabWidth = o.tabWidth
	}
	if o.maxLineLength != 0 {
		p.maxLineLength = o.maxLineLength
	}
}

// fillUnset merges the properties of a farther .editorconfig under the fields
// a nearer file already set.
func (p *editorConfigProps) fillUnset(o editorConfigProps) {
	if p.indentStyle == "" {
		p.indentStyle = o.indentStyle
	}
	if p.indentSize == 0 && !p.indentSizeTab {
		p.indentSize, p.indentSizeTab = o.indentSize, o.indentSizeTab
	}
	if p.tabWidth == 0 {
		p.tabWidth = o.tabWidth
	}
	if p.maxLineLength == 0 {
		p.maxLineLength = o.maxLineLength
	}
}

type editorConfigOptions struct {
	MaxFileSize   int64
	MaxTotalBytes int64
	Timeout       time.Duration
	Now           func() time.Time // nil uses time.Now; tests inject a clock
}

type editorConfigBudget struct {
	now      func() time.Time
	deadline time.Time
	maxTotal int64
	total    int64
	limited  bool
}

func newEditorConfigBudget(opts editorConfigOptions) *editorConfigBudget {
	if opts.MaxTotalBytes <= 0 {
		opts.MaxTotalBytes = editorConfigMaxTotalBytes
	}
	if opts.Timeout <= 0 {
		opts.Timeout = editorConfigTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	now := opts.Now()
	return &editorConfigBudget{now: opts.Now, deadline: now.Add(opts.Timeout), maxTotal: opts.MaxTotalBytes}
}

func (b *editorConfigBudget) timeout() bool {
	if b.limited {
		return true
	}
	if b.now().After(b.deadline) {
		b.limited = true
		return true
	}
	return false
}

type editorConfigSection struct {
	pattern *regexp.Regexp
	props   editorConfigProps
}

type editorConfigFile struct {
	root     bool
	sections []editorConfigSection
}

// parseEditorConfig parses an .editorconfig file, ignoring lines and keys it
// does not apply. A malformed section pattern skips only that section.
func parseEditorConfig(data []byte, budget *editorConfigBudget) editorConfigFile {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	var out editorConfigFile
	inSection := false
	section := -1
	for len(data) > 0 {
		if budget != nil && budget.timeout() {
			break
		}
		raw := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			raw, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		line := strings.TrimSpace(strings.TrimSuffix(string(raw), "\r"))
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			pattern := line[1 : len(line)-1]
			re, ok := compileEditorConfigGlob(pattern)
			if !ok {
				inSection, section = false, -1
				continue
			}
			if len(out.sections) >= editorConfigMaxSections {
				if budget != nil {
					budget.limited = true
				}
				break
			}
			out.sections = append(out.sections, editorConfigSection{pattern: re})
			inSection, section = true, len(out.sections)-1
			continue
		}
		key, value, ok := splitEditorConfigProperty(line)
		if !ok {
			continue
		}
		if !inSection {
			if key == "root" {
				out.root = value == "true"
			}
			continue
		}
		if section >= 0 {
			applyEditorConfigProperty(&out.sections[section].props, key, value)
		}
	}
	return out
}

func splitEditorConfigProperty(line string) (string, string, bool) {
	at := strings.IndexAny(line, "=:")
	if at < 0 {
		return "", "", false
	}
	key := strings.ToLower(strings.TrimSpace(line[:at]))
	value := strings.ToLower(strings.TrimSpace(line[at+1:]))
	if key == "" {
		return "", "", false
	}
	return key, value, true
}

func applyEditorConfigProperty(props *editorConfigProps, key, value string) {
	switch key {
	case "indent_style":
		if value == "space" || value == "tab" {
			props.indentStyle = value
		}
	case "indent_size":
		if value == "tab" {
			props.indentSize, props.indentSizeTab = 0, true
		} else if n, ok := positiveInt(value); ok {
			props.indentSize, props.indentSizeTab = n, false
		}
	case "tab_width":
		if n, ok := positiveInt(value); ok {
			props.tabWidth = n
		}
	case "max_line_length":
		if value == "off" {
			props.maxLineLength = -1
		} else if n, ok := positiveInt(value); ok {
			props.maxLineLength = n
		}
	}
}

func positiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// propsFor returns the properties that apply to rel, a slash path relative to
// the directory that holds the parsed file. Later matching sections override
// earlier ones property by property.
func (f editorConfigFile) propsFor(rel string, budget *editorConfigBudget) editorConfigProps {
	var out editorConfigProps
	for _, section := range f.sections {
		if budget != nil && budget.timeout() {
			break
		}
		if section.pattern != nil && section.pattern.MatchString(rel) {
			out.apply(section.props)
		}
	}
	return out
}

func compileEditorConfigGlob(pattern string) (*regexp.Regexp, bool) {
	if pattern == "" || len(pattern) > editorConfigMaxPatternBytes {
		return nil, false
	}
	anchored := strings.HasPrefix(pattern, "/")
	if anchored {
		pattern = pattern[1:]
	}
	anyDepth := !anchored && !strings.Contains(pattern, "/")
	body, ok := editorConfigGlobRegexp(pattern)
	if !ok {
		return nil, false
	}
	prefix := "^"
	if anyDepth {
		prefix = "^(?:.*/)?"
	}
	re, err := regexp.Compile(prefix + body + "$")
	if err != nil {
		return nil, false
	}
	return re, true
}

func editorConfigGlobRegexp(pattern string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '*':
			j := i
			for j < len(pattern) && pattern[j] == '*' {
				j++
			}
			if j-i > 1 {
				if j < len(pattern) && pattern[j] == '/' {
					b.WriteString("(?:.*/)?")
					i = j + 1
				} else {
					b.WriteString(".*")
					i = j
				}
			} else {
				b.WriteString("[^/]*")
				i++
			}
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			re, next, ok := editorConfigClassRegexp(pattern, i)
			if !ok {
				b.WriteString("\\[")
				i++
				continue
			}
			b.WriteString(re)
			i = next
		case '{':
			end, ok := matchingBrace(pattern, i)
			if !ok {
				b.WriteString("\\{")
				i++
				continue
			}
			inner := pattern[i+1 : end]
			if parts, ok := braceAlternatives(inner); ok {
				b.WriteString("(?:")
				for k, part := range parts {
					if k > 0 {
						b.WriteByte('|')
					}
					sub, ok := editorConfigGlobRegexp(part)
					if !ok {
						return "", false
					}
					b.WriteString(sub)
				}
				b.WriteString(")")
				i = end + 1
				continue
			}
			if alt, ok := numericRangeRegexp(inner); ok {
				b.WriteString(alt)
				i = end + 1
				continue
			}
			b.WriteString("\\{" + regexp.QuoteMeta(inner) + "\\}")
			i = end + 1
		default:
			b.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
			i++
		}
	}
	return b.String(), true
}

func editorConfigClassRegexp(pattern string, start int) (string, int, bool) {
	j := start + 1
	neg := false
	if j < len(pattern) && (pattern[j] == '!' || pattern[j] == '^') {
		neg = true
		j++
	}
	from := j
	for j < len(pattern) && pattern[j] != ']' {
		j++
	}
	if j >= len(pattern) || j == from {
		return "", 0, false
	}
	var b strings.Builder
	b.WriteByte('[')
	if neg {
		b.WriteByte('^')
	}
	for k := from; k < j; k++ {
		ch := pattern[k]
		if ch == '\\' || ch == '[' || ch == '^' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
	}
	b.WriteByte(']')
	return b.String(), j + 1, true
}

func matchingBrace(pattern string, start int) (int, bool) {
	depth := 0
	inClass := false
	for i := start; i < len(pattern); i++ {
		switch pattern[i] {
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '\\':
			i++
		case '{':
			if !inClass {
				depth++
			}
		case '}':
			if !inClass {
				depth--
				if depth == 0 {
					return i, true
				}
			}
		}
	}
	return 0, false
}

func braceAlternatives(inner string) ([]string, bool) {
	var parts []string
	start, depth, inClass := 0, 0, false
	hasComma := false
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '\\':
			i++
		case '{':
			if !inClass {
				depth++
			}
		case '}':
			if !inClass {
				depth--
			}
		case ',':
			if depth == 0 && !inClass {
				hasComma = true
				parts = append(parts, inner[start:i])
				start = i + 1
			}
		}
	}
	if !hasComma {
		return nil, false
	}
	parts = append(parts, inner[start:])
	return parts, true
}

func numericRangeRegexp(inner string) (string, bool) {
	lo, hi, ok := strings.Cut(inner, "..")
	if !ok {
		return "", false
	}
	a, errA := strconv.Atoi(lo)
	b, errB := strconv.Atoi(hi)
	if errA != nil || errB != nil || b < a || b-a > 1000 {
		return "", false
	}
	var out strings.Builder
	out.WriteString("(?:")
	for n := a; n <= b; n++ {
		if n > a {
			out.WriteByte('|')
		}
		out.WriteString(strconv.Itoa(n))
	}
	out.WriteByte(')')
	return out.String(), true
}

type editorConfigLookup struct {
	props   editorConfigProps
	limited bool
}

// lookupEditorConfig resolves the EditorConfig properties of file by walking
// up from its directory to boundary, inclusive. It stops early at a file with
// root = true, and never reads above boundary, which the caller sets to the
// workspace root (or the file's own directory for a folderless window).
func lookupEditorConfig(file, boundary string, opts editorConfigOptions) editorConfigLookup {
	if opts.MaxFileSize <= 0 {
		opts.MaxFileSize = editorConfigMaxFileSize
	}
	budget := newEditorConfigBudget(opts)
	var result editorConfigLookup
	dir := filepath.Clean(filepath.Dir(file))
	boundary = filepath.Clean(boundary)
	if boundary == "" || !workspace.Within(boundary, dir) {
		return result
	}
	realBoundary, err := filepath.EvalSymlinks(boundary)
	if err != nil {
		realBoundary = boundary
	}
	realBoundary = workspace.StripWindowsExtendedPrefix(realBoundary)
	var files []editorConfigProps
	for depth := 0; ; depth++ {
		if depth >= editorConfigMaxDepth || budget.timeout() {
			budget.limited = true
			break
		}
		path := filepath.Join(dir, editorConfigFileName)
		if data, ok := readEditorConfigFile(path, realBoundary, opts.MaxFileSize, budget); ok {
			parsed := parseEditorConfig(data, budget)
			files = append(files, parsed.propsFor(editorConfigRelPath(dir, file), budget))
			if parsed.root {
				break
			}
		}
		if dir == boundary {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir || !workspace.Within(boundary, parent) {
			break
		}
		dir = parent
	}
	for _, props := range files {
		result.props.fillUnset(props)
	}
	result.limited = budget.limited
	return result
}

func editorConfigRelPath(dir, file string) string {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return filepath.ToSlash(filepath.Base(file))
	}
	return filepath.ToSlash(rel)
}

func readEditorConfigFile(path, realBoundary string, maxFileSize int64, budget *editorConfigBudget) ([]byte, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return nil, false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !workspace.Within(realBoundary, workspace.StripWindowsExtendedPrefix(resolved)) {
		return nil, false
	}
	if fi.Size() > maxFileSize || budget.total+fi.Size() > budget.maxTotal {
		budget.limited = true
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, false
	}
	if int64(len(data)) > maxFileSize || budget.total+int64(len(data)) > budget.maxTotal {
		budget.limited = true
		return nil, false
	}
	budget.total += int64(len(data))
	return data, true
}
