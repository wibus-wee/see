//go:build dev

package app

import (
	"fmt"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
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
		{"dev", func() string { return "Dev" }, icons.Sparkle, s.RGB(0x30, 0xd1, 0x58), "dev toast feedback 开发 测试 提示"},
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
func (a *App) devSettingRow() {
	label := "Dev Mode"
	labeled(label, "显示 Dev 面板，用来手动检查 UI 样式。改动会随设置保存。")
	shown := !a.cfg.HideDevPane
	// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep shown in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if ui.Switch(&shown).Label(label).Changed() {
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
func (a *App) devPane() {
	c := ui.Current()
	heading("Toast")
	a.devToastPreviews()
	heading("触发")
	card(
		func() {
			labeled("成功提示", "实心圆徽章挖出对勾，自己消失")
			ui.Button("成功").Key("dev-toast-success").OnClick(func() {
				a.flash("已保存 main.go")
			})
		},
		func() {
			labeled("失败提示", "错误色徽章挖出感叹号，边框仍是中性的")
			ui.Button("失败").Key("dev-toast-error").OnClick(func() {
				a.fail("无法保存 main.go：文件只读")
			})
		},
		func() {
			labeled("中性提示", "灰色徽章挖出 i，既不是成功也不是失败")
			ui.Button("中性").Key("dev-toast-note").OnClick(func() {
				a.note("没找到定义")
			})
		},
		func() {
			labeled("失败提示 + 恢复动作", "停留更久，带一个按钮")
			ui.Button("失败 + 动作").Key("dev-toast-action").OnClick(func() {
				a.failAction("无法保存 main.go", action{label: "重试", fn: func() { a.flash("已重试，保存成功") }})
			})
		},
		func() {
			labeled("长文本提示", "看它如何换行，到多宽为止")
			ui.Button("长文本").Key("dev-toast-long").OnClick(func() {
				a.flash(strings.Repeat("一条很长的提示，用来看着色与换行。", 8))
			})
		},
		func() {
			labeled("带描述的提示", "标题下面一行说明")
			ui.Button("带描述").Key("dev-toast-description").OnClick(func() {
				c.AddToast(ui.Toast{ID: "dev-description", Title: "已复制 3 个文件", Description: "可以在编辑器里直接粘贴"})
			})
		},
		func() {
			labeled("常驻的提示", "不自己消失，直到被关闭")
			ui.Button("常驻").Key("dev-toast-sticky").OnClick(func() {
				c.AddToast(ui.Toast{ID: "dev-sticky", Title: "常驻提示", Description: "点右侧的关闭按钮才会消失", Timeout: -1})
			})
		},
		func() {
			labeled("堆叠三条", "一次三条，看间距和顺序")
			ui.Button("堆叠").Key("dev-toast-stack").OnClick(func() {
				for i := 1; i <= 3; i++ {
					a.flash(fmt.Sprintf("第 %d 条提示", i))
				}
			})
		},
		func() {
			labeled("全部关闭", "清掉现在所有的提示")
			ui.Button("关闭全部").Key("dev-toast-clear").OnClick(func() {
				c.CloseToast("")
			})
		},
	)
	heading("外观")
	card(func() {
		labeled("浅色与深色", "切换后看提示在两种外观下的样子")
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			for _, o := range []struct{ label, value string }{{"跟随系统", ""}, {"浅色", "light"}, {"深色", "dark"}} {
				ui.Button(o.label).Key("dev-appearance-" + o.value).OnClick(func() {
					a.chooseAppearance(o.value)
					a.post.Post(func() {})
				})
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
func (a *App) devToastPreviews() {
	c := ui.Current()
	pal := colors()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, pv := range previews {
			preview := ui.Box().Style(s.Shrink(1))
			preview.Children(func() {
				toastHead(pal, pv.badge, pv.title, pv.description)
				if pv.action != "" {
					toastActionLook(ui.Box(), s.Palette.Accent).Children(func() {
						ui.Text(pv.action).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(s.Palette.Accent))
					})
				}
				toastCloseLook(ui.Box(), pal).Children(func() { symbolIcon(icons.Close, 9, pal.Muted) })
			})
			toastPillLook(preview, pal, width)
		}
	})
}
