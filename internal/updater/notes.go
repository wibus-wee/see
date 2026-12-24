package updater

import (
	"regexp"
	"strconv"
	"strings"
)

type semver struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemver(raw string) semver {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "[")
	if idx := strings.IndexAny(s, "] \t"); idx >= 0 {
		s = s[:idx]
	}
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat := 0
	var err3 error
	if len(parts) == 3 {
		pat, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semver{}
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre, valid: true}
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		return cmpInt(a.major, b.major)
	}
	if a.minor != b.minor {
		return cmpInt(a.minor, b.minor)
	}
	if a.patch != b.patch {
		return cmpInt(a.patch, b.patch)
	}
	if a.pre == b.pre {
		return 0
	}
	if a.pre == "" {
		return 1
	}
	if b.pre == "" {
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	return 1
}

// SliceChangelog extracts changelog sections in (prevVersion..currVersion] in changelog order
// (typically newest-first), allowing multi-version upgrades (e.g. 0.3.10 -> 0.4.3) to surface
// every intermediate release section (`REQ-REL-080`). A prerelease build such as
// 0.4.5-canary.84 matches the section of its base release (0.4.5) when the changelog has no
// section for that exact prerelease.
func SliceChangelog(changelogMD, prevVersion, currVersion string) string {
	prevV := parseSemver(prevVersion)
	currV := parseSemver(currVersion)
	if !currV.valid {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(changelogMD, "\r\n", "\n"), "\n")
	type sec struct {
		ver   semver
		lines []string
	}
	var sections []sec
	var cur *sec
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			title := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			sv := parseSemver(title)
			if sv.valid {
				sections = append(sections, sec{ver: sv, lines: []string{line}})
				cur = &sections[len(sections)-1]
			} else {
				cur = nil
			}
			continue
		}
		if cur != nil {
			cur.lines = append(cur.lines, line)
		}
	}

	cutoff := currV
	if currV.pre != "" {
		exact := false
		for _, s := range sections {
			if compareSemver(s.ver, currV) == 0 {
				exact = true
				break
			}
		}
		if !exact {
			cutoff.pre = ""
		}
	}

	var kept []string
	for _, s := range sections {
		if compareSemver(s.ver, cutoff) > 0 {
			continue
		}
		if prevV.valid {
			if compareSemver(s.ver, prevV) <= 0 {
				continue
			}
		} else if compareSemver(s.ver, cutoff) != 0 {
			continue
		}
		block := strings.TrimSpace(strings.Join(s.lines, "\n"))
		if block != "" {
			kept = append(kept, block)
		}
	}
	return strings.Join(kept, "\n\n")
}

var (
	reScriptBlock  = regexp.MustCompile(`(?is)<\s*(script|iframe|object|embed|style)\b[^>]*>.*?<\s*/\s*(script|iframe|object|embed|style)\s*>`)
	reDangerousTag = regexp.MustCompile(`(?is)<\s*/?\s*(script|iframe|object|embed|img)\b[^>]*>`)
	reEventAttr    = regexp.MustCompile(`(?is)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	reJavaScript   = regexp.MustCompile(`(?i)javascript\s*:`)
	reRemoteMDImg  = regexp.MustCompile(`!\[[^\]]*\]\(\s*https?://[^)\s]+(?:\s+"[^"]*")?\s*\)`)
)

// SanitizeReleaseNotes strips active script/iframe tags, inline JS handlers,
// and remote tracking pixels/images from externally fetched or embedded release notes (`REQ-REL-080`).
func SanitizeReleaseNotes(raw string) string {
	s := reScriptBlock.ReplaceAllString(raw, "")
	s = reDangerousTag.ReplaceAllString(s, "")
	s = reEventAttr.ReplaceAllString(s, "")
	s = reJavaScript.ReplaceAllString(s, "blocked:")
	s = reRemoteMDImg.ReplaceAllString(s, "")
	// Collapse excessive blank lines left by stripped blocks.
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}
