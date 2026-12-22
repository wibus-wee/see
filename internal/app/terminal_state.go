package app

import (
	"os/exec"
	"time"

	"github.com/egoist/mygo/ui"
)

// The bottom panel's state is shared by every platform. Desktop builds
// fill it with Ghostty terminals; phones never start a shell, but the
// panel's views still exist for output, tasks, references and calls.

type panelView uint8

const (
	panelTerminal panelView = iota
	panelOutput
	panelTasks
	panelReferences
	panelCalls
)

// termFont is the part of the terminal's font settings the app owns,
// kept apart from the terminal plugin so phones can compile this state
// without its native library.
type termFont struct {
	Family     string
	Size       float32
	Weight     int
	LineHeight float32
	Features   []string
	Thicken    bool
}

type termScrollMultiplier struct {
	Discrete  float32
	Precision float32
}

type termCopyOnSelect uint8

const (
	termCopyOnSelectOff termCopyOnSelect = iota
	termCopyOnSelectClipboard
)

// terminalEmulator is what a pane needs from a running terminal. The
// desktop's Ghostty-backed handle implements it.
type terminalEmulator interface {
	Close()
	Dir() string
	ClearScreen()
	SetScrollMultiplier(termScrollMultiplier)
	SetFont(termFont)
	SetCopyOnSelect(termCopyOnSelect)
	SetMinimumContrast(float32)
	SetTheme(appearance string)
}

type pendingTermCallback struct {
	gen int
	fn  func()
}

// termPanel is the bottom panel's state.
type termPanel struct {
	open                bool
	view                panelView
	maximized           bool
	layoutRev           *ui.Signal[uint64]
	contentRev          uint64
	tabs                []*termTab
	active              *termTab
	pct                 float32 // the editors' share of the height, as a percentage
	pctSig              *ui.Signal[float32]
	nextID              int
	loading             bool                  // the emulator's library is loading
	loaded              bool                  // the emulator's library has loaded
	loadErr             error                 // it could not
	pending             []pendingTermCallback // callbacks queued while loading
	loadTerminal        func() error
	newTerminal         func(opts any) (terminalEmulator, error)
	runExternalTerminal func(*exec.Cmd) ([]byte, error)
	termOS              string // empty uses runtime.GOOS
	focus               *termPane
	focusSig            *ui.Signal[*termPane]
	focusReq            *termPane  // a terminal to focus once its view is built
	panelOf             ui.Element // the panel's place in the tree, for its focus read live
	wasMax              bool       // the layout the last frame drew
	renaming            *termTab
	rename              string
	renameSig           *ui.Signal[string]
	renameOff           bool // whether the field had the keyboard
}

// focusSignal is the signal every terminal view binds its focus to. It
// always holds the pane with the keyboard, or nil when keyboard focus is
// outside the terminals.
func (tp *termPanel) focusSignal() *ui.Signal[*termPane] {
	if tp.focusSig == nil {
		tp.focusSig = ui.NewSignal(tp.focus)
	}
	return tp.focusSig
}

// requestFocus makes p the pane the keyboard goes to. The focus signal
// is what the terminal views bind to, so writing it before a rebuild
// lets the new pane take the keyboard when it mounts; nil takes the
// keyboard out of the terminals.
func (tp *termPanel) requestFocus(p *termPane) {
	tp.focus, tp.focusReq = p, p
	tp.focusSignal().Set(p)
}

func (tp *termPanel) setLayout(open, maximized bool, view panelView) {
	tp.open, tp.maximized, tp.view = open, maximized, view
	bumpGitView(tp.layoutRev)
}

func (tp *termPanel) refreshContent() {
	tp.contentRev++
	bumpGitView(tp.layoutRev)
}

// termTab is a tab of the panel: one terminal, or a tree of them split
// right and down, as Rex arranges panes.
type termTab struct {
	id     int
	name   string // the user's name for it; empty follows the focused pane
	root   *termNode
	active *termPane
	zoom   *termPane // the pane the tab shows alone, or nil
}

// termNode is a pane, or two nodes split across: vertical when the first
// is above the second. ratio is the first's share, as a percentage.
type termNode struct {
	id            int
	pane          *termPane
	first, second *termNode
	vertical      bool
	ratio         float32
	ratioSig      *ui.Signal[float32]
}

// termPane is one terminal.
type termPane struct {
	id               int
	term             terminalEmulator
	scrollMultiplier termScrollMultiplier
	title            string
	attention        bool
	exited           bool // non-zero shell exit keeps last screen visible until restarted/closed
	exitCode         int
	closed           bool // the user closed it; late callbacks must not revive it
	lastText         string
	lastSeen         time.Time // the last time its program printed
	polled           time.Time
	bounds           ui.Rect // where the last frame drew it, to focus by direction
	pasteImage       bool    // the last paste carried an image, for its status toast
}
