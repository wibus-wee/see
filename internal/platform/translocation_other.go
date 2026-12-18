//go:build !darwin

package platform

import (
	"os"
	"path/filepath"
	"strings"
)

// BundleLocationStatus describes macOS translocation or read-only volume execution state (`REQ-REL-070`).
type BundleLocationStatus struct {
	Translocated   bool
	ReadOnlyVolume bool
	BundlePath     string
	TargetPath     string
}

// CanOfferRelocation reports whether See should prompt to move into Applications.
func (s BundleLocationStatus) CanOfferRelocation() bool {
	return s.BundlePath != "" && (s.Translocated || s.ReadOnlyVolume)
}

// InspectBundleLocation is a no-op outside macOS.
func InspectBundleLocation(exePath string) BundleLocationStatus {
	return BundleLocationStatus{}
}

// ClassifyBundleLocation exposes bundle classification cleanly for cross-platform unit tests.
func ClassifyBundleLocation(exePath string, readOnlyFS bool) BundleLocationStatus {
	clean := filepath.ToSlash(filepath.Clean(exePath))
	bundle := ""
	if idx := strings.Index(clean, ".app/"); idx >= 0 {
		bundle = clean[:idx+4]
	} else if strings.HasSuffix(clean, ".app") {
		bundle = clean
	}
	target := ""
	if bundle != "" {
		target = "/Applications/" + filepath.Base(bundle)
	}
	return BundleLocationStatus{
		Translocated:   strings.Contains(clean, "/AppTranslocation/"),
		ReadOnlyVolume: readOnlyFS || strings.HasPrefix(clean, "/Volumes/"),
		BundlePath:     bundle,
		TargetPath:     target,
	}
}

// CopyBundleToApplications is unsupported on non-macOS hosts.
func CopyBundleToApplications(string, string) (string, error) {
	return "", os.ErrInvalid
}
