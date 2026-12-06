package search

import (
	"cmp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/sahilm/fuzzy"
)

// Files matches every whitespace-separated term against a relative path.
// Terms containing / use path order; other terms prefer the filename and
// contiguous path segments.
func Files(paths []string, query string, limit int) []Scored {
	if limit <= 0 {
		return nil
	}
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return Fuzzy(paths, "", limit)
	}
	workers := min(runtime.GOMAXPROCS(0), 8, max(1, len(paths)/4096))
	if workers == 1 {
		if len(terms) == 1 && !strings.Contains(terms[0], "/") {
			return Fuzzy(paths, terms[0], limit)
		}
		return mergeFileRanks([][]fileRank{rankFiles(paths, terms, limit)}, limit)
	}
	ranks := make([][]fileRank, workers)
	var wg sync.WaitGroup
	for i := range ranks {
		start, end := i*len(paths)/workers, (i+1)*len(paths)/workers
		wg.Go(func() { ranks[i] = rankFiles(paths[start:end], terms, limit) })
	}
	wg.Wait()
	out := mergeFileRanks(ranks, limit)
	if out == nil && len(terms) == 1 && !strings.Contains(terms[0], "/") {
		return []Scored{}
	}
	return out
}

type fileRank struct {
	result Scored
	score  int
	index  int
}

func rankFiles(paths, terms []string, limit int) []fileRank {
	term := terms[0]
	pathOrder := strings.Contains(term, "/")
	matches := matchFiles(paths, term, pathOrder)
	if len(terms) == 1 {
		sortFileMatches(matches)
		matches = matches[:min(limit, len(matches))]
		ranks := make([]fileRank, len(matches))
		for i, match := range matches {
			path := paths[match.Index]
			ranks[i] = fileRank{Scored{Path: path, Hits: match.MatchedIndexes}, match.Score, match.Index}
		}
		return ranks
	}
	ranks := make([]fileRank, len(matches))
	for i, match := range matches {
		path := paths[match.Index]
		ranks[i] = fileRank{
			Scored{Path: path, Hits: append([]int(nil), match.MatchedIndexes...)},
			match.Score, match.Index,
		}
	}
	for _, term := range terms[1:] {
		if len(ranks) == 0 {
			return nil
		}
		remaining := make([]string, len(ranks))
		for i, rank := range ranks {
			remaining[i] = rank.result.Path
		}
		pathOrder := strings.Contains(term, "/")
		matches := matchFiles(remaining, term, pathOrder)
		// Matches arrive in input order, so compacting cannot overwrite a later match.
		next := ranks[:0]
		for _, match := range matches {
			candidate := ranks[match.Index]
			candidate.result.Hits = append(candidate.result.Hits, match.MatchedIndexes...)
			candidate.score += match.Score
			next = append(next, candidate)
		}
		ranks = next
	}
	slices.SortFunc(ranks, func(a, b fileRank) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.index, b.index)
	})
	ranks = ranks[:min(limit, len(ranks))]
	for i := range ranks {
		hits := ranks[i].result.Hits
		slices.Sort(hits)
		ranks[i].result.Hits = slices.Compact(hits)
	}
	return ranks
}

func sortFileMatches(matches fuzzy.Matches) {
	slices.SortFunc(matches, func(a, b fuzzy.Match) int {
		if a.Score != b.Score {
			return cmp.Compare(b.Score, a.Score)
		}
		return cmp.Compare(a.Index, b.Index)
	})
}

const (
	firstCharMatchBonus          = 10
	matchFollowingSeparatorBonus = 20
	camelCaseMatchBonus          = 20
	adjacentMatchBonus           = 5
	unmatchedLeadingCharPenalty  = -5
	maxUnmatchedLeadingPenalty   = -15
	filenameMatchBonus           = matchFollowingSeparatorBonus
)

// matchFiles matches one term. Slashless terms prefer filename and
// contiguous path-segment matches, scored as alignments of the real path;
// whole-path fuzzy matching is still there when neither interpretation
// matches, so a term may cross segments in path order. Never reordering
// the path keeps a contiguous directory or filename ahead of a
// coincidental subsequence scattered across segments.
func matchFiles(paths []string, term string, pathOrder bool) fuzzy.Matches {
	if term == "" {
		return nil
	}
	if pathOrder {
		return fuzzy.FindNoSort(term, paths)
	}
	type bestMatch struct {
		score int
		hits  []int
		name  bool
		found bool
	}
	best := make([]bestMatch, len(paths))
	consider := func(pathIndex, score int, hits []int, name, copyHits bool) {
		current := best[pathIndex]
		better := !current.found || score > current.score ||
			(score == current.score && name && !current.name)
		if !better {
			return
		}
		if copyHits {
			hits = slices.Clone(hits)
		}
		best[pathIndex] = bestMatch{score: score, hits: hits, name: name, found: true}
	}

	names := basenameSource(paths)
	for _, match := range fuzzy.FindFromNoSort(term, names) {
		path := paths[match.Index]
		offset := nameOffset(path)
		hits := make([]int, len(match.MatchedIndexes))
		for i, hit := range match.MatchedIndexes {
			hits[i] = offset + hit
		}
		consider(match.Index, scorePathAlignment(path, hits)+filenameMatchBonus, hits, true, false)
	}

	pattern := newFoldPattern(term)
	scratch := make([]int, len(pattern.runes))
	for pathIndex, path := range paths {
		nameStart := nameOffset(path)
		scanFoldMatches(path, pattern, scratch, func(hits []int) {
			name := hits[len(hits)-1] >= nameStart
			score := scorePathAlignment(path, hits)
			if name {
				score += filenameMatchBonus
			}
			consider(pathIndex, score, hits, name, true)
		})
	}

	var remaining []string
	var remainingIndexes []int
	for i := range paths {
		if !best[i].found {
			remaining = append(remaining, paths[i])
			remainingIndexes = append(remainingIndexes, i)
		}
	}
	for _, match := range fuzzy.FindNoSort(term, remaining) {
		pathIndex := remainingIndexes[match.Index]
		path := paths[pathIndex]
		consider(pathIndex, scorePathAlignment(path, match.MatchedIndexes), match.MatchedIndexes, false, false)
	}

	out := make(fuzzy.Matches, 0, len(best))
	for i, match := range best {
		if match.found {
			out = append(out, fuzzy.Match{Index: i, Score: match.score, MatchedIndexes: match.hits})
		}
	}
	return out
}

type basenameSource []string

func (s basenameSource) Len() int { return len(s) }

func (s basenameSource) String(i int) string {
	return s[i][nameOffset(s[i]):]
}

func nameOffset(path string) int {
	return strings.LastIndexByte(path, '/') + 1
}

type foldPattern struct {
	runes  []rune
	prefix []int
}

func newFoldPattern(s string) foldPattern {
	pattern := foldPattern{runes: make([]rune, 0, len(s))}
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		pattern.runes = append(pattern.runes, r)
		s = s[size:]
	}
	pattern.prefix = make([]int, len(pattern.runes))
	width := 0
	for i := 1; i < len(pattern.runes); i++ {
		for width > 0 && !equalFoldRune(pattern.runes[i], pattern.runes[width]) {
			width = pattern.prefix[width-1]
		}
		if equalFoldRune(pattern.runes[i], pattern.runes[width]) {
			width++
		}
		pattern.prefix[i] = width
	}
	return pattern
}

// scanFoldMatches finds every contiguous case-folded occurrence in one
// pass. scratch is reused across matches, so a match is valid only until
// the next one.
func scanFoldMatches(path string, pattern foldPattern, scratch []int, yield func([]int)) {
	width := 0
	for pos := 0; pos < len(path); {
		startByte := pos
		r, size := utf8.DecodeRuneInString(path[pos:])
		pos += size
		for width > 0 && !equalFoldRune(r, pattern.runes[width]) {
			width = pattern.prefix[width-1]
		}
		if equalFoldRune(r, pattern.runes[width]) {
			width++
		}
		if width == len(pattern.runes) {
			scratch[len(scratch)-1] = startByte
			for i := len(scratch) - 1; i > 0; i-- {
				_, size := utf8.DecodeLastRuneInString(path[:scratch[i]])
				scratch[i-1] = scratch[i] - size
			}
			yield(scratch)
			width = pattern.prefix[width-1]
		}
	}
}

// scorePathAlignment scores fixed hit byte positions with the same bonuses
// and penalties as sahilm/fuzzy, but without depending on how that
// library's greedy matcher happened to align them.
func scorePathAlignment(path string, hits []int) int {
	if len(hits) == 0 {
		return 0
	}
	var score, adjacentBonus int
	previousHit, previousWidth := -1, 0
	for i, hit := range hits {
		r, width := utf8.DecodeRuneInString(path[hit:])
		charScore := 0
		if hit == 0 {
			charScore += firstCharMatchBonus
		}
		if hit > 0 {
			last, _ := utf8.DecodeLastRuneInString(path[:hit])
			if unicode.IsLower(last) && unicode.IsUpper(r) {
				charScore += camelCaseMatchBonus
			}
			if isSeparator(last) {
				charScore += matchFollowingSeparatorBonus
			}
		}
		if i > 0 && hit == previousHit+previousWidth {
			bonus := adjacentBonus*2 + adjacentMatchBonus
			adjacentBonus += bonus
			charScore += bonus
		}
		score += charScore
		previousHit, previousWidth = hit, width
	}
	score += max(hits[0]*unmatchedLeadingCharPenalty, maxUnmatchedLeadingPenalty)
	score += len(hits) - len(path)
	return score
}

func isSeparator(r rune) bool {
	return strings.ContainsRune("/-_ .\\", r)
}

// equalFoldRune is strings.EqualFold's single-rune comparison, matching
// the comparison used by sahilm/fuzzy.
func equalFoldRune(tr, sr rune) bool {
	if tr == sr {
		return true
	}
	if tr < sr {
		tr, sr = sr, tr
	}
	if tr < utf8.RuneSelf {
		return 'A' <= sr && sr <= 'Z' && tr == sr+'a'-'A'
	}
	r := unicode.SimpleFold(sr)
	for r != sr && r < tr {
		r = unicode.SimpleFold(r)
	}
	return r == tr
}

func mergeFileRanks(ranks [][]fileRank, limit int) []Scored {
	total := 0
	for _, rank := range ranks {
		total += len(rank)
	}
	if total == 0 {
		return nil
	}
	out := make([]Scored, 0, min(limit, total))
	for len(out) < cap(out) {
		best := -1
		for i, rank := range ranks {
			// Earlier shards win ties to preserve input order.
			if len(rank) > 0 && (best < 0 || rank[0].score > ranks[best][0].score) {
				best = i
			}
		}
		out = append(out, ranks[best][0].result)
		ranks[best] = ranks[best][1:]
	}
	return out
}
