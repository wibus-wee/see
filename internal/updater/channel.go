package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// InstallChannel identifies how the running copy of See was installed or mounted,
// governing self-update capability vs explicit external upgrade instructions (`REQ-REL-050`).
type InstallChannel string

const (
	ChannelSelfUpdate   InstallChannel = "self-update"
	ChannelHomebrew     InstallChannel = "homebrew"
	ChannelScoop        InstallChannel = "scoop"
	ChannelWinget       InstallChannel = "winget"
	ChannelDeb          InstallChannel = "deb"
	ChannelRPM          InstallChannel = "rpm"
	ChannelPacman       InstallChannel = "pacman"
	ChannelPortable     InstallChannel = "portable"
	ChannelReadOnlyDMG  InstallChannel = "readonly-dmg"
	ChannelTranslocated InstallChannel = "translocated"
)

// ChannelContext describes filesystem and environment signals used to identify InstallChannel.
type ChannelContext struct {
	OS           string
	Executable   string
	Portable     bool
	Translocated bool
	ReadOnly     bool
	Env          map[string]string
	HasFile      func(path string) bool
}

// IsCanary reports whether version is a canary prerelease build.
func IsCanary(version string) bool {
	return strings.Contains(strings.ToLower(version), "-canary")
}

// UpdateFeedURL returns the isolated update feed URL for stable vs canary channels.
func UpdateFeedURL(repo, version string) string {
	if repo == "" {
		repo = "wibus-wee/see"
	}
	if IsCanary(version) {
		return "https://github.com/" + repo + "/releases/download/canary"
	}
	return "https://github.com/" + repo + "/releases/latest/download"
}

// DetectChannel identifies the active distribution channel from executable path,
// portable marker, read-only/translocated state, and package manager hints.
func DetectChannel(ctx ChannelContext) InstallChannel {
	osName := ctx.OS
	if osName == "" {
		osName = runtime.GOOS
	}
	exe := filepath.ToSlash(ctx.Executable)
	low := strings.ToLower(exe)
	hasFile := ctx.HasFile
	if hasFile == nil {
		hasFile = func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		}
	}

	if ctx.Translocated || strings.Contains(exe, "/AppTranslocation/") {
		return ChannelTranslocated
	}
	if ctx.ReadOnly || (osName == "darwin" && strings.HasPrefix(exe, "/Volumes/")) {
		return ChannelReadOnlyDMG
	}
	if ctx.Portable {
		return ChannelPortable
	}

	switch osName {
	case "darwin":
		if ctx.Env["HOMEBREW_PREFIX"] != "" || strings.Contains(low, "/homebrew/") || strings.Contains(low, "/caskroom/") {
			return ChannelHomebrew
		}
	case "windows":
		if strings.Contains(low, "/scoop/apps/see/") || strings.Contains(low, `\scoop\apps\see\`) || ctx.Env["SCOOP"] != "" {
			return ChannelScoop
		}
		if strings.Contains(low, "/winget/packages/") || strings.Contains(low, "windowsapps") {
			return ChannelWinget
		}
	case "linux":
		if strings.HasPrefix(exe, "/usr/") || strings.HasPrefix(exe, "/bin/") {
			if hasFile("/var/lib/pacman/local") {
				return ChannelPacman
			}
			if hasFile("/var/lib/rpm") || hasFile("/usr/lib/sysimage/rpm") {
				return ChannelRPM
			}
			if hasFile("/var/lib/dpkg/status") {
				return ChannelDeb
			}
		}
	}
	return ChannelSelfUpdate
}

// CanSelfUpdate reports whether in-app binary replacement is permitted and supported.
func (c InstallChannel) CanSelfUpdate() bool {
	return c == ChannelSelfUpdate
}

// ShouldNotifyUpdate ALWAYS returns true so non-self-updatable copies (package managers,
// portable, read-only mounts) never fall into silent blind spots when a new release exists.
func (c InstallChannel) ShouldNotifyUpdate() bool {
	return true
}

// UpgradeInstruction returns an actionable user-facing upgrade instruction for c.
func (c InstallChannel) UpgradeInstruction(version string) string {
	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if ver == "" {
		ver = "latest"
	}
	switch c {
	case ChannelHomebrew:
		return "brew upgrade --cask see"
	case ChannelScoop:
		return "scoop update see"
	case ChannelWinget:
		return "winget upgrade --id wibus-wee.See"
	case ChannelDeb:
		return fmt.Sprintf("Download and install the updated .deb (%s) from https://github.com/wibus-wee/see/releases/latest", ver)
	case ChannelRPM:
		return "sudo dnf upgrade see"
	case ChannelPacman:
		return "sudo pacman -Syu see"
	case ChannelPortable:
		return fmt.Sprintf("Download the new portable archive (%s) from https://github.com/wibus-wee/see/releases/latest and replace your portable folder", ver)
	case ChannelReadOnlyDMG, ChannelTranslocated:
		return "Move See.app to Applications first so automatic updates can run."
	default:
		return fmt.Sprintf("Click Install Update to upgrade to %s automatically.", ver)
	}
}
