package search

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"see/internal/encoding"
	"see/internal/safego"
	"see/internal/workspace"
)

// RunWalk searches root in this process using the adaptive 4-tier matcher,
// nested .gitignore stacking, include/exclude globs, bounded parallel workers,
// deterministic non-UTF-8 decoding, and honest error propagation.
func RunWalk(ctx context.Context, root string, o Options, extraExcludes []string, emit func(File)) (Stats, error) {
	if o.Query == "" {
		return Stats{}, nil
	}
	matcher, err := CompileMatcher(o)
	if err != nil {
		return Stats{}, err
	}
	limit := o.MaxMatches
	if limit <= 0 {
		limit = 20000
	}
	skipExtra := walkExcludes(extraExcludes)
	includeGlobs := splitCSVGlobs(o.Include)
	excludeGlobs := splitCSVGlobs(o.Exclude)

	var (
		st           Stats
		totalMatches atomic.Int64
		truncated    atomic.Bool
		walkErrCount atomic.Int64
		cappedCount  atomic.Int64
		mu           sync.Mutex
		firstWalkErr error
	)

	type candidate struct {
		path string
		rel  string
	}
	jobs := make(chan candidate, 256)
	workers := min(max(runtime.GOMAXPROCS(0), 1), 8)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		safego.Go("search/walk-worker", func() {
			defer wg.Done()
			for job := range jobs {
				if ctx.Err() != nil || truncated.Load() {
					continue
				}
				data, rerr := os.ReadFile(job.path)
				if rerr != nil {
					walkErrCount.Add(1)
					mu.Lock()
					if firstWalkErr == nil {
						firstWalkErr = rerr
					}
					mu.Unlock()
					continue
				}
				if isBinary(data) {
					continue
				}
				text := string(data)
				if !matcher.IsValidUTF8Bytes(data) {
					dec := encoding.DetectAndDecode(data, "")
					if dec.Binary {
						continue
					}
					text = dec.Text
				}
				rem := limit - int(totalMatches.Load())
				if rem <= 0 {
					truncated.Store(true)
					continue
				}
				matches, hitCap := matcher.SearchText(text, rem+1)
				if hitCap {
					cappedCount.Add(1)
				}
				if len(matches) == 0 {
					continue
				}
				var accepted []Match
				for _, m := range matches {
					for {
						cur := int(totalMatches.Load())
						if cur >= limit {
							truncated.Store(true)
							break
						}
						if totalMatches.CompareAndSwap(int64(cur), int64(cur+1)) {
							accepted = append(accepted, m)
							break
						}
					}
					if truncated.Load() {
						break
					}
				}
				if len(accepted) > 0 {
					mu.Lock()
					st.Files++
					emit(File{Path: job.path, Matches: accepted})
					mu.Unlock()
				}
			}
		})
	}

	var walkStackErr error
	rootAbs, _ := filepath.Abs(root)
	if rootAbs == "" {
		rootAbs = root
	}
	walkStackErr = walkWithIgnoreStack(ctx, root, "", &workspace.GitIgnoreStack{}, !o.NoIgnoreFiles.All, func(p, rel string, d fs.DirEntry, stack *workspace.GitIgnoreStack) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if truncated.Load() {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if p != root && (workspace.Ignored(d.Name()) || skipExtra(rel) || matchAnyGlob(excludeGlobs, rel) || (!o.NoIgnoreFiles.All && stack.Match(rel, true))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || skipExtra(rel) || matchAnyGlob(excludeGlobs, rel) || (!o.NoIgnoreFiles.All && stack.Match(rel, false)) {
			return nil
		}
		if len(includeGlobs) > 0 && !matchAnyGlob(includeGlobs, rel) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			walkErrCount.Add(1)
			mu.Lock()
			if firstWalkErr == nil {
				firstWalkErr = ierr
			}
			mu.Unlock()
			return nil
		}
		if info.Size() > 4<<20 {
			return nil
		}
		select {
		case jobs <- candidate{path: p, rel: rel}:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}, func(err error) {
		walkErrCount.Add(1)
		mu.Lock()
		if firstWalkErr == nil {
			firstWalkErr = err
		}
		mu.Unlock()
	})

	close(jobs)
	wg.Wait()

	st.Matches = int(totalMatches.Load())
	st.Truncated = truncated.Load()
	st.BacktrackCappedFiles = int(cappedCount.Load())
	st.WalkErrors = int(walkErrCount.Load())
	if errors.Is(walkStackErr, filepath.SkipAll) {
		walkStackErr = nil
	}
	if walkStackErr != nil && !errors.Is(walkStackErr, context.Canceled) {
		return st, walkStackErr
	}
	if ctx.Err() != nil {
		return st, ctx.Err()
	}
	if firstWalkErr != nil && st.Files == 0 && st.Matches == 0 {
		return st, firstWalkErr
	}
	return st, nil
}

func walkWithIgnoreStack(ctx context.Context, dir, relDir string, stack *workspace.GitIgnoreStack, honorIgnore bool, visit func(p, rel string, d fs.DirEntry, stack *workspace.GitIgnoreStack) error, onErr func(error)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	curStack := stack.Clone()
	if honorIgnore {
		curStack.PushDir(dir, relDir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		if relDir == "" {
			return err
		}
		return nil
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
	for _, d := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		p := filepath.Join(dir, name)
		rel := name
		if relDir != "" {
			rel = relDir + "/" + name
		}
		rel = filepath.ToSlash(rel)
		if err := visit(p, rel, d, curStack); err != nil {
			if errors.Is(err, filepath.SkipDir) {
				continue
			}
			return err
		}
		if d.IsDir() {
			if err := walkWithIgnoreStack(ctx, p, rel, curStack, honorIgnore, visit, onErr); err != nil {
				return err
			}
		}
	}
	return nil
}

// MatchFilter reports whether workspace-relative path rel should be skipped
// under comma-separated Include and Exclude globs.
func MatchFilter(rel, includeCSV, excludeCSV string) bool {
	rel = filepath.ToSlash(strings.TrimPrefix(rel, "./"))
	inc := splitCSVGlobs(includeCSV)
	if len(inc) > 0 && !matchAnyGlob(inc, rel) {
		return true
	}
	exc := splitCSVGlobs(excludeCSV)
	if len(exc) > 0 && matchAnyGlob(exc, rel) {
		return true
	}
	return false
}

func normalizeGlob(g string) string {
	g = strings.TrimSpace(filepath.ToSlash(g))
	anchored := strings.HasPrefix(g, "/")
	g = strings.TrimLeft(g, "/")
	g = strings.TrimRight(g, "/")
	if g == "" {
		return ""
	}
	if anchored {
		return "/" + g
	}
	return g
}

func splitCSVGlobs(csv string) []string {
	var out []string
	for g := range strings.SplitSeq(csv, ",") {
		if g = normalizeGlob(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func matchAnyGlob(globs []string, rel string) bool {
	if len(globs) == 0 {
		return false
	}
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	base := filepath.Base(rel)
	for _, g := range globs {
		if matchGlob(g, rel, base) {
			return true
		}
	}
	return false
}

func matchGlob(raw, rel, base string) bool {
	g := normalizeGlob(raw)
	if g == "" {
		return false
	}
	anchored := false
	if trimmed, ok := strings.CutPrefix(g, "/"); ok {
		anchored = true
		g = trimmed
	}
	anyDepth := false
	if !anchored {
		for strings.HasPrefix(g, "**/") {
			anyDepth = true
			g = strings.TrimPrefix(g, "**/")
		}
		if g == "" {
			return false
		}
	}
	if prefix, ok := strings.CutSuffix(g, "/**"); ok {
		if prefix == "" {
			return true
		}
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
		if anyDepth && (strings.HasSuffix(rel, "/"+prefix) || strings.Contains(rel, "/"+prefix+"/")) {
			return true
		}
		return false
	}
	if rel == g || strings.HasPrefix(rel, g+"/") {
		return true
	}
	if ok, _ := filepath.Match(g, rel); ok {
		return true
	}
	if anchored {
		return false
	}
	if anyDepth && (strings.HasSuffix(rel, "/"+g) || strings.Contains(rel, "/"+g+"/")) {
		return true
	}
	if g == base {
		return true
	}
	if ok, _ := filepath.Match(g, base); ok {
		return true
	}
	return false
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

type walkExcludeGlob struct {
	pattern  string
	anchored bool
}

// walkExcludes turns plain exclude globs and legacy "-g !glob" ripgrep
// arguments into a predicate for workspace-relative paths.
func walkExcludes(args []string) func(string) bool {
	var rules []walkExcludeGlob
	addGlob := func(raw string) {
		g := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
		if g == "" {
			return
		}
		anchored := strings.HasPrefix(g, "/")
		g = strings.Trim(g, "/")
		if g == "" {
			return
		}
		rules = append(rules, walkExcludeGlob{pattern: g, anchored: anchored})
	}
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		if arg == "-g" {
			if i+1 < len(args) {
				i++
				if g, ok := strings.CutPrefix(strings.TrimSpace(args[i]), "!"); ok {
					addGlob(g)
				}
			}
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if g, ok := strings.CutPrefix(arg, "!"); ok {
			addGlob(g)
			continue
		}
		addGlob(arg)
	}
	if len(rules) == 0 {
		return func(string) bool { return false }
	}
	return func(rel string) bool {
		rel = strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/")
		rel = strings.TrimPrefix(rel, "./")
		if rel == "" || rel == "." {
			return false
		}
		for _, rule := range rules {
			for p := rel; p != "" && p != "."; {
				if workspace.MatchVSCodeGlob(rule.pattern, p) {
					return true
				}
				if !rule.anchored {
					if i := strings.LastIndexByte(p, '/'); i >= 0 && workspace.MatchVSCodeGlob(rule.pattern, p[i+1:]) {
						return true
					}
				}
				i := strings.LastIndexByte(p, '/')
				if i < 0 {
					break
				}
				p = p[:i]
			}
		}
		return false
	}
}
