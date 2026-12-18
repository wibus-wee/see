//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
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

// InspectBundleLocation inspects exePath for macOS App Translocation or read-only volume execution.
func InspectBundleLocation(exePath string) BundleLocationStatus {
	readOnly := false
	if exePath != "" {
		var st unix.Statfs_t
		if err := unix.Statfs(exePath, &st); err == nil {
			readOnly = (st.Flags & unix.MNT_RDONLY) != 0
		}
	}
	return ClassifyBundleLocation(exePath, readOnly)
}

// ClassifyBundleLocation classifies a macOS bundle path purely for testing and UI guidance.
func ClassifyBundleLocation(exePath string, readOnlyFS bool) BundleLocationStatus {
	clean := filepath.Clean(exePath)
	bundle := extractAppBundlePath(clean)
	translocated := strings.Contains(filepath.ToSlash(clean), "/AppTranslocation/")
	roVol := readOnlyFS || strings.HasPrefix(filepath.ToSlash(clean), "/Volumes/")
	target := ""
	if bundle != "" {
		target = filepath.Join("/Applications", filepath.Base(bundle))
	}
	return BundleLocationStatus{
		Translocated:   translocated,
		ReadOnlyVolume: roVol,
		BundlePath:     bundle,
		TargetPath:     target,
	}
}

func extractAppBundlePath(p string) string {
	slashed := filepath.ToSlash(p)
	idx := strings.Index(slashed, ".app/")
	if idx >= 0 {
		return filepath.FromSlash(slashed[:idx+4])
	}
	if strings.HasSuffix(slashed, ".app") {
		return filepath.FromSlash(slashed)
	}
	return ""
}

// CopyBundleToApplications copies srcBundle into applicationsDir cleanly for migration away from DMGs.
func CopyBundleToApplications(srcBundle, applicationsDir string) (string, error) {
	if srcBundle == "" {
		return "", os.ErrInvalid
	}
	if applicationsDir == "" {
		applicationsDir = "/Applications"
	}
	dst := filepath.Join(applicationsDir, filepath.Base(srcBundle))
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	err := filepath.Walk(srcBundle, func(path string, info os.FileInfo, wErr error) error {
		if wErr != nil {
			return wErr
		}
		rel, err := filepath.Rel(srcBundle, path)
		if err != nil || rel == "." {
			return err
		}
		outPath := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(outPath, info.Mode().Perm())
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(outPath, raw, info.Mode().Perm())
	})
	return dst, err
}
