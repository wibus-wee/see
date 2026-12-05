//go:build dev

package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Dev mode is for looking at the app's UI by hand. It exists only in a
// build made with the dev tag:
//
//	make dev
//	make build-dev
//
// A build without the tag has none of this file, whatever the environment
// says. A dev build shows the Dev pane in Settings by default, and it is
// meant to: the build is local, and no other way of asking for it works
// from Finder or the Dock, which pass no shell environment. SEE_DEV=0 for
// a run started from a shell turns it off, and the Advanced pane's switch
// hides it for good.
const devEnv = "SEE_DEV"

// devEnabled reports whether a dev build shows its Dev pane.
func devEnabled() bool {
	v := strings.TrimSpace(os.Getenv(devEnv))
	if v != "" && (v == "0" || strings.EqualFold(v, "false")) {
		return false
	}
	return true
}

// devPanes are the settings panes a dev build adds, none when SEE_DEV
// turns dev mode off or the Advanced pane hid it.
func devPanes(hidden bool) []settingsPane {
	if !devEnabled() || hidden {
		return nil
	}
	return []settingsPane{
		{"dev", func() string { return "Dev" }, icons.Sparkle, ui.RGB(0x30, 0xd1, 0x58), "dev toast feedback 开发 测试 提示"},
	}
}

// devSettingsSections is the section the Dev pane stands in, none unless a
// dev build shows it.
func devSettingsSections(hidden bool) []settingsSection {
	if panes := devPanes(hidden); panes != nil {
		return []settingsSection{{func() string { return "Dev" }, panes}}
	}
	return nil
}

// devSettingRow is the switch the Advanced pane carries: the Dev pane
// shows by default, and this hides it for runs that start from Finder or
// the Dock, which pass no shell environment to SEE_DEV.
func (a *App) devSettingRow(c *ui.Context) {
	label := "Dev Mode"
	labeled(c, label, "显示 Dev 面板，用来手动检查 UI 样式。改动会随设置保存。")
	shown := !a.cfg.HideDevPane
	if ui.Switch(c, &shown).Label(label).Changed() {
		a.cfg.HideDevPane = !shown
		if !shown && a.settings.pane == "dev" {
			a.settings.pane = "advanced"
		}
		a.settingsChanged()
	}
}

// devPane fires each kind of feedback the app reports, and switches the
// appearance, so the toast's look can be compared in light and dark. A
// live preview draws every type at once, in the window's own colors: a
// toast's time shows three at most, so the buttons alone would never let
// all of them be compared.
func (a *App) devPane(c *ui.Context) {
	heading(c, "Toast")
	a.devToastPreviews(c)
	heading(c, "触发")
	card(c,
		func() {
			labeled(c, "成功提示", "实心圆徽章挖出对勾，自己消失")
			if ui.Button(c.Key("dev-toast-success"), "成功").Clicked() {
				a.flash("已保存 main.go")
			}
		},
		func() {
			labeled(c, "失败提示", "错误色徽章挖出感叹号，边框仍是中性的")
			if ui.Button(c.Key("dev-toast-error"), "失败").Clicked() {
				a.fail("无法保存 main.go：文件只读")
			}
		},
		func() {
			labeled(c, "中性提示", "灰色徽章挖出 i，既不是成功也不是失败")
			if ui.Button(c.Key("dev-toast-note"), "中性").Clicked() {
				a.note("没找到定义")
			}
		},
		func() {
			labeled(c, "失败提示 + 恢复动作", "停留更久，带一个按钮")
			if ui.Button(c.Key("dev-toast-action"), "失败 + 动作").Clicked() {
				a.failAction("无法保存 main.go", action{label: "重试", fn: func() { a.flash("已重试，保存成功") }})
			}
		},
		func() {
			labeled(c, "长文本提示", "看它如何换行，到多宽为止")
			if ui.Button(c.Key("dev-toast-long"), "长文本").Clicked() {
				a.flash(strings.Repeat("一条很长的提示，用来看着色与换行。", 8))
			}
		},
		func() {
			labeled(c, "带描述的提示", "标题下面一行说明")
			if ui.Button(c.Key("dev-toast-description"), "带描述").Clicked() {
				c.AddToast(ui.Toast{ID: "dev-description", Title: "已复制 3 个文件", Description: "可以在编辑器里直接粘贴"})
			}
		},
		func() {
			labeled(c, "常驻的提示", "不自己消失，直到被关闭")
			if ui.Button(c.Key("dev-toast-sticky"), "常驻").Clicked() {
				c.AddToast(ui.Toast{ID: "dev-sticky", Title: "常驻提示", Description: "点右侧的关闭按钮才会消失", Timeout: -1})
			}
		},
		func() {
			labeled(c, "堆叠三条", "一次三条，看间距和顺序")
			if ui.Button(c.Key("dev-toast-stack"), "堆叠").Clicked() {
				for i := 1; i <= 3; i++ {
					a.flash(fmt.Sprintf("第 %d 条提示", i))
				}
			}
		},
		func() {
			labeled(c, "全部关闭", "清掉现在所有的提示")
			if ui.Button(c.Key("dev-toast-clear"), "关闭全部").Clicked() {
				c.CloseToast("")
			}
		},
	)
	heading(c, "外观")
	card(c, func() {
		labeled(c, "浅色与深色", "切换后看提示在两种外观下的样子")
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			for _, o := range []struct{ label, value string }{{"跟随系统", ""}, {"浅色", "light"}, {"深色", "dark"}} {
				if ui.Button(c.Key("dev-appearance-"+o.value), o.label).Clicked() {
					a.chooseAppearance(o.value)
					a.post.Post(func() {})
				}
			}
		})
	})
}

// devToastPreviews draws every kind of toast at once, as the toast
// viewport would but standing still, so their badges, widths and spacing
// can be compared without waiting for one to close and another to show.
// The previews are not live toasts: they take no pointer, and nothing
// closes them. Each sizes to its content, as a toast does in the
// viewport's centred column, and a long one still stops at the toast's
// widest.
func (a *App) devToastPreviews(c *ui.Context) {
	pal := colors(c)
	w, _ := c.Size()
	width := min(toastMaxWidth, w-32)
	previews := []struct {
		name, title, description, action string
		badge                            toastBadge
	}{
		{name: "success", title: "已保存 main.go", badge: badgeSuccess},
		{name: "note", title: "没找到定义", badge: badgeNote},
		{name: "error", title: "无法保存 main.go：文件只读", badge: badgeError},
		{name: "description", title: "已复制 3 个文件", description: "可以在编辑器里直接粘贴", badge: badgeSuccess},
		{name: "action", title: "无法保存 main.go", action: "重试", badge: badgeError},
		{name: "long", title: strings.Repeat("一条很长的提示，用来看着色与换行。", 4), badge: badgeSuccess},
	}
	ui.Column(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
		for _, pv := range previews {
			preview := ui.Box(c).Shrink(1)
			preview.Children(func() {
				toastHead(c, pal, pv.badge, pv.title, pv.description)
				if pv.action != "" {
					toastActionLook(ui.Box(c), c.Theme().Accent).Children(func() {
						ui.Text(c, pv.action).FontSize(12).FontWeight(600).TextColor(c.Theme().Accent)
					})
				}
				toastCloseLook(ui.Box(c), pal).Children(func() { symbolIcon(c, icons.Close, 9, pal.Muted) })
			})
			toastPillLook(preview, pal, width)
		}
	})
}
