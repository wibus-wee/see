package app

import (
	"reflect"
	"testing"
)

// A theme may fill only some slots by starting from the default set, so
// every slot must be filled in the set the app ships.
func TestDefaultIconSetFillsEverySlot(t *testing.T) {
	v := reflect.ValueOf(icons)
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		if field.Kind() == reflect.Pointer && field.IsNil() {
			t.Errorf("icon %s is missing from the default set", v.Type().Field(i).Name)
		}
	}
	if icons.SystemSymbols {
		t.Error("the drawn set must not defer to AppKit's symbols")
	}
}

// Swapping the set changes what every call site draws.
func TestUseAppIconsSwapsTheWholeSet(t *testing.T) {
	old := icons
	defer useAppIcons(old)

	set := old
	set.Add = old.Close
	set.SearchSolid = old.Info
	set.Terminal = old.Close
	useAppIcons(set)

	if icons.Add != old.Close || icons.SearchSolid != old.Info {
		t.Fatal("the swapped icons are not the ones drawn")
	}
	if glyphTerminal.icon() != old.Close {
		t.Fatal("terminal glyphs still hold the old set")
	}
	found := false
	for _, section := range settingsSections() {
		for _, pane := range section.panes {
			if pane.id == "terminal" {
				found = true
				if pane.icon != old.Close {
					t.Fatal("settings panes still hold the old set")
				}
			}
		}
	}
	if !found {
		t.Fatal("no terminal settings pane to check")
	}
}
