package remote

import (
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"see/internal/workspace"
)

// RemotePathCandidate is a folder or file completion suggestion for a remote
// POSIX path in the Open Remote dialog.
type RemotePathCandidate struct {
	Name  string // base name (e.g. "see" or "main.go")
	Path  string // completed path ("~/code/see/" for folders, "~/code/main.go" for files)
	IsDir bool   // true for folders, false for files
}

// ParseRemotePathCompletion splits a user-entered remote POSIX path into:
//   - listDir: the canonical remote directory to list via ReadDir
//   - displayDir: the directory prefix to preserve in completions (e.g. "~/" or "/srv/")
//   - prefix: the partial child directory name being typed after the last "/"
//
// An empty input or bare "~" lists homeDir (or "/" if homeDir is empty).
func ParseRemotePathCompletion(input, homeDir string) (listDir, displayDir, prefix string) {
	home := cleanPOSIXRoot(homeDir)
	raw := strings.TrimSpace(input)
	if raw == "" || raw == "~" || raw == "~/" {
		if home != "" {
			return home, "~/", ""
		}
		return "/", "/", ""
	}
	if strings.HasPrefix(raw, "~/") {
		rest := strings.TrimPrefix(raw, "~/")
		dirPart, leaf := splitLastSlash(rest)
		if dirPart == "" {
			if home != "" {
				return home, "~/", leaf
			}
			return "/", "/", leaf
		}
		cleanRel := cleanRelativeSegments(dirPart)
		if cleanRel == "" {
			if home != "" {
				return home, "~/", leaf
			}
			return "/", "/", leaf
		}
		if home != "" {
			return path.Join(home, cleanRel), "~/" + cleanRel + "/", leaf
		}
		return "/" + cleanRel, "/" + cleanRel + "/", leaf
	}
	if strings.HasPrefix(raw, "/") {
		dirPart, leaf := splitLastSlash(raw)
		cleaned := path.Clean(dirPart)
		if cleaned == "" || cleaned == "." {
			cleaned = "/"
		}
		if cleaned == "/" {
			return "/", "/", leaf
		}
		return cleaned, cleaned + "/", leaf
	}
	// Bare relative path (no leading "/" or "~"): resolve against homeDir.
	dirPart, leaf := splitLastSlash(raw)
	cleanRel := cleanRelativeSegments(dirPart)
	if home != "" {
		if cleanRel == "" {
			return home, "~/", leaf
		}
		return path.Join(home, cleanRel), "~/" + cleanRel + "/", leaf
	}
	if cleanRel == "" {
		return "/", "/", leaf
	}
	return "/" + cleanRel, "/" + cleanRel + "/", leaf
}

func cleanPOSIXRoot(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	return path.Clean(p)
}

func splitLastSlash(s string) (dirPart, leaf string) {
	idx := strings.LastIndexByte(s, '/')
	if idx < 0 {
		return "", s
	}
	return s[:idx+1], s[idx+1:]
}

func cleanRelativeSegments(rel string) string {
	cleaned := path.Clean(strings.TrimLeft(rel, "/"))
	if cleaned == "." || cleaned == "/" {
		return ""
	}
	return strings.TrimSuffix(cleaned, "/")
}

// FilterRemotePathCompletions filters directory entries for displayDir and
// prefix, returning both folders and files. Dot-entries are hidden unless
// prefix itself starts with ".". Exact-case prefix matches sort ahead of
// case-insensitive matches, with folders ahead of files within each tier.
func FilterRemotePathCompletions(entries []workspace.Entry, displayDir, prefix string) []RemotePathCandidate {
	if len(entries) == 0 {
		return nil
	}
	showHidden := strings.HasPrefix(prefix, ".")
	lowerPrefix := strings.ToLower(prefix)
	var out []RemotePathCandidate
	for _, e := range entries {
		if e.Name == "" {
			continue
		}
		if strings.HasPrefix(e.Name, ".") && !showHidden {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToLower(e.Name), lowerPrefix) {
			continue
		}
		full := displayDir + e.Name
		if e.Dir {
			full += "/"
		}
		out = append(out, RemotePathCandidate{
			Name:  e.Name,
			Path:  full,
			IsDir: e.Dir,
		})
	}
	slices.SortFunc(out, func(a, b RemotePathCandidate) int {
		if prefix != "" {
			ae := strings.HasPrefix(a.Name, prefix)
			be := strings.HasPrefix(b.Name, prefix)
			if ae != be {
				if ae {
					return -1
				}
				return 1
			}
		}
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		al, bl := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if al != bl {
			return strings.Compare(al, bl)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// CommonRemotePathPrefix returns the longest common prefix of candidate paths
// (or "" when candidates is empty). When there is exactly one candidate, its
// full Path (including trailing "/") is returned.
func CommonRemotePathPrefix(candidates []RemotePathCandidate) string {
	if len(candidates) == 0 {
		return ""
	}
	prefix := candidates[0].Path
	for _, c := range candidates[1:] {
		prefix = commonBytePrefix(prefix, c.Path)
		if prefix == "" {
			return ""
		}
	}
	return prefix
}

func commonBytePrefix(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) {
		ra, sa := utf8.DecodeRuneInString(a[i:])
		rb, sb := utf8.DecodeRuneInString(b[i:])
		if ra != rb || sa != sb {
			break
		}
		i += sa
	}
	return a[:i]
}
