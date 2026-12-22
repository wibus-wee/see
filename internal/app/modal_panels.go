package app

import (
	"runtime"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/modal"
)

// modalState holds the headless modal editing engine and last physical key
// event metadata needed to correlate KeyDown and Text events.
type modalState struct {
	engine          *modal.Engine
	lastPhysicalHID uint16
	lastShift       bool
}

// ensureModalEngine initializes the app's headless modal state machine on
// first access and restores cross-session machine state from state.json.
func (a *App) ensureModalEngine() *modal.Engine {
	if a.modal.engine == nil {
		enabled := a.cfg != nil && a.cfg.ModalEnabled
		var policy map[string]string
		if a.cfg != nil {
			policy = a.cfg.ModalCtrlPolicy
		}
		eng := modal.NewEngine(enabled, runtime.GOOS, policy)
		if a.cfg != nil && a.cfg.State() != nil && a.cfg.State().ModalState != nil {
			eng.RestoreState(a.cfg.State().ModalState)
		}
		a.modal.engine = eng
	}
	return a.modal.engine
}

func (a *App) syncModalConfig() {
	if a.modal.engine == nil || a.cfg == nil {
		return
	}
	a.modal.engine.SetEnabled(a.cfg.ModalEnabled)
	a.modal.engine.SetPolicy(runtime.GOOS, a.cfg.ModalCtrlPolicy)
}

func (a *App) persistModalState() {
	if a.modal.engine == nil || a.cfg == nil || a.cfg.State() == nil {
		return
	}
	snap := a.modal.engine.SnapshotState()
	a.cfg.State().ModalState = &snap
	a.saveConfigSoon()
}

type editorModalAdapter struct {
	d  *doc
	st *editor.State
}

func (b editorModalAdapter) Path() string {
	if b.d == nil {
		return ""
	}
	return b.d.path
}
func (b editorModalAdapter) Text() string {
	if b.d == nil || b.d.buf == nil {
		return ""
	}
	return b.d.buf.String()
}
func (b editorModalAdapter) ByteLen() int {
	if b.d == nil || b.d.buf == nil {
		return 0
	}
	return b.d.buf.Len()
}
func (b editorModalAdapter) LineCount() int {
	if b.d == nil || b.d.buf == nil {
		return 1
	}
	return b.d.buf.LineCount()
}
func (b editorModalAdapter) LineText(line int) string {
	if b.d == nil || b.d.buf == nil || line < 0 || line >= b.d.buf.LineCount() {
		return ""
	}
	return b.d.buf.Line(line)
}
func (b editorModalAdapter) LineStartOffset(line int) int {
	if b.d == nil || b.d.buf == nil || line <= 0 {
		return 0
	}
	if line >= b.d.buf.LineCount() {
		return b.d.buf.Len()
	}
	return b.d.buf.Offset(editor.Pos{Line: line, Col: 0})
}
func (b editorModalAdapter) OffsetOf(pos modal.CursorPos) int {
	if b.d == nil || b.d.buf == nil {
		return 0
	}
	return b.d.buf.Offset(editor.Pos{Line: pos.Line, Col: pos.Col})
}
func (b editorModalAdapter) PosOf(offset int) modal.CursorPos {
	if b.d == nil || b.d.buf == nil {
		return modal.CursorPos{}
	}
	p := b.d.buf.Pos(offset)
	return modal.CursorPos{Line: p.Line, Col: p.Col}
}
func (b editorModalAdapter) CursorOffset() int {
	if b.st == nil {
		return 0
	}
	return b.st.Cursor()
}
func (b editorModalAdapter) SetCursorOffset(off int) {
	if b.st == nil || b.d == nil || b.d.buf == nil {
		return
	}
	p := b.d.buf.Pos(off)
	b.st.GoTo(p)
}
func (b editorModalAdapter) Selection() (int, int) {
	if b.st == nil {
		return 0, 0
	}
	sel := b.st.Selection()
	return sel.Anchor, sel.Head
}
func (b editorModalAdapter) SetSelection(start, end int) {
	if b.st == nil {
		return
	}
	b.st.Select(start, end)
}
func (b editorModalAdapter) ReplaceRange(start, end int, text string) {
	if b.d == nil || b.d.buf == nil {
		return
	}
	b.d.buf.Edit(editor.Edit{Start: start, End: end, Text: text})
}

func (a *App) attachModalToEditor(_ *group, _ *doc, st *editor.State) {
	if st == nil {
		return
	}
	if a.cfg == nil || !a.cfg.ModalEnabled {
		st.NoInputMethod = false
		st.CursorShape = editor.CursorBar
		return
	}
	eng := a.ensureModalEngine()
	eng.SetEnabled(true)
	a.syncModalVisualState(eng, st)
}

func (a *App) modalEditorInput(g *group, d *doc, st *editor.State, ev editor.InputEvent) bool {
	if a.cfg == nil || !a.cfg.ModalEnabled || st == nil || d == nil {
		return false
	}
	eng := a.ensureModalEngine()
	if !eng.Enabled() {
		return false
	}
	switch ev.Kind {
	case editor.InputKeyDown:
		a.modal.lastPhysicalHID = uint16(ev.Code)
		a.modal.lastShift = ev.Mods&ui.Shift != 0
		if ev.Mods&ui.Cmd != 0 {
			return false
		}
		in, isKey := translateEditorKeyDown(ev)
		if !isKey {
			return false
		}
		res := eng.HandleKey(in, editorModalAdapter{d: d, st: st})
		a.applyModalResult(g, d, st, eng, res)
		return res.Consumed
	case editor.InputText:
		if ev.Text == "" {
			return false
		}
		if (eng.Mode() == modal.ModeInsert || eng.Mode() == modal.ModeReplace) && utf8.RuneCountInString(ev.Text) > 1 {
			return false
		}
		r, _ := utf8.DecodeRuneInString(ev.Text)
		in := modal.KeyInput{
			Rune:        r,
			PhysicalHID: a.modal.lastPhysicalHID,
			Shift:       a.modal.lastShift,
		}
		res := eng.HandleKey(in, editorModalAdapter{d: d, st: st})
		a.applyModalResult(g, d, st, eng, res)
		return res.Consumed
	default:
		return false
	}
}

func (a *App) syncModalVisualState(eng *modal.Engine, st *editor.State) {
	if st == nil || eng == nil || !eng.Enabled() {
		return
	}
	switch eng.CursorShapeForMode() {
	case modal.CursorBar:
		st.CursorShape = editor.CursorBar
	case modal.CursorUnderline:
		st.CursorShape = editor.CursorUnderline
	default:
		st.CursorShape = editor.CursorBlock
	}
	st.NoInputMethod = eng.Mode() != modal.ModeInsert && eng.Mode() != modal.ModeReplace && eng.Mode() != modal.ModeCommandLine
}

func (a *App) applyModalResult(g *group, d *doc, st *editor.State, eng *modal.Engine, res modal.Result) {
	a.syncModalVisualState(eng, st)
	if res.Error != nil {
		a.fail(res.Error.Error())
	}
	if res.Undo {
		if d != nil && d.buf != nil {
			d.buf.Undo()
		}
	}
	if res.Redo {
		if d != nil && d.buf != nil {
			d.buf.Redo()
		}
	}
	if res.OpenMark != nil {
		p := editor.Pos{Line: res.OpenMark.Line, Col: res.OpenMark.Col}
		a.openIn(g, res.OpenMark.Path, goTo{pos: &p})
	}
	switch res.ExAction.Type {
	case modal.ExSave:
		a.saveDoc(d, false)
	case modal.ExQuit:
		a.closeTab(g, d.path)
	case modal.ExSaveAndQuit:
		if a.saveDoc(d, false) {
			a.closeTab(g, d.path)
		}
	case modal.ExForceQuit:
		a.closeTab(g, d.path)
	case modal.ExMessage:
		if res.ExAction.Message != "" {
			a.note(res.ExAction.Message)
		}
	}
	if res.Changed || res.ExAction.Type == modal.ExSearch || len(eng.SnapshotState().GlobalMarks) > 0 {
		a.persistModalState()
	}
}

func translateEditorKeyDown(ev editor.InputEvent) (modal.KeyInput, bool) {
	in := modal.KeyInput{
		PhysicalHID: uint16(ev.Code),
		Ctrl:        ev.Mods&ui.Ctrl != 0,
		Alt:         ev.Mods&ui.Alt != 0,
		Cmd:         ev.Mods&ui.Cmd != 0,
		Shift:       ev.Mods&ui.Shift != 0,
	}
	switch ev.Key {
	case ui.KeyEscape:
		in.Special = modal.KeyEscape
		return in, true
	case ui.KeyEnter:
		in.Special = modal.KeyEnter
		return in, true
	case ui.KeyBackspace:
		in.Special = modal.KeyBackspace
		return in, true
	case ui.KeyTab:
		in.Special = modal.KeyTab
		return in, true
	case ui.KeyLeft:
		in.Special = modal.KeyLeft
		return in, true
	case ui.KeyRight:
		in.Special = modal.KeyRight
		return in, true
	case ui.KeyUp:
		in.Special = modal.KeyUp
		return in, true
	case ui.KeyDown:
		in.Special = modal.KeyDown
		return in, true
	case ui.KeyPageUp:
		in.Special = modal.KeyPageUp
		return in, true
	case ui.KeyPageDown:
		in.Special = modal.KeyPageDown
		return in, true
	}
	if in.Ctrl || in.Alt {
		if ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
			r := rune('a' + (ev.Key - ui.KeyA))
			if in.Shift {
				r = rune('A' + (ev.Key - ui.KeyA))
			}
			in.Rune = r
			return in, true
		}
		if r, ok := modal.PhysicalHIDToRune(uint16(ev.Code), in.Shift); ok {
			in.Rune = r
			return in, true
		}
	}
	return in, false
}

// PanelModalNavigator provides thin j/k/gg/G/Enter/Esc list modal navigation
// for sidebar, quick open, command palette, and search results when modal mode
// is enabled (`REQ-CLI-060`).
type PanelModalNavigator struct {
	pendingG bool
}

// PanelNavOutcome describes what action a panel list should perform after a modal key.
type PanelNavOutcome uint8

const (
	PanelNavNone PanelNavOutcome = iota
	PanelNavMoved
	PanelNavActivate
	PanelNavCancel
)

// Handle navigates a list of length total and updates *selected, returning the outcome.
func (n *PanelModalNavigator) Handle(enabled bool, ev editor.InputEvent, total int, selected *int) PanelNavOutcome {
	if !enabled || total <= 0 || selected == nil {
		return PanelNavNone
	}
	if ev.Mods&(ui.Cmd|ui.Ctrl|ui.Alt) != 0 {
		n.pendingG = false
		return PanelNavNone
	}
	if ev.Kind == editor.InputKeyDown {
		switch ev.Key {
		case ui.KeyEscape:
			n.pendingG = false
			return PanelNavCancel
		case ui.KeyEnter:
			n.pendingG = false
			return PanelNavActivate
		case ui.KeyUp:
			n.pendingG = false
			*selected = max(*selected-1, 0)
			return PanelNavMoved
		case ui.KeyDown:
			n.pendingG = false
			*selected = min(*selected+1, total-1)
			return PanelNavMoved
		}
		return PanelNavNone
	}
	if ev.Kind == editor.InputText && ev.Text != "" {
		r, _ := utf8.DecodeRuneInString(ev.Text)
		if r == 0 && ev.Code != 0 {
			r, _ = modal.PhysicalHIDToRune(uint16(ev.Code), ev.Mods&ui.Shift != 0)
		}
		switch r {
		case 'j':
			n.pendingG = false
			*selected = min(*selected+1, total-1)
			return PanelNavMoved
		case 'k':
			n.pendingG = false
			*selected = max(*selected-1, 0)
			return PanelNavMoved
		case 'G':
			n.pendingG = false
			*selected = total - 1
			return PanelNavMoved
		case 'g':
			if n.pendingG {
				n.pendingG = false
				*selected = 0
				return PanelNavMoved
			}
			n.pendingG = true
			return PanelNavMoved
		}
		n.pendingG = false
	}
	return PanelNavNone
}
