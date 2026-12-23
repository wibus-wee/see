package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"see/internal/atomicfile"
)

// stateLockTimeout bounds how long State.Save waits to acquire the cross-process
// state.json lock file so a stalled peer never freezes the UI thread.
var stateLockTimeout = 2 * time.Second

// CurrentStateVersion is the schema version of state.json.
const CurrentStateVersion = 1

// ExtensionGrant records the user's explicit capability grant for one extension
// bound to a specific manifest version and normalized command/capability digest.
type ExtensionGrant struct {
	Version      string   `json:"version"`
	Digest       string   `json:"digest"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// ModalPersistedState stores cross-window modal navigation state in state.json
// rather than shareable human configuration.
type ModalPersistedState struct {
	Registers   map[string]string   `json:"registers,omitempty"`
	GlobalMarks map[string]FileMark `json:"globalMarks,omitempty"`
	CmdHistory  []string            `json:"cmdHistory,omitempty"`
	FindHistory []string            `json:"findHistory,omitempty"`
}

// FileMark identifies a saved cursor location in a file for a global mark.
type FileMark struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

// PDFPosition persists the last read page and vertical scroll offset of a PDF.
type PDFPosition struct {
	Page   int     `json:"page"`
	Scroll float32 `json:"scroll,omitempty"`
}

// State holds machine-local operational state, session geometry, workspace
// trust, execution approvals, extension grants, and last launched product
// version. It is persisted to state.json, physically isolated from shareable
// human config.json.
type State struct {
	Version         int                       `json:"version"`
	LastWorkspace   string                    `json:"lastWorkspace,omitempty"`
	Recent          []string                  `json:"recentWorkspaces,omitempty"`
	Pinned          []string                  `json:"pinnedEntries,omitempty"`
	Trusted         []string                  `json:"trustedWorkspaces,omitempty"`
	Workspaces      map[string]Workspace      `json:"workspaceSessions,omitempty"`
	ApprovedRuns    map[string]string         `json:"approvedRuns,omitempty"`
	ApprovedLSP     map[string]string         `json:"approvedLSP,omitempty"`
	ExtensionGrants map[string]ExtensionGrant `json:"extensionGrants,omitempty"`
	TermEnvConsent  map[string]string         `json:"termEnvConsent,omitempty"`
	ModalState      *ModalPersistedState      `json:"modalState,omitempty"`
	LastVersion     string                    `json:"lastVersion,omitempty"`
	PDFPositions    map[string]PDFPosition    `json:"pdfPositions,omitempty"`

	path       string
	base       *stateSnapshot
	tombstones stateTombstones
	onMerged   func()
}

// StatePath returns the machine state file path alongside configPath, or "".
func StatePath(configPath string) string {
	if configPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath), "state.json")
}

// StateLockPath returns the cross-process lock file paired with statePath, or "".
func StateLockPath(statePath string) string {
	if statePath == "" {
		return ""
	}
	return statePath + ".lock"
}

// LoadState reads state.json from p. A missing file returns an empty State.
func LoadState(p string) (*State, error) {
	s := &State{Version: CurrentStateVersion, path: p, base: &stateSnapshot{}}
	if p == "" {
		return s, nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return &State{Version: CurrentStateVersion, path: p, base: &stateSnapshot{}}, err
	}
	if s.Version == 0 {
		s.Version = CurrentStateVersion
	}
	s.path = p
	s.base = snapshotFromState(s)
	return s, nil
}

// Save acquires an exclusive cross-process file lock, reads the latest
// state.json from disk, merges local deltas and deletion tombstones, and writes
// state.json atomically with 0600 permissions.
func (s *State) Save() error {
	if s == nil || s.path == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), stateLockTimeout)
	defer cancel()
	lock, err := acquireStateLock(ctx, StateLockPath(s.path))
	if err != nil {
		return err
	}
	defer lock.Unlock()

	disk, err := loadStateDisk(s.path)
	if err != nil {
		return err
	}
	local := snapshotFromState(s)
	merged := mergeSnapshots(s.base, local, snapshotFromState(disk), s.tombstones)

	out := &State{Version: CurrentStateVersion}
	out.applySnapshot(merged)
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	if err := atomicfile.WriteFilePerm(s.path, 0o600, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}); err != nil {
		return err
	}
	s.applySnapshot(merged)
	s.base = snapshotFromState(s)
	s.tombstones.reset()
	if s.onMerged != nil {
		s.onMerged()
	}
	return nil
}

// loadStateDisk reads state.json while the state lock is held. A missing file
// or malformed JSON falls back to an empty State so Save can heal it; OS read
// errors other than ENOENT are returned.
func loadStateDisk(p string) (*State, error) {
	disk := &State{Version: CurrentStateVersion, path: p}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return disk, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, disk); err != nil {
		return &State{Version: CurrentStateVersion, path: p}, nil
	}
	if disk.Version == 0 {
		disk.Version = CurrentStateVersion
	}
	return disk, nil
}

// MergeExternal reloads state.json from path (or s.path when empty) and merges
// non-conflicting external updates into s while preserving unsaved local deltas
// for the next Save().
func (s *State) MergeExternal(path string) (StateMergeResult, error) {
	if s == nil {
		return StateMergeResult{}, nil
	}
	if path == "" {
		path = s.path
	}
	if path == "" {
		return StateMergeResult{}, nil
	}
	disk, err := LoadState(path)
	if err != nil {
		return StateMergeResult{}, err
	}
	diskSnap := snapshotFromState(disk)
	if s.base != nil && reflect.DeepEqual(diskSnap, s.base) {
		return StateMergeResult{}, nil
	}
	prevSnap := snapshotFromState(s)
	merged := mergeSnapshots(s.base, prevSnap, diskSnap, s.tombstones)
	s.applySnapshot(merged)
	s.base = diskSnap
	res := StateMergeResult{
		Changed:        !reflect.DeepEqual(prevSnap, merged),
		TrustedChanged: !slices.Equal(prevSnap.Trusted, merged.Trusted),
		RecentChanged:  !slices.Equal(prevSnap.Recent, merged.Recent),
		ModalChanged:   !reflect.DeepEqual(prevSnap.ModalState, merged.ModalState),
	}
	if s.onMerged != nil {
		s.onMerged()
	}
	return res, nil
}

// ReloadStateExternal merges external state.json updates into c's attached
// machine state and synchronizes Config's mirror fields.
func (c *Config) ReloadStateExternal(path string) (StateMergeResult, error) {
	if c == nil {
		return StateMergeResult{}, nil
	}
	st := c.ensureState()
	if path == "" {
		path = st.path
	}
	res, err := st.MergeExternal(path)
	if err != nil {
		return StateMergeResult{}, err
	}
	c.syncFromState()
	return res, nil
}

func (s *State) SetPath(p string) {
	if s != nil {
		if s.path != p {
			s.base = &stateSnapshot{}
		}
		s.path = p
	}
}

func (s *State) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// ensureState returns the attached machine state, synchronizing Config's
// mirror fields when initializing lazily.
func (c *Config) ensureState() *State {
	if c.state == nil {
		c.state = &State{
			Version: CurrentStateVersion,
			path:    StatePath(c.path),
			base:    &stateSnapshot{},
		}
	}
	c.state.onMerged = c.syncFromState
	c.syncToState()
	return c.state
}

// State returns the machine-local state associated with this configuration.
func (c *Config) State() *State {
	return c.ensureState()
}

func (c *Config) syncToState() {
	if c.state == nil {
		return
	}
	c.state.LastWorkspace = c.LastWorkspace
	c.state.Recent = c.Recent
	c.state.Trusted = c.Trusted
	c.state.Workspaces = c.Workspaces
	c.state.path = StatePath(c.path)
}

func (c *Config) syncFromState() {
	if c.state == nil {
		return
	}
	c.LastWorkspace = c.state.LastWorkspace
	c.Recent = c.state.Recent
	c.Trusted = c.state.Trusted
	c.Workspaces = c.state.Workspaces
}

// stateOnlyJSONKeys are persisted exclusively in state.json and stripped during
// human config export/import.
var stateOnlyJSONKeys = map[string]bool{
	"lastWorkspace":     true,
	"recentWorkspaces":  true,
	"trustedWorkspaces": true,
	"workspaceSessions": true,
	"pinnedEntries":     true,
	"approvedRuns":      true,
	"approvedLSP":       true,
	"extensionGrants":   true,
	"termEnvConsent":    true,
	"modalState":        true,
	"lastVersion":       true,
	"onboardingDone":    true,
	"pdfPositions":      true,
}

func isForbiddenImportKey(k string) bool {
	if stateOnlyJSONKeys[k] {
		return true
	}
	lk := strings.ToLower(k)
	return strings.Contains(lk, "trust") || strings.Contains(lk, "approv") || strings.Contains(lk, "grant")
}

// ExportConfig writes only shareable human preferences to dstPath with 0600
// permissions. Machine state, trust records, approvals, and sessions are never exported.
func (c *Config) ExportConfig(dstPath string) error {
	if strings.TrimSpace(dstPath) == "" {
		return errors.New("destination path is empty")
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	return atomicfile.WriteFilePerm(dstPath, 0o600, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// ImportConfig validates and imports human configuration from srcPath into
// c.Path(), automatically backing up the previous config.json to config.json.bak
// (0600) and stripping any state, trust, or approval fields. Existing machine
// state in state.json is preserved intact.
func (c *Config) ImportConfig(srcPath string) (imported *Config, stripped []string, err error) {
	if strings.TrimSpace(srcPath) == "" {
		return nil, nil, errors.New("import path is empty")
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return nil, nil, fmt.Errorf("invalid configuration JSON: %w", err)
	}
	for k := range raw {
		if isForbiddenImportKey(k) {
			stripped = append(stripped, k)
			delete(raw, k)
		}
	}
	slices.Sort(stripped)
	clean, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, nil, err
	}

	target := c.path
	if target != "" {
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, nil, err
		}
		if prev, err := os.ReadFile(target); err == nil {
			if err := atomicfile.WriteFilePerm(target+".bak", 0o600, func(w io.Writer) error {
				_, err := w.Write(prev)
				return err
			}); err != nil {
				return nil, nil, fmt.Errorf("backup existing config: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return nil, nil, err
		}
		if err := atomicfile.WriteFilePerm(target, 0o600, func(w io.Writer) error {
			_, err := w.Write(clean)
			return err
		}); err != nil {
			return nil, nil, err
		}
	}

	// Preserve existing machine state untouched while loading imported preferences.
	curState := c.ensureState()
	next := &Config{path: target, HiddenNames: ".DS_Store", onRecent: c.onRecent}
	betaChanged := next.decode(clean)
	next.state = curState
	next.state.onMerged = next.syncFromState
	next.syncFromState()
	if migrated := next.migrateBeta(); migrated || betaChanged {
		if err := next.Save(); err != nil {
			return nil, stripped, err
		}
	} else if target != "" {
		if err := next.Save(); err != nil {
			return nil, stripped, err
		}
	}
	return next, stripped, nil
}

// ReplacePreferences replaces user preferences from next while preserving
// machine state, onRecent hooks, and search queries from c.
func (c *Config) ReplacePreferences(next *Config) {
	if c == nil || next == nil {
		return
	}
	st := c.ensureState()
	hook := c.onRecent
	hooks := c.recentHooks
	savedQueries := c.SavedFindQueries
	*c = *next
	c.onRecent = hook
	c.recentHooks = hooks
	c.state = st
	c.state.onMerged = c.syncFromState
	if len(c.SavedFindQueries) == 0 && len(savedQueries) > 0 {
		c.SavedFindQueries = savedQueries
	}
	c.syncFromState()
}

// ResetPreferences restores default human preferences while keeping machine
// state (trust, recent folders, approvals) intact.
func (c *Config) ResetPreferences() {
	def := Load("")
	def.SetPath(c.path)
	def.SavedFindQueries = c.SavedFindQueries
	c.ReplacePreferences(def)
}
