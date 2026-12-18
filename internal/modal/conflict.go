package modal

import (
	"maps"
	"strings"
)

// ConflictTarget selects whether an overlapping Ctrl+<key> shortcut goes to the
// editor's host/clipboard bindings or the modal engine.
type ConflictTarget string

const (
	TargetModal  ConflictTarget = "modal"
	TargetEditor ConflictTarget = "editor"
)

// CtrlPolicy holds OS-aware default Ctrl shortcut conflict rules merged with
// user configuration overrides (`REQ-CLI-080`).
type CtrlPolicy struct {
	rules map[string]ConflictTarget
}

// DefaultCtrlPolicy builds the conflict resolution map for goos ("darwin",
// "linux", "windows") plus user overrides from config.ModalCtrlPolicy.
func DefaultCtrlPolicy(goos string, overrides map[string]string) CtrlPolicy {
	rules := map[string]ConflictTarget{
		"ctrl+d": TargetModal,
		"ctrl+u": TargetModal,
		"ctrl+r": TargetModal,
		"ctrl+b": TargetModal,
		"ctrl+o": TargetModal,
		"ctrl+i": TargetModal,
	}
	if goos == "darwin" {
		// On macOS, Cmd handles Copy/Paste/Find/Save/Close, leaving Ctrl chords to modal.
		rules["ctrl+f"] = TargetModal
		rules["ctrl+v"] = TargetModal
		rules["ctrl+w"] = TargetModal
	} else {
		// On Windows and Linux, Ctrl+C/V/X/A/Z/F/S/W belong to standard editor chords unless overridden.
		for _, k := range []string{"ctrl+c", "ctrl+v", "ctrl+x", "ctrl+a", "ctrl+z", "ctrl+f", "ctrl+s", "ctrl+w"} {
			rules[k] = TargetEditor
		}
	}
	for k, v := range overrides {
		normKey := strings.ToLower(strings.TrimSpace(k))
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "modal":
			rules[normKey] = TargetModal
		case "editor":
			rules[normKey] = TargetEditor
		}
	}
	return CtrlPolicy{rules: rules}
}

// RouteCtrl decides whether "ctrl+<letter>" should be handled by modal or passed to the editor.
func (p CtrlPolicy) RouteCtrl(keyRune rune) ConflictTarget {
	k := "ctrl+" + strings.ToLower(string(keyRune))
	if t, ok := p.rules[k]; ok {
		return t
	}
	return TargetEditor
}

// Rules returns a defensive copy of the resolved conflict map.
func (p CtrlPolicy) Rules() map[string]ConflictTarget {
	return maps.Clone(p.rules)
}

// PhysicalHIDToRune maps USB HID usage IDs (keyboard page 0x07, matching
// ui.KeyCode values) + Shift state to US-QWERTY ASCII runes so Normal-mode
// commands work under non-Latin keyboard layouts or active IMEs (`REQ-CLI-080`).
func PhysicalHIDToRune(hid uint16, shift bool) (rune, bool) {
	if hid >= 0x04 && hid <= 0x1D {
		r := rune('a' + (hid - 0x04))
		if shift {
			r = rune('A' + (hid - 0x04))
		}
		return r, true
	}
	type pair struct{ unshift, shift rune }
	digits := map[uint16]pair{
		0x1E: {'1', '!'},
		0x1F: {'2', '@'},
		0x20: {'3', '#'},
		0x21: {'4', '$'},
		0x22: {'5', '%'},
		0x23: {'6', '^'},
		0x24: {'7', '&'},
		0x25: {'8', '*'},
		0x26: {'9', '('},
		0x27: {'0', ')'},
		0x2D: {'-', '_'},
		0x2E: {'=', '+'},
		0x2F: {'[', '{'},
		0x30: {']', '}'},
		0x31: {'\\', '|'},
		0x33: {';', ':'},
		0x34: {'\'', '"'},
		0x35: {'`', '~'},
		0x36: {',', '<'},
		0x37: {'.', '>'},
		0x38: {'/', '?'},
	}
	if p, ok := digits[hid]; ok {
		if shift {
			return p.shift, true
		}
		return p.unshift, true
	}
	return 0, false
}
