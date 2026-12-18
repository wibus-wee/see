package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestClassifyBundleLocationAndCopy(t *testing.T) {
	trans := ClassifyBundleLocation("/private/var/folders/xx/AppTranslocation/GUID/d/See.app/Contents/MacOS/See", false)
	if !trans.Translocated || !trans.CanOfferRelocation() || filepath.ToSlash(trans.TargetPath) != "/Applications/See.app" {
		t.Fatalf("unexpected translocated classification: %+v", trans)
	}
	dmg := ClassifyBundleLocation("/Volumes/See 0.4.3/See.app/Contents/MacOS/See", false)
	if !dmg.ReadOnlyVolume || !dmg.CanOfferRelocation() {
		t.Fatalf("unexpected DMG classification: %+v", dmg)
	}
	apps := ClassifyBundleLocation("/Applications/See.app/Contents/MacOS/See", false)
	if apps.CanOfferRelocation() {
		t.Fatalf("/Applications install should not offer relocation: %+v", apps)
	}

	if runtime.GOOS == "darwin" {
		tmp := t.TempDir()
		srcBundle := filepath.Join(tmp, "See.app")
		_ = os.MkdirAll(filepath.Join(srcBundle, "Contents", "MacOS"), 0o755)
		_ = os.WriteFile(filepath.Join(srcBundle, "Contents", "MacOS", "See"), []byte("bin"), 0o755)
		dstDir := filepath.Join(tmp, "Apps")
		dst, err := CopyBundleToApplications(srcBundle, dstDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dst, "Contents", "MacOS", "See")); err != nil {
			t.Fatal(err)
		}
	}
}
