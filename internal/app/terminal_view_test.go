package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

// The pane status dots follow the theme: both branches exist, and a
// change to one palette cannot silently drop the other.
func TestTermStatusColorsFollowTheme(t *testing.T) {
	cases := []struct {
		name string
		got  s.Color
		want s.Color
	}{
		{"attention dark", termAttentionColorFor(true), s.Hex("#fbbf24")},
		{"attention light", termAttentionColorFor(false), s.Hex("#f59e0b")},
		{"busy dark", termBusyColorFor(true), s.Hex("#4ade80")},
		{"busy light", termBusyColorFor(false), s.Hex("#34a853")},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}
