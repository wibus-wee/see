package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"see/internal/tasks"
)

// The settings switches and the window's focus gate every notification
// path: these drive the seams, not a desktop.

func TestNotifyTaskDoneFollowsPrefsAndFocus(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	run := &taskRun{kind: tasks.Build, output: &tasks.Output{}, status: "taskSucceeded"}

	// Pref off, window unfocused: nothing.
	notifyFocusedOn = false
	h.a.notifyTaskDone(run)
	if len(notifySent) != 0 {
		t.Fatalf("notified with the switch off: %+v", notifySent)
	}

	// Pref on, window focused: nothing either.
	h.a.cfg.NotifyDone = true
	notifyFocusedOn = true
	h.a.notifyTaskDone(run)
	if len(notifySent) != 0 {
		t.Fatalf("notified a focused window: %+v", notifySent)
	}

	// Pref on, window unfocused.
	notifyFocusedOn = false
	h.a.notifyTaskDone(run)
	if len(notifySent) != 1 || notifySent[0].body == "" {
		t.Fatalf("task done did not notify: %+v", notifySent)
	}
	if !notifySent[0].silent {
		t.Fatal("sound played with NotifySound off")
	}

	// A failure needs its own switch; NotifyDone alone stays quiet.
	resetNotify()
	notifyFocusedOn = false
	failed := &taskRun{kind: tasks.Test, output: &tasks.Output{}, status: "taskFailed"}
	h.a.notifyTaskDone(failed)
	if len(notifySent) != 0 {
		t.Fatalf("failure notified under NotifyDone alone: %+v", notifySent)
	}
	h.a.cfg.NotifyFailed = true
	h.a.notifyTaskDone(failed)
	if len(notifySent) != 1 {
		t.Fatalf("failure did not notify under NotifyFailed: %+v", notifySent)
	}

	// A cancelled task never does.
	resetNotify()
	notifyFocusedOn = false
	h.a.notifyTaskDone(&taskRun{kind: tasks.Build, status: "taskCancelled"})
	if len(notifySent) != 0 {
		t.Fatalf("cancelled task notified: %+v", notifySent)
	}
}

func TestNotifyTerminalWaiting(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	h.a.cfg.NotifyWaiting = true

	// Focused: no desktop notification, but the terminal's notification
	// becomes an in-app toast so an agent finishing is not lost.
	h.a.notifyTerminal("zsh", "")
	if len(notifySent) != 0 {
		t.Fatalf("bell notified a focused window: %+v", notifySent)
	}
	if !h.feedbackContains("zsh") {
		t.Fatalf("focused bell left no toast: %v", h.feedbackTexts())
	}
	h.clearFeedback()
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 0 || !h.hasFeedback("agent — needs you") {
		t.Fatalf("focused escape: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}

	// Unfocused: the bell carries the terminal's title, and the toast
	// stays with the window the user is not looking at.
	h.clearFeedback()
	notifyFocusedOn = false
	h.a.notifyTerminal("zsh", "")
	if len(notifySent) != 1 || notifySent[0].title != "zsh" {
		t.Fatalf("bell notification: %+v", notifySent)
	}
	if len(h.feedback) != 0 {
		t.Fatalf("unfocused bell also toasted: %v", h.feedbackTexts())
	}

	// OSC 9 carries its own title and body.
	h.a.notifyTerminal("agent", "needs you")
	if notifySent[len(notifySent)-1].title != "agent" || notifySent[len(notifySent)-1].body != "needs you" {
		t.Fatalf("notification escape: %+v", notifySent[len(notifySent)-1])
	}

	// The switch governs desktop notifications alone: an unfocused window
	// stays quiet, while a focused one still gets its toast.
	h.a.cfg.NotifyWaiting = false
	notifyFocusedOn = false
	h.clearFeedback()
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 2 || len(h.feedback) != 0 {
		t.Fatalf("notified with the switch off: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
	notifyFocusedOn = true
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 2 || !h.hasFeedback("agent — needs you") {
		t.Fatalf("the switch off silenced a focused bell: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
}

// TestNotifyTerminalNeverSilentlyDrops pins the focus matrix: every bell
// or escape reaches the user at most one way — a toast in the window that
// has the keyboard, or a desktop notification when the switch allows it.
// A focused window always toasts, the switch being about the system rather
// than the app; and reading the focus twice could pick neither branch when
// it changed in between.
func TestNotifyTerminalNeverSilentlyDrops(t *testing.T) {
	for _, waiting := range []bool{true, false} {
		for _, focused := range []bool{true, false} {
			t.Run(fmt.Sprintf("waiting=%v/focused=%v", waiting, focused), func(t *testing.T) {
				h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
				h.a.cfg.NotifyWaiting = waiting
				resetNotify()
				h.clearFeedback()
				notifyFocusedOn = focused
				reads := 0
				old := notifyFocused
				t.Cleanup(func() { notifyFocused = old })
				notifyFocused = func(*App) bool { reads++; return notifyFocusedOn }

				h.a.notifyTerminal("agent", "needs you")

				if reads != 1 {
					t.Fatalf("read focus %d times, want 1", reads)
				}
				switch {
				case focused:
					if len(notifySent) != 0 || !h.hasFeedback("agent — needs you") {
						t.Fatalf("focused: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
					}
				case !waiting:
					if len(notifySent) != 0 || len(h.feedback) != 0 {
						t.Fatalf("switch off: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
					}
				default:
					if len(notifySent) != 1 || len(h.feedback) != 0 {
						t.Fatalf("unfocused: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
					}
				}
			})
		}
	}
}

// TestNotifyTerminalUsesItsOwnWindowFocus: another project window having
// the keyboard must not turn this app's notification into a toast in a
// window the user is not looking at.
func TestNotifyTerminalUsesItsOwnWindowFocus(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	// The harness replaces notifyFocused; put the app's own check back.
	old := notifyFocused
	notifyFocused = func(a *App) bool { return a.host.Focused() }
	t.Cleanup(func() { notifyFocused = old })
	h.a.cfg.NotifyWaiting = true

	h.host.focused = false
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 1 || len(h.feedback) != 0 {
		t.Fatalf("own window unfocused: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}

	h.host.focused = true
	h.a.notifyTerminal("agent", "needs you")
	if len(notifySent) != 1 || !h.hasFeedback("agent — needs you") {
		t.Fatalf("own window focused: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
}

func TestNotifyIncomingOncePerCount(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	h.a.cfg.DockBadge, h.a.cfg.BounceDock = true, true

	// Unfocused fetches badge and bounce at a new count, once.
	notifyFocusedOn = false
	h.a.notifyIncoming(2)
	if len(notifyBadges) != 1 || notifyBadges[0] != "●" || notifyBounces != 1 {
		t.Fatalf("first fetch: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}
	h.a.notifyIncoming(2)
	if len(notifyBadges) != 1 || notifyBounces != 1 {
		t.Fatalf("same count announced again: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}
	h.a.notifyIncoming(3)
	if len(notifyBadges) != 2 || notifyBounces != 2 {
		t.Fatalf("a grown count stayed quiet: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}

	// Focus resets what was told, so the next fetch tells again; the
	// badge goes with the user's attention.
	h.a.clearNotifyIncoming()
	if len(notifyBadges) != 3 || notifyBadges[2] != "" {
		t.Fatalf("badge left after focus: %v", notifyBadges)
	}
	h.a.notifyIncoming(3)
	if len(notifyBadges) != 4 || notifyBadges[3] != "●" || notifyBounces != 3 {
		t.Fatalf("post-focus fetch stayed quiet: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}
}

func TestNotifyIncomingWhileFocusedStaysQuiet(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	h.a.cfg.DockBadge, h.a.cfg.BounceDock = true, true

	// Focused: nothing shows, but the count is told, so unfocused
	// fetches at the same count stay quiet too.
	h.a.notifyIncoming(1)
	if len(notifyBadges) != 0 || notifyBounces != 0 {
		t.Fatalf("notified a focused window: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}
	notifyFocusedOn = false
	h.a.notifyIncoming(1)
	if len(notifyBadges) != 0 {
		t.Fatalf("told again at the same count: %v", notifyBadges)
	}
}

func TestAutoFetchAnnouncesNewIncoming(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.go": "package a\n"})
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare")
	gitRun(t, root, "remote", "add", "origin", bare)
	gitRun(t, root, "push", "-qu", "origin", "main")
	watches := installControlledWatches(t)
	h := newHarness(t, root)
	t.Cleanup(h.a.wsCancel)
	h.a.trust()
	h.a.cfg.SetGitAutoFetch(true)
	h.a.cfg.DockBadge, h.a.cfg.BounceDock = true, true
	idle := func() bool { return !h.a.git.busy && !h.a.git.loading }
	h.readGit() // settles the repository; the interval is fresh
	h.a.git.lastFetch = time.Now().Add(-gitFetchInterval)

	// A background fetch finding nothing new announces nothing.
	h.readGit()
	h.settle(idle)
	if len(notifyBadges) != 0 {
		t.Fatalf("quiet fetch announced: %v", notifyBadges)
	}

	// Someone else pushes; the next background fetch finds it.
	other := t.TempDir()
	gitRun(t, other, "clone", "-q", "-b", "main", bare, ".")
	writeFile(t, other, "incoming.go", "package a\n")
	gitRun(t, other, "add", ".")
	gitRun(t, other, "commit", "-qm", "incoming work")
	gitRun(t, other, "push", "-q", "origin", "main")
	h.a.git.lastFetch = time.Now().Add(-gitFetchInterval)
	h.readGit()
	h.settle(idle)
	watch := watches.at(filepath.Join(root, ".git"))
	if watch == nil {
		t.Fatal("no metadata watch")
	}
	watch.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "refs/remotes/origin/main"}}
	h.settle(func() bool { return !h.a.git.loading && h.a.git.behind == 1 })
	if h.a.git.behind != 1 {
		t.Fatalf("fetch found no incoming commit: behind=%d", h.a.git.behind)
	}
	// The test's window is focused: told, but nothing shown.
	if h.a.git.notifiedBehind != 1 || len(notifyBadges) != 0 || notifyBounces != 0 {
		t.Fatalf("focused fetch: notifiedBehind=%d badges=%v bounces=%d", h.a.git.notifiedBehind, notifyBadges, notifyBounces)
	}

	// The user's own fetch announces nothing: it clears the badge,
	// never re-announces the incoming count they see.
	h.a.git.notifiedBehind = 0
	h.a.gitFetch()
	h.settle(idle)
	if len(notifyBadges) != 1 || notifyBadges[0] != "" || notifyBounces != 0 {
		t.Fatalf("user fetch announced: badges=%v bounces=%d", notifyBadges, notifyBounces)
	}
}

// TestAgentTitleNamesTheProgram pins the titles that count as an agent's:
// the terminal reports nothing else, so its title is the only sign that the
// work the user handed off finished.
func TestAgentTitleNamesTheProgram(t *testing.T) {
	cases := map[string]bool{
		"✳ Claude Code":     true,
		"claude":            true,
		"codex":             true,
		"cursor-agent":      true,
		"Claude Code - see": true,
		"zsh":               false,
		"~/code/see":        false,
		"main.go - nvim":    false,
		"":                  false,
	}
	for title, want := range cases {
		if got := isAgentTitle(title); got != want {
			t.Errorf("isAgentTitle(%q) = %v, want %v", title, got, want)
		}
	}
}

// TestAgentCompletionAlwaysRings pins the promise: an agent's completion
// reaches the user whatever the switches say — a toast and the alert sound
// while the window has the keyboard, an audible notification when it does
// not. Reading the focus twice could pick neither.
func TestAgentCompletionAlwaysRings(t *testing.T) {
	for _, focused := range []bool{true, false} {
		for _, waiting := range []bool{true, false} {
			t.Run(fmt.Sprintf("focused=%v/waiting=%v", focused, waiting), func(t *testing.T) {
				h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
				h.a.cfg.NotifyWaiting, h.a.cfg.NotifySound = waiting, false
				resetNotify()
				notifyFocusedOn = focused

				p := &termPane{id: 1, title: "✳ Claude Code"}
				h.a.notifyPaneTerminal(p, "Claude Code", "needs you")

				if focused {
					if len(notifySent) != 0 {
						t.Fatalf("focused agent notified: %+v", notifySent)
					}
					if notifyBeeps != 1 {
						t.Fatalf("focused agent did not ring: beeps=%d", notifyBeeps)
					}
					if !h.hasFeedback("Claude Code — needs you") {
						t.Fatalf("focused agent left no toast: %v", h.feedbackTexts())
					}
					return
				}
				if notifyBeeps != 0 {
					t.Fatalf("unfocused agent beeped instead of notifying: beeps=%d", notifyBeeps)
				}
				if len(notifySent) != 1 || notifySent[0].silent {
					t.Fatalf("unfocused agent stayed quiet: sent=%+v", notifySent)
				}
				if len(h.feedback) != 0 {
					t.Fatalf("unfocused agent toasted: %v", h.feedbackTexts())
				}
			})
		}
	}
}

// A bell names no title of its own: the pane's title still tells the
// agent, so its completion rings.
func TestAgentPaneBellRingsFromThePaneTitle(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	h.a.cfg.NotifyWaiting, h.a.cfg.NotifySound = false, false
	p := &termPane{id: 1, title: "codex"}

	h.a.notifyPaneTerminal(p, "", "")
	if notifyBeeps != 1 || len(notifySent) != 0 {
		t.Fatalf("agent bell: beeps=%d sent=%+v", notifyBeeps, notifySent)
	}
}

// A program that is not an agent keeps the old rules: the switch decides
// whether an unfocused window notifies, and the sound switch its silence;
// a focused one toasts without ringing.
func TestTerminalCompletionKeepsItsSwitches(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.go": "package a\n"}))
	h.a.cfg.NotifyWaiting, h.a.cfg.NotifySound = true, false

	notifyFocusedOn = true
	h.a.notifyTerminal("zsh", "")
	if notifyBeeps != 0 || !h.feedbackContains("zsh") {
		t.Fatalf("focused shell bell: beeps=%d feedback=%v", notifyBeeps, h.feedbackTexts())
	}

	h.clearFeedback()
	notifyFocusedOn = false
	h.a.notifyTerminal("zsh", "")
	if len(notifySent) != 1 || !notifySent[0].silent || len(h.feedback) != 0 {
		t.Fatalf("unfocused shell bell: sent=%+v feedback=%v", notifySent, h.feedbackTexts())
	}
}
