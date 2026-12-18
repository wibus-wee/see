package theme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/atomicfile"
)

// JSONTheme is an external user-editable color theme overriding a built-in
// "dark" or "light" baseline palette.
type JSONTheme struct {
	Name    string            `json:"name"`
	Base    string            `json:"base"` // "dark" or "light"
	UI      map[string]string `json:"ui,omitempty"`
	Borders map[string]string `json:"borders,omitempty"`
	Diff    map[string]string `json:"diff,omitempty"`
	Syntax  map[string]string `json:"syntax,omitempty"`
	ANSI    []string          `json:"ansi,omitempty"`
}

// CustomTheme holds a validated external theme ready to apply to UI and editors.
type CustomTheme struct {
	ID   string
	Path string
	Raw  JSONTheme
}

// ThemeError reports a theme parse or validation failure with exact coordinates.
type ThemeError struct {
	File   string
	Line   int
	Col    int
	Detail string
}

func (e *ThemeError) Error() string {
	if e.File != "" && e.Line > 0 {
		return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Col, e.Detail)
	}
	return e.Detail
}

const maxThemeFileBytes = 2 << 20

// LoadThemeFile reads and validates a JSON theme file at p.
func LoadThemeFile(p string) (*CustomTheme, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxThemeFileBytes {
		return nil, &ThemeError{File: p, Line: 1, Col: 1, Detail: "theme file exceeds 2 MiB limit"}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return ParseThemeBytes(p, data)
}

// ParseThemeBytes parses and validates JSON theme bytes with line:col errors.
func ParseThemeBytes(path string, data []byte) (*CustomTheme, error) {
	var jt JSONTheme
	if err := json.Unmarshal(data, &jt); err != nil {
		line, col := 1, 1
		var synErr *json.SyntaxError
		if errors.As(err, &synErr) {
			line, col = offsetLineCol(data, synErr.Offset)
		} else {
			var typeErr *json.UnmarshalTypeError
			if errors.As(err, &typeErr) {
				line, col = offsetLineCol(data, typeErr.Offset)
			}
		}
		return nil, &ThemeError{File: path, Line: line, Col: col, Detail: err.Error()}
	}
	if jt.Base != "" && jt.Base != "dark" && jt.Base != "light" {
		return nil, &ThemeError{File: path, Line: 1, Col: 1, Detail: fmt.Sprintf("unknown base %q (expected dark or light)", jt.Base)}
	}
	for section, m := range map[string]map[string]string{
		"ui": jt.UI, "borders": jt.Borders, "diff": jt.Diff, "syntax": jt.Syntax,
	} {
		for k, v := range m {
			if _, ok := ParseHexColor(v); !ok {
				line, col := findKeyLineCol(data, k)
				return nil, &ThemeError{File: path, Line: line, Col: col, Detail: fmt.Sprintf("invalid %s.%s color %q", section, k, v)}
			}
		}
	}
	for i, v := range jt.ANSI {
		if v == "" {
			continue
		}
		if _, ok := ParseHexColor(v); !ok {
			return nil, &ThemeError{File: path, Line: 1, Col: 1, Detail: fmt.Sprintf("invalid ansi[%d] color %q", i, v)}
		}
	}
	id := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if jt.Name == "" {
		jt.Name = id
	}
	return &CustomTheme{ID: id, Path: path, Raw: jt}, nil
}

// ListThemes lists valid external JSON themes in themesDir.
func ListThemes(themesDir string) ([]*CustomTheme, []error) {
	if themesDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(themesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}
	var out []*CustomTheme
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		ct, err := LoadThemeFile(filepath.Join(themesDir, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, ct)
	}
	slices.SortFunc(out, func(a, b *CustomTheme) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, errs
}

// ApplyCustom constructs UI, editor, and palette colors by layering custom
// overrides onto the built-in dark or light baseline.
func ApplyCustom(base *ui.Theme, textScale float32, custom *CustomTheme) (*ui.Theme, *editor.Theme, Palette) {
	dark := base.Dark
	if custom != nil && custom.Raw.Base == "dark" {
		dark = true
	} else if custom != nil && custom.Raw.Base == "light" {
		dark = false
	}
	b := *base
	b.Dark = dark
	ut, ed := New(&b, textScale)
	pal := *For(dark)
	if custom == nil {
		return ut, ed, pal
	}

	applyPaletteColor := func(key string, dst *s.Color) {
		if v, ok := custom.Raw.UI[key]; ok {
			if c, ok := ParseHexColor(v); ok {
				*dst = c
			}
		}
		if v, ok := custom.Raw.Borders[key]; ok {
			if c, ok := ParseHexColor(v); ok {
				*dst = c
			}
		}
	}
	applyPaletteColor("editor", &pal.Editor)
	applyPaletteColor("background", &pal.Editor)
	applyPaletteColor("sidebar", &pal.Sidebar)
	applyPaletteColor("toolbar", &pal.Toolbar)
	applyPaletteColor("tabBar", &pal.TabBar)
	applyPaletteColor("tabActive", &pal.TabActive)
	applyPaletteColor("tabHover", &pal.TabHover)
	applyPaletteColor("separator", &pal.Separator)
	applyPaletteColor("hairline", &pal.Hairline)
	applyPaletteColor("text", &pal.Text)
	applyPaletteColor("foreground", &pal.Text)
	applyPaletteColor("muted", &pal.Muted)
	applyPaletteColor("dim", &pal.Dim)
	applyPaletteColor("err", &pal.Err)
	applyPaletteColor("error", &pal.Err)
	applyPaletteColor("warnBg", &pal.WarnBg)
	applyPaletteColor("infoBg", &pal.InfoBg)
	applyPaletteColor("pill", &pal.Pill)
	applyPaletteColor("folder", &pal.Folder)
	applyPaletteColor("link", &pal.Link)
	applyPaletteColor("match", &pal.Match)
	applyPaletteColor("popover", &pal.Popover)
	applyPaletteColor("popoverEdge", &pal.PopoverEdge)
	applyPaletteColor("settings", &pal.Settings)
	applyPaletteColor("settingsCard", &pal.SettingsCard)
	applyPaletteColor("card", &pal.Card)
	applyPaletteColor("selectedRow", &pal.SelectedRow)

	ut.Background = pal.Editor
	ut.Text = pal.Text
	ut.TextMuted = pal.Muted
	ut.Border = pal.Separator
	if v, ok := custom.Raw.UI["selection"]; ok {
		if c, ok := ParseHexColor(v); ok {
			ut.Selection = c
		}
	}
	if v, ok := custom.Raw.UI["accent"]; ok {
		if c, ok := ParseHexColor(v); ok {
			ut.Accent = c
		}
	}

	ed.Background = pal.Editor
	ed.WrapGuide = pal.Editor.Mix(pal.Text, 0.48)
	if v, ok := custom.Raw.Diff["inserted"]; ok {
		if c, ok := ParseHexColor(v); ok {
			ed.Added = c
		}
	}
	if v, ok := custom.Raw.Diff["deleted"]; ok {
		if c, ok := ParseHexColor(v); ok {
			ed.Deleted = c
		}
	}
	if v, ok := custom.Raw.Diff["modified"]; ok {
		if c, ok := ParseHexColor(v); ok {
			ed.Modified = c
		}
	}
	syntaxMap := map[string]editor.TokenKind{
		"keyword":   editor.TokenKeyword,
		"type":      editor.TokenType,
		"function":  editor.TokenFunction,
		"variable":  editor.TokenVariable,
		"property":  editor.TokenProperty,
		"constant":  editor.TokenConstant,
		"number":    editor.TokenNumber,
		"string":    editor.TokenString,
		"escape":    editor.TokenEscape,
		"regexp":    editor.TokenRegexp,
		"comment":   editor.TokenComment,
		"operator":  editor.TokenOperator,
		"tag":       editor.TokenTag,
		"attribute": editor.TokenAttribute,
		"meta":      editor.TokenMeta,
	}
	for k, kind := range syntaxMap {
		if v, ok := custom.Raw.Syntax[k]; ok {
			if c, ok := ParseHexColor(v); ok {
				ed.Tokens[kind].Color = c
			}
		}
	}
	return ut, ed, pal
}

// ForkThemeDraft writes a new starter JSON theme file derived from dark or light
// baseline into themesDir and returns its path.
func ForkThemeDraft(dark bool, name, themesDir string) (string, error) {
	if themesDir == "" {
		return "", errors.New("themes directory unavailable")
	}
	baseName := "light"
	pal := Light
	if dark {
		baseName = "dark"
		pal = Dark
	}
	if strings.TrimSpace(name) == "" {
		name = "custom-" + baseName
	}
	slug := sanitizeThemeSlug(name)
	if err := os.MkdirAll(themesDir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(themesDir, slug+".json")
	for i := 2; ; i++ {
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(themesDir, fmt.Sprintf("%s-%d.json", slug, i))
	}
	jt := JSONTheme{
		Name: name,
		Base: baseName,
		UI: map[string]string{
			"editor":    formatHexColor(pal.Editor),
			"sidebar":   formatHexColor(pal.Sidebar),
			"text":      formatHexColor(pal.Text),
			"tabBar":    formatHexColor(pal.TabBar),
			"tabActive": formatHexColor(pal.TabActive),
		},
		Borders: map[string]string{
			"separator": formatHexColor(pal.Separator),
			"hairline":  formatHexColor(pal.Hairline),
		},
		Diff: map[string]string{
			"inserted": "#2ea04333",
			"deleted":  "#f8514933",
		},
		Syntax: map[string]string{
			"keyword": "#ff7b72",
			"string":  "#a5d6ff",
			"comment": "#8b949e",
		},
	}
	raw, err := json.MarshalIndent(jt, "", "  ")
	if err != nil {
		return "", err
	}
	if err := atomicfile.WriteFilePerm(dst, 0o600, func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	}); err != nil {
		return "", err
	}
	return dst, nil
}

// SaveTheme writes a CustomTheme JSON file into themesDir atomically with 0600 permissions.
func SaveTheme(themesDir string, ct *CustomTheme) (string, error) {
	if themesDir == "" || ct == nil {
		return "", errors.New("themes directory and theme are required")
	}
	if err := os.MkdirAll(themesDir, 0o700); err != nil {
		return "", err
	}
	slug := sanitizeThemeSlug(ct.ID)
	if slug == "" {
		slug = sanitizeThemeSlug(ct.Raw.Name)
	}
	if slug == "" {
		slug = "imported-theme"
	}
	dst := filepath.Join(themesDir, slug+".json")
	raw, err := json.MarshalIndent(ct.Raw, "", "  ")
	if err != nil {
		return "", err
	}
	if err := atomicfile.WriteFilePerm(dst, 0o600, func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	}); err != nil {
		return "", err
	}
	return dst, nil
}

func sanitizeThemeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_', r == ' ':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// ParseHexColor parses #RGB, #RGBA, #RRGGBB, or #RRGGBBAA into s.Color.
func ParseHexColor(raw string) (s.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	switch len(h) {
	case 3, 4:
		r, ok1 := parseHexNibble(h[0])
		g, ok2 := parseHexNibble(h[1])
		b, ok3 := parseHexNibble(h[2])
		if !ok1 || !ok2 || !ok3 {
			return s.Color{}, false
		}
		a := uint8(255)
		if len(h) == 4 {
			var ok4 bool
			a, ok4 = parseHexNibble(h[3])
			if !ok4 {
				return s.Color{}, false
			}
		}
		return s.RGBA(r, g, b, float32(a)/255), true
	case 6, 8:
		r, err1 := strconv.ParseUint(h[0:2], 16, 8)
		g, err2 := strconv.ParseUint(h[2:4], 16, 8)
		b, err3 := strconv.ParseUint(h[4:6], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return s.Color{}, false
		}
		a := float32(1)
		if len(h) == 8 {
			av, err4 := strconv.ParseUint(h[6:8], 16, 8)
			if err4 != nil {
				return s.Color{}, false
			}
			a = float32(av) / 255
		}
		return s.RGBA(uint8(r), uint8(g), uint8(b), a), true
	default:
		return s.Color{}, false
	}
}

func parseHexNibble(c byte) (uint8, bool) {
	v, err := strconv.ParseUint(string([]byte{c}), 16, 8)
	if err != nil {
		return 0, false
	}
	return uint8(v*16 + v), true
}

func formatHexColor(c s.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func offsetLineCol(data []byte, off int64) (int, int) {
	if off < 0 {
		off = 0
	}
	if int(off) > len(data) {
		off = int64(len(data))
	}
	line, col := 1, 1
	for i := 0; i < int(off); i++ {
		if data[i] == '\n' {
			line++
			col = 1
		} else if data[i] != '\r' {
			col++
		}
	}
	return line, col
}

func findKeyLineCol(data []byte, key string) (int, int) {
	needle := []byte(`"` + key + `"`)
	idx := bytes.Index(data, needle)
	if idx < 0 {
		return 1, 1
	}
	return offsetLineCol(data, int64(idx))
}
