package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"see/internal/datadir"
	"see/internal/platform"
	"see/internal/updater"
	"see/locales"
)

type releaseLifecycleState struct {
	whatsNewNotice string
	whatsNewNotes  string
	bundleStatus   platform.BundleLocationStatus
	channel        updater.InstallChannel
	channelNotice  string
}

func (a *App) runStartupReleaseLifecycle() {
	if exe, err := os.Executable(); err == nil && exe != "" {
		a.checkBundleRelocation(exe, false, true)
	}
	a.checkPostUpdateLifecycle(loadLocalChangelog())
}

// bundledChangelog is the CHANGELOG.md embedded by the main package, so
// packaged apps can show What's New without shipping a separate resource file.
var bundledChangelog string

// SetBundledChangelog supplies the changelog embedded in the executable.
func SetBundledChangelog(md string) {
	bundledChangelog = md
}

func loadLocalChangelog() string {
	candidates := []string{"CHANGELOG.md"}
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		candidates = append([]string{
			filepath.Join(dir, "CHANGELOG.md"),
			filepath.Join(dir, "..", "Resources", "CHANGELOG.md"),
		}, candidates...)
	}
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil {
			return string(raw)
		}
	}
	return bundledChangelog
}

// checkPostUpdateLifecycle compares current app version against persisted LastVersion,
// updates state.LastVersion, and prepares a non-blocking localized sanitized What's New
// notice covering (prev..curr] on upgrades (`REQ-REL-080`).
func (a *App) checkPostUpdateLifecycle(changelogMD string) bool {
	if a.cfg == nil {
		return false
	}
	curr := strings.TrimSpace(a.version)
	if curr == "" {
		return false
	}
	configSaveMu.Lock()
	st := a.cfg.State()
	prev := strings.TrimSpace(st.LastVersion)
	if curr == prev {
		configSaveMu.Unlock()
		return false
	}
	st.LastVersion = curr
	err := st.Save()
	configSaveMu.Unlock()
	if err != nil {
		a.logErrorf("saving state version: %v", err)
	}

	if prev == "" {
		return false
	}
	sliced := updater.SliceChangelog(changelogMD, prev, curr)
	if sliced == "" {
		sliced = updater.SliceChangelog(changelogMD, "", curr)
	}
	a.release.whatsNewNotes = updater.SanitizeReleaseNotes(sliced)
	a.release.whatsNewNotice = fmt.Sprintf("Updated to v%s (from v%s). Open What's New to inspect changes.", curr, prev)
	a.note(a.release.whatsNewNotice)
	return true
}

func (a *App) openWhatsNewFromMenu() {
	notes := a.release.whatsNewNotes
	if notes == "" {
		notes = updater.SanitizeReleaseNotes(updater.SliceChangelog(loadLocalChangelog(), "", a.version))
		a.release.whatsNewNotes = notes
	}
	if notes == "" {
		a.note("Release notes unavailable locally for v" + a.version)
		return
	}
	a.flash(fmt.Sprintf("See v%s release notes ready (%d chars)", a.version, len(notes)))
}

// diagnosticSummary builds standardized environment details matching bug_report.yml (`REQ-REL-090`).
func (a *App) diagnosticSummary(ctx updater.ChannelContext) string {
	if ctx.Executable == "" {
		if exe, err := os.Executable(); err == nil {
			ctx.Executable = exe
		}
	}
	var logsDir, latestCrash string
	if dr, err := datadir.Resolve(); err == nil {
		ctx.Portable = dr.Portable
		logsDir = dr.LogsDir()
		latestCrash = updater.LatestCrashLog(dr.Cache)
	}
	ch := updater.DetectChannel(ctx)
	a.release.channel = ch
	ver := a.version
	if ver == "" {
		ver = "dev"
	}
	info := updater.CurrentDiagnosticInfo(ver, ch, ctx.Portable)
	info.LogsDir = logsDir
	info.LatestCrashPath = latestCrash
	if sink := a.logs.Sink(); sink != nil {
		if stats, ok := sink.(interface{ Dropped() uint64 }); ok {
			info.DroppedLogCount = stats.Dropped()
		}
	}
	return info.FormatIssueSummary()
}

func (a *App) copyDiagnosticSummary() string {
	summary := a.diagnosticSummary(updater.ChannelContext{})
	if a.ctx == nil {
		a.fail(locales.MsgClipboardUnavailable())
		return summary
	}
	a.copyText(summary)
	a.flash("Copied diagnostic info")
	return summary
}

// channelUpdateGuidance produces non-silent upgrade guidance for every distribution channel (`REQ-REL-050`).
func (a *App) channelUpdateGuidance(latestVersion string, ctx updater.ChannelContext) (updater.InstallChannel, string) {
	ch := updater.DetectChannel(ctx)
	a.release.channel = ch
	msg := fmt.Sprintf("Update v%s available (%s): %s", strings.TrimPrefix(latestVersion, "v"), ch, ch.UpgradeInstruction(latestVersion))
	a.release.channelNotice = msg
	a.note(msg)
	return ch, msg
}

// checkBundleRelocation inspects macOS translocation / read-only volume launch state (`REQ-REL-070`).
func (a *App) checkBundleRelocation(exePath string, forceReadOnly bool, probeLive bool) platform.BundleLocationStatus {
	var st platform.BundleLocationStatus
	if probeLive && !forceReadOnly {
		st = platform.InspectBundleLocation(exePath)
	} else {
		st = platform.ClassifyBundleLocation(exePath, forceReadOnly)
	}
	a.release.bundleStatus = st
	if st.CanOfferRelocation() {
		a.note("See is running from a read-only or translocated location. Move " + filepath.Base(st.BundlePath) + " to Applications.")
	}
	return st
}
