package config

const (
	SidebarXcode  = "xcode"
	SidebarVSCode = "vscode"
	SidebarCustom = "custom"

	MinSidebarFontSize  = 10
	MaxSidebarFontSize  = 16
	MinSidebarRowHeight = 20
	MaxSidebarRowHeight = 40
)

type SidebarMetrics struct {
	FontSize  int
	RowHeight int
}

func (c *Config) SidebarPreset() string {
	switch c.SidebarDensity {
	case SidebarVSCode, SidebarCustom:
		return c.SidebarDensity
	default:
		return SidebarXcode
	}
}

func (c *Config) SidebarMetrics(preset string) SidebarMetrics {
	metrics := SidebarMetrics{FontSize: 13, RowHeight: 26}
	switch preset {
	case SidebarVSCode:
		metrics.RowHeight = 22
	case SidebarCustom:
		if n := c.SidebarFontSize; n >= MinSidebarFontSize && n <= MaxSidebarFontSize {
			metrics.FontSize = n
		}
		if n := c.SidebarRowHeight; n >= MinSidebarRowHeight && n <= MaxSidebarRowHeight {
			metrics.RowHeight = n
		}
	}
	return metrics
}
