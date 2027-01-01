package config

const (
	VibrancySidebar = "sidebar"
	VibrancyWindow  = "window"
	VibrancyGlass   = "glass"
)

// EffectiveVibrancyMaterial returns the window material to draw, defaulting
// to the sidebar material when the stored value is unset or unrecognized.
func (c *Config) EffectiveVibrancyMaterial() string {
	switch c.VibrancyMaterial {
	case VibrancyWindow, VibrancyGlass:
		return c.VibrancyMaterial
	default:
		return VibrancySidebar
	}
}
