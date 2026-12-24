package app

import (
	"fmt"
	"slices"
	"testing"
)

type workspaceSizeFake struct {
	maximized     bool
	calls         []string
	width, height int
}

func (w *workspaceSizeFake) IsMaximized() bool { return w.maximized }
func (w *workspaceSizeFake) Unmaximize() {
	w.maximized = false
	w.calls = append(w.calls, "unmaximize")
}
func (w *workspaceSizeFake) SetSize(width, height int) {
	w.width, w.height = width, height
	w.calls = append(w.calls, fmt.Sprintf("size %dx%d", width, height))
}
func (w *workspaceSizeFake) Center() { w.calls = append(w.calls, "center") }

func TestWorkspaceSizeRestoresMaximizedWindowBeforeSizing(t *testing.T) {
	w := &workspaceSizeFake{maximized: true}
	setWorkspaceWindowSize(w, 1280, 820)
	want := []string{"unmaximize", "size 1280x820", "center"}
	if !slices.Equal(w.calls, want) {
		t.Fatalf("calls = %v, want %v", w.calls, want)
	}
	if w.maximized {
		t.Fatal("window is still maximized")
	}
}

func TestWorkspaceSizeLeavesNormalWindowNormal(t *testing.T) {
	w := &workspaceSizeFake{}
	setWorkspaceWindowSize(w, 1280, 820)
	want := []string{"size 1280x820", "center"}
	if !slices.Equal(w.calls, want) {
		t.Fatalf("calls = %v, want %v", w.calls, want)
	}
}
