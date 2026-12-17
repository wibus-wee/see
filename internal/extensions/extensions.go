// Package extensions loads zero-VM declarative extension manifests and
// enforces per-capability, version-and-digest-bound authorization grants.
package extensions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"see/internal/workspace"
)

// Capability names a sensitive capability an extension manifest may request.
type Capability string

const (
	CapExec           Capability = "exec"
	CapOnSave         Capability = "on_save"
	CapWriteWorkspace Capability = "write_workspace"
	CapNetwork        Capability = "network"
	CapSecrets        Capability = "secrets"
)

var validCapabilities = map[Capability]bool{
	CapExec:           true,
	CapOnSave:         true,
	CapWriteWorkspace: true,
	CapNetwork:        true,
	CapSecrets:        true,
}

type ThemeContrib struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type GrammarContrib struct {
	Language   string   `json:"language"`
	Extensions []string `json:"extensions,omitempty"`
	Path       string   `json:"path"`
}

type SnippetContrib struct {
	Language string `json:"language"`
	Prefix   string `json:"prefix"`
	Body     string `json:"body"`
}

type FormatterContrib struct {
	ID         string   `json:"id"`
	Languages  []string `json:"languages,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	Command    []string `json:"command"`
	OnSave     bool     `json:"onSave,omitempty"`
}

type LSPPreset struct {
	Name       string   `json:"name"`
	Languages  []string `json:"languages,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	Command    []string `json:"command"`
}

type FormField struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
}

type FormContrib struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Fields  []FormField `json:"fields"`
	Command string      `json:"command"`
}

type MenuContrib struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Command string `json:"command"`
	Place   string `json:"place,omitempty"` // "palette", "toolbar", "editorContext"
}

type CommandContrib struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Command []string          `json:"command"`
	Env     map[string]string `json:"env,omitempty"`
	OnSave  bool              `json:"onSave,omitempty"`
}

// Manifest declares static contributions and bounded external actions without
// embedding any resident scripting VM.
type Manifest struct {
	ID               string             `json:"id"`
	Version          string             `json:"version"`
	Name             string             `json:"name"`
	Description      string             `json:"description,omitempty"`
	Themes           []ThemeContrib     `json:"themes,omitempty"`
	Grammars         []GrammarContrib   `json:"grammars,omitempty"`
	FileAssociations map[string]string  `json:"fileAssociations,omitempty"`
	Snippets         []SnippetContrib   `json:"snippets,omitempty"`
	Formatters       []FormatterContrib `json:"formatters,omitempty"`
	LSPPresets       []LSPPreset        `json:"lspPresets,omitempty"`
	Forms            []FormContrib      `json:"forms,omitempty"`
	Menus            []MenuContrib      `json:"menus,omitempty"`
	Commands         []CommandContrib   `json:"commands,omitempty"`
	Capabilities     []Capability       `json:"capabilities,omitempty"`
	SecretKeys       []string           `json:"secretKeys,omitempty"`
}

// Extension is a validated declarative extension loaded from disk.
type Extension struct {
	Dir      string
	Manifest Manifest
}

const maxManifestBytes = 2 << 20

// LoadDir scans dir for subdirectories containing manifest.json.
func LoadDir(dir string) ([]*Extension, []error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}
	var out []*Extension
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		extDir := filepath.Join(dir, entry.Name())
		ext, err := LoadExtension(extDir)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.Name(), err))
			continue
		}
		out = append(out, ext)
	}
	slices.SortFunc(out, func(a, b *Extension) int {
		return strings.Compare(a.Manifest.ID, b.Manifest.ID)
	})
	return out, errs
}

// LoadExtension parses and validates a single extension directory.
func LoadExtension(extDir string) (*Extension, error) {
	mPath := filepath.Join(extDir, "manifest.json")
	fi, err := os.Lstat(mPath)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxManifestBytes {
		return nil, errors.New("manifest.json missing, non-regular, or exceeds size budget")
	}
	data, err := os.ReadFile(mPath)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("invalid manifest.json: %w", err)
	}
	if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Version) == "" || strings.TrimSpace(m.Name) == "" {
		return nil, errors.New("manifest requires non-empty id, version, and name")
	}
	if err := validateManifestPaths(extDir, &m); err != nil {
		return nil, err
	}
	for _, c := range m.Capabilities {
		if !validCapabilities[c] {
			return nil, fmt.Errorf("unknown capability %q", c)
		}
	}
	return &Extension{Dir: extDir, Manifest: m}, nil
}

func validateManifestPaths(extDir string, m *Manifest) error {
	realRoot, err := filepath.EvalSymlinks(extDir)
	if err != nil {
		return err
	}
	checkRel := func(rel string) error {
		if strings.TrimSpace(rel) == "" || filepath.IsAbs(rel) {
			return fmt.Errorf("contribution path %q must be relative inside extension directory", rel)
		}
		joined := filepath.Join(extDir, rel)
		resolved, err := filepath.EvalSymlinks(joined)
		if err != nil {
			return err
		}
		if !workspace.Within(realRoot, resolved) {
			return fmt.Errorf("contribution path %q escapes extension root", rel)
		}
		return nil
	}
	for _, th := range m.Themes {
		if err := checkRel(th.Path); err != nil {
			return err
		}
	}
	for _, g := range m.Grammars {
		if err := checkRel(g.Path); err != nil {
			return err
		}
	}
	return nil
}

// EffectiveCapabilities returns the sorted unique set of capabilities implied
// or declared by ext.
func (e *Extension) EffectiveCapabilities() []Capability {
	seen := map[Capability]bool{}
	for _, c := range e.Manifest.Capabilities {
		seen[c] = true
	}
	if len(e.Manifest.Commands) > 0 || len(e.Manifest.Formatters) > 0 || len(e.Manifest.LSPPresets) > 0 {
		seen[CapExec] = true
	}
	for _, cmd := range e.Manifest.Commands {
		if cmd.OnSave {
			seen[CapOnSave] = true
		}
	}
	for _, f := range e.Manifest.Formatters {
		if f.OnSave {
			seen[CapOnSave] = true
		}
	}
	if len(e.Manifest.SecretKeys) > 0 {
		seen[CapSecrets] = true
	}
	out := make([]Capability, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}
