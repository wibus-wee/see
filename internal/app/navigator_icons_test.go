package app

import "testing"

// The selector's icons are solid like the Project folder. They must stay
// our artwork: a native SF Symbol would replace a solid glyph with its
// line version and break the set again.
func TestNavigatorIconsUseTheSolidArtwork(t *testing.T) {
	for navigator := navFind; navigator <= navBookmarks; navigator++ {
		icon, label := navigatorViewSpec(navigator)
		if name := symbolName(icon); name != "" {
			t.Errorf("%s uses the system symbol %q instead of its solid artwork", label, name)
		}
	}
}
