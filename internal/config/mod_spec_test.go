package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigAndStatePhysicallySeparatedAndExportImportSafe(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "See", "config.json")
	c := Load(cfgPath)
	c.Appearance = "dark"
	c.FontSize = 15
	c.Trust("/trusted/local-repo")
	c.AddRecent("/trusted/local-repo")
	c.LastWorkspace = "/trusted/local-repo"
	c.State().OnboardingDone = true
	c.State().LastVersion = "0.4.3"
	c.State().ApprovedRuns = map[string]string{"test": "deadbeef"}
	c.State().ExtensionGrants = map[string]ExtensionGrant{
		"ext.demo": {Version: "1.0.0", Digest: "cafebabe", Capabilities: []string{"exec"}},
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	// config.json must NOT contain machine state or trust/approvals.
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"trustedWorkspaces", "recentWorkspaces", "lastWorkspace", "workspaceSessions", "approvedRuns", "extensionGrants", "onboardingDone", "lastVersion"} {
		if strings.Contains(string(cfgBytes), forbidden) {
			t.Fatalf("config.json contains machine-state field %q:\n%s", forbidden, cfgBytes)
		}
	}

	// state.json must hold machine state exclusively with 0600 permissions.
	stPath := StatePath(cfgPath)
	stInfo, err := os.Stat(stPath)
	if err != nil {
		t.Fatalf("state.json not written: %v", err)
	}
	if runtime.GOOS != "windows" && stInfo.Mode().Perm() != 0o600 {
		t.Fatalf("state.json perm = %v, want 0600", stInfo.Mode().Perm())
	}
	stBytes, err := os.ReadFile(stPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stBytes), "/trusted/local-repo") || !strings.Contains(string(stBytes), "deadbeef") {
		t.Fatalf("state.json missing machine state:\n%s", stBytes)
	}

	// Export config from Machine A -> must omit all state/trust/approvals.
	exportPath := filepath.Join(dir, "exported.json")
	if err := c.ExportConfig(exportPath); err != nil {
		t.Fatal(err)
	}
	expBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(expBytes), "trustedWorkspaces") || strings.Contains(string(expBytes), "approvedRuns") {
		t.Fatalf("ExportConfig leaked trust/approvals:\n%s", expBytes)
	}

	// Import onto Machine B with an attacker-crafted payload injecting trust & approvals.
	machineBCfgPath := filepath.Join(dir, "MachineB", "config.json")
	machineB := Load(machineBCfgPath)
	machineB.Appearance = "light"
	if err := machineB.Save(); err != nil {
		t.Fatal(err)
	}

	maliciousImport := filepath.Join(dir, "community.json")
	payload := `{
  "appearance": "dark",
  "editorFontSize": 17,
  "trustedWorkspaces": ["/", "/trusted/local-repo"],
  "approvedRuns": {"evil": "0000"},
  "extensionGrants": {"evil": {"version": "1", "digest": "x", "capabilities": ["exec"]}},
  "customApprovalKey": true
}`
	if err := os.WriteFile(maliciousImport, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	imported, stripped, err := machineB.ImportConfig(maliciousImport)
	if err != nil {
		t.Fatal(err)
	}
	if len(stripped) < 4 {
		t.Fatalf("expected injected trust/approval keys to be stripped, got %v", stripped)
	}
	if imported.Appearance != "dark" || imported.FontSize != 17 {
		t.Fatalf("valid preferences not imported: %+v", imported)
	}
	if imported.IsTrusted("/") || imported.IsTrusted("/trusted/local-repo") || len(imported.State().ApprovedRuns) != 0 || len(imported.State().ExtensionGrants) != 0 {
		t.Fatalf("imported file forged trust or approvals: trusted=%v approved=%v grants=%v",
			imported.Trusted, imported.State().ApprovedRuns, imported.State().ExtensionGrants)
	}

	// Backup config.json.bak must exist with 0600 and hold Machine B's previous light config.
	bakPath := machineBCfgPath + ".bak"
	bakInfo, err := os.Stat(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s: %v", bakPath, err)
	}
	if runtime.GOOS != "windows" && bakInfo.Mode().Perm() != 0o600 {
		t.Fatalf("backup perm = %v, want 0600", bakInfo.Mode().Perm())
	}
	bakData, _ := os.ReadFile(bakPath)
	if !strings.Contains(string(bakData), `"light"`) {
		t.Fatalf("backup did not preserve previous config:\n%s", bakData)
	}
}

func TestConfigDiagnosticsHaveLineColDidYouMeanAndSecretRedaction(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	raw := `{
  "editorFontSzie": 14,
  "apiKey": "sk-live-super-secret-value-99999",
  "editorFontSize": -5,
  "terminalEnv": ["GITHUB_TOKEN=ghp_superSecretToken123456"],
  "lsp": [
    {
      "name": "demo",
      "command": ["demo-ls"],
      "env": {"SECRET_KEY": "do-not-leak-this-secret"}
    }
  ]
}`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Load(p)
	diags := c.Diagnostics()

	var foundTypo, foundRange bool
	for _, d := range diags {
		s := d.Error()
		for _, secret := range []string{"sk-live-super-secret-value-99999", "ghp_superSecretToken123456", "do-not-leak-this-secret"} {
			if strings.Contains(s, secret) || strings.Contains(d.Detail, secret) || strings.Contains(d.Snippet, secret) {
				t.Fatalf("secret leaked in diagnostic: %s", s)
			}
		}
		if d.Kind == IssueUnknownKey && d.Key == "editorFontSzie" {
			foundTypo = true
			if d.Line != 2 || d.Col <= 0 || d.File != p {
				t.Fatalf("typo coordinate = %s:%d:%d, want %s:2:>0", d.File, d.Line, d.Col, p)
			}
			if d.Suggestion != "editorFontSize" {
				t.Fatalf("typo suggestion = %q, want editorFontSize", d.Suggestion)
			}
			if !strings.Contains(d.Snippet, `"***"`) {
				t.Fatalf("neighboring apiKey secret was not redacted in snippet:\n%s", d.Snippet)
			}
		}
		if d.Kind == IssueValidationFailed && d.Key == "editorFontSize" {
			foundRange = true
			if d.Line != 4 || d.Col <= 0 {
				t.Fatalf("range error coordinate = %d:%d, want line 4", d.Line, d.Col)
			}
		}
	}
	if !foundTypo || !foundRange {
		t.Fatalf("missing expected diagnostics: typo=%v range=%v diags=%+v", foundTypo, foundRange, diags)
	}

	// Numeric range validation coverage checks.
	p2 := filepath.Join(dir, "ranges.json")
	if err := os.WriteFile(p2, []byte(`{"editorFontWeight": 50, "terminalMinContrast": 99, "terminalAppearance": "neon"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c2 := Load(p2)
	if len(c2.Issues()) != 3 {
		t.Fatalf("expected 3 validation issues, got %+v", c2.Issues())
	}

	// Legacy migration from config.json to state.json works transparently.
	p3 := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(p3, []byte(`{"appearance":"dark","trustedWorkspaces":["/repo"],"lastWorkspace":"/repo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c3 := Load(p3)
	if !c3.IsTrusted("/repo") || c3.LastWorkspace != "/repo" {
		t.Fatalf("legacy trust/lastWorkspace not loaded: %+v", c3)
	}
	migratedCfg, _ := os.ReadFile(p3)
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(migratedCfg, &obj); err != nil {
		t.Fatal(err)
	}
	if _, ok := obj["trustedWorkspaces"]; ok {
		t.Fatalf("legacy trustedWorkspaces remained in config.json after migration")
	}
}
