package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"see/internal/workspace"
)

const (
	maxThemeIncludeDepth = 16
	maxThemeImportBytes  = 16 << 20 // 16 MiB total across recursive includes
)

var (
	ErrImportEscapesRoot = errors.New("theme import path escapes allowed directory")
	ErrImportCycle       = errors.New("cyclic theme include detected")
	ErrImportBudget      = errors.New("theme import exceeds size or depth budget")
)

type thirdPartyThemeDoc struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Include     string            `json:"include"`
	Colors      map[string]string `json:"colors"`
	TokenColors []struct {
		Scope    any `json:"scope"`
		Settings struct {
			Foreground string `json:"foreground"`
		} `json:"settings"`
	} `json:"tokenColors"`
}

// ImportThirdPartyTheme loads an external VS Code-style JSON color theme and
// resolves recursive "include" references strictly inside allowedRoot, enforcing
// symlink confinement, cycle detection, depth cap, and total byte budget.
func ImportThirdPartyTheme(srcPath, allowedRoot string) (*CustomTheme, error) {
	if strings.TrimSpace(srcPath) == "" || strings.TrimSpace(allowedRoot) == "" {
		return nil, errors.New("source path and allowed root are required")
	}
	realRoot, err := filepath.EvalSymlinks(allowedRoot)
	if err != nil {
		return nil, err
	}
	visited := map[string]bool{}
	var totalBytes int64
	doc, err := loadThirdPartyDoc(srcPath, realRoot, 0, &totalBytes, visited)
	if err != nil {
		return nil, err
	}

	base := "dark"
	if strings.EqualFold(doc.Type, "light") {
		base = "light"
	}
	name := strings.TrimSpace(doc.Name)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))
	}

	jt := JSONTheme{
		Name:    name,
		Base:    base,
		UI:      map[string]string{},
		Borders: map[string]string{},
		Diff:    map[string]string{},
		Syntax:  map[string]string{},
	}
	mapColor := func(srcKey, dstSection, dstKey string) {
		val, ok := doc.Colors[srcKey]
		if !ok {
			return
		}
		if _, ok := ParseHexColor(val); !ok {
			return
		}
		switch dstSection {
		case "ui":
			jt.UI[dstKey] = val
		case "borders":
			jt.Borders[dstKey] = val
		case "diff":
			jt.Diff[dstKey] = val
		}
	}
	mapColor("editor.background", "ui", "editor")
	mapColor("editor.foreground", "ui", "text")
	mapColor("sideBar.background", "ui", "sidebar")
	mapColor("editorGroupHeader.tabsBackground", "ui", "tabBar")
	mapColor("tab.activeBackground", "ui", "tabActive")
	mapColor("editor.selectionBackground", "ui", "selection")
	mapColor("focusBorder", "ui", "accent")
	mapColor("panel.border", "borders", "separator")
	mapColor("sideBar.border", "borders", "hairline")
	mapColor("diffEditor.insertedTextBackground", "diff", "inserted")
	mapColor("diffEditor.removedTextBackground", "diff", "deleted")

	for _, tc := range doc.TokenColors {
		if _, ok := ParseHexColor(tc.Settings.Foreground); !ok {
			continue
		}
		var scopes []string
		switch s := tc.Scope.(type) {
		case string:
			for _, part := range strings.Split(s, ",") {
				scopes = append(scopes, strings.TrimSpace(part))
			}
		case []any:
			for _, item := range s {
				if str, ok := item.(string); ok {
					scopes = append(scopes, strings.TrimSpace(str))
				}
			}
		}
		for _, sc := range scopes {
			switch {
			case strings.Contains(sc, "comment"):
				jt.Syntax["comment"] = tc.Settings.Foreground
			case strings.Contains(sc, "string"):
				jt.Syntax["string"] = tc.Settings.Foreground
			case strings.Contains(sc, "keyword"):
				jt.Syntax["keyword"] = tc.Settings.Foreground
			case strings.Contains(sc, "entity.name.function"):
				jt.Syntax["function"] = tc.Settings.Foreground
			case strings.Contains(sc, "constant.numeric"):
				jt.Syntax["number"] = tc.Settings.Foreground
			}
		}
	}

	return &CustomTheme{
		ID:   sanitizeThemeSlug(name),
		Path: srcPath,
		Raw:  jt,
	}, nil
}

func loadThirdPartyDoc(p, realRoot string, depth int, totalBytes *int64, visited map[string]bool) (*thirdPartyThemeDoc, error) {
	if depth > maxThemeIncludeDepth {
		return nil, fmt.Errorf("%w: include depth > %d", ErrImportBudget, maxThemeIncludeDepth)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	if !workspace.Within(realRoot, resolved) {
		return nil, fmt.Errorf("%w: %s", ErrImportEscapesRoot, p)
	}
	if visited[resolved] {
		return nil, fmt.Errorf("%w: %s", ErrImportCycle, p)
	}
	visited[resolved] = true

	fi, err := os.Lstat(resolved)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("theme file %q is not a regular file", p)
	}
	*totalBytes += fi.Size()
	if *totalBytes > maxThemeImportBytes {
		return nil, fmt.Errorf("%w: total size exceeds %d bytes", ErrImportBudget, maxThemeImportBytes)
	}

	raw, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}
	clean := stripJSONCommentsAndTrailingCommas(raw)
	var doc thirdPartyThemeDoc
	if err := json.Unmarshal(clean, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", filepath.Base(p), err)
	}
	if doc.Include != "" {
		incPath := doc.Include
		if !filepath.IsAbs(incPath) {
			incPath = filepath.Join(filepath.Dir(resolved), incPath)
		}
		parent, err := loadThirdPartyDoc(incPath, realRoot, depth+1, totalBytes, visited)
		if err != nil {
			return nil, err
		}
		mergedColors := map[string]string{}
		for k, v := range parent.Colors {
			mergedColors[k] = v
		}
		for k, v := range doc.Colors {
			mergedColors[k] = v
		}
		doc.Colors = mergedColors
		if doc.Type == "" {
			doc.Type = parent.Type
		}
		if doc.Name == "" {
			doc.Name = parent.Name
		}
		doc.TokenColors = append(parent.TokenColors, doc.TokenColors...)
	}
	return &doc, nil
}

// stripJSONCommentsAndTrailingCommas converts VS Code JSONC theme files into strict JSON.
func stripJSONCommentsAndTrailingCommas(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(src) {
				i++
				out = append(out, src[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				out = append(out, '\n')
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		out = append(out, c)
	}
	// Strip trailing commas before '}' or ']'.
	res := make([]byte, 0, len(out))
	inString = false
	for i := 0; i < len(out); i++ {
		c := out[i]
		if inString {
			res = append(res, c)
			if c == '\\' && i+1 < len(out) {
				i++
				res = append(res, out[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			res = append(res, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\r' || out[j] == '\n') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		res = append(res, c)
	}
	return res
}
