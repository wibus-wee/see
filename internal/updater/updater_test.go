package updater

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDetectChannelAndNonSilentGuidance(t *testing.T) {
	cases := []struct {
		name      string
		ctx       ChannelContext
		wantCh    InstallChannel
		selfUpd   bool
		wantCmdIn string
	}{
		{
			name:      "homebrew",
			ctx:       ChannelContext{OS: "darwin", Executable: "/opt/homebrew/Caskroom/see/0.4.3/See.app/Contents/MacOS/See"},
			wantCh:    ChannelHomebrew,
			selfUpd:   false,
			wantCmdIn: "brew upgrade --cask see",
		},
		{
			name:      "scoop",
			ctx:       ChannelContext{OS: "windows", Executable: `C:\Users\u\scoop\apps\see\current\see.exe`},
			wantCh:    ChannelScoop,
			selfUpd:   false,
			wantCmdIn: "scoop update see",
		},
		{
			name:      "linux-deb",
			ctx:       ChannelContext{OS: "linux", Executable: "/usr/bin/see", HasFile: func(p string) bool { return p == "/var/lib/dpkg/status" }},
			wantCh:    ChannelDeb,
			selfUpd:   false,
			wantCmdIn: ".deb",
		},
		{
			name:      "portable",
			ctx:       ChannelContext{OS: "windows", Executable: `D:\Apps\See\see.exe`, Portable: true},
			wantCh:    ChannelPortable,
			selfUpd:   false,
			wantCmdIn: "portable archive",
		},
		{
			name:      "translocated",
			ctx:       ChannelContext{OS: "darwin", Executable: "/private/var/folders/x/AppTranslocation/ABC/d/See.app/Contents/MacOS/See"},
			wantCh:    ChannelTranslocated,
			selfUpd:   false,
			wantCmdIn: "Move See.app to Applications",
		},
		{
			name:      "standard-self-update",
			ctx:       ChannelContext{OS: "darwin", Executable: "/Applications/See.app/Contents/MacOS/See"},
			wantCh:    ChannelSelfUpdate,
			selfUpd:   true,
			wantCmdIn: "Install Update",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := DetectChannel(tc.ctx)
			if ch != tc.wantCh {
				t.Fatalf("got %s want %s", ch, tc.wantCh)
			}
			if ch.CanSelfUpdate() != tc.selfUpd {
				t.Fatalf("CanSelfUpdate() = %v want %v", ch.CanSelfUpdate(), tc.selfUpd)
			}
			if !ch.ShouldNotifyUpdate() {
				t.Fatal("ShouldNotifyUpdate() must never silently disable notifications")
			}
			if msg := ch.UpgradeInstruction("0.4.4"); !strings.Contains(msg, tc.wantCmdIn) {
				t.Fatalf("UpgradeInstruction = %q missing %q", msg, tc.wantCmdIn)
			}
		})
	}
	if !IsCanary("0.4.3-canary.12") || !strings.Contains(UpdateFeedURL("", "0.4.3-canary.12"), "/download/canary") {
		t.Fatal("canary feed isolation broken")
	}
	if IsCanary("0.4.3") || !strings.Contains(UpdateFeedURL("", "0.4.3"), "/latest/download") {
		t.Fatal("stable feed mismatch")
	}
}

func TestOpenAndVerifyArtifactResistsTOCTOUAndTamper(t *testing.T) {
	dir := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("valid signed installer payload v0.4.3")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(priv, sum[:])

	artPath := filepath.Join(dir, "update.tar.gz")
	if err := os.WriteFile(artPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	// Open & verify while pinned to original FD.
	va, err := OpenAndVerifyArtifact(artPath, sumHex, pub, sig)
	if err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "windows" {
		// Windows enforces sharing/delete locks while the verified FD remains open.
		if remErr := os.Remove(artPath); remErr == nil {
			_ = va.Close()
			t.Fatal("expected Windows open-handle lock to refuse path removal while verified FD is open")
		}
		var out bytes.Buffer
		if err := va.CopyTo(&out); err != nil {
			_ = va.Close()
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), payload) {
			_ = va.Close()
			t.Fatalf("CopyTo bytes mismatch: %q", out.Bytes())
		}
		_ = va.Close()
		if err := os.WriteFile(artPath, []byte("EVIL PAYLOAD"), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		defer va.Close()
		// Attacker replaces artPath on disk between verification and install (TOCTOU swap).
		if err := os.Remove(artPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(artPath, []byte("EVIL PAYLOAD"), 0o600); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		if err := va.CopyTo(&out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), payload) {
			t.Fatalf("CopyTo delivered swapped disk bytes instead of verified FD: %q", out.Bytes())
		}
	}

	// Mutated cache file on disk before verification must fail cleanly.
	evilSum := sha256.Sum256([]byte("EVIL PAYLOAD"))
	if _, err := OpenAndVerifyArtifact(artPath, sumHex, pub, sig); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch, got %v", err)
	}
	if _, err := OpenAndVerifyArtifact(artPath, hex.EncodeToString(evilSum[:]), pub, sig); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid for re-hashed untrusted bytes, got %v", err)
	}
}

func TestDeltaFallbackAndVerifyExecutableReplaced(t *testing.T) {
	dir := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	fullData := []byte("full archive binary")
	fullSum := sha256.Sum256(fullData)
	fullSig := ed25519.Sign(priv, fullSum[:])
	fullPath := filepath.Join(dir, "full.tar.gz")
	if err := os.WriteFile(fullPath, fullData, 0o600); err != nil {
		t.Fatal(err)
	}

	badDeltaPath := filepath.Join(dir, "bad.delta")
	_ = os.WriteFile(badDeltaPath, []byte("corrupt delta"), 0o600)

	plan, err := OpenVerifiedWithFallback(pub,
		&ArtifactSource{Path: badDeltaPath, SHA256Hex: "deadbeef", IsDelta: true},
		func(*VerifiedArtifact) error { return errors.New("should not apply unverified delta") },
		ArtifactSource{Path: fullPath, SHA256Hex: hex.EncodeToString(fullSum[:]), Signature: fullSig},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Artifact.Close()
	if !plan.FallbackUsed || plan.UsedDelta {
		t.Fatalf("expected fallback to full package, got %+v", plan)
	}

	exe := filepath.Join(dir, "see")
	_ = os.WriteFile(exe, []byte("v0.4.2"), 0o755)
	oldHex, _ := FileSHA256(exe)
	if _, err := VerifyExecutableReplaced(exe, oldHex); !errors.Is(err, ErrTargetUnchanged) {
		t.Fatalf("expected ErrTargetUnchanged when binary wasn't replaced, got %v", err)
	}
	_ = os.WriteFile(exe, []byte("v0.4.3"), 0o755)
	if _, err := VerifyExecutableReplaced(exe, oldHex); err != nil {
		t.Fatalf("expected replaced binary verification to pass, got %v", err)
	}
}

func TestSliceChangelogPrereleaseMatchesBaseOrExactSection(t *testing.T) {
	md := `# Changelog
## 0.4.5
- Current release
## 0.4.4
- Earlier release
`
	got := SliceChangelog(md, "", "0.4.5-canary.84")
	if !strings.Contains(got, "## 0.4.5") || strings.Contains(got, "## 0.4.4") {
		t.Fatalf("open-ended prerelease should select base release 0.4.5, got %q", got)
	}
	got = SliceChangelog(md, "0.4.4", "0.4.5-canary.84")
	if !strings.Contains(got, "## 0.4.5") || strings.Contains(got, "## 0.4.4") {
		t.Fatalf("upgrade to prerelease should include 0.4.5, got %q", got)
	}
	got = SliceChangelog(md, "0.4.3", "0.4.5-canary.84")
	if !strings.Contains(got, "## 0.4.5") || !strings.Contains(got, "## 0.4.4") {
		t.Fatalf("multi-version upgrade to prerelease should include 0.4.5 and 0.4.4, got %q", got)
	}

	exact := `# Changelog
## 0.5.0-rc.1
- Release candidate fix
## 0.4.5
- Stable release
`
	got = SliceChangelog(exact, "", "0.5.0-rc.1")
	if !strings.Contains(got, "## 0.5.0-rc.1") || strings.Contains(got, "Stable release") {
		t.Fatalf("exact prerelease section should win over base release, got %q", got)
	}
}

func TestSliceChangelogSanitizationCrashLogsAndDiagnostics(t *testing.T) {
	md := `# Changelog
## Unreleased
- WIP
## 0.4.3
- Feature B <script>alert(1)</script>
- Badge ![](https://evil.example/pixel.png)
## 0.4.2
- Fix A <img src="https://track.example/p.gif" onload="steal()">
## 0.3.10
- Legacy baseline
`
	sliced := SliceChangelog(md, "0.3.10", "0.4.3")
	if !strings.Contains(sliced, "## 0.4.3") || !strings.Contains(sliced, "## 0.4.2") {
		t.Fatalf("expected multi-version range (0.3.10..0.4.3], got %q", sliced)
	}
	if strings.Contains(sliced, "## 0.3.10") || strings.Contains(sliced, "## Unreleased") {
		t.Fatalf("unexpected sections included: %q", sliced)
	}
	clean := SanitizeReleaseNotes(sliced)
	for _, forbidden := range []string{"<script", "alert(1)", "<img", "pixel.png", "track.example", "onload="} {
		if strings.Contains(clean, forbidden) {
			t.Fatalf("sanitized notes leaked %q: %q", forbidden, clean)
		}
	}
	if !strings.Contains(clean, "Feature B") || !strings.Contains(clean, "Fix A") {
		t.Fatalf("sanitization removed legitimate text: %q", clean)
	}

	cw := NewCrashLogWriter(t.TempDir(), 2, 4096)
	base := time.Date(2026, 4, 3, 12, 0, 0, 0, time.UTC)
	var lastPath string
	for i := range 4 {
		p, err := cw.Write(base.Add(time.Duration(i)*time.Second),
			"panic: boom\nGITHUB_TOKEN=ghp_1234567890abcdef1234567890abcdef\nSOURCE_SNIPPET: secretCode()\n")
		if err != nil {
			t.Fatal(err)
		}
		lastPath = p
	}
	rawLog, _ := os.ReadFile(lastPath)
	if strings.Contains(string(rawLog), "ghp_1234567890") || strings.Contains(string(rawLog), "secretCode()") {
		t.Fatalf("crash log leaked secret or code snippet: %q", rawLog)
	}
	entries, _ := os.ReadDir(filepath.Dir(lastPath))
	if len(entries) != 2 {
		t.Fatalf("expected crash log rotation maxFiles=2, got %d", len(entries))
	}

	summary := DiagnosticInfo{
		Version:       "0.4.3",
		OS:            "darwin",
		Arch:          "arm64",
		DisplayServer: "Cocoa (AppKit)",
		Channel:       ChannelHomebrew,
		Portable:      false,
	}.FormatIssueSummary()
	for _, field := range []string{"See Version: 0.4.3", "OS / Arch: darwin/arm64", "Display Server: Cocoa (AppKit)", "Install Channel: homebrew", "Portable Mode: false"} {
		if !strings.Contains(summary, field) {
			t.Fatalf("diagnostic summary missing %q: %q", field, summary)
		}
	}
}

func TestCurrentDiagnosticInfoAndFormatIssueSummaryContext(t *testing.T) {
	info := CurrentDiagnosticInfo("0.5.0", ChannelSelfUpdate, true)
	if info.OSVersion == "" {
		t.Fatalf("expected CurrentDiagnosticInfo to populate OSVersion on %s", runtime.GOOS)
	}

	cacheDir := t.TempDir()
	if got := LatestCrashLog(cacheDir); got != "" {
		t.Fatalf("LatestCrashLog(empty) = %q, want empty", got)
	}
	cw := NewCrashLogWriter(cacheDir, 5, 4096)
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	first, err := cw.Write(base, "panic: first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := cw.Write(base.Add(time.Second), "panic: second")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("expected distinct crash log paths, got %q", second)
	}
	if got := LatestCrashLog(cacheDir); got != second {
		t.Fatalf("LatestCrashLog = %q, want %q", got, second)
	}

	info.LogsDir = filepath.Join(cacheDir, "logs")
	info.LatestCrashPath = second
	summaryNoDrops := info.FormatIssueSummary()
	for _, want := range []string{
		"See Version: 0.5.0",
		"(" + info.OSVersion + ")",
		"Logs Directory: " + info.LogsDir,
		"Latest Crash Report: " + second,
	} {
		if !strings.Contains(summaryNoDrops, want) {
			t.Fatalf("FormatIssueSummary missing %q:\n%s", want, summaryNoDrops)
		}
	}
	if strings.Contains(summaryNoDrops, "Dropped Log Entries:") {
		t.Fatalf("expected Dropped Log Entries omitted when zero:\n%s", summaryNoDrops)
	}

	info.DroppedLogCount = 17
	summaryWithDrops := info.FormatIssueSummary()
	if !strings.Contains(summaryWithDrops, "Dropped Log Entries: 17") {
		t.Fatalf("expected Dropped Log Entries: 17:\n%s", summaryWithDrops)
	}
}
