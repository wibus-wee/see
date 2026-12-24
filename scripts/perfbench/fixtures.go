package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

// FixtureScale scales deterministic corpus sizes for quick smoke vs full CI budget runs.
type FixtureScale struct {
	Name          string
	HundredKLines int
	LogBytes      int
	MarkdownSecs  int
}

var (
	ScaleQuick = FixtureScale{
		Name:          "quick",
		HundredKLines: 20_000,
		LogBytes:      2 << 20,
		MarkdownSecs:  120,
	}
	ScaleFull = FixtureScale{
		Name:          "full",
		HundredKLines: 100_000,
		LogBytes:      16 << 20,
		MarkdownSecs:  400,
	}
)

// FixtureSet holds deterministic synthetic files and isolated temp home/config paths.
type FixtureSet struct {
	Root          string
	ConfigHome    string
	DataHome      string
	HundredKFile  string
	HugeLogFile   string
	ComplexMDFile string
}

// BuildDeterministicFixtures generates a reproducible benchmark dataset using a fixed PRNG seed.
func BuildDeterministicFixtures(baseDir string, scale FixtureScale) (FixtureSet, error) {
	rng := rand.New(rand.NewSource(20260403))
	root := filepath.Join(baseDir, "workspace")
	cfgHome := filepath.Join(baseDir, "isolated-config")
	dataHome := filepath.Join(baseDir, "isolated-data")
	for _, dir := range []string{root, cfgHome, dataHome} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return FixtureSet{}, err
		}
	}

	fs := FixtureSet{
		Root:          root,
		ConfigHome:    cfgHome,
		DataHome:      dataHome,
		HundredKFile:  filepath.Join(root, "hundred_k.go"),
		HugeLogFile:   filepath.Join(root, "huge.log"),
		ComplexMDFile: filepath.Join(root, "COMPLEX.md"),
	}

	tokens := []string{"alpha", "beta", "gamma", "delta", "resolveSymbol", "computeBudget", "handleEvent"}

	var hk strings.Builder
	hk.Grow(scale.HundredKLines * 44)
	hk.WriteString("package main\n")
	for i := 1; i < scale.HundredKLines; i++ {
		tok := tokens[rng.Intn(len(tokens))]
		fmt.Fprintf(&hk, "func f_%06d(x int) int { /* %s */ return x + %d }\n", i, tok, i%97)
	}
	if err := os.WriteFile(fs.HundredKFile, []byte(hk.String()), 0o644); err != nil {
		return FixtureSet{}, err
	}

	var lg strings.Builder
	lg.Grow(scale.LogBytes + 128)
	lineTemplate := "2026-04-03T12:00:00Z INFO worker=%02d event=%s status=200 latency_us=%04d\n"
	for lg.Len() < scale.LogBytes {
		tok := tokens[rng.Intn(len(tokens))]
		fmt.Fprintf(&lg, lineTemplate, rng.Intn(16), tok, rng.Intn(2500))
	}
	if err := os.WriteFile(fs.HugeLogFile, []byte(lg.String()), 0o644); err != nil {
		return FixtureSet{}, err
	}

	var md strings.Builder
	md.WriteString("<div align=\"center\">\n\n# Benchmark Document\n\n</div>\n\n")
	for s := 0; s < scale.MarkdownSecs; s++ {
		fmt.Fprintf(&md, "## Section %d (%s)\n\n", s, tokens[rng.Intn(len(tokens))])
		md.WriteString("- Bullet item with `inlineCode()` and **bold** text.\n")
		md.WriteString("```go\nfunc demo() int { return 42 }\n```\n\n")
		if s%10 == 0 {
			fmt.Fprintf(&md, "<details>\n<summary><strong>Details %d</strong></summary>\n\nExpanded note for `%s`.\n\n</details>\n\n", s, tokens[rng.Intn(len(tokens))])
		}
	}
	if err := os.WriteFile(fs.ComplexMDFile, []byte(md.String()), 0o644); err != nil {
		return FixtureSet{}, err
	}

	return fs, nil
}
