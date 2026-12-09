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
	player    *ui.VideoPlayer
	err       error
	posSig    *ui.Signal[float64]
	volumeSig *ui.Signal[float64]
	loopSig   *ui.Signal[bool]
	mutedSig  *ui.Signal[bool]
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
	ui.DynamicOn(func() error {
		if v.err != nil {
			return v.err
		}
		return v.player.Err()
	}, func(err error) {
		if err != nil {
			a.message(locales.VideoFailed(), err.Error(), locales.Retry(), func() {
				g.closeVideo(d.path)
				g.touch()
			})
			return
		}
		a.videoPlayerView(v)
	})
}

func (a *App) videoPlayerView(v *videoPreview) {
	p := v.player
	if v.posSig == nil {
		v.posSig = ui.NewSignal(float64(0))
		v.volumeSig = ui.NewSignal(p.Volume())
		v.loopSig = ui.NewSignal(p.Loop())
		v.mutedSig = ui.NewSignal(p.Muted())
	}
	ui.Watch(func() float64 { return p.Position().Seconds() }, func(pos, _ float64) {
		v.posSig.Set(pos)
	})
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(16), style.Gap(10)).Label(locales.VideoPreview()).Children(func() {
		ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			ui.Video(p).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(locales.VideoPreview())
		})
		ui.Show(func() bool { return !p.Ready() }, func() {
			ui.Text(locales.MsgLoading()).Style(style.TextColor(func() style.Color { return colors().Muted }))
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Button(func() string {
				if p.IsPlaying() {
					return locales.VideoPause()
				}
				return locales.VideoPlay()
			}).Key("video-play").OnClick(func() {
				if p.Playing() {
					p.Pause()
				} else {
					p.Play()
				}
			})
			ui.DynamicOn(p.Duration, func(dur time.Duration) {
				ui.Slider(v.posSig, 0, max(dur.Seconds(), 0.001)).Key("video-seek").Style(style.Grow(1)).Disabled(dur <= 0).Label(locales.VideoSeek()).OnChange(func() {
					p.Seek(time.Duration(v.posSig.Peek() * float64(time.Second)))
				})
			})
			clock := func(t time.Duration) string { s := int(t / time.Second); return fmt.Sprintf("%d:%02d", s/60, s%60) }
			ui.Text(func() string { return clock(p.Position()) + " / " + clock(p.Duration()) }).Style(style.SingleLine(true))
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Button(func() string {
				if v.mutedSig.Get() {
					return locales.VideoUnmute()
				}
				return locales.VideoMute()
			}).Key("video-mute").OnClick(func() {
				p.SetMuted(!p.Muted())
				v.mutedSig.Set(p.Muted())
			})
			ui.Text(locales.VideoVolume())
			ui.Slider(v.volumeSig, 0, 1).Key("video-volume").Style(style.Width(140)).Label(locales.VideoVolume()).OnChange(func() {
				p.SetVolume(v.volumeSig.Peek())
			})
			ui.Checkbox(v.loopSig, locales.VideoLoop()).Key("video-loop").OnChange(func() {
				p.SetLoop(v.loopSig.Peek())
			})
		})
	})
}
