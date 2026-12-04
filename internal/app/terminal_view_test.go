package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The pane status dots follow the theme: both branches exist, and a
// change to one palette cannot silently drop the other.
func TestTermStatusColorsFollowTheme(t *testing.T) {
	cases := []struct {
		name string
		got  ui.Color
		want ui.Color
	}{
		{"attention dark", termAttentionColorFor(true), ui.Hex("#fbbf24")},
		{"attention light", termAttentionColorFor(false), ui.Hex("#f59e0b")},
		{"busy dark", termBusyColorFor(true), ui.Hex("#4ade80")},
		{"busy light", termBusyColorFor(false), ui.Hex("#34a853")},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}
