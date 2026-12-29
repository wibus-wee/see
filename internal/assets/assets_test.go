package assets

import "testing"

func TestIconsSupported(t *testing.T) {
	for name, icon := range map[string]interface{ Unsupported() []string }{
		"stable":          Icon,
		"canary":          CanaryIcon,
		"wibus-signature": WibusSignature,
	} {
		if missing := icon.Unsupported(); len(missing) != 0 {
			t.Errorf("%s icon has unsupported SVG features: %v", name, missing)
		}
	}
}
