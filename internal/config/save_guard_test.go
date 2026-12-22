package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveSkipsConfigRewriteWhenPreferencesUnchanged(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	c := Load(cfgPath)
	c.FontSize = 15
	if err := c.Save(); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	// Set config.json mtime to the past so any rewrite is unambiguously detected.
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(cfgPath, past, past); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	beforeInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat before: %v", err)
	}

	// Mutate session/state-only fields and call Save.
	c.LastWorkspace = "/tmp/project-a"
	c.AddRecent("/tmp/project-a")
	c.Trust("/tmp/project-a")
	if err := c.Save(); err != nil {
		t.Fatalf("session-only Save: %v", err)
	}

	afterInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat after: %v", err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("config.json was rewritten on session-only save: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}

	// Verify state.json was persisted with the updated session state.
	st, err := LoadState(StatePath(cfgPath))
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if st.LastWorkspace != "/tmp/project-a" {
		t.Fatalf("state.json LastWorkspace = %q, want /tmp/project-a", st.LastWorkspace)
	}

	// Mutating a preference must rewrite config.json and update MatchesDiskDigest.
	c.FontSize = 18
	if err := c.Save(); err != nil {
		t.Fatalf("preference Save: %v", err)
	}
	updatedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !c.MatchesDiskDigest(updatedBytes) {
		t.Fatal("MatchesDiskDigest returned false for just-saved config bytes")
	}
	if c.MatchesDiskDigest([]byte(`{"editorFontSize": 19}`)) {
		t.Fatal("MatchesDiskDigest returned true for modified bytes")
	}

	// Reloading from disk records the loaded digest so a subsequent session-only
	// Save also skips rewriting config.json.
	reloaded := Load(cfgPath)
	if !reloaded.MatchesDiskDigest(updatedBytes) {
		t.Fatal("reloaded config did not record loaded disk digest")
	}
	if err := os.Chtimes(cfgPath, past, past); err != nil {
		t.Fatalf("Chtimes reloaded: %v", err)
	}
	reloaded.LastWorkspace = "/tmp/project-b"
	if err := reloaded.Save(); err != nil {
		t.Fatalf("reloaded session-only Save: %v", err)
	}
	reloadedInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat reloaded: %v", err)
	}
	if !reloadedInfo.ModTime().Equal(past) {
		t.Fatalf("reloaded config.json was rewritten on session-only save: got=%v want=%v", reloadedInfo.ModTime(), past)
	}

	// SetPath to a new location invalidates the digest so Save writes the new file.
	newPath := filepath.Join(dir, "other", "config.json")
	reloaded.SetPath(newPath)
	if reloaded.MatchesDiskDigest(updatedBytes) {
		t.Fatal("SetPath did not clear previous disk digest")
	}
	if err := reloaded.Save(); err != nil {
		t.Fatalf("Save to new path: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("expected Save after SetPath to write %s: %v", newPath, err)
	}
}
