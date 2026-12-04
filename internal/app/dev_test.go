//go:build dev

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// devSettings builds the settings window in a tester taller than the
// window's own, so that every row of the Dev pane is in view. It shows a
// pane whose rows ask the platform nothing: the general pane's
// start-at-login switch waits on the app's loop, which a headless window
// has none of.
func devSettings(t *testing.T, h *harness, pane string) *ui.Tester {
	t.Helper()
	h.a.settings.pane = pane
	tt := ui.NewTester(h.a.settingsView, 900, 1000)
	tt.Frame()
	return tt
}

// A dev build shows the Dev pane without being asked: no shell environment
// reaches an app started from Finder or the Dock, so a pane that waited
// for one would never show.
func TestDevPaneShowsByDefault(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "")
	tt := devSettings(t, h, "about")
	if _, ok := tt.Find("Dev"); !ok {
		t.Fatalf("a dev build shows no Dev pane: %q", tt.Texts())
	}
}

// SEE_DEV=0 turns dev mode off for a run started from a shell.
func TestDevEnvironmentOffHidesThePane(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "0")
	tt := devSettings(t, h, "about")
	if _, ok := tt.Find("Dev"); ok {
		t.Fatalf("the Dev pane shows with %s=0: %q", devEnv, tt.Texts())
	}
}

// The Advanced pane's switch hides the Dev pane, and the choice saves, so
// the next launch starts without it.
func TestDevModeSwitchHidesThePane(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "")
	tt := devSettings(t, h, "advanced")
	control, ok := tt.AccessByRole(ui.RoleSwitch, "Dev Mode")
	if !ok {
		t.Fatalf("no Dev Mode switch: %v", tt.AccessAll())
	}
	clickAccess(t, tt, control)
	if !h.a.cfg.HideDevPane {
		t.Fatal("the switch did not hide the Dev pane")
	}
	if _, ok := tt.Find("Dev"); ok {
		t.Fatalf("the Dev pane still shows after hiding it: %q", tt.Texts())
	}
	control, ok = tt.AccessByRole(ui.RoleSwitch, "Dev Mode")
	if !ok {
		t.Fatalf("the switch went away: %v", tt.AccessAll())
	}
	clickAccess(t, tt, control)
	if h.a.cfg.HideDevPane {
		t.Fatal("the switch did not show the Dev pane again")
	}
	if _, ok := tt.Find("Dev"); !ok {
		t.Fatalf("the Dev pane does not show again: %q", tt.Texts())
	}
}

// The pane's buttons fire the feedback the app reports, and the settings
// window shows it as its own toast.
func TestDevPaneFiresToasts(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "")
	tt := devSettings(t, h, "dev")
	for _, want := range []struct{ button, toast string }{
		{"成功", "已保存 main.go"},
		{"失败", "无法保存 main.go：文件只读"},
		{"中性", "没找到定义"},
		{"失败 + 动作", "重试"},
		{"带描述", "可以在编辑器里直接粘贴"},
	} {
		if err := tt.Click(want.button); err != nil {
			t.Fatalf("%s: %v", want.button, err)
		}
		tt.Frame()
		tt.Frame()
		if !tt.HasText(want.toast) {
			t.Fatalf("%s did not toast %q: %q", want.button, want.toast, tt.Texts())
		}
	}
}

// The pane previews every kind of toast at once, so a missed kind would
// hide a look from the very pane that exists to show it. The previews are
// not live toasts, and a long one stops at the toast's widest.
func TestDevPanePreviewsEveryToast(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "")
	tt := devSettings(t, h, "dev")
	for _, want := range []string{
		"已保存 main.go",
		"没找到定义",
		"无法保存 main.go：文件只读",
		"已复制 3 个文件",
		"可以在编辑器里直接粘贴",
		"重试",
	} {
		if !tt.HasText(want) {
			t.Fatalf("the pane does not preview %q: %q", want, tt.Texts())
		}
	}
	long := strings.Repeat("一条很长的提示，用来看着色与换行。", 4)
	r, ok := tt.Find(long)
	if !ok {
		t.Fatalf("the pane does not preview the long text: %q", tt.Texts())
	}
	// The previews size to their content, so a long one grows to the
	// toast's widest and no further.
	if r.W > toastMaxWidth {
		t.Fatalf("a preview runs past the toast's widest: %v > %v", r.W, toastMaxWidth)
	}
}

// A sticky toast stays until it is closed, and the pane's own button
// closes every toast showing.
func TestDevPaneClosesStickyToasts(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	t.Setenv(devEnv, "")
	tt := devSettings(t, h, "dev")
	if err := tt.Click("常驻"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("常驻提示") {
		t.Fatalf("the sticky toast does not show: %q", tt.Texts())
	}
	tt.Advance(time.Minute)
	tt.Frame()
	if !tt.HasText("常驻提示") {
		t.Fatalf("the sticky toast erased itself: %q", tt.Texts())
	}
	if err := tt.Click("关闭全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("常驻提示") {
		t.Fatalf("closing every toast left it: %q", tt.Texts())
	}
}
