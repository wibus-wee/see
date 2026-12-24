package main

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestPlanAppShards(t *testing.T) {
	names, err := listTests("TestOpen\r\nTestOpenOther\r\nBenchmarkOpen\r\nFuzzOpen\r\nExampleOpen\r\n")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"TestOpen", "FuzzOpen"}, {"TestOpenOther", "ExampleOpen"}}
	if got := splitTests(names, 2); !reflect.DeepEqual(got, want) {
		t.Fatalf("shards = %v, want %v", got, want)
	}
	filter := regexp.MustCompile(pattern(want[0]))
	if !filter.MatchString("TestOpen") || filter.MatchString("TestOpenOther") {
		t.Fatalf("filter is not exact: %s", filter)
	}
	for _, input := range []string{"", "TestOpen\nTestOpen\n", "unrecognized\n"} {
		if _, err := listTests(input); err == nil {
			t.Errorf("accepted test list %q", input)
		}
	}
}

func TestBatchPatternsStayWithinCommandLineLimit(t *testing.T) {
	first := "Test" + strings.Repeat("A", patternLimit/2)
	second := "Test" + strings.Repeat("B", patternLimit/2)
	groups := batches([]string{first, second, "TestShort"})
	want := [][]string{{first}, {second, "TestShort"}}
	if !reflect.DeepEqual(groups, want) {
		t.Fatal("failed to split a long filter without dropping tests")
	}
	for _, group := range groups {
		if len(pattern(group)) > patternLimit {
			t.Fatal("filter exceeds command-line budget")
		}
	}
}

func TestCheckResults(t *testing.T) {
	const started = `{"Action":"run","Test":"TestOpen"}`
	const passed = `{"Action":"pass","Test":"TestOpen"}`
	const skipped = `{"Action":"skip","Test":"TestOpen"}`
	const failed = `{"Action":"fail","Test":"TestOpen"}`
	const subtest = `{"Action":"run","Test":"TestOpen/sub"}` + `{"Action":"pass","Test":"TestOpen/sub"}`
	for _, tc := range []struct {
		name, events    string
		passed, skipped int
		wantErr         bool
	}{
		{"pass", started + subtest + passed, 1, 0, false},
		{"skip", started + skipped, 0, 1, false},
		{"missing", "", 0, 0, true},
		{"unfinished", started, 0, 0, true},
		{"never started", passed, 1, 0, true},
		{"duplicate", started + started + passed, 1, 0, true},
		{"unexpected", started + passed + `{"Action":"run","Test":"TestOther"}`, 1, 0, true},
		{"failed", started + failed, 0, 0, true},
		{"malformed", started + passed + "{", 1, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkResults(strings.NewReader(tc.events), []string{"TestOpen"})
			if (got.err != nil) != tc.wantErr || got.passed != tc.passed || got.skipped != tc.skipped {
				t.Fatalf("result = %+v", got.result)
			}
		})
	}
}

func TestRaceCommandArgs(t *testing.T) {
	pkgs := []string{"see/internal/ipc", "see/internal/avatar"}

	if got, want := nonAppTestArgs(pkgs, false), []string{"test", "-count=1", "-timeout=15m", "see/internal/ipc", "see/internal/avatar"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nonAppTestArgs(false) = %v, want %v", got, want)
	}
	if got, want := nonAppTestArgs(pkgs, true), []string{"test", "-race", "-count=1", "-timeout=15m", "see/internal/ipc", "see/internal/avatar"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nonAppTestArgs(true) = %v, want %v", got, want)
	}
	if got, want := appBuildArgs("/tmp/app.test", false), []string{"test", "-c", "-o", "/tmp/app.test", app}; !reflect.DeepEqual(got, want) {
		t.Fatalf("appBuildArgs(false) = %v, want %v", got, want)
	}
	if got, want := appBuildArgs("/tmp/app.test", true), []string{"test", "-race", "-c", "-o", "/tmp/app.test", app}; !reflect.DeepEqual(got, want) {
		t.Fatalf("appBuildArgs(true) = %v, want %v", got, want)
	}
}

func TestFilterPackages(t *testing.T) {
	allPkgs := []string{
		app,
		"see/internal/arch",
		"see/internal/ipc",
		"see/locales",
		"see/scripts/perfbench",
	}

	for _, tc := range []struct {
		name    string
		listed  []string
		rawSkip string
		want    []string
		wantErr bool
	}{
		{
			name:    "empty skip preserves all non-app packages",
			listed:  allPkgs,
			rawSkip: "",
			want:    []string{"see/internal/arch", "see/internal/ipc", "see/locales", "see/scripts/perfbench"},
		},
		{
			name:    "comma-separated list with whitespace and empty entries",
			listed:  allPkgs,
			rawSkip: " see/internal/arch , , see/locales,  see/scripts/perfbench ",
			want:    []string{"see/internal/ipc"},
		},
		{
			name:    "refuses to skip see/internal/app",
			listed:  allPkgs,
			rawSkip: "see/internal/app,see/locales",
			want:    []string{"see/internal/arch", "see/internal/ipc", "see/scripts/perfbench"},
		},
		{
			name:    "empty non-app result when all non-app packages skipped",
			listed:  []string{app, "see/internal/arch", "see/locales"},
			rawSkip: "see/internal/arch,see/locales",
			want:    nil,
		},
		{
			name:    "errors when see/internal/app is missing",
			listed:  []string{"see/internal/arch", "see/locales"},
			rawSkip: "see/internal/arch",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skip := parseSkipList(tc.rawSkip)
			if skip[app] {
				t.Fatalf("parseSkipList(%q) must not include %s", tc.rawSkip, app)
			}
			got, err := filterPackages(tc.listed, skip)
			if (err != nil) != tc.wantErr {
				t.Fatalf("filterPackages() err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("filterPackages() = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("filterPackages directly refuses to skip see/internal/app", func(t *testing.T) {
		got, err := filterPackages([]string{app, "see/internal/ipc"}, map[string]bool{app: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"see/internal/ipc"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("filterPackages() = %v, want %v", got, want)
		}
	})
}
