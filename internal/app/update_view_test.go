package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

func TestUpdateWindowUsesLocaleAndShowsProgress(t *testing.T) {
	defer i18n.SetLocaleFunc(nil)
	a := newHarness(t, "").a
	a.version = "0.3.19"
	u := a.updates
	u.release.Set(&mygo.Update{Version: "0.4.0", Notes: "### English notes\n\n- A fix — by [@example[bot]](https://github.com/apps/example) in [#42](https://github.com/wibus-wee/see/pull/42)\n\n" +
		updateNotesChinese + "\n### 简体中文\n\n#### 中文说明\n" + updateNotesEnd})
	u.stage.Set(updateAvailable)

	for _, tc := range []struct{ locale, notes, other, install, progress string }{
		{"en", "English notes", "中文说明", "Install & Relaunch", "Downloading update… 42%"},
		{"zh-Hans", "中文说明", "English notes", "安装并重新启动", "正在下载更新… 42%"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			i18n.SetLocaleFunc(func() string { return tc.locale })
			u.stage.Set(updateAvailable)
			tt := ui.NewTester(u.view, 560, 480)
			tt.Frame()
			if !tt.HasText(tc.notes) || tt.HasText(tc.other) || tt.HasText("简体中文") {
				t.Fatalf("window should show only %q", tc.notes)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, tc.install); !ok {
				t.Fatalf("window has no %q action", tc.install)
			}
			version := "Current version 0.3.19"
			if tc.locale == "zh-Hans" {
				version = "当前版本 0.3.19"
			}
			if !tt.HasText(appName()+" 0.4.0") || !tt.HasText(version) {
				t.Errorf("window should show the available and current versions")
			}
			if tc.locale == "en" {
				if !tt.HasText("A fix") || tt.HasText("@example[bot]") || !tt.HasText("#42") {
					t.Errorf("release notes should omit the author and keep the PR reference")
				}
			}
			u.progress.Set(42)
			u.stage.Set(updateDownloading)
			tt.Frame()
			if !tt.HasText(tc.progress) {
				t.Errorf("window did not show %q", tc.progress)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, tc.install); ok {
				t.Errorf("window still shows %q during download", tc.install)
			}
		})
	}
}
