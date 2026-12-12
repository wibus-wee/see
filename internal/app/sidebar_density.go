package app

import (
	"github.com/egoist/mygo/ui"

	"see/internal/config"
)

var sidebarDensityRevision = ui.NewSignal(0)

func refreshSidebarDensity() {
	sidebarDensityRevision.Set(sidebarDensityRevision.Peek() + 1)
}

func (a *App) sidebarPreset() string {
	sidebarDensityRevision.Get()
	return a.cfg.SidebarPreset()
}

func (a *App) sidebarMetrics() config.SidebarMetrics {
	return a.cfg.SidebarMetrics(a.sidebarPreset())
}

func (a *App) sidebarFontSize() float32 {
	return float32(a.sidebarMetrics().FontSize)
}

func (a *App) sidebarRowHeight() float32 {
	return float32(a.sidebarMetrics().RowHeight)
}

func sidebarIconSize(metrics config.SidebarMetrics) float32 {
	return float32(min(metrics.FontSize+3, metrics.RowHeight-4))
}

func (a *App) sidebarIconSize() float32 {
	return sidebarIconSize(a.sidebarMetrics())
}

func (a *App) updateSidebarDensity() {
	refreshSidebarDensity()
	a.saveConfig()
}
