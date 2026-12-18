package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"see/internal/diffview"
	"see/internal/largedoc"
	"see/internal/preview"
	"see/internal/search"
	"see/internal/syntaxhl"
)

// MetricResult captures one benchmark check against a hard budget.
type MetricResult struct {
	Name        string  `json:"name"`
	ObservedMs  float64 `json:"observedMs"`
	BudgetMs    float64 `json:"budgetMs"`
	Samples     int     `json:"samples"`
	Passed      bool    `json:"passed"`
	ExtraDetail string  `json:"extraDetail,omitempty"`
}

// Report is the structured output of a perfbench run.
type Report struct {
	Suite      string         `json:"suite"`
	Passed     bool           `json:"passed"`
	Metrics    []MetricResult `json:"metrics"`
	FixtureDir string         `json:"fixtureDir,omitempty"`
}

// BudgetConfig controls hard regression ceilings (generous enough for noisy CI runners,
// strict enough to catch multi-millisecond O(N^2) regressions or injected delays).
type BudgetConfig struct {
	FixtureGenMs        float64
	LargeDocViewportP95 float64
	SyntaxViewportP95   float64
	DiffComputeP95      float64
	SearchMatchP95      float64
	PreviewMarkdownMs   float64
	BinaryStartupMs     float64
}

func defaultBudgets() BudgetConfig {
	return BudgetConfig{
		FixtureGenMs:        10_000,
		LargeDocViewportP95: 25,
		SyntaxViewportP95:   15,
		DiffComputeP95:      100,
		SearchMatchP95:      50,
		PreviewMarkdownMs:   25,
		BinaryStartupMs:     3000,
	}
}

func main() {
	suite := flag.String("suite", "quick", "benchmark suite: quick or full")
	asJSON := flag.Bool("json", false, "emit structured JSON report")
	binary := flag.String("binary", "", "optional path to built see release binary for headless CLI startup check")
	flag.Parse()

	scale := ScaleQuick
	if *suite == "full" {
		scale = ScaleFull
	} else if *suite != "quick" {
		fmt.Fprintf(os.Stderr, "unknown suite %q (want quick or full)\n", *suite)
		os.Exit(2)
	}

	tmpDir, err := os.MkdirTemp("", "see-perfbench-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "mkdtemp: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmpDir)

	rep, err := runBenchmarks(tmpDir, scale, defaultBudgets(), *binary)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench error: %v\n", err)
		os.Exit(1)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		for _, m := range rep.Metrics {
			status := "PASS"
			if !m.Passed {
				status = "FAIL"
			}
			fmt.Printf("%-26s %s  observed=%.3fms  budget=%.3fms  samples=%d %s\n",
				m.Name, status, m.ObservedMs, m.BudgetMs, m.Samples, m.ExtraDetail)
		}
	}
	if !rep.Passed {
		os.Exit(1)
	}
}

func runBenchmarks(baseDir string, scale FixtureScale, budgets BudgetConfig, releaseBinary string) (Report, error) {
	rep := Report{Suite: scale.Name, Passed: true}

	t0 := time.Now()
	fs, err := BuildDeterministicFixtures(baseDir, scale)
	if err != nil {
		return rep, err
	}
	fixMs := float64(time.Since(t0).Microseconds()) / 1000.0
	rep.Metrics = append(rep.Metrics, checkMetric("fixture_gen", fixMs, budgets.FixtureGenMs, 1, ""))

	// 1. LargeDoc open + 60 viewport scroll steps.
	doc, err := largedoc.Open(fs.HugeLogFile, largedoc.Options{SmallLimit: 256 << 10})
	if err != nil {
		return rep, fmt.Errorf("largedoc.Open: %w", err)
	}
	totalLines := doc.LineCount()
	var vpSamples []time.Duration
	step := max(int64(1), totalLines/60)
	for line := int64(0); line < totalLines && len(vpSamples) < 60; line += step {
		s := time.Now()
		lines, vErr := doc.Viewport(context.Background(), line, 80)
		d := time.Since(s)
		if vErr != nil {
			_ = doc.Close()
			return rep, fmt.Errorf("largedoc.Viewport: %w", vErr)
		}
		if len(lines) == 0 {
			_ = doc.Close()
			return rep, errors.New("largedoc.Viewport returned zero lines")
		}
		vpSamples = append(vpSamples, d)
	}
	_ = doc.Close()
	rep.Metrics = append(rep.Metrics, checkMetric("largedoc_viewport_p95", p95Ms(vpSamples), budgets.LargeDocViewportP95, len(vpSamples), fmt.Sprintf("lines=%d", totalLines)))

	// 2. Windowed syntaxhl over 80-line scroll slices from hundred_k.go.
	rawHK, err := os.ReadFile(fs.HundredKFile)
	if err != nil {
		return rep, err
	}
	hkLines := strings.Split(string(rawHK), "\n")
	eng := syntaxhl.New(int64(len(rawHK)), 64<<10)
	var hlSamples []time.Duration
	for off := 0; off+80 < len(hkLines) && len(hlSamples) < 50; off += max(1, len(hkLines)/50) {
		lookback := max(0, off-40)
		slice := hkLines[lookback : off+80]
		s := time.Now()
		toks := eng.HighlightWindow(int64(lookback), int64(off), slice)
		d := time.Since(s)
		if len(toks) == 0 {
			return rep, errors.New("HighlightWindow returned zero lines")
		}
		hlSamples = append(hlSamples, d)
	}
	rep.Metrics = append(rep.Metrics, checkMetric("syntaxhl_window_p95", p95Ms(hlSamples), budgets.SyntaxViewportP95, len(hlSamples), ""))

	// 3. DiffView Myers + word highlights over realistic source chunk.
	nDiff := min(800, len(hkLines))
	oldSlice := hkLines[:nDiff]
	newSlice := slices.Clone(oldSlice)
	for i := 10; i < len(newSlice); i += 40 {
		newSlice[i] = strings.Replace(newSlice[i], "return", "yield", 1)
	}
	var diffSamples []time.Duration
	for range 12 {
		s := time.Now()
		res := diffview.Compute(oldSlice, newSlice, diffview.Options{IndentHeuristic: true})
		d := time.Since(s)
		if len(res.Hunks) == 0 {
			return rep, errors.New("diffview.Compute produced empty diff")
		}
		diffSamples = append(diffSamples, d)
	}
	rep.Metrics = append(rep.Metrics, checkMetric("diffview_compute_p95", p95Ms(diffSamples), budgets.DiffComputeP95, len(diffSamples), ""))

	// 4. Search regex/prefilter matching over hundred_k.go.
	m, err := search.CompileMatcher(search.Options{Query: "resolveSymbol", Regexp: false})
	if err != nil {
		return rep, err
	}
	rawStr := string(rawHK)
	var searchSamples []time.Duration
	for range 10 {
		s := time.Now()
		hits, _ := m.SearchText(rawStr, 500)
		d := time.Since(s)
		if len(hits) == 0 {
			return rep, errors.New("search matcher produced zero hits on deterministic fixture")
		}
		searchSamples = append(searchSamples, d)
	}
	rep.Metrics = append(rep.Metrics, checkMetric("search_match_p95", p95Ms(searchSamples), budgets.SearchMatchP95, len(searchSamples), ""))

	// 5. Preview Markdown DoS budget verification.
	rawMD, err := os.ReadFile(fs.ComplexMDFile)
	if err != nil {
		return rep, err
	}
	var mdSamples []time.Duration
	for range 15 {
		s := time.Now()
		if err := preview.CheckMarkdown(rawMD, preview.DefaultBudgets()); err != nil {
			return rep, err
		}
		mdSamples = append(mdSamples, time.Since(s))
	}
	rep.Metrics = append(rep.Metrics, checkMetric("preview_markdown_p95", p95Ms(mdSamples), budgets.PreviewMarkdownMs, len(mdSamples), ""))

	// 6. Optional real built binary startup & isolated HOME verification.
	if releaseBinary != "" {
		absBin, err := filepath.Abs(releaseBinary)
		if err != nil {
			return rep, err
		}
		var startSamples []time.Duration
		for range 5 {
			s := time.Now()
			cmd := exec.Command(absBin, "--version")
			cmd.Env = append(os.Environ(),
				"HOME="+fs.ConfigHome,
				"XDG_CONFIG_HOME="+fs.ConfigHome,
				"XDG_DATA_HOME="+fs.DataHome,
			)
			out, runErr := cmd.CombinedOutput()
			d := time.Since(s)
			if runErr != nil && cmd.ProcessState == nil {
				return rep, fmt.Errorf("running release binary: %w (%s)", runErr, out)
			}
			startSamples = append(startSamples, d)
		}
		rep.Metrics = append(rep.Metrics, checkMetric("binary_cli_startup_p95", p95Ms(startSamples), budgets.BinaryStartupMs, len(startSamples), runtime.GOOS+"/"+runtime.GOARCH))
	}

	for _, m := range rep.Metrics {
		if !m.Passed {
			rep.Passed = false
			break
		}
	}
	return rep, nil
}

func checkMetric(name string, observedMs, budgetMs float64, samples int, extra string) MetricResult {
	return MetricResult{
		Name:        name,
		ObservedMs:  observedMs,
		BudgetMs:    budgetMs,
		Samples:     samples,
		Passed:      observedMs <= budgetMs,
		ExtraDetail: extra,
	}
}

func p95Ms(samples []time.Duration) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	idx := (len(cp) - 1) * 95 / 100
	return float64(cp[idx].Microseconds()) / 1000.0
}
