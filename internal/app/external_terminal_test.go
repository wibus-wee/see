package app

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"see/locales"
)

func TestExternalTerminalCommandAcrossPlatformsAndApps(t *testing.T) {
	dir := "/tmp/project"

	// Non-macOS platforms are rejected.
	for _, goos := range []string{"linux", "windows"} {
		if _, err := externalTerminalCommand("Terminal", "", dir, goos); err == nil {
			t.Fatalf("platform %q: expected error, got nil", goos)
		}
	}

	// Custom App requires a non-empty path.
	for _, empty := range []string{"", "   "} {
		if _, err := externalTerminalCommand("Custom App", empty, dir, "darwin"); err == nil {
			t.Fatalf("Custom App with %q: expected error, got nil", empty)
		}
	}

	cases := []struct {
		name     string
		appName  string
		appPath  string
		wantBase string
		wantArgs []string
	}{
		{
			name:     "Custom App",
			appName:  "Custom App",
			appPath:  "/Applications/WezTerm.app",
			wantBase: "open",
			wantArgs: []string{"open", "-a", "/Applications/WezTerm.app", dir},
		},
		{
			name:     "Seedmux",
			appName:  "Seedmux",
			wantBase: "osascript",
			wantArgs: []string{"osascript", "-l", "JavaScript", "-e", seedmuxService, "--", dir},
		},
		{
			name:     "Ghostty",
			appName:  "Ghostty",
			wantBase: "open",
			wantArgs: []string{"open", "-b", "com.mitchellh.ghostty", dir},
		},
		{
			name:     "Rex",
			appName:  "Rex",
			wantBase: "open",
			wantArgs: []string{"open", "-b", "com.superlogical.rex", dir},
		},
		{
			name:     "Terminal default",
			appName:  "Terminal",
			wantBase: "open",
			wantArgs: []string{"open", "-b", "com.apple.Terminal", dir},
		},
		{
			name:     "Unknown falls back to Terminal",
			appName:  "UnknownApp",
			wantBase: "open",
			wantArgs: []string{"open", "-b", "com.apple.Terminal", dir},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := externalTerminalCommand(tc.appName, tc.appPath, dir, "darwin")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := filepath.Base(cmd.Args[0]); got != tc.wantBase {
				t.Fatalf("cmd base = %q, want %q", got, tc.wantBase)
			}
			if !slices.Equal(cmd.Args, tc.wantArgs) {
				t.Fatalf("cmd.Args = %#v, want %#v", cmd.Args, tc.wantArgs)
			}
		})
	}
}

func TestOpenExternalTerminalEmptyRootAndSuccess(t *testing.T) {
	// Empty workspace root fails immediately with MsgOpenAFolderFirst.
	hEmpty := newHarness(t, "")
	hEmpty.clearFeedback()
	hEmpty.a.openExternalTerminal()
	if !hEmpty.hasFeedback(locales.MsgOpenAFolderFirst()) {
		t.Fatalf("feedback = %v, want %q", hEmpty.feedbackTexts(), locales.MsgOpenAFolderFirst())
	}

	// Non-empty workspace root invokes the configured runner with the root directory.
	root := writeTree(t, map[string]string{"a.txt": "hi"})
	h := newHarness(t, root)
	h.a.cfg.ExternalTerminal = "Ghostty"
	h.a.term.termOS = "darwin"

	ran := make(chan []string, 1)
	h.a.term.runExternalTerminal = func(cmd *exec.Cmd) ([]byte, error) {
		ran <- slices.Clone(cmd.Args)
		return nil, nil
	}

	h.clearFeedback()
	h.a.openExternalTerminal()
	args := <-ran
	want := []string{"open", "-b", "com.mitchellh.ghostty", root}
	if !slices.Equal(args, want) {
		t.Fatalf("runner args = %#v, want %#v", args, want)
	}
	if len(h.feedback) != 0 {
		t.Fatalf("unexpected feedback on success: %v", h.feedbackTexts())
	}
}

func TestOpenExternalTerminalAtFailureToastsAndGenGuard(t *testing.T) {
	root := writeTree(t, map[string]string{"a.txt": "hi"})

	// 1. Command-building error (non-macOS) fails synchronously without calling runner.
	h := newHarness(t, root)
	h.a.term.termOS = "linux"
	runnerCalled := false
	h.a.term.runExternalTerminal = func(*exec.Cmd) ([]byte, error) {
		runnerCalled = true
		return nil, nil
	}
	h.clearFeedback()
	h.a.openExternalTerminalAt(root)
	if runnerCalled {
		t.Fatal("runner should not be called when externalTerminalCommand fails")
	}
	if !h.feedbackContains("supported on macOS") {
		t.Fatalf("feedback = %v, want macOS error", h.feedbackTexts())
	}

	// 2. Async runner error with trimmed command output shows failure toast when a.gen matches.
	h.a.cfg.ExternalTerminal = "Rex"
	h.a.term.termOS = "darwin"
	h.a.term.runExternalTerminal = func(*exec.Cmd) ([]byte, error) {
		return []byte("  LSOpenURLsWithRole() failed  \n"), errors.New("exit status 1")
	}
	h.clearFeedback()
	h.a.openExternalTerminalAt(root)
	h.settle(func() bool { return len(h.feedback) > 0 })
	msg, ok := h.feedbackError()
	if !ok || !strings.Contains(msg, "Rex: LSOpenURLsWithRole() failed") {
		t.Fatalf("error toast = (%q, %v), want Rex output detail", msg, ok)
	}

	// 3. Async runner error with empty output falls back to err.Error().
	h.a.term.runExternalTerminal = func(*exec.Cmd) ([]byte, error) {
		return []byte("   "), errors.New("permission denied")
	}
	h.clearFeedback()
	h.a.openExternalTerminalAt(root)
	h.settle(func() bool { return len(h.feedback) > 0 })
	msg, ok = h.feedbackError()
	if !ok || !strings.Contains(msg, "Rex: permission denied") {
		t.Fatalf("error toast = (%q, %v), want err.Error() fallback", msg, ok)
	}

	// 4. Stale a.gen suppresses async failure toast.
	started := make(chan struct{})
	release := make(chan struct{})
	h.a.term.runExternalTerminal = func(*exec.Cmd) ([]byte, error) {
		close(started)
		<-release
		return []byte("late failure"), errors.New("exit status 1")
	}
	h.clearFeedback()
	h.a.openExternalTerminalAt(root)
	<-started
	h.a.gen++
	close(release)
	done := make(chan struct{})
	h.a.post.Post(func() { close(done) })
	h.settle(func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	// Drain any remaining posted callback.
	done2 := make(chan struct{})
	h.a.post.Post(func() { close(done2) })
	h.settle(func() bool {
		select {
		case <-done2:
			return true
		default:
			return false
		}
	})
	if len(h.feedback) != 0 {
		t.Fatalf("stale generation leaked failure toast: %v", h.feedbackTexts())
	}
}
