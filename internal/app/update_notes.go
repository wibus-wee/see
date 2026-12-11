package app

import (
	"regexp"
	"strings"

	"golang.org/x/text/language"
)

var updateNoteAttribution = regexp.MustCompile(`(?m)^([ \t]*[-*+] .+?)[ \t]*— by (?:\[@[^\n]+?\]\(https://github\.com/[^)\n]+\)|[^\[\]\n]+?)( in \[#[0-9]+\]\(https://github\.com/[^)\n]+\))?[ \t]*$`)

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
		translation := strings.TrimSpace(chinese.String())
		if heading, rest, _ := strings.Cut(translation, "\n"); heading == "### 简体中文" {
			translation = strings.TrimSpace(rest)
		}
		if translation != "" {
			return translation
		}
	}
	return strings.TrimSpace(english.String())
}
