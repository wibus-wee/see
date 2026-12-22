package modal

import (
	"maps"
	"slices"

	"see/internal/config"
)

// Store holds cross-editor shared modal state owned by the host app:
// enabled/policy configuration, registers, marks, command/find histories,
// macros, and last search/find/dot repeat state.
type Store struct {
	enabled    bool
	policy     CtrlPolicy
	lastFindOp byte
	lastFindCh rune
	lastSearch string

	cmdHistory  []string
	findHistory []string

	registers   map[string]string
	localMarks  map[string]map[byte]CursorPos // filePath -> 'a'..'z' -> pos
	globalMarks map[string]config.FileMark

	// Macro recording & replay state
	recordingReg byte
	recordBuf    []KeyInput
	macros       map[byte][]KeyInput
	lastMacro    byte
	macroDepth   int
	macroSteps   int

	lastDot []KeyInput
}

// NewStore creates a shared modal state store with initial enabled status and OS Ctrl policy.
func NewStore(enabled bool, goos string, ctrlOverrides map[string]string) *Store {
	return &Store{
		enabled:     enabled,
		policy:      DefaultCtrlPolicy(goos, ctrlOverrides),
		registers:   make(map[string]string),
		localMarks:  make(map[string]map[byte]CursorPos),
		globalMarks: make(map[string]config.FileMark),
		macros:      make(map[byte][]KeyInput),
	}
}

// NewSession creates a per-editor modal Engine session backed by this shared Store.
func (s *Store) NewSession() *Engine {
	if s == nil {
		return nil
	}
	return &Engine{
		Store: s,
		mode:  ModeNormal,
	}
}

// SetEnabled enables or disables modal processing across all sessions sharing this store.
// Disabling immediately aborts any in-progress macro recording or replay counters.
func (s *Store) SetEnabled(enabled bool) {
	if s == nil || s.enabled == enabled {
		return
	}
	s.enabled = enabled
	if !enabled {
		s.recordingReg = 0
		s.recordBuf = nil
		s.macroDepth = 0
		s.macroSteps = 0
	}
}

// SetPolicy updates Ctrl conflict routing for all sessions sharing this store.
func (s *Store) SetPolicy(goos string, overrides map[string]string) {
	if s == nil {
		return
	}
	s.policy = DefaultCtrlPolicy(goos, overrides)
}

// Enabled reports whether modal editing is active.
func (s *Store) Enabled() bool { return s != nil && s.enabled }

// RecordingRegister returns the register currently being recorded (`q<reg>`), or 0 if idle.
func (s *Store) RecordingRegister() byte {
	if s == nil {
		return 0
	}
	return s.recordingReg
}

// Register reads the current text stored in register name (`""`, `"a`, `"0`, `"+`, etc.).
func (s *Store) Register(name string) string {
	if s == nil {
		return ""
	}
	if name == "" {
		name = `"`
	}
	return s.registers[name]
}

// SnapshotState exports cross-session registers, global marks, and histories
// for machine-local state.json persistence (`REQ-CLI-070`).
func (s *Store) SnapshotState() config.ModalPersistedState {
	if s == nil {
		return config.ModalPersistedState{}
	}
	return config.ModalPersistedState{
		Registers:   maps.Clone(s.registers),
		GlobalMarks: maps.Clone(s.globalMarks),
		CmdHistory:  slices.Clone(s.cmdHistory),
		FindHistory: slices.Clone(s.findHistory),
	}
}

// RestoreState imports previously persisted registers, global marks, and histories.
func (s *Store) RestoreState(st *config.ModalPersistedState) {
	if s == nil || st == nil {
		return
	}
	if len(st.Registers) > 0 {
		s.registers = maps.Clone(st.Registers)
	}
	if len(st.GlobalMarks) > 0 {
		s.globalMarks = maps.Clone(st.GlobalMarks)
	}
	s.cmdHistory = slices.Clone(st.CmdHistory)
	s.findHistory = slices.Clone(st.FindHistory)
}
