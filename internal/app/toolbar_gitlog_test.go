package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

// The log opens in the main viewport, so its toolbar button sits with the
// other window controls and works whatever navigator is showing.
func TestToolbarGitLogButtonOpensLog(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "a\n"}))
	h.readGit()
	h.tt.Frame()

	b, ok := h.tt.AccessByRole(ui.RoleToggleButton, locales.MsgShowLog())
	if !ok {
		t.Fatalf("toolbar Git Log button is missing: %v", h.tt.AccessAll())
	}
	if err := h.tt.Click(locales.MsgShowLog()); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()

	g := h.a.focus
	if g == nil || g.active != gitLogTab || g.diffs[gitLogTab] == nil {
		active := ""
		if g != nil {
			active = g.active
		}
		t.Fatalf("toolbar Git Log button did not open the log: active=%q", active)
	}
	b, ok = h.tt.AccessByRole(ui.RoleToggleButton, locales.MsgShowLog())
	if !ok || !b.Checked {
		t.Fatal("the log's toolbar button is not pressed while the log is active")
	}
}

func TestToolbarGitLogButtonDisabledWithoutRepository(t *testing.T) {
	h := newHarness(t, writeTree(t, map[string]string{"a.txt": "a\n"}))
	h.tt.Frame()

	b, ok := h.tt.AccessByRole(ui.RoleToggleButton, locales.MsgShowLog())
	if !ok {
		t.Fatalf("toolbar Git Log button is missing: %v", h.tt.AccessAll())
	}
	if !b.Disabled {
		t.Fatal("the log's toolbar button is enabled without a repository")
	}
}
