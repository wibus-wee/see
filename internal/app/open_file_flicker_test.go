package app

import (
	"bytes"
	"testing"
)

func TestOpenFileNoFirstFrameLayoutFlickerAtHiDPI(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"view.go":           "package app\n\nfunc view() {}\n",
		"crash_recovery.go": "package app\n\nimport (\n\t\"fmt\"\n)\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n",
	})
	h := newHarness(t, root)
	h.readGit()
	h.tt.SetScale(2)
	h.tt.Frame()

	// Open an initial file so the tab bar and jump bar are visible when
	// opening a second file, matching the multi-tab file-open flow.
	h.open("view.go")
	h.tt.Frame()

	// Open the second file; h.open settles until !d.loading and renders Frame 1
	// (before loadGitBase has posted its baseline).
	d := h.open("crash_recovery.go")
	st := h.a.activeEditor()
	if st == nil {
		t.Fatal("expected active editor")
	}
	frame1LineHeight := st.LineTop(1) - st.LineTop(0)
	frame1GutterW := st.GutterWidth()
	frame1TextX := st.TextX()
	frame1EditorImg := captureEditorRegion(t, h)

	// Render Frame 2 without any user interaction.
	h.tt.Frame()
	frame2LineHeight := st.LineTop(1) - st.LineTop(0)
	frame2GutterW := st.GutterWidth()
	frame2TextX := st.TextX()

	if frame1LineHeight != frame2LineHeight {
		t.Errorf("line height jumped between first and second frame at 2x scale: frame1=%g frame2=%g", frame1LineHeight, frame2LineHeight)
	}
	if frame1GutterW != frame2GutterW {
		t.Errorf("gutter width jumped between first and second frame at 2x scale: frame1=%g frame2=%g", frame1GutterW, frame2GutterW)
	}
	if frame1TextX != frame2TextX {
		t.Errorf("text origin jumped between first and second frame at 2x scale: frame1=%g frame2=%g", frame1TextX, frame2TextX)
	}

	// Wait for the unchanged Git baseline to arrive and render again.
	h.settle(func() bool { return d.gitBase != nil })
	h.tt.Frame()
	afterGitLineHeight := st.LineTop(1) - st.LineTop(0)
	afterGitGutterW := st.GutterWidth()
	afterGitTextX := st.TextX()
	afterGitEditorImg := captureEditorRegion(t, h)

	if afterGitLineHeight != frame1LineHeight {
		t.Errorf("line height changed after Git baseline arrived: frame1=%g after=%g", frame1LineHeight, afterGitLineHeight)
	}
	if afterGitGutterW != frame1GutterW {
		t.Errorf("gutter width changed after Git baseline arrived: frame1=%g after=%g", frame1GutterW, afterGitGutterW)
	}
	if afterGitTextX != frame1TextX {
		t.Errorf("text origin changed after Git baseline arrived: frame1=%g after=%g", frame1TextX, afterGitTextX)
	}
	if !bytes.Equal(frame1EditorImg, afterGitEditorImg) {
		t.Errorf("editor pixels changed between first frame and settled frame (gutter/active-line/scale flicker)")
	}
}

func captureEditorRegion(t *testing.T, h *harness) []byte {
	t.Helper()
	b := h.a.focus.textFocusHandle.Bounds()
	if b.W <= 0 || b.H <= 0 {
		t.Fatalf("invalid editor bounds: %+v", b)
	}
	img := h.tt.Image()
	scale := 2
	x0 := max(0, int(b.X)*scale)
	y0 := max(0, int(b.Y)*scale)
	x1 := min(img.Bounds().Dx(), int(b.X+b.W)*scale)
	y1 := min(img.Bounds().Dy(), int(b.Y+b.H)*scale)
	out := make([]byte, 0, (x1-x0)*(y1-y0)*4)
	for y := y0; y < y1; y++ {
		off := img.PixOffset(x0, y)
		out = append(out, img.Pix[off:off+(x1-x0)*4]...)
	}
	return out
}
