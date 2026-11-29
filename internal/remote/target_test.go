package remote

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		in   string
		want Target
		uri  string
	}{
		{
			in:   "ssh://alice@example.com/home/alice/proj",
			want: Target{User: "alice", Host: "example.com", Path: "/home/alice/proj"},
			uri:  "ssh://alice@example.com/home/alice/proj",
		},
		{
			in:   "ssh://alice@example.com:2222/srv/app?bin=%2Fopt%2Fsee",
			want: Target{User: "alice", Host: "example.com", Port: 2222, Path: "/srv/app", Binary: "/opt/see"},
			uri:  "ssh://alice@example.com:2222/srv/app?bin=%2Fopt%2Fsee",
		},
		{
			in:   "alice@devbox:/home/alice/proj",
			want: Target{User: "alice", Host: "devbox", Path: "/home/alice/proj"},
			uri:  "ssh://alice@devbox/home/alice/proj",
		},
		{
			in:   "devbox:~/code/see",
			want: Target{Host: "devbox", Path: "~/code/see"},
			uri:  "ssh://devbox/~/code/see",
		},
		{
			in:   "ssh://devbox/~/code/see",
			want: Target{Host: "devbox", Path: "~/code/see"},
			uri:  "ssh://devbox/~/code/see",
		},
		{
			in:   "[::1]:2222:/tmp/proj",
			want: Target{Host: "::1", Port: 2222, Path: "/tmp/proj"},
			uri:  "ssh://[::1]:2222/tmp/proj",
		},
	}
	for _, tc := range cases {
		got, err := ParseTarget(tc.in)
		if err != nil {
			t.Fatalf("ParseTarget(%q) error = %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ParseTarget(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
		if got.URI() != tc.uri {
			t.Errorf("URI(%q) = %q, want %q", tc.in, got.URI(), tc.uri)
		}
		roundTrip, err := ParseTarget(got.URI())
		if err != nil {
			t.Fatalf("round-trip ParseTarget(%q) error = %v", got.URI(), err)
		}
		if roundTrip != got {
			t.Errorf("round-trip mismatch: got %+v, want %+v", roundTrip, got)
		}
	}
}

func TestParseTargetRejectsInjection(t *testing.T) {
	bad := []string{
		"",
		"ssh://-oProxyCommand=evil/tmp",
		"-oProxyCommand=evil:/tmp",
		"ssh://user:-pass@host/tmp",
		"ssh://-user@host/tmp",
		"ssh://host;rm/tmp",
		"ssh://host",
		"ssh://host:99999/tmp",
		"host:relative/path",
		"ssh://user:secret@example.com/tmp",
		"ssh://host/tmp\nwhoami",
	}
	for _, in := range bad {
		if got, err := ParseTarget(in); err == nil {
			t.Errorf("ParseTarget(%q) succeeded with %+v; expected rejection", in, got)
		}
	}
}

func TestParseHostAndPath(t *testing.T) {
	got, err := ParseHostAndPath("alice@devbox:2222", "/srv/repo", "/usr/local/bin/see")
	if err != nil {
		t.Fatalf("ParseHostAndPath error: %v", err)
	}
	want := Target{User: "alice", Host: "devbox", Port: 2222, Path: "/srv/repo", Binary: "/usr/local/bin/see"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// Empty path defaults to "~".
	homeTarget, err := ParseHostAndPath("devbox", "", "")
	if err != nil {
		t.Fatalf("ParseHostAndPath empty path error: %v", err)
	}
	if homeTarget.Path != "~" {
		t.Fatalf("expected ~ default path, got %q", homeTarget.Path)
	}
}

func TestSSHServerArgsHasSeparatorAndBatchMode(t *testing.T) {
	target := Target{User: "alice", Host: "devbox", Port: 2200, Path: "/srv/app", Binary: "/opt/my see/see"}
	args := target.SSHServerArgs()
	if !slices.Contains(args, "BatchMode=yes") {
		t.Fatalf("missing BatchMode=yes in %v", args)
	}
	sep := slices.Index(args, "--")
	if sep < 0 || sep+2 >= len(args) {
		t.Fatalf("missing -- separator before destination in %v", args)
	}
	if args[sep+1] != "alice@devbox" {
		t.Fatalf("unexpected destination %q", args[sep+1])
	}
	if !strings.Contains(args[sep+2], `'/opt/my see/see' --remote-server`) {
		t.Fatalf("binary not safely quoted in remote command: %q", args[sep+2])
	}
}

func TestTargetIdentityURIDecouplesBinaryOverride(t *testing.T) {
	a, err := ParseTarget("ssh://alice@devbox:2222/srv/app?bin=%2Fopt%2Fsee-v1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseTarget("ssh://alice@devbox:2222/srv/app?bin=%2Fopt%2Fsee-v2")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseTarget("ssh://alice@devbox:2222/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	if a.URI() == b.URI() {
		t.Fatalf("URI() should preserve ?bin= override: %q vs %q", a.URI(), b.URI())
	}
	wantID := "ssh://alice@devbox:2222/srv/app"
	if a.IdentityURI() != wantID || b.IdentityURI() != wantID || c.IdentityURI() != wantID {
		t.Fatalf("IdentityURI mismatch: a=%q b=%q c=%q want=%q", a.IdentityURI(), b.IdentityURI(), c.IdentityURI(), wantID)
	}
}

func TestRemoteServerCommandDetectsMacAppBundles(t *testing.T) {
	// Explicit .app bundle path resolves to Contents/MacOS/See.
	if got := RemoteServerCommand("/Applications/See.app"); got != "exec '/Applications/See.app/Contents/MacOS/See' --remote-server" {
		t.Fatalf("RemoteServerCommand(.app) = %q", got)
	}
	if got := RemoteServerCommand("/Applications/See.app/"); got != "exec '/Applications/See.app/Contents/MacOS/See' --remote-server" {
		t.Fatalf("RemoteServerCommand(.app/) = %q", got)
	}

	cmdStr := RemoteServerCommand("")
	for _, want := range []string{
		"/Applications/See.app/Contents/MacOS/See",
		"$HOME/Applications/See.app/Contents/MacOS/See",
		"$HOME/.local/see.app/see",
		"/opt/homebrew/bin",
	} {
		if !strings.Contains(cmdStr, want) {
			t.Errorf("RemoteServerCommand(\"\") missing %q: %s", want, cmdStr)
		}
	}

	if runtime.GOOS == "windows" {
		return
	}

	// Execute the generated POSIX shell lookup in /bin/sh against isolated temp directories
	// simulating /Applications, ~/Applications, and ~/.local/see.app with minimal PATH.
	root := t.TempDir()
	sysApps := filepath.Join(root, "Applications")
	home := filepath.Join(root, "home")
	sysBin := filepath.Join(sysApps, "See.app", "Contents", "MacOS", "See")
	userBin := filepath.Join(home, "Applications", "See.app", "Contents", "MacOS", "See")
	linuxBin := filepath.Join(home, ".local", "see.app", "see")
	for _, item := range []struct {
		p   string
		tag string
	}{
		{sysBin, "SYS_APP"},
		{userBin, "USER_APP"},
		{linuxBin, "LINUX_APP"},
	} {
		if err := os.MkdirAll(filepath.Dir(item.p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(item.p, []byte("#!/bin/sh\necho \""+item.tag+":$*\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	testCmd := remoteServerCommandFor("", []string{"$HOME/.local/bin"}, []string{
		filepath.Join(sysApps, "See.app", "Contents", "MacOS", "See"),
		"$HOME/Applications/See.app/Contents/MacOS/See",
		"$HOME/.local/see.app/see",
	})
	runLookup := func() (string, error) {
		cmd := exec.Command("/bin/sh", "-c", testCmd)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	// 1. Detects /Applications/See.app/Contents/MacOS/See when `see` is not in PATH.
	if out, err := runLookup(); err != nil || out != "SYS_APP:--remote-server" {
		t.Fatalf("system Applications lookup = (%q, %v), want (SYS_APP:--remote-server, nil)", out, err)
	}

	// 2. Falls back to ~/Applications/See.app/Contents/MacOS/See.
	if err := os.Remove(sysBin); err != nil {
		t.Fatal(err)
	}
	if out, err := runLookup(); err != nil || out != "USER_APP:--remote-server" {
		t.Fatalf("user Applications lookup = (%q, %v), want (USER_APP:--remote-server, nil)", out, err)
	}

	// 3. Falls back to ~/.local/see.app/see.
	if err := os.Remove(userBin); err != nil {
		t.Fatal(err)
	}
	if out, err := runLookup(); err != nil || out != "LINUX_APP:--remote-server" {
		t.Fatalf("linux bundle lookup = (%q, %v), want (LINUX_APP:--remote-server, nil)", out, err)
	}

	// 4. When not installed anywhere, exits non-zero and classifies as ErrRemoteBinaryNotFound.
	if err := os.Remove(linuxBin); err != nil {
		t.Fatal(err)
	}
	out, err := runLookup()
	if err == nil {
		t.Fatalf("expected non-zero exit when see is not installed, got output %q", out)
	}
	classified := formatSSHError(Target{Host: "mac"}, err, out)
	if !strings.Contains(classified.Error(), ErrRemoteBinaryNotFound.Error()) {
		t.Fatalf("expected ErrRemoteBinaryNotFound, got %v", classified)
	}
}
