package search

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"see/internal/workspace"
)

// RunWalk searches root in this process, without ripgrep: it reads the
// text files under root in order and reports the lines the query matches.
// Phones cannot start a program of their own, so they use this; it keeps
// ripgrep's observable shape—one File per file with lines from 0—and
// skips what the tree ignores and files larger than 4 MB.
func RunWalk(ctx context.Context, root string, o Options, extraExcludes []string, emit func(File)) (Stats, error) {
	if o.Query == "" {
		return Stats{}, nil
	}
	pattern := o.Query
	if !o.Regexp {
		pattern = regexp.QuoteMeta(pattern)
	}
	if o.WholeWord {
		pattern = `\b(?:` + pattern + `)\b`
	}
	if !o.CaseSensitive {
		pattern = `(?i)` + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return Stats{}, err
	}
	limit := o.MaxMatches
	if limit <= 0 {
		limit = 20000
	}
	skip := walkExcludes(extraExcludes)
	var st Stats
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != root && (workspace.Ignored(d.Name()) || skip(rel)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || skip(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 4<<20 {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || isBinary(data) {
			return nil
		}
		var matches []Match
		line := 0
		for _, text := range strings.Split(string(data), "\n") {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			text = strings.TrimSuffix(text, "\r")
			for _, at := range re.FindAllStringIndex(text, -1) {
				if st.Matches >= limit {
					st.Truncated = true
					break
				}
				matches = append(matches, preview(line, text, at[0], at[1]))
				st.Matches++
			}
			if st.Truncated {
				break
			}
			line++
		}
		if len(matches) > 0 {
			st.Files++
			emit(File{Path: p, Matches: matches})
		}
		if st.Truncated {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil && err != filepath.SkipAll {
		return st, err
	}
	return st, nil
}

func isBinary(data []byte) bool {
	if len(data) > 8000 {
		data = data[:8000]
	}
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

// walkExcludes turns the "-g !glob" arguments the ripgrep path takes into
// a test for a relative path.
func walkExcludes(args []string) func(string) bool {
	var globs []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-g" && i+1 < len(args) {
			i++
			if g, ok := strings.CutPrefix(args[i], "!"); ok {
				globs = append(globs, strings.TrimSuffix(g, "/"))
			}
		}
	}
	if len(globs) == 0 {
		return func(string) bool { return false }
	}
	return func(rel string) bool {
		base := filepath.Base(rel)
		for _, g := range globs {
			if g == rel || g == base {
				return true
			}
			if ok, _ := filepath.Match(g, rel); ok {
				return true
			}
			if ok, _ := filepath.Match(g, base); ok {
				return true
			}
			if strings.HasSuffix(g, "/**") && strings.HasPrefix(rel, strings.TrimSuffix(g, "/**")+"/") {
				return true
			}
		}
		return false
	}
}
