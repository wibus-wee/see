package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/internal/prreview"
	"see/internal/reviewstate"
)

type fakePasteTerminal struct {
	pasted []string
	sent   [][]byte
}

func (f *fakePasteTerminal) Close()                                   {}
func (f *fakePasteTerminal) Dir() string                              { return "" }
func (f *fakePasteTerminal) ClearScreen()                             {}
func (f *fakePasteTerminal) SetScrollMultiplier(termScrollMultiplier) {}
func (f *fakePasteTerminal) SetFont(termFont)                         {}
func (f *fakePasteTerminal) SetCopyOnSelect(termCopyOnSelect)         {}
func (f *fakePasteTerminal) SetMinimumContrast(float32)               {}
func (f *fakePasteTerminal) SetTheme(string)                          {}
func (f *fakePasteTerminal) Send(b []byte)                            { f.sent = append(f.sent, append([]byte(nil), b...)) }
func (f *fakePasteTerminal) Paste(s string)                           { f.pasted = append(f.pasted, s) }
func (f *fakePasteTerminal) PasteData(transfer.Data)                  {}

func TestLocalReviewNotesPersistFormatAndPasteWithoutNewline(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, home)
	}
	root := t.TempDir()
	h := newHarness(t, root)
	state := reviewstate.State{Viewed: map[string]string{}}
	notesUI := localNotesUI{
		anchor: localNoteAnchor{path: "pkg/foo.go", side: "RIGHT", startLine: 10, endLine: 14, quote: "func foo() {}"},
		body:   "Split this helper",
	}
	if !h.a.saveLocalNote(root, "uncommitted", &state, &notesUI) {
		t.Fatal("saveLocalNote returned false")
	}
	h.settle(func() bool { return h.a.reviewStateSaves == 0 })
	if len(state.Notes) != 1 || state.Notes[0].StartLine != 10 || state.Notes[0].EndLine != 14 {
		t.Fatalf("saved notes = %+v", state.Notes)
	}

	// Verify persistence round-trip.
	loaded, err := reviewstate.Load(root, "uncommitted")
	if err != nil || len(loaded.Notes) != 1 || loaded.Notes[0].Body != "Split this helper" {
		t.Fatalf("loaded notes = %+v err=%v", loaded.Notes, err)
	}

	// Verify Markdown & JSON formatting.
	md := formatReviewNotesMarkdown("Uncommitted", loaded.Notes)
	if !strings.Contains(md, "### `pkg/foo.go:10-14` (RIGHT)") || !strings.Contains(md, "Split this helper") || !strings.Contains(md, "func foo() {}") {
		t.Fatalf("unexpected markdown:\n%s", md)
	}
	rawJSON, err := formatReviewNotesJSON(loaded.Notes)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []reviewstate.LocalNote
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil || len(decoded) != 1 {
		t.Fatalf("decoded JSON = %+v err=%v", decoded, err)
	}

	// Verify Send to Terminal uses bracketed Paste and NEVER appends newline / Send.
	fakeTerm := &fakePasteTerminal{}
	pane := &termPane{term: fakeTerm}
	h.a.term.focus = pane
	if !h.a.sendReviewNotesToTerminal(md) {
		t.Fatal("sendReviewNotesToTerminal returned false")
	}
	if len(fakeTerm.sent) != 0 {
		t.Fatalf("terminal Send should not be called; got %d calls", len(fakeTerm.sent))
	}
	if len(fakeTerm.pasted) != 1 {
		t.Fatalf("expected 1 Paste call, got %d", len(fakeTerm.pasted))
	}
	if strings.HasSuffix(fakeTerm.pasted[0], "\n") || strings.HasSuffix(fakeTerm.pasted[0], "\r") {
		t.Fatalf("pasted text must not end with newline: %q", fakeTerm.pasted[0])
	}
}

func TestPRReplyThreadAppendsCommentAndRespectsTrust(t *testing.T) {
	root := t.TempDir()
	h := newHarness(t, root)
	oldReply := prReviewReply
	t.Cleanup(func() { prReviewReply = oldReply })

	called := 0
	prReviewReply = func(_ context.Context, _ *prreview.Review, id, body string) (prreview.Comment, error) {
		called++
		c := prreview.Comment{Body: body}
		c.Author.Login = "me"
		return c, nil
	}

	v := &pullRequestReview{
		root: root,
		review: &prreview.Review{
			Number: 7,
			State:  "OPEN",
			Threads: []prreview.Thread{
				{ID: "t1", Path: "a.go", Line: 1, DiffSide: "RIGHT"},
			},
		},
		replyDrafts: map[string]string{"t1": "Looks good now"},
	}

	// Untrusted workspace must block reply.
	h.a.cfg = &config.Config{}
	h.a.replyPRThread(v, v.review.Threads[0], "Looks good now")
	if called != 0 {
		t.Fatal("untrusted workspace sent PR thread reply")
	}

	// Trusted workspace appends returned comment and clears draft.
	h.a.cfg.Trusted = []string{root}
	h.a.replyPRThread(v, v.review.Threads[0], "Looks good now")
	h.settle(func() bool { return !v.busy })
	if called != 1 || len(v.review.Threads[0].Comments) != 1 || v.review.Threads[0].Comments[0].Body != "Looks good now" {
		t.Fatalf("after reply: called=%d comments=%+v", called, v.review.Threads[0].Comments)
	}
	if v.replyDrafts["t1"] != "" {
		t.Fatalf("reply draft was not cleared: %q", v.replyDrafts["t1"])
	}
}

func TestLocalNoteAnchorPreservesMultilineAndLeftSide(t *testing.T) {
	d := &editor.DiffState{
		Old:           editor.NewBuffer("old1\nold2\nold3\n"),
		New:           editor.NewBuffer("new1\nnew2\nnew3\n"),
		LineSelection: true,
	}
	d.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 2}, true)
	anc := localNoteAnchorFromDiff("a.go", "unstaged", d)
	if anc.side != "LEFT" || anc.startLine != 1 || anc.endLine != 3 || !strings.Contains(anc.quote, "old2") {
		t.Fatalf("unexpected localNoteAnchor: %+v", anc)
	}
}
