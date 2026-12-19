package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"see/internal/config"
)

func TestWelcomeRecentsKeepHistoryAfterClosingWorkspace(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for _, p := range []string{first, second} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Load(cfgPath)
	cfg.AddRecent(first)
	cfg.AddRecent(second)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	h := newHarnessWithConfig(t, "", cfg)
	h.a.showWelcome.Set(true)
	h.tt.Frame()

	h.a.openRecent(first)
	h.tt.Frame()
	h.a.closeFolder()
	h.tt.Frame()

	for _, p := range []string{first, second} {
		if !h.tt.HasText(p) {
			t.Errorf("welcome is missing recent folder %q after closing workspace", p)
		}
	}
	reloaded := config.Load(cfgPath)
	if !slices.Equal(reloaded.Recent, []string{first, second}) {
		t.Fatalf("persisted recent folders = %v, want [%s %s]", reloaded.Recent, first, second)
	}
}

func TestWelcomeRecentsRefreshWhenAnotherWindowOpensWorkspace(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	third := filepath.Join(dir, "third")
	for _, p := range []string{first, second, third} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Load(cfgPath)
	cfg.AddRecent(first)
	cfg.AddRecent(second)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	primary := newHarnessWithConfig(t, "", cfg)
	primary.a.showWelcome.Set(true)
	primary.tt.Frame()
	if primary.tt.HasText(third) {
		t.Fatal("welcome listed the not-yet-opened folder")
	}

	child := newHarnessWithConfig(t, "", cfg)
	child.a.openWorkspace(third)
	child.a.closeFolder()
	primary.tt.Frame()

	for _, p := range []string{third, second, first} {
		if !primary.tt.HasText(p) {
			t.Errorf("welcome is missing recent folder %q after another window opened and closed a workspace", p)
		}
	}
	reloaded := config.Load(cfgPath)
	if !slices.Equal(reloaded.Recent, []string{third, second, first}) {
		t.Fatalf("persisted recent folders = %v, want [%s %s %s]", reloaded.Recent, third, second, first)
	}
}
