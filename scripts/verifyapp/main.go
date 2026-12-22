package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const app = "see/internal/app"

// packageTestTimeout bounds each go test batch. The app suite runs on shared
// macOS GitHub runners where a shard can take well over five minutes under
// load; keep this in sync with docs/specs/conformance/lane-c-conformance.md.
const packageTestTimeout = "15m"

// Leave room below the Windows command-line limit, including executable paths.
const patternLimit = 24 << 10

func main() {
	race := flag.Bool("race", false, "run tests with the Go race detector")
	skip := flag.String("skip", "", "comma-separated Go import paths to skip from non-app tests")
	flag.Parse()
	if err := verify(*race, parseSkipList(*skip)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func parseSkipList(raw string) map[string]bool {
	skip := make(map[string]bool)
	for entry := range strings.SplitSeq(raw, ",") {
		pkg := strings.TrimSpace(entry)
		if pkg != "" && pkg != app {
			skip[pkg] = true
		}
	}
	return skip
}

func filterPackages(listed []string, skip map[string]bool) ([]string, error) {
	var nonApp []string
	foundApp := false
	for _, pkg := range listed {
		if pkg == app {
			foundApp = true
			continue
		}
		if skip[pkg] {
			continue
		}
		nonApp = append(nonApp, pkg)
	}
	if !foundApp {
		return nil, fmt.Errorf("go list did not include %s", app)
	}
	return nonApp, nil
}

func nonAppTestArgs(pkgs []string, race bool) []string {
	args := []string{"test"}
	if race {
		args = append(args, "-race")
	}
	args = append(args, "-count=1", "-timeout="+packageTestTimeout)
	return append(args, pkgs...)
}

func appBuildArgs(binary string, race bool) []string {
	args := []string{"test"}
	if race {
		args = append(args, "-race")
	}
	return append(args, "-c", "-o", binary, app)
}

func verify(race bool, skip map[string]bool) error {
	list := exec.Command("go", "list", "./...")
	list.Stderr = os.Stderr
	out, err := list.Output()
	if err != nil {
		return fmt.Errorf("list packages: %w", err)
	}
	nonApp, err := filterPackages(strings.Fields(string(out)), skip)
	if err != nil {
		return err
	}
	if len(nonApp) == 0 {
		return runApp(race)
	}

	rest := exec.Command("go", nonAppTestArgs(nonApp, race)...)
	rest.Stdout, rest.Stderr = os.Stdout, os.Stderr
	if err := rest.Start(); err != nil {
		return fmt.Errorf("start non-app tests: %w", err)
	}
	appErr := runApp(race)
	if err := rest.Wait(); err != nil {
		return errors.Join(appErr, fmt.Errorf("non-app tests: %w", err))
	}
	return appErr
}

func runApp(race bool) error {
	dir, err := os.MkdirTemp("", "see-verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, "app.test")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", appBuildArgs(binary, race)...)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build app tests: %w", err)
	}

	list := exec.Command(binary, "-test.list=.")
	list.Dir = "internal/app"
	list.Stderr = os.Stderr
	out, err := list.Output()
	if err != nil {
		return fmt.Errorf("list app tests: %w", err)
	}
	tests, err := listTests(string(out))
	if err != nil {
		return err
	}

	shards := splitTests(tests, runtime.NumCPU())
	results := make(chan result, len(shards))
	start := time.Now()
	for i, shard := range shards {
		go func() { results <- runShard(binary, i+1, shard) }()
	}
	var passed, skipped int
	var shardErr error
	for range shards {
		r := <-results
		passed += r.passed
		skipped += r.skipped
		shardErr = errors.Join(shardErr, r.err)
	}
	if shardErr != nil {
		return shardErr
	}
	fmt.Printf("ok  \t%s\t%.3fs (%d shards, %d passed, %d skipped)\n", app, time.Since(start).Seconds(), len(shards), passed, skipped)
	return nil
}

var listedName = regexp.MustCompile(`^(Test|Fuzz|Example|Benchmark)[\pL\pN_]*$`)

func listTests(output string) ([]string, error) {
	var tests []string
	seen := make(map[string]bool)
	for line := range strings.Lines(output) {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !listedName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("unexpected output from app -test.list: %q", name)
		}
		seen[name] = true
		if !strings.HasPrefix(name, "Benchmark") {
			tests = append(tests, name)
		}
	}
	if len(tests) == 0 {
		return nil, errors.New("app -test.list found no tests")
	}
	return tests, nil
}

func splitTests(tests []string, cores int) [][]string {
	shards := make([][]string, min(cores, len(tests)))
	for i, name := range tests {
		j := i % len(shards)
		shards[j] = append(shards[j], name)
	}
	return shards
}

func batches(tests []string) [][]string {
	var groups [][]string
	start, size := 0, len("^()$")
	for i, name := range tests {
		add := len(regexp.QuoteMeta(name)) + 1
		if i > start && size+add > patternLimit {
			groups = append(groups, tests[start:i])
			start, size = i, len("^()$")
		}
		size += add
	}
	return append(groups, tests[start:])
}

func pattern(tests []string) string {
	names := make([]string, len(tests))
	for i, name := range tests {
		names[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(names, "|") + ")$"
}

type result struct {
	passed, skipped int
	err             error
}

func runShard(binary string, id int, tests []string) result {
	var total result
	for _, batch := range batches(tests) {
		cmd := exec.Command("go", "tool", "test2json", "-p", app, binary,
			"-test.count=1", "-test.timeout="+packageTestTimeout, "-test.paniconexit0", "-test.v=test2json", "-test.run="+pattern(batch))
		cmd.Dir = "internal/app"
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, runErr := cmd.Output()
		r := checkResults(bytes.NewReader(out), batch)
		if err := errors.Join(runErr, r.err); err != nil {
			total.err = errors.Join(total.err, fmt.Errorf("app shard %d: %w\n%s%s", id, err, r.output.String(), stderr.String()))
		}
		total.passed += r.passed
		total.skipped += r.skipped
	}
	return total
}

type checkedResults struct {
	result
	output strings.Builder
}

func checkResults(events io.Reader, expected []string) *checkedResults {
	type state struct{ started, finished bool }
	tests := make(map[string]state, len(expected))
	for _, name := range expected {
		tests[name] = state{}
	}
	r := &checkedResults{}
	d := json.NewDecoder(events)
	for {
		var e struct{ Action, Test, Output string }
		if err := d.Decode(&e); err != nil {
			if err != io.EOF {
				r.err = errors.Join(r.err, fmt.Errorf("read test2json: %w", err))
			}
			break
		}
		r.output.WriteString(e.Output)
		if e.Action == "fail" {
			r.err = errors.Join(r.err, fmt.Errorf("test failure: %s %s", app, e.Test))
		}
		if e.Test == "" || strings.Contains(e.Test, "/") {
			continue
		}
		s, ok := tests[e.Test]
		if !ok {
			r.err = errors.Join(r.err, fmt.Errorf("unexpected test %s", e.Test))
			continue
		}
		switch e.Action {
		case "run":
			if s.started {
				r.err = errors.Join(r.err, fmt.Errorf("duplicate run: %s", e.Test))
			}
			s.started = true
		case "pass", "skip", "fail":
			if !s.started || s.finished {
				r.err = errors.Join(r.err, fmt.Errorf("unexpected %s event: %s", e.Action, e.Test))
			}
			s.finished = true
			if e.Action == "pass" {
				r.passed++
			} else if e.Action == "skip" {
				r.skipped++
			}
		}
		tests[e.Test] = s
	}
	for _, name := range expected {
		if !tests[name].finished {
			r.err = errors.Join(r.err, fmt.Errorf("test did not finish: %s", name))
		}
	}
	return r
}
