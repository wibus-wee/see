package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeterministicFixturesReproducible(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	fa, err := BuildDeterministicFixtures(dirA, ScaleQuick)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := BuildDeterministicFixtures(dirB, ScaleQuick)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"hundred_k.go", "huge.log", "minified.json", "COMPLEX.md", filepath.Join("pkg", "mod00.go")} {
		ba, err := os.ReadFile(filepath.Join(fa.Root, rel))
		if err != nil {
			t.Fatal(err)
		}
		bb, err := os.ReadFile(filepath.Join(fb.Root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if string(ba) != string(bb) {
			t.Fatalf("fixture %s differed between seeded runs", rel)
		}
	}
}

func TestP95MsPreservesSubMicrosecondMeasurements(t *testing.T) {
	if got := p95Ms([]time.Duration{500 * time.Nanosecond}); got != 0.0005 {
		t.Fatalf("expected 500ns to report as 0.0005ms, got %v", got)
	}
}

func TestPerfBenchBudgetPassAndRegressionCatch(t *testing.T) {
	rep, err := runBenchmarks(t.TempDir(), ScaleQuick, defaultBudgets(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Passed {
		t.Fatalf("expected quick perfbench suite to pass within budgets: %+v", rep.Metrics)
	}
	for _, metric := range rep.Metrics {
		if metric.ObservedMs <= 0 {
			t.Fatalf("expected positive measurement for %s: %+v", metric.Name, rep.Metrics)
		}
	}

	tight := defaultBudgets()
	tight.DiffComputeP95 = 0.0001
	failRep, err := runBenchmarks(t.TempDir(), ScaleQuick, tight, "")
	if err != nil {
		t.Fatal(err)
	}
	if failRep.Passed {
		t.Fatalf("expected impossible diffview budget to fail regression check: %+v", failRep.Metrics)
	}
}
