package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"see/internal/git"
	"see/locales"
)

// gitCommitKindOf decides as VSCode's commit does: staged changes commit
// at once, a merge always does, nothing staged asks to stage everything,
// and a clean tree asks for an empty commit.
func TestGitCommitKindOf(t *testing.T) {
	staged := []git.Change{{Path: "a.txt", Index: 'M', Work: ' '}}
	unstaged := []git.Change{{Path: "a.txt", Index: ' ', Work: 'M'}}
	untracked := []git.Change{{Path: "a.txt", Index: '?', Work: '?'}}
	both := []git.Change{{Path: "a.txt", Index: 'M', Work: ' '}, {Path: "b.txt", Index: ' ', Work: 'M'}}
	conflicted := []git.Change{{Path: "a.txt", Index: 'U', Work: 'U'}}

	for _, test := range []struct {
		name    string
		changes []git.Change
		merging bool
		message string
		busy    bool
		want    gitCommitKind
	}{
		{"no message commits nothing", staged, false, "", false, gitCommitNone},
		{"spaces are no message", staged, false, "  \n ", false, gitCommitNone},
		{"busy commits nothing", staged, false, "m", true, gitCommitNone},
		{"staged changes commit", staged, false, "m", false, gitCommitReady},
		{"staged before unstaged", both, false, "m", false, gitCommitReady},
		{"a merge commits", nil, true, "m", false, gitCommitReady},
		{"unstaged ask to stage all", unstaged, false, "m", false, gitCommitConfirmStageAll},
		{"untracked ask to stage all", untracked, false, "m", false, gitCommitConfirmStageAll},
		{"a clean tree asks for empty", nil, false, "m", false, gitCommitConfirmEmpty},
		{"conflicts are neither", conflicted, false, "m", false, gitCommitConfirmEmpty},
	} {
		if got := gitCommitKindOf(test.changes, test.merging, test.message, test.busy); got != test.want {
			t.Errorf("%s: got %v", test.name, got)
		}
	}
}

func commitSetup(t *testing.T, files map[string]string) *harness {
	t.Helper()
	root := gitRepo(t, files)
	h := newHarness(t, root)
	h.readGit()
	h.a.navigator.Set(navGit)
	h.tt.Frame()
	return h
}

func gitLog(t *testing.T, root, format string) string {
	t.Helper()
	pinGitEnv(t)
	out, err := git.Command(context.Background(), root, "-c", "user.name=See", "-c", "user.email=see@example.com", "log", "--format="+format, "-1")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func commitMessageField(h *harness) (ui.AccessInfo, bool) {
	return h.tt.AccessByRole(ui.RoleTextField, locales.MsgCommitMessage())
}

func focusCommitField(t *testing.T, h *harness) {
	t.Helper()
	if err := h.tt.Click(locales.MsgCommitMessage()); err != nil {
		t.Fatal(err)
	}
}

// A one-line draft is centred in the capsule: the field is as tall as
// the commit control beside it, in the repository's composer and in a
// discovered repository's.
func assertCommitFieldCentred(t *testing.T, field, button ui.AccessInfo) {
	t.Helper()
	if field.Bounds.Y != button.Bounds.Y || field.Bounds.H != button.Bounds.H {
		t.Fatalf("commit message is not centred beside the commit control: field=%+v button=%+v", field.Bounds, button.Bounds)
	}
}

func TestCommitMessageIsCentredInItsCapsule(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})
	field, ok := commitMessageField(h)
	button, found := h.tt.AccessByRole(ui.RoleButton, locales.MsgCommit())
	if !ok || !found {
		t.Fatalf("commit composer missing: field=%v button=%v", ok, found)
	}
	assertCommitFieldCentred(t, field, button)
}

// Enter in the commit message adds a line and the field grows with it;
// it never commits. Only Cmd+Enter does.
func TestCommitMessageMultilineEnterDoesNotCommit(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, h.a.git.root, "a.txt", "changed\n")
	h.readGit()
	if err := h.tt.Click("Stage All Changes"); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })

	focusCommitField(t, h)
	h.tt.Type("subject")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Type("body line")
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })

	if h.a.git.message != "subject\nbody line" {
		t.Fatalf("Enter did not add a line: %q", h.a.git.message)
	}
	if out := gitLog(t, h.a.git.root, "%s"); out != "first" {
		t.Fatalf("Enter committed: %q", out)
	}
	field, ok := commitMessageField(h)
	if !ok {
		t.Fatal("commit field gone")
	}
	if field.Bounds.H < 20 {
		t.Fatalf("the field did not grow for two lines: %+v", field.Bounds)
	}
}

// Cmd+Enter in the commit message commits the staged changes, wherever
// the caret is in it, and clears the draft.
func TestCommitMessageCmdEnterCommits(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, h.a.git.root, "a.txt", "changed\n")
	h.readGit()
	if err := h.tt.Click("Stage All Changes"); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })

	focusCommitField(t, h)
	h.tt.Type("subject")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Type("body line")
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.tt.Frame()
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })
	h.readGit()

	if got := gitLog(t, h.a.git.root, "%B"); strings.TrimSpace(got) != "subject\nbody line" {
		t.Fatalf("the commit message is %q", got)
	}
	if h.a.git.message != "" {
		t.Fatalf("the draft was not cleared: %q", h.a.git.message)
	}
	if !h.hasFeedback(locales.MsgCommitted("subject")) {
		t.Fatalf("no commit flash: %v", h.feedbackTexts())
	}
}

// Committing with only unstaged changes asks first, as VSCode does:
// staging everything is one answer, cancelling keeps the draft.
func TestCommitWithoutStagedChangesAsksToStageAll(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, h.a.git.root, "a.txt", "changed\n")
	writeFile(t, h.a.git.root, "untracked.txt", "new\n")
	h.readGit()

	h.a.git.message = "all of it"
	h.tt.Frame()
	focusCommitField(t, h)
	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.tt.Frame()

	if !h.tt.HasText(locales.GitCommitNoStaged()) {
		t.Fatalf("no stage-all question: %q", h.tt.Texts())
	}
	if gitLog(t, h.a.git.root, "%s") != "first" {
		t.Fatal("committing did not wait for the answer")
	}

	// Cancelling keeps the draft and stages nothing.
	if err := h.tt.Click(locales.Cancel()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.git.message != "all of it" {
		t.Fatalf("cancel lost the draft: %q", h.a.git.message)
	}
	if len(gitChangesInSection(h.a.git.changes, true)) != 0 {
		t.Fatal("cancel staged changes")
	}

	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.tt.Frame()
	if !h.tt.HasText(locales.GitCommitNoStaged()) {
		t.Fatalf("no second question: %q", h.tt.Texts())
	}
	if err := h.tt.Click(locales.GitCommitStageAll()); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })
	h.readGit()

	if got := gitLog(t, h.a.git.root, "%s"); got != "all of it" {
		t.Fatalf("the commit is %q", got)
	}
	// Everything committed: the modified file and the untracked one.
	if len(h.a.git.changes) != 0 {
		t.Fatalf("changes left after stage-all commit: %+v", h.a.git.changes)
	}
	if h.a.git.message != "" {
		t.Fatalf("the draft was not cleared: %q", h.a.git.message)
	}
}

// Committing with nothing to commit at all asks for an empty commit,
// which --allow-empty then makes.
func TestCommitWithNoChangesAsksForEmptyCommit(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})

	h.a.git.message = "nothing but a message"
	h.tt.Frame()
	focusCommitField(t, h)
	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.tt.Frame()

	if !h.tt.HasText(locales.GitCommitEmpty()) {
		t.Fatalf("no empty-commit question: %q", h.tt.Texts())
	}
	if err := h.tt.Click(locales.GitCommitEmptyYes()); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })
	h.readGit()

	if got := gitLog(t, h.a.git.root, "%s"); got != "nothing but a message" {
		t.Fatalf("the empty commit is %q", got)
	}
	if h.a.git.message != "" {
		t.Fatalf("the draft was not cleared: %q", h.a.git.message)
	}
}

// Answering the commit question while the checkout is busy keeps the
// question open and commits nothing: the yes is not lost to a commit
// that does not run.
func TestCommitConfirmBusyKeepsTheQuestion(t *testing.T) {
	h := commitSetup(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, h.a.git.root, "a.txt", "changed\n")
	h.readGit()

	h.a.git.message = "all of it"
	h.tt.Frame()
	focusCommitField(t, h)
	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.tt.Frame()
	if !h.tt.HasText(locales.GitCommitNoStaged()) {
		t.Fatalf("no stage-all question: %q", h.tt.Texts())
	}

	// As another action starts before the answer, yes waits for a
	// quieter moment rather than closing over a commit gitActions
	// would drop.
	h.a.git.busy = true
	h.tt.Frame()
	if err := h.tt.Click(locales.GitCommitStageAll()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.deleteConfirm.Get() == nil {
		t.Fatal("the busy yes closed the question")
	}
	if !h.hasFeedback(locales.MsgGitBusyTryAgain()) {
		t.Fatalf("no busy feedback: %v", h.feedbackTexts())
	}
	if gitLog(t, h.a.git.root, "%s") != "first" {
		t.Fatal("the busy yes committed")
	}

	// Once the work finishes, the same answer commits.
	h.a.git.busy = false
	h.tt.Frame()
	if err := h.tt.Click(locales.GitCommitStageAll()); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })
	h.readGit()
	if got := gitLog(t, h.a.git.root, "%s"); got != "all of it" {
		t.Fatalf("the commit is %q", got)
	}
	if !h.hasFeedback(locales.MsgCommitted("all of it")) {
		t.Fatalf("no commit flash: %v", h.feedbackTexts())
	}
}

// A commit git refuses keeps the draft, so the message survives a hook's
// or sign-off's no.
func TestCommitFailureRetainsTheDraft(t *testing.T) {
	root := gitRepo(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, root, "a.txt", "changed\n")
	// A hook that refuses every commit.
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	writeFile(t, root, ".git/hooks/pre-commit", "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, root)
	h.a.trust()
	h.readGit()
	h.a.navigator.Set(navGit)
	h.tt.Frame()
	if err := h.tt.Click("Stage All Changes"); err != nil {
		t.Fatal(err)
	}
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })

	focusCommitField(t, h)
	h.tt.Type("doomed")
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyEnter)
	h.settle(func() bool { return !h.a.git.busy && !h.a.git.loading })

	if h.a.git.message != "doomed" {
		t.Fatalf("a failed commit lost the draft: %q", h.a.git.message)
	}
	if gitLog(t, root, "%s") != "first" {
		t.Fatal("the refused commit exists")
	}
}
