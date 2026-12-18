package theme

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCustomJSONThemeApplyForkAndErrorCoordinates(t *testing.T) {
	dir := t.TempDir()
	draftPath, err := ForkThemeDraft(true, "Midnight Slate", dir)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := LoadThemeFile(draftPath)
	if err != nil {
		t.Fatal(err)
	}
	ut, ed, pal := ApplyCustom(ui.DarkTheme(), 1, ct)
	if pal.Editor != Dark.Editor || ut.Background != Dark.Editor || ed.Background != Dark.Editor {
		t.Fatalf("forked draft baseline mismatch")
	}

	// Custom override updates UI and editor colors cleanly.
	override := `{
  "name": "Override",
  "base": "dark",
  "ui": { "editor": "#101820" }
}`
	ovPath := filepath.Join(dir, "override.json")
	if err := os.WriteFile(ovPath, []byte(override), 0o600); err != nil {
		t.Fatal(err)
	}
	ct2, err := LoadThemeFile(ovPath)
	if err != nil {
		t.Fatal(err)
	}
	ut2, ed2, pal2 := ApplyCustom(ui.DarkTheme(), 1, ct2)
	want := s.RGB(0x10, 0x18, 0x20)
	if pal2.Editor != want || ut2.Background != want || ed2.Background != want {
		t.Fatalf("override not applied: pal=%v ut=%v ed=%v", pal2.Editor, ut2.Background, ed2.Background)
	}

	// Invalid hex color reports exact file:line:col.
	bad := "{\n  \"name\": \"Bad\",\n  \"ui\": {\n    \"editor\": \"not-a-color\"\n  }\n}"
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadThemeFile(badPath); err == nil || !strings.Contains(err.Error(), ":4:") {
		t.Fatalf("expected line 4 error coordinate, got %v", err)
	}
}

func TestThirdPartyThemeImportConfinesIncludesAndBlocksSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test")
	}
	root := t.TempDir()
	allowed := filepath.Join(root, "themes")
	outside := filepath.Join(root, "secret.json")
	if err := os.MkdirAll(allowed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte(`{"type":"dark","colors":{"editor.background":"#000000"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Legitimate nested include inside allowed dir succeeds.
	baseTheme := `{
  // comment allowed in VS Code themes
  "type": "dark",
  "colors": {
    "editor.background": "#112233",
    "editor.foreground": "#eeeeee",
  }
}`
	if err := os.WriteFile(filepath.Join(allowed, "base.json"), []byte(baseTheme), 0o600); err != nil {
		t.Fatal(err)
	}
	childTheme := `{
  "name": "Child Theme",
  "include": "./base.json",
  "colors": { "sideBar.background": "#0a0b0c" }
}`
	childPath := filepath.Join(allowed, "child.json")
	if err := os.WriteFile(childPath, []byte(childTheme), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := ImportThirdPartyTheme(childPath, allowed)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Raw.UI["editor"] != "#112233" || imported.Raw.UI["sidebar"] != "#0a0b0c" {
		t.Fatalf("unexpected imported theme colors: %+v", imported.Raw.UI)
	}

	// Symlink escaping allowedRoot must fail with ErrImportEscapesRoot.
	escapeLink := filepath.Join(allowed, "escape-link.json")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	escTheme := filepath.Join(allowed, "evil.json")
	if err := os.WriteFile(escTheme, []byte(`{"name":"Evil","include":"./escape-link.json"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportThirdPartyTheme(escTheme, allowed); !errors.Is(err, ErrImportEscapesRoot) {
		t.Fatalf("expected ErrImportEscapesRoot, got %v", err)
	}

	// Cyclic include must fail with ErrImportCycle.
	cycA := filepath.Join(allowed, "cycA.json")
	cycB := filepath.Join(allowed, "cycB.json")
	_ = os.WriteFile(cycA, []byte(`{"include":"./cycB.json"}`), 0o600)
	_ = os.WriteFile(cycB, []byte(`{"include":"./cycA.json"}`), 0o600)
	if _, err := ImportThirdPartyTheme(cycA, allowed); !errors.Is(err, ErrImportCycle) {
		t.Fatalf("expected ErrImportCycle, got %v", err)
	}
}
