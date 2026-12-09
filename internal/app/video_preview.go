package app

import (
	"fmt"
	"path/filepath"
	"see/locales"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

type videoPreview struct {
	player *ui.VideoPlayer
	err    error
}

func isVideoPath(path string) bool {
	if strings.Contains(path, "://") {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".wmv":
		return true
	}
	return false
}

func (a *App) videoPreview(g *group, d *doc) {
	if g.videos == nil {
		g.videos = make(map[string]*videoPreview)
	}
	v := g.videos[d.path]
	if v == nil {
		v = &videoPreview{}
		g.videos[d.path] = v
		v.player, v.err = video.Open(d.path)
	}
	if v.err == nil && v.player != nil {
		v.err = v.player.Err()
	}
	if v.err != nil {
		if v.player != nil {
			v.player.Close()
		}
		a.message(locales.VideoFailed(), v.err.Error(), locales.Retry(), func() {
			if v.player != nil {
				v.player.Close()
			}
			delete(g.videos, d.path)
		})
		return
	}
	p := v.player
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(16), style.Gap(10)).Label(locales.VideoPreview()).Children(func() {
		ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			ui.Video(p).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(locales.VideoPreview())
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !p.Ready() {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgLoading()).Style(style.TextColor(colors().Muted))
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label := locales.VideoPlay()
			if p.Playing() {
				label = locales.VideoPause()
			}
			ui.Button(label).Key("video-play").OnClick(func() {
				if p.Playing() {
					p.Pause()
				} else {
					p.Play()
				}
			})
			pos, dur := p.Position().Seconds(), p.Duration().Seconds()
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep pos in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&pos, 0, max(dur, 0.001)).Key("video-seek").Style(style.Grow(1)).Disabled(dur <= 0).Label(locales.VideoSeek()).Changed() {
				p.Seek(time.Duration(pos * float64(time.Second)))
			}
			clock := func(t time.Duration) string { s := int(t / time.Second); return fmt.Sprintf("%d:%02d", s/60, s%60) }
			ui.Text(clock(p.Position()) + " / " + clock(p.Duration())).Style(style.SingleLine(true))
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label := locales.VideoMute()
			if p.Muted() {
				label = locales.VideoUnmute()
			}
			ui.Button(label).Key("video-mute").OnClick(func() {
				p.SetMuted(!p.Muted())
			})
			ui.Text(locales.VideoVolume())
			volume := p.Volume()
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep volume in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&volume, 0, 1).Key("video-volume").Style(style.Width(140)).Label(locales.VideoVolume()).Changed() {
				p.SetVolume(volume)
			}
			loop := p.Loop()
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep loop in a *ui.Signal and pass it
			ui.Checkbox(&loop, locales.VideoLoop()).Key("video-loop").OnClick(func() { p.SetLoop(loop) })
		})
	})
}
