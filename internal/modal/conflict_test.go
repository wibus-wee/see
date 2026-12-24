package modal

import (
	"testing"
)

func TestDefaultCtrlPolicyAndRouteCtrl(t *testing.T) {
	tests := []struct {
		name      string
		goos      string
		overrides map[string]string
		checks    map[rune]ConflictTarget
	}{
		{
			name: "darwin defaults",
			goos: "darwin",
			checks: map[rune]ConflictTarget{
				'd': TargetModal,
				'u': TargetModal,
				'r': TargetModal,
				'b': TargetModal,
				'o': TargetModal,
				'i': TargetModal,
				'f': TargetModal,
				'v': TargetModal,
				'w': TargetModal,
				'c': TargetEditor, // unmapped defaults to editor
				'z': TargetEditor,
			},
		},
		{
			name: "linux defaults",
			goos: "linux",
			checks: map[rune]ConflictTarget{
				'd': TargetModal,
				'u': TargetModal,
				'r': TargetModal,
				'b': TargetModal,
				'o': TargetModal,
				'i': TargetModal,
				'c': TargetEditor,
				'v': TargetEditor,
				'x': TargetEditor,
				'a': TargetEditor,
				'z': TargetEditor,
				'f': TargetEditor,
				's': TargetEditor,
				'w': TargetEditor,
				'q': TargetEditor, // unmapped
			},
		},
		{
			name: "windows defaults",
			goos: "windows",
			checks: map[rune]ConflictTarget{
				'd': TargetModal,
				'u': TargetModal,
				'r': TargetModal,
				'b': TargetModal,
				'o': TargetModal,
				'i': TargetModal,
				'c': TargetEditor,
				'v': TargetEditor,
				'x': TargetEditor,
				'a': TargetEditor,
				'z': TargetEditor,
				'f': TargetEditor,
				's': TargetEditor,
				'w': TargetEditor,
			},
		},
		{
			name: "override normalization and invalid values ignored",
			goos: "windows",
			overrides: map[string]string{
				"  CTRL+V  ": "  MODAL ",
				"Ctrl+D":     "Editor",
				"ctrl+k":     "modal",
				"ctrl+f":     "invalid-target", // should remain editor
			},
			checks: map[rune]ConflictTarget{
				'v': TargetModal,
				'V': TargetModal, // uppercase rune normalized by RouteCtrl
				'd': TargetEditor,
				'D': TargetEditor,
				'k': TargetModal,
				'f': TargetEditor,
			},
		},
		{
			name: "darwin override to editor",
			goos: "darwin",
			overrides: map[string]string{
				"ctrl+v": "editor",
				"ctrl+f": "editor",
			},
			checks: map[rune]ConflictTarget{
				'v': TargetEditor,
				'f': TargetEditor,
				'w': TargetModal,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pol := DefaultCtrlPolicy(tc.goos, tc.overrides)
			for r, want := range tc.checks {
				if got := pol.RouteCtrl(r); got != want {
					t.Errorf("RouteCtrl(%q) = %q, want %q", r, got, want)
				}
			}
		})
	}
}

func TestCtrlPolicyRulesDefensiveClone(t *testing.T) {
	pol := DefaultCtrlPolicy("darwin", map[string]string{"ctrl+k": "modal"})
	rules := pol.Rules()
	if rules["ctrl+v"] != TargetModal || rules["ctrl+k"] != TargetModal {
		t.Fatalf("unexpected rules snapshot: %+v", rules)
	}

	// Mutating the returned map must not affect the policy.
	rules["ctrl+v"] = TargetEditor
	rules["ctrl+z"] = TargetModal
	delete(rules, "ctrl+k")

	if got := pol.RouteCtrl('v'); got != TargetModal {
		t.Fatalf("RouteCtrl('v') mutated to %q, want %q", got, TargetModal)
	}
	if got := pol.RouteCtrl('z'); got != TargetEditor {
		t.Fatalf("RouteCtrl('z') mutated to %q, want %q", got, TargetEditor)
	}
	if got := pol.RouteCtrl('k'); got != TargetModal {
		t.Fatalf("RouteCtrl('k') mutated to %q, want %q", got, TargetModal)
	}
}

func TestPhysicalHIDToRune(t *testing.T) {
	t.Run("all letters a-z unshifted and shifted", func(t *testing.T) {
		for hid := uint16(0x04); hid <= 0x1D; hid++ {
			wantLower := rune('a' + (hid - 0x04))
			wantUpper := rune('A' + (hid - 0x04))

			gotLower, ok := PhysicalHIDToRune(hid, false)
			if !ok || gotLower != wantLower {
				t.Errorf("PhysicalHIDToRune(0x%02X, false) = (%q, %v), want (%q, true)", hid, gotLower, ok, wantLower)
			}
			gotUpper, ok := PhysicalHIDToRune(hid, true)
			if !ok || gotUpper != wantUpper {
				t.Errorf("PhysicalHIDToRune(0x%02X, true) = (%q, %v), want (%q, true)", hid, gotUpper, ok, wantUpper)
			}
		}
	})

	digitAndPunct := []struct {
		hid     uint16
		unshift rune
		shift   rune
	}{
		{0x1E, '1', '!'},
		{0x1F, '2', '@'},
		{0x20, '3', '#'},
		{0x21, '4', '$'},
		{0x22, '5', '%'},
		{0x23, '6', '^'},
		{0x24, '7', '&'},
		{0x25, '8', '*'},
		{0x26, '9', '('},
		{0x27, '0', ')'},
		{0x2D, '-', '_'},
		{0x2E, '=', '+'},
		{0x2F, '[', '{'},
		{0x30, ']', '}'},
		{0x31, '\\', '|'},
		{0x33, ';', ':'},
		{0x34, '\'', '"'},
		{0x35, '`', '~'},
		{0x36, ',', '<'},
		{0x37, '.', '>'},
		{0x38, '/', '?'},
	}

	t.Run("digits and punctuation unshifted and shifted", func(t *testing.T) {
		for _, tc := range digitAndPunct {
			got, ok := PhysicalHIDToRune(tc.hid, false)
			if !ok || got != tc.unshift {
				t.Errorf("PhysicalHIDToRune(0x%02X, false) = (%q, %v), want (%q, true)", tc.hid, got, ok, tc.unshift)
			}
			gotS, okS := PhysicalHIDToRune(tc.hid, true)
			if !okS || gotS != tc.shift {
				t.Errorf("PhysicalHIDToRune(0x%02X, true) = (%q, %v), want (%q, true)", tc.hid, gotS, okS, tc.shift)
			}
		}
	})

	unmapped := []uint16{0x00, 0x01, 0x03, 0x28, 0x29, 0x2C, 0x32, 0x39, 0xFF, 0xFFFF}
	t.Run("unmapped codes", func(t *testing.T) {
		for _, hid := range unmapped {
			for _, shift := range []bool{false, true} {
				if r, ok := PhysicalHIDToRune(hid, shift); ok || r != 0 {
					t.Errorf("PhysicalHIDToRune(0x%02X, %v) = (%q, %v), want (0, false)", hid, shift, r, ok)
				}
			}
		}
	})
}
