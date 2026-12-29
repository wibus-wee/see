package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"see/locales"
)

func TestCommandTranslations(t *testing.T) {
	for _, cmd := range commands() {
		key := commandMessages[cmd.id]
		if key == "" {
			// Numbered tab commands are generated dynamically.
			if strings.HasPrefix(cmd.id, "tab.select") && cmd.id != "tab.selectLast" {
				continue
			}
			t.Errorf("missing translation for %q", cmd.id)
			continue
		}
		// Tab commands take their names from the live locale, unlike the
		// rest of the table, which the catalog translates when shown.
		if strings.HasPrefix(cmd.id, "tab.select") {
			continue
		}
		if got := locales.Catalog.Format("en", key, nil); got != cmd.name {
			t.Errorf("%q has English label %q", cmd.id, got)
		}
		if got := locales.Catalog.Format("zh-Hans", key, nil); got == cmd.name {
			t.Errorf("%q has no Chinese label", cmd.id)
		}
	}
}

func TestCommandDescriptionsAreTranslatedAndKnown(t *testing.T) {
	for id, key := range commandDescriptions {
		if !hasCommandID(id) {
			t.Errorf("description for unknown command %q", id)
		}
		en := locales.Catalog.Format("en", key, nil)
		zh := locales.Catalog.Format("zh-Hans", key, nil)
		if strings.TrimSpace(en) == "" {
			t.Errorf("%q has no English description", id)
		}
		if strings.TrimSpace(zh) == "" || zh == en {
			t.Errorf("%q has no Chinese description (%q)", id, zh)
		}
		if got := commandDescription(id); got == "" || got != locales.Catalog.Format(i18n.Locale(), key, nil) {
			t.Errorf("commandDescription(%q) = %q, want localized %q", id, got, key)
		}
	}
	for _, id := range []string{
		"selection.nextOccurrence", "selection.previousOccurrence", "selection.allOccurrences",
		"selection.addCursorAbove", "selection.addCursorBelow", "selection.collapse",
		"selection.splitLines", "selection.undoChange", "selection.redoChange", "edit.allInScope",
	} {
		if commandDescriptions[id] == "" {
			t.Errorf("missing command description for %q", id)
		}
	}
}
