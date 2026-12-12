package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSidebarPresetsPersistCustomMetrics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Load(path)
	if got := cfg.SidebarPreset(); got != SidebarXcode {
		t.Fatalf("default preset = %q", got)
	}
	for _, tt := range []struct {
		preset string
		want   SidebarMetrics
	}{
		{SidebarXcode, SidebarMetrics{13, 26}},
		{SidebarVSCode, SidebarMetrics{13, 22}},
		{SidebarCustom, SidebarMetrics{15, 34}},
	} {
		cfg.SidebarDensity, cfg.SidebarFontSize, cfg.SidebarRowHeight = tt.preset, 15, 34
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		cfg = Load(path)
		if got := cfg.SidebarMetrics(cfg.SidebarPreset()); cfg.SidebarPreset() != tt.preset || got != tt.want {
			t.Errorf("saved %q, reloaded %q with %+v, want %+v", tt.preset, cfg.SidebarPreset(), got, tt.want)
		}
		if got := cfg.SidebarMetrics(SidebarCustom); got != (SidebarMetrics{15, 34}) {
			t.Errorf("custom metrics lost after saving %q: %+v", tt.preset, got)
		}
	}
}

func TestInvalidSidebarSettingsUseDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"sidebarDensity":"unknown","sidebarFontSize":17,"sidebarRowHeight":19}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Load(path)
	if cfg.SidebarPreset() != SidebarXcode || cfg.SidebarMetrics(SidebarCustom) != (SidebarMetrics{13, 26}) || len(cfg.Issues()) != 3 {
		t.Fatalf("invalid sidebar values did not fall back: %q, %+v, issues %v", cfg.SidebarPreset(), cfg.SidebarMetrics(SidebarCustom), cfg.Issues())
	}
}
