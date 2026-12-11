package app

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"see/internal/atomicfile"
)

type updateStage int

const (
	updateChecking updateStage = iota
	updateAvailable
	updateDownloading
	updateInstalling
	updateReady
	updateCurrent
	updateUnavailable
	updateCheckFailed
	updateInstallFailed
)

type updatePreferences struct {
	AutomaticChecks    *bool     `json:"automaticChecks,omitempty"`
	AutomaticDownloads bool      `json:"automaticDownloads,omitzero"`
	SkippedVersion     string    `json:"skippedVersion,omitzero"`
	LastCheck          time.Time `json:"lastCheck,omitzero"`
}

// updateWindow is shared by all See windows and is only accessed on the UI thread.
type updateWindow struct {
	app       *App
	window    *mygo.Window
	stage     *ui.Signal[updateStage]
	release   *ui.Signal[*mygo.Update]
	progress  *ui.Signal[int]
	automatic *ui.Signal[bool]
	detail    string
	relaunch  func()

	preferences updatePreferences
	path        string
	timer       *time.Timer
	cancelCheck context.CancelFunc
	checkID     uint64
	started     bool
	manual      bool
	lastFailure time.Time
}

func newUpdateWindow(a *App) *updateWindow {
	return &updateWindow{
		app:       a,
		stage:     ui.NewSignal(updateChecking),
		release:   ui.NewSignal[*mygo.Update](nil),
		progress:  ui.NewSignal(-1),
		automatic: ui.NewSignal(true),
	}
}

func (u *updateWindow) start() {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil {
		path := filepath.Join(dir, "updater.json")
		data, err := os.ReadFile(path)
		if err == nil {
			if json.Unmarshal(data, &u.preferences) != nil {
				u.preferences = updatePreferences{}
			}
		}
		if err == nil || os.IsNotExist(err) {
			u.path = path
		}
	}
	if on := u.preferences.AutomaticChecks; on != nil {
		u.automatic.Set(*on)
	}
	u.schedule(true)
}

func (u *updateWindow) save() {
	if u.path == "" {
		return
	}
	if err := atomicfile.WriteFilePerm(u.path, 0o600, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(u.preferences)
	}); err != nil {
		log.Printf("see: save update preferences: %v", err)
	}
}

func (u *updateWindow) setAutomatic(on bool) {
	u.automatic.Set(on)
	u.preferences.AutomaticChecks = &on
	u.save()
	u.schedule(!u.started)
}

func (u *updateWindow) installing() bool {
	stage := u.stage.Get()
	return stage == updateDownloading || stage == updateInstalling
}

func (u *updateWindow) schedule(first bool) {
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	if u.window != nil || u.cancelCheck != nil || u.installing() ||
		u.stage.Get() == updateReady || !u.automatic.Get() || !mygo.Updater.Enabled() {
		return
	}
	now := time.Now()
	wait := 10 * time.Second
	if !first {
		last := u.preferences.LastCheck
		if last.After(now) {
			last = now
		}
		due := last.Add(24 * time.Hour)
		if !u.lastFailure.IsZero() {
			due = u.lastFailure.Add(time.Hour)
		}
		wait = max(wait, due.Sub(now))
	}
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		mygo.RunOnMain(func() {
			if u.timer == timer {
				u.timer = nil
				u.check(false)
			}
		})
	})
	u.timer = timer
}

func (u *updateWindow) check(manual bool) {
	if u.window != nil && u.stage.Get() != updateCheckFailed {
		if manual {
			u.window.Focus()
		}
		return
	}
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	u.manual = u.manual || manual
	if u.cancelCheck != nil || u.installing() || u.stage.Get() == updateReady {
		if manual {
			u.open()
		}
		return
	}
	u.started = true
	u.release.Set(nil)
	u.detail = ""
	if !mygo.Updater.Enabled() {
		u.stage.Set(updateUnavailable)
		if manual {
			u.open()
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	u.cancelCheck = cancel
	u.checkID++
	id := u.checkID
	u.stage.Set(updateChecking)
	if manual {
		u.open()
	}
	go func() {
		release, err := mygo.Updater.Check(ctx)
		mygo.RunOnMain(func() {
			if u.cancelCheck == nil || u.checkID != id {
				return
			}
			cancel()
			u.cancelCheck = nil
			u.checked(release, err)
		})
	}()
}

func (u *updateWindow) checked(release *mygo.Update, err error) {
	if err != nil {
		u.lastFailure = time.Now()
		u.detail = err.Error()
		u.stage.Set(updateCheckFailed)
		u.schedule(false)
		return
	}
	u.lastFailure = time.Time{}
	u.preferences.LastCheck = time.Now()
	u.save()
	if release == nil || (!u.manual && (!u.automatic.Get() || release.Version == u.preferences.SkippedVersion)) {
		u.stage.Set(updateCurrent)
		u.schedule(false)
		return
	}
	u.release.Set(release)
	u.stage.Set(updateAvailable)
	if !u.manual && u.preferences.AutomaticDownloads {
		u.install(false)
		return
	}
	u.open()
}

func (u *updateWindow) skip() {
	u.preferences.SkippedVersion = u.release.Get().Version
	u.save()
	u.window.Close()
}

func (u *updateWindow) install(relaunch bool) {
	if stage := u.stage.Get(); stage != updateAvailable && stage != updateInstallFailed {
		return
	}
	release := u.release.Get()
	u.progress.Set(-1)
	u.stage.Set(updateDownloading)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		previous := -1
		err := release.Install(ctx, func(downloaded, total int64) {
			if total <= 0 {
				return
			}
			pct := int(100 * float64(downloaded) / float64(total))
			if pct == previous {
				return
			}
			previous = pct
			mygo.RunOnMain(func() {
				u.progress.Set(min(pct, 100))
				if downloaded >= total {
					u.stage.Set(updateInstalling)
				} else {
					u.stage.Set(updateDownloading)
				}
			})
		})
		mygo.RunOnMain(func() {
			if err != nil {
				u.detail = err.Error()
				u.stage.Set(updateInstallFailed)
				u.schedule(false)
				return
			}
			u.stage.Set(updateReady)
			if relaunch {
				u.relaunch()
			}
		})
	}()
}
