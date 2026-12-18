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
	RegularCount  int
	HundredKLines int
	LogBytes      int
	LongLineBytes int
	MarkdownSecs  int
}

var (
	ScaleQuick = FixtureScale{
		Name:          "quick",
		RegularCount:  24,
		HundredKLines: 20_000,
		LogBytes:      2 << 20,
		LongLineBytes: 512 << 10,
		MarkdownSecs:  120,
	}
	ScaleFull = FixtureScale{
		Name:          "full",
		RegularCount:  64,
		HundredKLines: 100_000,
		LogBytes:      16 << 20,
		LongLineBytes: 2 << 20,
		MarkdownSecs:  400,
	}
)

// FixtureSet holds deterministic synthetic files and isolated temp home/config paths.
type FixtureSet struct {
	Root          string
	ConfigHome    string
	DataHome      string
	RegularGo     string
	HundredKFile  string
	HugeLogFile   string
	LongLineFile  string
	ComplexMDFile string
}

// BuildDeterministicFixtures generates a reproducible benchmark dataset using a fixed PRNG seed.
func BuildDeterministicFixtures(baseDir string, scale FixtureScale) (FixtureSet, error) {
	rng := rand.New(rand.NewSource(20260403))
	root := filepath.Join(baseDir, "workspace")
	cfgHome := filepath.Join(baseDir, "isolated-config")
	dataHome := filepath.Join(baseDir, "isolated-data")
	for _, dir := range []string{root, cfgHome, dataHome, filepath.Join(root, "pkg")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return FixtureSet{}, err
		}
	}

	fs := FixtureSet{
		Root:          root,
		ConfigHome:    cfgHome,
		DataHome:      dataHome,
		RegularGo:     filepath.Join(root, "pkg", "mod00.go"),
		HundredKFile:  filepath.Join(root, "hundred_k.go"),
		HugeLogFile:   filepath.Join(root, "huge.log"),
		LongLineFile:  filepath.Join(root, "minified.json"),
		ComplexMDFile: filepath.Join(root, "COMPLEX.md"),
	}

	tokens := []string{"alpha", "beta", "gamma", "delta", "resolveSymbol", "computeBudget", "handleEvent"}
	for i := 0; i < scale.RegularCount; i++ {
		p := filepath.Join(root, "pkg", fmt.Sprintf("mod%02d.go", i))
		var sb strings.Builder
		sb.WriteString("package pkg\n\n")
		for fn := 0; fn < 40; fn++ {
			tok := tokens[rng.Intn(len(tokens))]
			fmt.Fprintf(&sb, "func fn_%02d_%02d() string { return %q }\n", i, fn, tok)
		}
		if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
			return FixtureSet{}, err
		}
	}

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

	var ll strings.Builder
	ll.Grow(scale.LongLineBytes + 64)
	ll.WriteString(`{"items":[`)
	for ll.Len() < scale.LongLineBytes {
		if ll.Len() > 10 {
			ll.WriteByte(',')
		}
		fmt.Fprintf(&ll, `{"id":%d,"tag":%q}`, rng.Intn(10000), tokens[rng.Intn(len(tokens))])
	}
	ll.WriteString("]}")
	if err := os.WriteFile(fs.LongLineFile, []byte(ll.String()), 0o644); err != nil {
		return FixtureSet{}, err
	}

	var md strings.Builder
	for s := 0; s < scale.MarkdownSecs; s++ {
		fmt.Fprintf(&md, "## Section %d (%s)\n\n", s, tokens[rng.Intn(len(tokens))])
		md.WriteString("- Bullet item with `inlineCode()` and **bold** text.\n")
		md.WriteString("```go\nfunc demo() int { return 42 }\n```\n\n")
	}
	if err := os.WriteFile(fs.ComplexMDFile, []byte(md.String()), 0o644); err != nil {
		return FixtureSet{}, err
	}

	return fs, nil
}
