package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestLocalizedUpdateNotes(t *testing.T) {
	en := "### Fixed\n\n- Read the [guide](https://example.com/guide)."
	zh := "### 修复\n\n- 阅读[指南](https://example.com/guide)。"
	bilingual := en + "\n\n" + updateNotesChinese + "\n\n### 简体中文\n\n" + zh + "\n\n" + updateNotesEnd
	for _, tc := range []struct{ locale, input, want string }{
		{"en", bilingual, en},
		{"zh-Hans", bilingual, zh},
		{"zh-CN", strings.ReplaceAll(bilingual, "\n", "\r\n"), zh},
		{"zh-Hant", bilingual, en},
		{"fr", bilingual, en},
		{"zh-Hans", en, en},
		{"zh-Hans", en + "\n" + updateNotesChinese + "\n \n" + updateNotesEnd, en},
		{"zh-Hans", en + "\n" + updateNotesChinese + "\n### 简体中文\n" + updateNotesEnd, en},
		{"en", bilingual + "\n\nMore notes", en + "\n\n\nMore notes"},
		{"zh-Hans", "", ""},
	} {
		if got := localizedUpdateNotes(tc.input, tc.locale); got != tc.want {
			t.Errorf("locale %q: got %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestLocalizedUpdateNotesMarkdown(t *testing.T) {
	notes := "### Fixed\n- A fix\n\n" + updateNotesChinese +
		"\n### 简体中文\n\n#### 修复\n\n- 阅读[指南](https://example.com/guide)。\n" + updateNotesEnd
	doc := parser.Parse(localizedUpdateNotes(notes, "zh-Hans"))
	if doc.Len() != 5 || doc.Block(1).Kind != parser.Heading || doc.Block(2).Kind != parser.List || doc.Block(2).Ordered {
		t.Fatal("want a heading and an unordered list")
	}
	for _, inline := range doc.Inlines(4) {
		if inline.Kind == parser.Link && inline.Dest == "https://example.com/guide" {
			return
		}
	}
	t.Fatal("localized bullet lost its link")
}
