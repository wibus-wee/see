package app

import (
	"time"

	"see/internal/uiguard"
)

func (a *App) ensureFrameDiag() *uiguard.FrameDiag {
	if a.frameDiag == nil {
		a.frameDiag = uiguard.NewFrameDiagFromEnv()
	}
	return a.frameDiag
}

func (a *App) beginFrameDiag() time.Time {
	return a.ensureFrameDiag().BeginFrame()
}

func (a *App) endFrameDiag(start time.Time) {
	a.ensureFrameDiag().EndFrame(start)
}

func (a *App) frameDiagStats() uiguard.FrameStats {
	return a.ensureFrameDiag().Snapshot()
}
