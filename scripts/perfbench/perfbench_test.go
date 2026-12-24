package main

import (
	"os"
	"path/filepath"
	"runtime"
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
	for _, rel := range []string{"hundred_k.go", "huge.log", "COMPLEX.md"} {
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

func writeHelperBinary(t *testing.T, name, unixBody, windowsBody string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, name+".cmd")
		if err := os.WriteFile(p, []byte(windowsBody), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(unixBody), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPerfbenchBinaryCheckFailsClosedOnNonZeroExit(t *testing.T) {
	failBin := writeHelperBinary(
		t,
		"fail-see",
		"#!/bin/sh\necho 'simulated failure' >&2\nexit 2\n",
		"@echo off\r\necho simulated failure 1>&2\r\nexit /b 2\r\n",
	)
	if _, err := runBenchmarks(t.TempDir(), ScaleQuick, defaultBudgets(), failBin); err == nil {
		t.Fatal("expected runBenchmarks to fail closed when release binary exits non-zero")
	}

	okBin := writeHelperBinary(
		t,
		"ok-see",
		"#!/bin/sh\nif [ \"$1\" = \"--see-cli\" ] && [ \"$2\" = \"--help\" ] && [ \"$#\" -eq 2 ]; then\n  exit 0\nfi\necho \"unexpected args: $*\" >&2\nexit 2\n",
		"@echo off\r\nif \"%~1\"==\"--see-cli\" if \"%~2\"==\"--help\" if \"%~3\"==\"\" exit /b 0\r\necho unexpected args: %* 1>&2\r\nexit /b 2\r\n",
	)
	rep, err := runBenchmarks(t.TempDir(), ScaleQuick, defaultBudgets(), okBin)
	if err != nil {
		t.Fatalf("expected headless --see-cli --help check to pass, got error: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("expected report with valid helper binary to pass: %+v", rep.Metrics)
	}
	foundBinaryMetric := false
	for _, m := range rep.Metrics {
		if m.Name == "binary_cli_startup_p95" {
			foundBinaryMetric = true
			if !m.Passed || m.Samples != 5 {
				t.Fatalf("unexpected binary_cli_startup_p95 metric: %+v", m)
			}
		}
	}
	if !foundBinaryMetric {
		t.Fatalf("missing binary_cli_startup_p95 metric: %+v", rep.Metrics)
	}
}
