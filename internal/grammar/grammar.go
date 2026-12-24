package grammar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"see/internal/safego"
)

// Hard ReDoS & memory budgets protecting UI responsiveness from untrusted
// declarative syntax grammars (`REQ-NAV-090`).
const (
	MaxGrammarFileBytes = 512 << 10 // 512 KiB
	MaxDynamicLanguages = 32
	MaxRulesPerGrammar  = 512
	MaxNestingDepth     = 16
	MaxLineFuel         = 20_000
	MaxLineBytes        = 1 << 20 // 1 MiB per line highlight cap
	MaxCacheEntries     = 2048
)

var (
	ErrGrammarTooLarge   = errors.New("grammar file exceeds size budget")
	ErrTooManyLanguages  = errors.New("dynamic languages exceed maximum budget")
	ErrTooManyRules      = errors.New("grammar exceeds maximum rule/state budget")
	ErrNestingTooDeep    = errors.New("grammar rule nesting exceeds maximum depth")
	ErrEmptyMatchPattern = errors.New("grammar pattern can match empty string")
)

// TokenKind maps declarative token names to categories.
type TokenKind string

const (
	TokenPlain   TokenKind = "plain"
	TokenKeyword TokenKind = "keyword"
	TokenType    TokenKind = "type"
	TokenString  TokenKind = "string"
	TokenComment TokenKind = "comment"
	TokenNumber  TokenKind = "number"
	TokenFunc    TokenKind = "function"
)

// RuleDef defines one declarative syntax rule in JSON.
type RuleDef struct {
	Name   string    `json:"name"`
	Match  string    `json:"match"`
	Token  TokenKind `json:"token"`
	Nested []RuleDef `json:"nested,omitempty"`
}

// GrammarDef defines one declarative dynamic language grammar.
type GrammarDef struct {
	Name        string    `json:"name"`
	Extensions  []string  `json:"extensions"`
	LineComment string    `json:"lineComment,omitempty"`
	Rules       []RuleDef `json:"rules"`
}

// TokenSpan holds a highlighted byte range [Start, End) on a line.
type TokenSpan struct {
	Start int
	End   int
	Kind  TokenKind
}

// LineHighlight holds the result of fuel-bounded tokenization for one line.
type LineHighlight struct {
	Spans    []TokenSpan
	Degraded bool // true when fuel or line-length budget triggered plain fallback
}

type compiledRule struct {
	name   string
	re     *regexp.Regexp
	token  TokenKind
	nested []*compiledRule
}

// CompiledGrammar is an immutable validated runtime grammar.
type CompiledGrammar struct {
	Def       GrammarDef
	ruleCount int
	rules     []*compiledRule
}

// Compile validates and compiles raw JSON grammar bytes under all hard safety caps.
func Compile(raw []byte) (*CompiledGrammar, error) {
	if len(raw) > MaxGrammarFileBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrGrammarTooLarge, len(raw), MaxGrammarFileBytes)
	}
	var def GrammarDef
	if err := json.Unmarshal(raw, &def); err != nil {
		return nil, err
	}
	if strings.TrimSpace(def.Name) == "" {
		return nil, errors.New("grammar requires non-empty name")
	}
	stateCount := 0
	var compileList func([]RuleDef, int) ([]*compiledRule, error)
	compileList = func(defs []RuleDef, depth int) ([]*compiledRule, error) {
		if depth > MaxNestingDepth {
			return nil, fmt.Errorf("%w: depth %d > %d", ErrNestingTooDeep, depth, MaxNestingDepth)
		}
		var out []*compiledRule
		for _, rd := range defs {
			stateCount++
			if stateCount > MaxRulesPerGrammar {
				return nil, fmt.Errorf("%w: > %d", ErrTooManyRules, MaxRulesPerGrammar)
			}
			if rd.Match == "" {
				return nil, ErrEmptyMatchPattern
			}
			re, err := regexp.Compile(rd.Match)
			if err != nil {
				return nil, fmt.Errorf("rule %q: %w", rd.Name, err)
			}
			// Compile-time empty-match check to prevent infinite match loops.
			if re.MatchString("") {
				return nil, fmt.Errorf("%w: rule %q pattern %q matches empty string", ErrEmptyMatchPattern, rd.Name, rd.Match)
			}
			tok := rd.Token
			if tok == "" {
				tok = TokenPlain
			}
			nested, err := compileList(rd.Nested, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, &compiledRule{name: rd.Name, re: re, token: tok, nested: nested})
		}
		return out, nil
	}
	rules, err := compileList(def.Rules, 1)
	if err != nil {
		return nil, err
	}
	return &CompiledGrammar{Def: def, ruleCount: stateCount, rules: rules}, nil
}

// HighlightLine tokenizes a single line strictly within fuelBudget iterations
// (defaults to MaxLineFuel). If exceeded or line > MaxLineBytes, degrades safely
// to plain text.
func (g *CompiledGrammar) HighlightLine(line string, fuelBudget int) LineHighlight {
	if g == nil || line == "" || len(g.rules) == 0 {
		return LineHighlight{}
	}
	if len(line) > MaxLineBytes {
		return LineHighlight{Degraded: true}
	}
	if fuelBudget <= 0 {
		fuelBudget = MaxLineFuel
	}
	fuel := fuelBudget
	var spans []TokenSpan
	pos := 0
	for pos < len(line) {
		if fuel <= 0 {
			return LineHighlight{Spans: nil, Degraded: true}
		}
		bestStart, bestEnd := -1, -1
		var bestRule *compiledRule
		for _, r := range g.rules {
			fuel--
			if fuel <= 0 {
				return LineHighlight{Spans: nil, Degraded: true}
			}
			loc := r.re.FindStringIndex(line[pos:])
			if loc == nil {
				continue
			}
			s, e := pos+loc[0], pos+loc[1]
			if e <= s {
				continue
			}
			if bestStart < 0 || s < bestStart || (s == bestStart && e > bestEnd) {
				bestStart, bestEnd, bestRule = s, e, r
			}
		}
		if bestRule == nil {
			break
		}
		spans = append(spans, TokenSpan{Start: bestStart, End: bestEnd, Kind: bestRule.token})
		if len(bestRule.nested) > 0 && bestEnd > bestStart {
			// Consume nested budget proportionally
			fuel -= len(bestRule.nested)
		}
		pos = bestEnd
	}
	return LineHighlight{Spans: spans}
}

type registrySnapshot struct {
	gen      uint64
	byExt    map[string]*CompiledGrammar
	byName   map[string]*CompiledGrammar
	grammars []*CompiledGrammar
}

// Registry publishes validated runtime syntax grammars atomically in the
// background with bounded cache eviction (`REQ-NAV-090`).
type Registry struct {
	snap atomic.Pointer[registrySnapshot]

	cacheMu sync.Mutex
	cache   map[string]LineHighlight
	order   []string

	errMu   sync.Mutex
	lastErr error
}

// NewRegistry returns an initialized empty grammar Registry.
func NewRegistry() *Registry {
	r := &Registry{cache: make(map[string]LineHighlight)}
	r.snap.Store(&registrySnapshot{
		byExt:  make(map[string]*CompiledGrammar),
		byName: make(map[string]*CompiledGrammar),
	})
	return r
}

// Generation returns the current atomic published generation.
func (r *Registry) Generation() uint64 { return r.snap.Load().gen }

// LastError returns the most recent grammar validation/load error, if any.
func (r *Registry) LastError() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.lastErr
}

// MatchFile returns the compiled dynamic grammar for path, if any.
func (r *Registry) MatchFile(path string) *CompiledGrammar {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return nil
	}
	return r.snap.Load().byExt[ext]
}

// HighlightLineCached highlights line with bounded LRU/FIFO cache and per-line fuel.
func (r *Registry) HighlightLineCached(g *CompiledGrammar, line string) LineHighlight {
	if g == nil || line == "" {
		return LineHighlight{}
	}
	key := fmt.Sprintf("%s:%d:%s", g.Def.Name, len(line), line)
	if len(line) <= 1024 {
		r.cacheMu.Lock()
		if cached, ok := r.cache[key]; ok {
			r.cacheMu.Unlock()
			return cached
		}
		r.cacheMu.Unlock()
	}
	hl := g.HighlightLine(line, MaxLineFuel)
	if len(line) <= 1024 {
		r.cacheMu.Lock()
		if len(r.cache) >= MaxCacheEntries && len(r.order) > 0 {
			evict := r.order[0]
			r.order = r.order[1:]
			delete(r.cache, evict)
		}
		r.cache[key] = hl
		r.order = append(r.order, key)
		r.cacheMu.Unlock()
	}
	return hl
}

// LoadAsync compiles JSON grammar files from dir in a background goroutine and
// atomically publishes a new generation snapshot without blocking callers.
func (r *Registry) LoadAsync(ctx context.Context, files []string) <-chan error {
	done := make(chan error, 1)
	safego.Go("grammar/load", func() {
		defer close(done)
		if len(files) > MaxDynamicLanguages {
			err := fmt.Errorf("%w: %d > %d", ErrTooManyLanguages, len(files), MaxDynamicLanguages)
			r.recordErr(err)
			done <- err
			return
		}
		next := &registrySnapshot{
			gen:    r.snap.Load().gen + 1,
			byExt:  make(map[string]*CompiledGrammar),
			byName: make(map[string]*CompiledGrammar),
		}
		var errs []error
		for _, p := range files {
			if ctx.Err() != nil {
				done <- ctx.Err()
				return
			}
			info, err := os.Stat(p)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if info.Size() > MaxGrammarFileBytes {
				errs = append(errs, fmt.Errorf("%s: %w", p, ErrGrammarTooLarge))
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			cg, err := Compile(raw)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", p, err))
				continue
			}
			if len(next.grammars) >= MaxDynamicLanguages {
				errs = append(errs, ErrTooManyLanguages)
				break
			}
			next.grammars = append(next.grammars, cg)
			next.byName[cg.Def.Name] = cg
			for _, ext := range cg.Def.Extensions {
				ext = strings.ToLower(strings.TrimSpace(ext))
				if ext != "" && !strings.HasPrefix(ext, ".") {
					ext = "." + ext
				}
				if ext != "" {
					next.byExt[ext] = cg
				}
			}
		}
		r.snap.Store(next)
		r.cacheMu.Lock()
		r.cache = make(map[string]LineHighlight)
		r.order = nil
		r.cacheMu.Unlock()
		joined := errors.Join(errs...)
		r.recordErr(joined)
		done <- joined
	})
	return done
}

func (r *Registry) recordErr(err error) {
	r.errMu.Lock()
	r.lastErr = err
	r.errMu.Unlock()
}
