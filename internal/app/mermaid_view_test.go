package app

import "testing"

func TestMermaidPreviewRendersNativeScene(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{
		"flow.mmd": "flowchart LR\n  A[Input] --> B[Output]\n",
	}))
	d := h.open("flow.mmd")
	if got := d.buf.Language(); got == nil || got.Name != "Mermaid" {
		t.Fatalf("language: %v", got)
	}
	h.a.openMarkdownTab(h.a.focus)
	h.tt.Frame()
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	h.tt.Frame()
	if d.mermaid.err != nil {
		t.Fatal(d.mermaid.err)
	}
	if d.mermaid.scene == nil || len(d.mermaid.scene.Items) == 0 {
		t.Fatalf("scene: %#v", d.mermaid.scene)
	}
	if got := h.a.focus.active; got != markdownTab(d.path) {
		t.Fatalf("active tab: %q", got)
	}
}

func TestMermaidPreviewReportsSyntaxError(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"bad.mmd": "flowchart LR\n  A[broken\n"}))
	d := h.open("bad.mmd")
	h.a.openMarkdownTab(h.a.focus)
	h.tt.Frame()
	h.settleFrames(func() bool { return d.mermaid.scene != nil || d.mermaid.err != nil })
	if d.mermaid.err == nil {
		t.Fatal("expected syntax error")
	}
}
