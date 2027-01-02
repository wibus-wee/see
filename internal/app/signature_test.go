package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
	"see/internal/testutil"
)

func TestCallStartAt(t *testing.T) {
	text := `package a

func call() {
	helper(1, (2 + 3), "x (not a call") // (nor this
	/* (nor this) */
	arr[i] = x{y: z}
}
`
	buf := editor.NewBuffer(text)
	inside := func(sub string, add int) int {
		return strings.Index(text, sub) + add
	}
	open := inside("helper(", 6)
	for _, tc := range []struct {
		name   string
		offset int
		want   int
	}{
		{"top level", inside("package", 3), -1},
		{"inside helper args", inside("helper(1", 10), open},
		{"inside nested paren", inside("(2 + 3)", 4), inside(", (2", 2)},
		{"at nested open", inside("(2 + 3)", 2), inside(", (2", 2)},
		{"after string quote paren", inside("\"x (not a call\")", 15), open},
		{"inside string paren", inside("\"x (not a call\")", 10), open},
		{"inside line comment", inside("// (nor this", 10), -1},
		{"inside block comment", inside("/* (nor this) */", 5), -1},
		{"inside index", inside("arr[i]", 5), -1},
		{"inside literal", inside("{y: z}", 3), -1},
		{"inside braces only", inside("{\n\thelper", 1), -1},
		{"before the call", inside("\thelper", 3), -1},
		{"at file end", len(text) - 2, -1},
	} {
		if got := callStartAt(buf, tc.offset); got != tc.want {
			t.Errorf("%s: callStartAt = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func signatureHarness(t *testing.T, help *lsp.SignatureHelp) (*harness, *doc) {
	t.Helper()
	root := writeTree(t, map[string]string{
		"a.go": "package a\nfunc main() { greet(1, 2) }\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.a.cfg.ParameterHelp = "always"
	h.fc.signature = func(context.Context, string, lsp.Position) (*lsp.SignatureHelp, error) {
		return help, nil
	}
	d := h.open("a.go")
	t.Cleanup(func() { h.a.lsp.StopWait(5 * time.Second) })
	return h, d
}

func signatureHelpResult() *lsp.SignatureHelp {
	return &lsp.SignatureHelp{
		Signatures: []lsp.SignatureInformation{
			{Label: "greet(n int, s string) int"},
			{Label: "greet(n int)"},
		},
		ActiveSignature: ptr(0), ActiveParameter: ptr(0),
	}
}

func ptr[T any](v T) *T { return &v }

func waitForSignatureText(t *testing.T, h *harness, text string) {
	t.Helper()
	posted, stopWatch := watchHarnessPosts(h)
	defer stopWatch()
	h.tt.Frame()
	testutil.Eventually(t, 5*time.Second, posted, func() bool {
		drainHarnessPosts(h)
		h.tt.Frame()
		return h.tt.HasText(text)
	}, "signature strip did not appear")
}

func TestSignatureHelpShowsAtCaret(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	waitForSignatureText(t, h, "greet(n int, s string) int")
	if countCalls(h.fc.calls(), "signatureHelp") != 1 {
		t.Fatalf("signature help requests = %d", countCalls(h.fc.calls(), "signatureHelp"))
	}
}

func TestSignatureHelpManualTrigger(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	h.a.cfg.ParameterHelp = "trigger"
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	h.tt.Frame()
	drainHarnessPosts(h)
	if h.a.signature.timer != nil || h.a.signature.cancel != nil || countCalls(h.fc.calls(), "signatureHelp") != 0 {
		t.Fatalf("On Trigger requested help without the shortcut: timer=%v cancel=%v calls=%v", h.a.signature.timer != nil, h.a.signature.cancel != nil, h.fc.calls())
	}
	h.tt.Key(ui.Ctrl|ui.Shift, ui.KeySpace)
	waitForSignatureText(t, h, "greet(n int, s string) int")
}

func TestSignatureHelpOffDoesNothing(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	h.a.cfg.ParameterHelp = "off"
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	h.tt.Frame()
	drainHarnessPosts(h)
	if h.a.signature.timer != nil || h.a.signature.cancel != nil || countCalls(h.fc.calls(), "signatureHelp") != 0 {
		t.Fatalf("Off requested signature help: timer=%v cancel=%v calls=%v", h.a.signature.timer != nil, h.a.signature.cancel != nil, h.fc.calls())
	}
}

func TestSignatureHelpEscapeDismisses(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	waitForSignatureText(t, h, "greet(n int, s string) int")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.tt.HasText("greet(n int, s string) int") {
		t.Fatal("Escape did not dismiss the signature strip")
	}
	// Inside the same call it stays down; the next call shows again.
	for range 3 {
		h.tt.Frame()
		drainHarnessPosts(h)
	}
	if !h.a.signature.dismissed || h.a.signature.timer != nil || h.a.signature.cancel != nil || countCalls(h.fc.calls(), "signatureHelp") > 1 {
		t.Fatalf("dismissed signature help re-asked in the same call: dismissed=%v timer=%v cancel=%v calls=%v",
			h.a.signature.dismissed, h.a.signature.timer != nil, h.a.signature.cancel != nil, h.fc.calls())
	}
}

func TestSignatureHelpHidesWhenCaretMovesWithinCall(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	waitForSignatureText(t, h, "greet(n int, s string) int")
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 2))
	h.tt.Frame()
	if h.tt.HasText("greet(n int, s string) int") {
		t.Fatal("signature strip stayed at the old caret after moving inside the call")
	}
}

func TestSignatureHelpStaleReplyIsDropped(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	returned := make(chan struct{}, 1)
	root := writeTree(t, map[string]string{
		"a.go": "package a\nfunc main() { greet(1, 2) }\n",
	})
	h := newHarness(t, root)
	h.a.cfg.Trust(root)
	h.a.cfg.ParameterHelp = "always"
	h.fc.signature = func(context.Context, string, lsp.Position) (*lsp.SignatureHelp, error) {
		started <- struct{}{}
		defer func() { returned <- struct{}{} }()
		<-release
		return signatureHelpResult(), nil
	}
	d := h.open("a.go")
	t.Cleanup(func() { h.a.lsp.StopWait(5 * time.Second) })
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	h.tt.Frame()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-started:
			goto requested
		case fn := <-h.q:
			fn()
		case <-deadline.C:
			t.Fatal("request never sent")
		}
	}
requested:
	// The caret leaves the call before the reply lands.
	st.GoTo(d.buf.Pos(0))
	h.tt.Frame()
	drainHarnessPosts(h)
	posted, stopWatch := watchHarnessPosts(h)
	defer stopWatch()
	close(release)
	waitForSignal(t, returned, "signature help handler return")
	waitForSignal(t, posted, "stale signature help reply post")
	drainHarnessPosts(h)
	h.tt.Frame()
	if h.a.signature.help != nil || h.tt.HasText("greet(n int, s string) int") {
		t.Fatalf("stale reply showed the strip: %q", h.tt.Texts())
	}
}

func TestSignatureHelpOverloadSwitch(t *testing.T) {
	h, d := signatureHarness(t, signatureHelpResult())
	st := h.a.activeEditor()
	st.GoTo(d.buf.Pos(strings.Index(d.buf.String(), "1, 2") + 1))
	waitForSignatureText(t, h, "1/2")
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if !h.tt.HasText("2/2") || !h.tt.HasText("greet(n int)") {
		t.Fatalf("Down did not switch the overload: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyUp)
	h.tt.Frame()
	if !h.tt.HasText("1/2") {
		t.Fatalf("Up did not switch back: %q", h.tt.Texts())
	}
}
