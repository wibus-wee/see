package app

import (
	"strings"

	"golang.org/x/text/language"
)

const (
	updateNotesChinese = "<!-- see:release-notes:zh-Hans -->"
	updateNotesEnd     = "<!-- see:release-notes:end -->"
)

func localizedUpdateNotes(notes, locale string) string {
	var english, chinese strings.Builder
	localized := false
	for line := range strings.SplitSeq(strings.ReplaceAll(notes, "\r\n", "\n"), "\n") {
		switch line {
		case updateNotesChinese:
			localized = true
		case updateNotesEnd:
			localized = false
		default:
			dst := &english
			if localized {
				dst = &chinese
			}
			dst.WriteString(line)
			dst.WriteByte('\n')
		}
	}
	tag, err := language.Parse(locale)
	base, _ := tag.Base()
	script, _ := tag.Script()
	if err == nil && base.String() == "zh" && script.String() == "Hans" {
		if translation := strings.TrimSpace(chinese.String()); translation != "" {
			return translation
		}
	}
	return strings.TrimSpace(english.String())
}
